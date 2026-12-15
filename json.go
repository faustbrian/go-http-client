package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"

	retry "github.com/faustbrian/go-retry/v3"
	"golang.org/x/net/idna"
)

const jsonMediaType = "application/json"

// jsonDefaults holds the validated Config fields that only GetJSON and
// PostJSON read, so Do keeps its existing behavior.
type jsonDefaults struct {
	baseURL          string
	header           http.Header
	maximumBodyBytes int64
	// originGuard strips the Config.Header names from any physical attempt,
	// including a followed redirect, whose origin differs from the base. It is
	// nil when Config.Header is empty.
	originGuard *Middleware
}

// jsonOriginGuardName names the attempt middleware GetJSON and PostJSON add.
const jsonOriginGuardName = "json-default-header-origin"

func newJSONDefaults(config Config) (jsonDefaults, error) {
	var base *url.URL
	if config.BaseURL != "" {
		if _, err := NewRequestSpec(config.BaseURL, ""); err != nil {
			return jsonDefaults{}, fmt.Errorf("%w: base URL: %w", ErrInvalidConfig, err)
		}
		parsed, err := url.Parse(config.BaseURL)
		if err != nil || parsed.RawQuery != "" || parsed.ForceQuery {
			return jsonDefaults{}, fmt.Errorf("%w: base URL must not contain a query", ErrInvalidConfig)
		}
		base = parsed
	}
	if config.MaximumJSONBodyBytes < 0 || config.MaximumJSONBodyBytes > maximumDecodeBytes {
		return jsonDefaults{}, fmt.Errorf("%w: maximum JSON body bytes must be within [0,%d]", ErrInvalidConfig, maximumDecodeBytes)
	}
	header := make(http.Header, len(config.Header))
	for name, values := range config.Header {
		canonicalName, err := validateHeader(name, values)
		if err != nil {
			return jsonDefaults{}, fmt.Errorf("%w: default header: %w", ErrInvalidConfig, err)
		}
		if reservedJSONDefaultHeader(canonicalName) {
			return jsonDefaults{}, fmt.Errorf("%w: default header %s is not allowed", ErrInvalidConfig, canonicalName)
		}
		if _, duplicate := header[canonicalName]; duplicate {
			return jsonDefaults{}, fmt.Errorf("%w: default header %s is set more than once", ErrInvalidConfig, canonicalName)
		}
		header[canonicalName] = append([]string(nil), values...)
	}
	maximumBodyBytes := config.MaximumJSONBodyBytes
	if maximumBodyBytes == 0 {
		maximumBodyBytes = defaultMaximumDecodeBytes
	}

	defaults := jsonDefaults{baseURL: config.BaseURL, header: header, maximumBodyBytes: maximumBodyBytes}
	if len(header) > 0 && base != nil {
		baseOrigin, ok := comparisonOrigin(base)
		if !ok {
			return jsonDefaults{}, fmt.Errorf("%w: base URL host cannot be converted to ASCII", ErrInvalidConfig)
		}
		guard, err := newJSONOriginGuard(baseOrigin, header)
		if err != nil {
			return jsonDefaults{}, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
		}
		defaults.originGuard = &guard
	}

	return defaults, nil
}

// newJSONOriginGuard runs innermost on every physical attempt, after all
// caller middleware, so the names are removed from what reaches the wire.
// net/http copies non-credential headers to every redirect hop, including a
// cross-origin or https-to-http one, so the origin check is per attempt.
func newJSONOriginGuard(baseOrigin string, header http.Header) (Middleware, error) {
	names := make([]string, 0, len(header))
	for name := range header {
		names = append(names, name)
	}

	return NewTransportMiddleware(MiddlewareOptions{
		Name:     jsonOriginGuardName,
		Scope:    ScopeAttempt,
		Layer:    MiddlewareOneShot,
		Priority: math.MaxInt,
	}, func(request *http.Request, next Next) (*http.Response, error) {
		origin, ok := "", false
		if request.URL != nil {
			origin, ok = comparisonOrigin(request.URL)
		}
		if !ok || origin != baseOrigin {
			for _, name := range names {
				request.Header.Del(name)
			}
		}

		return next(request)
	})
}

// comparisonOrigin canonicalizes scheme, host and port only to compare two
// origins. It converts the host the way net/http does before dialing: an
// ASCII host is lowercased in ASCII only, so hosts outside DNS label rules
// such as billing_api still work, and a non-ASCII host is converted with
// idna.Lookup. A default port is dropped; a trailing dot is kept, because a
// name with and without one can resolve differently. ok is false when the
// host cannot be converted, and the caller then treats the origin as foreign.
func comparisonOrigin(target *url.URL) (origin string, ok bool) {
	scheme := asciiLower(target.Scheme)
	host := target.Hostname()
	if isASCII(host) {
		host = asciiLower(host)
	} else {
		converted, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return "", false
		}
		host = asciiLower(converted)
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := target.Port()
	if scheme == "http" && port == "80" || scheme == "https" && port == "443" {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}

	return scheme + "://" + host, true
}

func isASCII(value string) bool {
	for index := 0; index < len(value); index++ {
		if value[index] >= 0x80 {
			return false
		}
	}

	return true
}

// asciiLower lowercases only A-Z; strings.ToLower would fold non-ASCII
// letters into names net/http dials differently.
func asciiLower(value string) string {
	return strings.Map(func(character rune) rune {
		if character >= 'A' && character <= 'Z' {
			return character + ('a' - 'A')
		}
		return character
	}, value)
}

// jsonDefaultHeaderNamesKey carries the Config.Header names of a JSON helper
// operation, so idempotency middleware can refuse a key that came from a
// client-wide default rather than the operation.
type jsonDefaultHeaderNamesKey struct{}

func jsonDefaultHeaderName(ctx context.Context, name string) bool {
	header, _ := ctx.Value(jsonDefaultHeaderNamesKey{}).(http.Header)
	_, found := header[name]

	return found
}

// reservedJSONDefaultHeader rejects credentials, which belong to
// origin-bound authentication middleware, the default idempotency key, which
// must differ per operation, and fields the request body or transport owns.
func reservedJSONDefaultHeader(name string) bool {
	switch name {
	case "Authorization", "Proxy-Authorization", "Cookie", "Idempotency-Key", "Host",
		"Content-Length", "Content-Type", "Transfer-Encoding", "Trailer", "Te":
		return true
	default:
		return false
	}
}

// GetJSON sends GET for reference, resolved against Config.BaseURL, through
// the client pipeline. A non-2xx status returns *HTTPStatusError after a
// bounded drain. When retry middleware stops after a rejected response, such
// as a go-retry ExhaustedError after the last attempt or a budget or
// cancellation stop during backoff, the error joins that stop with an
// *HTTPStatusError for the final status, so errors.As finds either. That
// synthesized error has no Header, RequestID or Excerpt, and Retryable is
// false as ClassifyResponse reports it here. Other middleware errors pass
// through. A 2xx body must be one JSON document within
// Config.MaximumJSONBodyBytes; an empty body, another media type or trailing
// data fails, while 204, 205 and 1xx responses return the zero value. The
// response body is always closed.
//
// References with a scheme, authority or fragment fail with ErrInvalidURL.
// The Config.Header names are removed from every physical attempt whose
// origin differs from Config.BaseURL, including a followed redirect to
// another host or port or from https to http. Origins compare scheme, the
// host as net/http dials it (ASCII-lowercased, or IDNA-converted when it is
// not ASCII; a trailing dot makes a different origin) and the port with a
// default port dropped; a host that cannot be converted counts as foreign.
func GetJSON[T any](ctx context.Context, client *Client, reference string) (T, error) {
	return doJSON[T](ctx, client, http.MethodGet, reference, nil)
}

// PostJSON marshals body with encoding/json and sends it as an
// application/json POST, then handles the response like GetJSON. The encoded
// body is replayable, but the default retry policy repeats POST only when
// idempotency middleware applied a key; see NewDefaultRetryMiddleware.
// A 201 or 202 response with an empty body usually fails with
// *UnexpectedContentTypeError, because it carries no Content-Type; call Do
// for endpoints that answer without a body. The caller bounds the size
// of body.
func PostJSON[T any](ctx context.Context, client *Client, reference string, body any) (T, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		var zero T
		return zero, fmt.Errorf("%w: encode JSON: %w", ErrInvalidBody, err)
	}
	requestBody, err := NewBytesBody(jsonMediaType, encoded)
	if err != nil {
		var zero T
		return zero, err
	}

	return doJSON[T](ctx, client, http.MethodPost, reference, requestBody)
}

func doJSON[T any](ctx context.Context, client *Client, method string, reference string, body RequestBody) (T, error) {
	var zero T
	if client == nil {
		return zero, fmt.Errorf("%w: client is nil", ErrInvalidConfig)
	}
	if len(client.json.header) > 0 && ctx != nil {
		ctx = context.WithValue(ctx, jsonDefaultHeaderNamesKey{}, client.json.header)
	}
	request, err := client.json.request(ctx, method, reference, body)
	if err != nil {
		return zero, err
	}
	response, err := client.do(request, client.jsonPipeline)
	if err != nil {
		return zero, withFinalStatus(err)
	}
	if err := ClassifyResponse(response, StatusOptions{}); err != nil {
		return zero, err
	}

	return DecodeJSONResponse[T](response, DecodeOptions{MaximumBodyBytes: client.json.maximumBodyBytes})
}

func (defaults jsonDefaults) request(ctx context.Context, method string, reference string, body RequestBody) (*http.Request, error) {
	if defaults.baseURL == "" {
		return nil, fmt.Errorf("%w: JSON helpers require a base URL", ErrInvalidConfig)
	}
	spec, err := NewRequestSpec(defaults.baseURL, reference)
	if err != nil {
		return nil, err
	}
	if _, accept := defaults.header["Accept"]; !accept {
		if spec, err = spec.WithHeader(LayerClient, "Accept", jsonMediaType); err != nil {
			return nil, err
		}
	}
	for name, values := range defaults.header {
		if spec, err = spec.WithHeader(LayerClient, name, values...); err != nil {
			return nil, err
		}
	}
	if body != nil {
		if spec, err = spec.WithBody(body); err != nil {
			return nil, err
		}
	}

	return spec.Build(ctx, method)
}

// withFinalStatus joins an *HTTPStatusError to a retry stop whose final
// attempt was a rejected response but which carries no status error of its
// own, so callers can match a rejected status the same way with or without
// retry middleware. The status comes from the stop itself or, for elapsed
// budget and cancellation stops, from the last retry history entry.
func withFinalStatus(err error) error {
	var statusErr *HTTPStatusError
	if errors.As(err, &statusErr) {
		return err
	}
	code, ok := retryStopStatus(err)
	if !ok || code < 100 || code > 999 {
		return err
	}

	// Retryable matches ClassifyResponse with the helpers' StatusOptions,
	// which configure no retry classifier.
	return errors.Join(err, &HTTPStatusError{StatusCode: code})
}

type statusCoder interface{ StatusCode() int }

func retryStopStatus(err error) (int, bool) {
	var status statusCoder
	if errors.As(err, &status) {
		return status.StatusCode(), true
	}
	var stop interface{ Result() retry.Result }
	if !errors.As(err, &stop) {
		return 0, false
	}
	history := stop.Result().History
	if len(history) == 0 || !errors.As(history[len(history)-1].Err, &status) {
		return 0, false
	}

	return status.StatusCode(), true
}

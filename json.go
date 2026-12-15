package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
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
	var baseOrigin string
	if config.BaseURL != "" {
		if _, err := NewRequestSpec(config.BaseURL, ""); err != nil {
			return jsonDefaults{}, fmt.Errorf("%w: base URL: %w", ErrInvalidConfig, err)
		}
		base, err := url.Parse(config.BaseURL)
		if err != nil || base.RawQuery != "" || base.ForceQuery {
			return jsonDefaults{}, fmt.Errorf("%w: base URL must not contain a query", ErrInvalidConfig)
		}
		if baseOrigin, err = canonicalOrigin(base); err != nil {
			return jsonDefaults{}, fmt.Errorf("%w: base URL: %w", ErrInvalidConfig, err)
		}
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
	if len(header) > 0 && baseOrigin != "" {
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
		origin, err := requestOrigin(request)
		if err != nil || origin != baseOrigin {
			for _, name := range names {
				request.Header.Del(name)
			}
		}

		return next(request)
	})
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
// bounded drain. When retry middleware stops on a status, such as a go-retry
// ExhaustedError after the last attempt, the error joins that stop with an
// *HTTPStatusError for the final status, so errors.As finds either; that
// synthesized error has no headers or excerpt. Other middleware errors pass
// through. A 2xx body must be one JSON document within
// Config.MaximumJSONBodyBytes; an empty body, another media type or trailing
// data fails, while 204, 205 and 1xx responses return the zero value. The
// response body is always closed.
//
// References with a scheme, authority or fragment fail with ErrInvalidURL.
// The Config.Header names are removed from every physical attempt whose
// origin (scheme, host and port) differs from Config.BaseURL, including a
// followed redirect to another host or from https to http.
func GetJSON[T any](ctx context.Context, client *Client, reference string) (T, error) {
	return doJSON[T](ctx, client, http.MethodGet, reference, nil)
}

// PostJSON marshals body with encoding/json and sends it as an
// application/json POST, then handles the response like GetJSON. The encoded
// body is replayable, but the default retry policy repeats POST only when
// idempotency middleware applied a key; see NewDefaultRetryMiddleware.
// A 201 or 202 response with an empty body fails as an empty JSON document;
// call Do for endpoints that answer without one. The caller bounds the size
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
	request, err := client.json.request(ctx, method, reference, body)
	if err != nil {
		return zero, err
	}
	var response *http.Response
	if client.json.originGuard != nil {
		response, err = client.DoWithMiddleware(request, *client.json.originGuard)
	} else {
		response, err = client.Do(request)
	}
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

// withFinalStatus joins an *HTTPStatusError to a retry stop that carries the
// final response status but no status error of its own, so callers can match
// a rejected status the same way with or without retry middleware.
func withFinalStatus(err error) error {
	var statusErr *HTTPStatusError
	if errors.As(err, &statusErr) {
		return err
	}
	var status interface{ StatusCode() int }
	if !errors.As(err, &status) {
		return err
	}
	code := status.StatusCode()
	if code < 100 || code > 999 {
		return err
	}

	return errors.Join(err, &HTTPStatusError{StatusCode: code, Retryable: true})
}

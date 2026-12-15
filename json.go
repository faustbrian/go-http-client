package httpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

const jsonMediaType = "application/json"

// jsonDefaults holds the validated Config fields that only GetJSON and
// PostJSON read, so Do keeps its existing behavior.
type jsonDefaults struct {
	baseURL          string
	header           http.Header
	maximumBodyBytes int64
}

func newJSONDefaults(config Config) (jsonDefaults, error) {
	if config.BaseURL != "" {
		if _, err := NewRequestSpec(config.BaseURL, ""); err != nil {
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

	return jsonDefaults{baseURL: config.BaseURL, header: header, maximumBodyBytes: maximumBodyBytes}, nil
}

// reservedJSONDefaultHeader rejects credentials, which belong to
// origin-bound authentication middleware, and fields the request body or
// transport owns.
func reservedJSONDefaultHeader(name string) bool {
	switch name {
	case "Authorization", "Proxy-Authorization", "Cookie", "Host",
		"Content-Length", "Content-Type", "Transfer-Encoding", "Trailer", "Te":
		return true
	default:
		return false
	}
}

// GetJSON sends GET for reference, resolved against Config.BaseURL, through
// the client pipeline. A non-2xx status returns *HTTPStatusError after a
// bounded drain. A 2xx body must be one JSON document within
// Config.MaximumJSONBodyBytes; an empty body, another media type or trailing
// data fails, while 204, 205 and 1xx responses return the zero value. Errors
// from middleware pass through, such as a go-retry ExhaustedError once retry
// middleware gives up. The response body is always closed. References with a
// scheme, authority or fragment fail with ErrInvalidURL, so Config.Header
// never leaves the base origin.
func GetJSON[T any](ctx context.Context, client *Client, reference string) (T, error) {
	return doJSON[T](ctx, client, http.MethodGet, reference, nil)
}

// PostJSON marshals body with encoding/json and sends it as an
// application/json POST, then handles the response like GetJSON. The encoded
// body is replayable, but the default retry policy repeats POST only when
// idempotency middleware applied a key; see NewDefaultRetryMiddleware.
// The caller bounds the size of body.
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
	response, err := client.Do(request)
	if err != nil {
		return zero, err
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

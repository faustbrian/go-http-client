# Response Lifecycle And Decoding

[Documentation index](README.md) · [Repository entry](../README.md)

Callers own successful response bodies returned by `Client.Do` and must close
them. `Client.Close` is a final safety net for bodies still active at client
shutdown; it is not a replacement for closing each response promptly.

The ownership contract is consistent across every exit path:

| Path | Body owner and action |
| --- | --- |
| Final network, cache-hit, or synthetic response | Caller closes, decodes, transfers, or drains it. |
| Response middleware replacement | Pipeline closes the superseded body; caller owns the returned replacement. |
| Retry-discarded response | Retry middleware boundedly drains and closes it before another attempt. |
| Redirect-intermediate response | The standard `net/http` client closes it; caller owns only the final response. |
| `DecodeResponse` or `DecodeJSONResponse` | Helper consumes ownership and always closes it. |
| `ProbeBody`, `ReadBoundedBody` | Caller owns the reader, including any draining and closure. |
| `ReadResponseBytes` | Helper buffers a bounded raw body and always closes the admitted body. |
| Rejected `ClassifyResponse` | Helper boundedly drains and closes it; accepted bodies stay caller-owned. |
| `CopyResponse` and file/resume helpers | Ownership transfers after admission; see the precondition and temporary-mode exceptions below. Destinations remain caller-owned. |
| Request-pool executor | Pool never owns bodies; each executor must finish its direct-operation contract. |

When a caller does not need a returned body, `DrainResponse` boundedly consumes
it for possible connection reuse and always closes it:

```go
err := httpclient.DrainResponse(
	response,
	httpclient.DrainOptions{MaximumBytes: 64 << 10},
)
```

An exactly-at-limit body succeeds when EOF is reached. More data returns
`ResponseDrainLimitError`, matching `ErrResponseDrainLimit`, after a one-byte
probe. Read and close causes remain available through `errors.Is` and
`errors.As` without being rendered. Zero selects the finite 64 KiB default;
explicit limits cannot exceed 16 MiB.

## Raw bodies without codec policy

Use `ReadResponseBytes` when the typed integration owns status and payload
interpretation, including APIs that omit or mislabel their content type:

```go
body, err := httpclient.ReadResponseBytes(response, httpclient.ReadOptions{
	MaximumBodyBytes: 1 << 20,
})
```

The helper preserves bytes, including empty or non-UTF-8 data. It does not
interpret status, media type, declared content length or document framing;
the transport may independently reject malformed HTTP. Use the typed decoding
helpers below when their stricter representation policy is appropriate.

The default bound is 8 MiB and explicit bounds may not exceed 1 GiB. An
exactly-at-limit body succeeds; overflow uses a one-byte probe and returns
`ResponseLimitError`, matching `ErrResponseBodyLimit`. If the probe returns a byte and
a non-EOF read failure together, both the limit and the read cause are
available through `errors.Is` and `errors.As`. Read and limit failures
return no partial body. Invalid options still close an admitted non-nil body.
The bound limits payload bytes, not the extra memory used by buffer growth.
The caller must not concurrently mutate the response or its body.

Close errors are returned as `ResponseBodyError` without rendering their cause;
a close-only failure can accompany the complete body, and callers decide
whether that failure matters for their operation. Unwrapped
causes and the returned raw bytes may contain sensitive data and remain the
integration's responsibility. Reads and close are cooperative: use the body
from a request with an appropriate context and timeout, rather than assuming
the byte bound can interrupt arbitrary custom IO.

### When the caller owns the stream

Use `ReadBoundedBody` for a borrowed reader, for example when a carrier
drains part of the unread body before closing it. The caller must supply
a positive, trusted byte budget and a source with a deadline. This lower
level operation has no default and does not apply the 1 GiB policy ceiling
of `ReadResponseBytes`. It grows a buffer as bytes arrive. Allow room for
buffer growth and simultaneous requests when setting the budget.

```go
payload, consumed, readErr := httpclient.ReadBoundedBody(response.Body, limit)
closeErr := response.Body.Close()
recordResponseBytes(consumed)
```

The count includes the overflow probe and bytes returned with a read
failure. A failure returns no payload. Check read and close errors before
turning a clean size rejection into a provider outcome. Use
`ReadResponseBytes` instead when the helper should own the response.

## Inspecting a partial body

Use `ProbeBody` only when an incomplete response has meaning, such as a
diagnostic prefix, or when a cache must replay every byte it took. It borrows
the reader. Set a positive memory budget and bound the read lifetime. It
does not inspect HTTP status or declared length. It returns at most one
byte **beyond** the budget and leaves the rest unread.

```go
prefix, exceeded, readErr := httpclient.ProbeBody(response.Body, limit)
```

A clean excess byte sets `exceeded` without a read error. A reader can
return that byte and fail in the same call. In that case both signals are
present. Do not treat partial bytes as a complete response or as evidence
that a write is safe to retry. Reader errors unwrap once to their original
cause. Neither the prefix nor that cause is safe to log. The caller still
owns cleanup.

## Typed decoding

`DecodeJSONResponse` transfers body ownership to a bounded decoder. It always
closes the body before returning, whether decoding succeeds or fails:

```go
type Widget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

widget, err := httpclient.DecodeJSONResponse[Widget](
	response,
	httpclient.DecodeOptions{
		MaximumBodyBytes: 1 << 20,
	},
)
```

The helper streams one JSON document through a finite reader. It does not
silently buffer the complete body. The default maximum is 8 MiB and explicit
bounds may not exceed 1 GiB. Exceeding the bound returns
`ResponseLimitError`, which matches `ErrResponseBodyLimit`.

Vendor-specific codecs use `DecodeResponse` with an explicit media-type
allowlist and a typed `DecodeFunc`:

```go
widget, err := httpclient.DecodeResponse(
	response,
	httpclient.DecodeOptions{
		MaximumBodyBytes:   1 << 20,
		ExpectedMediaTypes: []string{"application/vnd.example.widget"},
	},
	func(reader io.Reader) (Widget, error) {
		return decodeWidget(reader)
	},
)
```

The codec receives only the bounded stream and must consume one complete
representation. Any unread byte is trailing data unless `AllowTrailingData`
is explicit; opted-in trailing bytes are still drained through the same bound.
Unlike the generic helper, `DecodeJSONResponse` uses a JSON decoder to
distinguish legal trailing whitespace from a second or malformed document.
Both helpers consume ownership and always close the body.

When `ContentLength` is declared, reaching EOF with a different byte count
returns `ResponseLengthError`, matching `ErrResponseLength`. An explicit
`Content-Length: 0` is distinct from an omitted unknown length. Length errors
expose only numeric expected and actual counts, and their rendered text contains
neither value. The configured body limit still wins when the peer sends more
than the decoder is allowed to inspect.

## Media types and document boundaries

JSON decoding accepts `application/json` and structured `application/*+json`
by default, including valid parameters such as `charset`. Set
`ExpectedMediaTypes` to require another exact parsed media type. Generic
`DecodeResponse` requires an explicit nonempty allowlist so a custom codec
cannot silently inherit JSON media types.

Trailing JSON values or malformed trailing bytes are rejected. Set
`AllowTrailingData` only for a protocol that deliberately places data after
the first JSON value; the full stream remains bounded and is consumed before
returning.

## Empty responses

`HEAD`, 1xx, 204, 205, and 304 responses are semantically empty and return the
zero value without invoking decoding or declared payload-length validation. An
empty representation for another status returns `ErrEmptyResponseBody` unless
`AllowEmpty` is explicit.

Status classification is intentionally independent from body decoding. A
vendor client decides which statuses are successful before selecting its
success or error codec; the decoder does not assume every 2xx response has the
same schema or that every non-2xx response is JSON.

## Errors and sensitive data

`ResponseDecodeError` preserves codec and reader causes through `errors.Is` and
`errors.As` without rendering them, because decoder errors can contain response
data. `ResponseBodyError` applies the same rule to close failures.
`UnexpectedContentTypeError` exposes only parsed media-type values, never the
URL, query, headers, credentials, or response body.

## Status classification and vendor errors

Classify status before selecting a success or error decoder:

```go
err := httpclient.ClassifyResponse(response, httpclient.StatusOptions{
	MaximumExcerptBytes: 4 << 10,
	RedactExcerpt: func(content []byte) ([]byte, error) {
		return redactVendorPayload(content), nil
	},
	Retryable: func(status int, _ http.Header) bool {
		return status == http.StatusTooManyRequests || status >= 500
	},
	MapVendorError: func(snapshot httpclient.StatusSnapshot) (string, error) {
		return extractVendorCode(snapshot.Excerpt), nil
	},
})
```

The default accepts 2xx. An accepted response body remains untouched and
caller-owned for subsequent decoding or streaming. A rejected response is
boundedly drained and always closed.

Safe excerpts are opt-in: `MaximumExcerptBytes` cannot be nonzero without a
redactor, redactor expansion beyond the bound is rejected, and only the
redacted snapshot reaches vendor mapping. Draining remains independently
bounded for connection reuse. Reader, redactor, mapper, and close causes are
preserved without being rendered.

`HTTPStatusError` exposes cloned headers, status, bounded redacted excerpt,
configured vendor code, retryability, and the first allowlisted request ID.
The default request-ID headers are `X-Request-ID` and `X-Correlation-ID`;
applications can provide an explicit ordered list. Error text contains none of
those values.

## Implementation boundaries

These ownership transfers begin only after each helper's preconditions are
accepted. `CopyResponse` retains caller ownership for invalid context, response,
body or destination; `CopyResponseToFile` also has an existing temporary-mode
failure path that leaves the body open. Close it on that error. Byte-bounded
reads/drains are not independently time-bounded against a blocking custom body.
Decode errors can return partial typed output. Status mapping receives raw cloned
headers and raw request IDs in addition to an optional redacted excerpt; exported
fields and unwrapped causes still need application redaction.

Choose the next guide in the [documentation index](README.md)
or return to the [repository entry](../README.md) for installation and ownership.

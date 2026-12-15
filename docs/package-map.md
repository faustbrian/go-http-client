# Package map

[Documentation index](README.md) · [Repository entry](../README.md)

This map follows the current source modules, not a synchronized release.
Use the repository README for published installation versions; an unpublished
source major is not installable merely because its package appears here.
Internal packages and non-releasable fixtures are intentionally excluded.

## github.com/faustbrian/go-http-client/v3

`http-client` is a policy layer for typed outbound HTTP integrations. It is built on `net/http`, preserves standard requests and responses, and is neutral about vendor models and payload codecs.

| Import path | Responsibility |
| --- | --- |
| [`github.com/faustbrian/go-http-client/v3`](../auth.go) | Use for bounded outbound HTTP transport, request construction, authentication, middleware, response ownership, and explicitly selected HTTP policy. |
| [`github.com/faustbrian/go-http-client/v3/httpclienttest`](../httpclienttest/fake.go) | Use in tests to stub responses by method and path, record requests and fail on requests nothing stubbed. |

Choose the next guide in the [documentation index](README.md)
or return to the [repository entry](../README.md) for installation and ownership.

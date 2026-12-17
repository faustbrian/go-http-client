# Testing Integrations

[Documentation index](README.md) · [Repository entry](../README.md)

Use deterministic seams for clocks, jitter, identifiers, continuation keys,
transports, and fixture migration. Avoid real sleeps and public network calls.

Contract tests should combine strict scripted transports, real
`httptest.Server` framing, and sanitized representative fixtures. Cover success,
vendor errors, timeout, cancellation, truncation, malformed responses,
redirects, retries, connection reuse, and every response ownership exit. Use
TLS and HTTP/2 test servers where those behaviors matter.

Race-sensitive tests should share token sources, caches, coalescing state,
limiters, pagination, pools, breaker adapters, and transports under
`go test -race`. Leak regressions should prove that cancellation joins pending
operations and that discarded bodies, timers, workers, files, and connections
are closed through deterministic probes rather than timing-only assertions.

The repository gate is:

```console
scripts/check.sh
```

It runs vet, race-enabled tests, glippy lint, vulnerability scanning and
gosec. CI also runs the documentation and conformance checks and a bounded
fuzz smoke for each root fuzz target. The root `TestMain` applies
`goleak` to every root-package test exit without broad ignore rules. For
fixture construction, recording, persistence, migration, and hostile-input
rules, see `testing-fixtures.md`.

Choose the next guide in the [documentation index](README.md)
or return to the [repository entry](../README.md) for installation and ownership.

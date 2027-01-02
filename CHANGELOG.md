# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Add `PinnedDialer` for caller-owned transports that validate a bounded DNS
  answer before connecting to any of its numeric addresses.

## [3.3.0] - 2027-01-01

### Added

- Add `ProbeBody` for borrowed streams whose callers need to inspect partial
  data or replay the excess byte. Read failures and overflow are independent.
  The existing complete-body helpers still discard failed reads.

## [3.2.0] - 2026-12-31

### Added

- Add `ReadBoundedBody` for callers that own the body and need the byte
  count even when a read fails. It consumes at most one extra byte and
  leaves draining and closing to the caller.

## [3.1.1] - 2026-12-31

### Fixed

- Preserve a response read failure returned alongside the first excess
  byte. Callers can still detect the limit and now also inspect the read
  failure without exposing its text in the returned error.

### Changed

- Run CI with this repository's own `scripts/check.sh` and standard tools
  pinned in `tools/go.mod`: `go vet`, race-enabled tests, glippy, govulncheck,
  gosec, gitleaks and apidiff, plus the existing conformance script. The
  repository no longer depends on go-library-tools; `.golib.yaml`,
  `modules.json`, `packages.json`, the Makefiles, the cspell setup, the API
  text baseline and the `.verification` evidence are removed.

## [3.1.0] - 2026-12-15

### Added

- Add `GetJSON` and `PostJSON`, which build a request from the new
  `Config.BaseURL` and `Config.Header`, run it through the client pipeline,
  return `*HTTPStatusError` for a non-2xx status and decode one JSON document
  bounded by the new `Config.MaximumJSONBodyBytes` (8 MiB by default). When
  retry middleware stops on a status, the go-retry error is joined with an
  `*HTTPStatusError` for the final status. `Config.Header` rejects
  credentials, cookies and `Idempotency-Key`, its names are removed from any
  attempt, including a followed redirect, whose origin differs from
  `Config.BaseURL`, and idempotency middleware refuses a key that came from
  it. `Do` ignores the new fields.
- Add `NewDefaultRetryMiddleware`, a three-attempt retry preset that repeats
  `POST` and `PATCH` only when idempotency middleware applied a key.
- Add the `httpclienttest` package with `Fake`, a stub `http.RoundTripper`
  that answers by method and path glob, serves response sequences, records
  requests, offers `AssertSent`, `AssertNotSent` and `AssertSentCount`, and
  fails the test on a request nothing stubbed.

## [3.0.0] - 2026-10-22

### Added

- Add `RetryOptions.Random` to inject the `go-retry/v3` random source used to
  jitter exponential delays.
- Add `ErrRetryClockRegressed` for a custom retry clock that moves backwards.

### Removed

- Remove the local Retry-After parser, the retry backoff, jitter, budget and
  exhaustion engine, `RetryOptions.Jitter`, `RetryJitter`, `RetryJitterFunc`,
  `RetryExhaustedError` and `ErrRetryExhausted`. Retry scheduling and terminal
  errors now come from `github.com/faustbrian/go-retry/v3`.
- Remove `ReadOptions.IgnoreCloseError`; close failures are always reported.
- Remove `TelemetryObserver`, `TelemetryOptions.Observer`,
  `SlogTelemetryObserver.Start` and `Config.Timeout`.

### Changed

- Move the module to `github.com/faustbrian/go-http-client/v3`.
- Treat Retry-After as a minimum wait capped by `MaximumRetryAfter`, ignore
  values beyond 128 raw bytes and accept seconds beyond 31 bits, saturating
  beyond the duration range, in retry and both rate-limit observers; the
  observers keep their own server-delay bound. `MaximumDelay` and explicit
  delays must not exceed `MaximumRetryAfter`, an unset `MaximumDelay` defaults
  to the lower of 2s and `MaximumRetryAfter`, an unset `BaseDelay` to the lower
  of 100ms and `MaximumDelay`, and explicit delays are no longer jittered.
- Report a custom retry clock that moves backwards as `ErrRetryClockRegressed`,
  stopping before the next wait or exchange, with the `retry_exhausted`
  telemetry outcome.
- Return the original failure for exchanges that retry policy does not repeat.
- Report failed exchanges that policy does not retry, and replay,
  non-replayable-body, response-cleanup and custom `RetryClock.Wait` stops, with the `failure` or
  `transport_error` telemetry outcome instead of `retry_exhausted`; attempt-limit and elapsed-budget stops keep `retry_exhausted`, which
  now takes precedence over cancellation, rate-limit and circuit outcomes for
  those errors.
- Make `go-retry/v3` types (`retry.Random` and its terminal errors) part of the
  public contract.
- Stop without another exchange when a wait ends at or past `MaximumElapsed`;
  that `BudgetError` also matches `context.DeadlineExceeded`.
- Draw jitter from one generator per middleware seeded from `crypto/rand`
  instead of reading `crypto/rand` for every delay.

### Security

- Build with Go 1.27.3 to address GO-2026-6809 in `crypto/x509`.

## [2.1.0] - 2026-10-15

### Added

- Add bounded raw response consumption with `ReadResponseBytes` and
  `ReadOptions`. Preserve raw payload interpretation at the integration
  boundary while sharing inclusive byte limits and close-once ownership.
  Close errors remain visible by default; an explicit compatibility option
  suppresses only close failures, never reader or limit errors.

### Fixed

- Keep private reader errors redacted when their chain includes the body-limit
  sentinel. Raw and strict response readers preserve unwrapping and native
  byte-limit errors without rendering arbitrary reader text.

## [2.0.4] - 2026-10-13

Prepared release: select this version only after its tag and stable release
are published. These notes account for the ten committed changes from the
published v2.0.3 source `084b7b28` through `bd40aa7c`; this final source-note
alignment is outside that frozen range.

### Fixed

- Reject URI fragment delimiters during request construction, including empty
  fragments, while retaining escaped hashes in paths and queries.
- Reject nonfinite compression ratios instead of silently disabling ratio
  checks; zero still selects the finite default.
- Close admitted response bodies after temporary-file permission failures and
  retain body-close failures alongside the original filesystem error.
- Keep each authentication pair's operation origin/header policy independent;
  overlapping sensitive-header stripping still follows pipeline order.
  ([6289680df3](https://github.com/faustbrian/go-http-client/commit/6289680df3a50d55e48c2285790ca46170935378))

- HTTPCLIENT-DEC-001 sha256:413371570441ba65379c415008e3ed0d4a71bf37ff4f2243239d7bd8e46f6f84
- HTTPCLIENT-DEC-009 sha256:0d72076667f17a1712a0ee7508b3cd5daa6ca563bee87a5a884baccd49d602ae

### Changed

- Clarify HTTP policy recipes, cooperative cancellation and provider ownership,
  response privacy and partial transfer/publication boundaries. Record the
  existing fragment-admission and NaN compression-ratio limitations without
  changing request execution or the selected protocol policy.
  ([91d723db90](https://github.com/faustbrian/go-http-client/commit/91d723db908a341e74d0226f8a741c9a1d8f2c44))

- Enforce source-documentation contracts with focused native contributor
  checks while retaining full release qualification.
  ([10a4d336b4](https://github.com/faustbrian/go-http-client/commit/10a4d336b4d638e3704ca3348f2e6d61f42440af))
- Adopt authenticated supply-chain tooling without changing runtime
  dependency locks.
  ([caddd5839a](https://github.com/faustbrian/go-http-client/commit/caddd5839a23926cdc651ec74e12f89f07566d2c))
- Standardize the risk-based development policy and connect adoption guidance
  and source-package maps.
  ([af6ab75fe6](https://github.com/faustbrian/go-http-client/commit/af6ab75fe68cbcec4da378d0f69f0689535b36d9),
  [eb40147f47](https://github.com/faustbrian/go-http-client/commit/eb40147f4706ca9c769cebfce9104f8956fd1616))

- Align patch metadata, credential-policy failure coverage, reviewed mutation
  identities and the valid fragment-free request-construction workload.
  ([e9b1b1a9af](https://github.com/faustbrian/go-http-client/commit/e9b1b1a9af6c318805a9ab1e4022732614c0eed0),
  [f5c941557c](https://github.com/faustbrian/go-http-client/commit/f5c941557c81c42ddbe70ed62296c08dd06e4464),
  [166cb5a9c8](https://github.com/faustbrian/go-http-client/commit/166cb5a9c80e54ece4d4955afbad68f1915ea043),
  [bd40aa7c7e](https://github.com/faustbrian/go-http-client/commit/bd40aa7c7e4d80861eb7a3633795f5ed05dc112e)).

## [2.0.3] - 2026-10-11

### Fixed

- Reject ASCII control characters in both HTTP Basic credential components,
  as required by RFC 7617 (HTTPCLIENT-DEC-004). Valid UTF-8, printable
  characters, password colons,
  empty passwords and existing finite credential limits remain unchanged.
  ([c2c0c6babd](https://github.com/faustbrian/go-http-client/commit/c2c0c6babd3336738575e6318bde72082026b76a))

### Changed

- Keep ordinary contributor checks focused and move selected exploratory
  assurance to a separate bounded schedule, using the published verifier.
  ([ea53d380d9](https://github.com/faustbrian/go-http-client/commit/ea53d380d945c36e68a9b71934eb2b67e13ddb1d),
  [b3aa28ac6f](https://github.com/faustbrian/go-http-client/commit/b3aa28ac6f4e9193050842ceee9dbec88e1ecd44),
  [2b8379686d](https://github.com/faustbrian/go-http-client/commit/2b8379686dd30ff0984bc9a5268a55b1230bfc54))

## [2.0.2] - 2026-10-10

### Security

- Update x/net to v0.60.0 and build with Go 1.27.2 for the October 2026
  HTTP and TLS security fixes. Rebuild applications with Go 1.27.2 or later;
  updating this module alone does not replace an application's standard library.
  The Go language minimum and owned public APIs remain unchanged.

## [2.0.1] - 2026-10-08

### Changed

- Update the circuit-breaker dependency to v1.0.1, retaining its existing
  public API and runtime behavior. Its Go 1.27.0 minimum matches the
  HTTP client’s existing toolchain requirement.

## [2.0.0] - 2026-10-06

### Changed

- Validate tracestate key continuation characters without narrowing Unicode
  runes to bytes. Non-ASCII keys are rejected before context retention.
- Accept digit-leading multi-tenant tracestate identifiers while retaining
  lowercase-leading simple and system keys required by the W3C grammar.
- Clarify opt-in egress enforcement and trusted caller-owned file destinations;
  document narrow scanner dispositions at their capability boundaries.

- Adopt root `v2.0.0` at `github.com/faustbrian/go-http-client/v2` for finite
  credential admission and the new option fields. Consumers must migrate
  nominal request and client types together; wrappers exposing those types
  need their own compatibility decision. Historical v1 releases remain
  available on their original module and import path.

- Apply shared finite credential admission before built-in authentication scans,
  copies, encoding, and package-owned OAuth credential-cache admission. Defaults
  are 64 KiB aggregate raw bytes, 256 KiB encoded output, and 256 collection
  items; additive policy constructors and option fields permit bounded overrides.
- Copy admitted retained credential strings while preserving OAuth opaque Extra
  sharing. External token acquisition/metadata and HMAC callbacks retain explicit
  trusted-collaborator ownership rather than whole-request resource guarantees.

### Breaking

- Oversized ordinary-valid credentials and returned OAuth tokens are now
  rejected. This accepted-input narrowing requires a new major release and Go
  major import suffix. Existing function signatures remain unchanged, but
  unkeyed authentication options literals must include the added policy field.
  Zero policy fields select finite defaults, never unlimited processing.

## [1.1.2] - 2026-10-01

### Changed

- Adopt the compatible v1.8.5 shared CI workflow while retaining the
  checksum-verified v1.4.0 Golib CLI.

### Compatibility

- Carry forward the Go 1.27.0 minimum adopted in v1.1.1. Upgrade Go before
  installing v1.1.1 or later when migrating from v1.1.0 on Go 1.26.6.
- Document the x/net v0.59.0 and x/oauth2 v0.37.0 dependency updates already
  published in v1.1.1; this release retains those dependency versions.

## [1.1.0] - 2026-09-09

### Added

- Add `BeginTelemetryObserver` and `TelemetryOptions.BeginObserver` as the
  additive observation API while retaining legacy `TelemetryObserver`
  integrations.

### Specification Decision Records

- HTTPCLIENT-DEC-001 sha256:97631f28c8d6a17ae9747e9fa3c16d5c902dda58bac4c3c07cddb8115e41849f
- HTTPCLIENT-DEC-002 sha256:0dddb9fae23b8fcbda8bdecc8ed05fc74b66632089b5ca57840b1e731e9ba15b
- HTTPCLIENT-DEC-003 sha256:cdd49ac5871e94a252dba9b396546e67e9e5cc61f9a636f2a89277842d60e28a
- HTTPCLIENT-DEC-004 sha256:e32a0e50c2b4f42d9242a87bbfde2ec51f72e6ae9c40da9054e6c27cdab45d6b
- HTTPCLIENT-DEC-005 sha256:50d3457720427b4b10656b99983284388271841156226d62dd8c98d226762f5e
- HTTPCLIENT-DEC-006 sha256:61d54177f0bee624a4dfd8e207abd7e4773edd4358a94ea3793d016b4aca3c63
- HTTPCLIENT-DEC-007 sha256:4856c8dbfa149a0f1f88a4beb02ff128299c1fe298ef8e12a3a3e489561b8585
- HTTPCLIENT-DEC-008 sha256:8a1593f5ff0f594e3a4631b7b53ad3650c212abeca00d20a73997009bd978f7e
- HTTPCLIENT-DEC-009 sha256:06a81dfa129c2246eafe7762596a87d9b43576cdbc0df7eb975c272202efbf5f
- HTTPCLIENT-DEC-010 sha256:9aef52b08a239291beebd988ae2657c014a6134f56b43c7ca84af652b2f7e3ad
- HTTPCLIENT-DEC-011 sha256:ea9bb215ae9507866c64cce17f07ff665d950b2c11090e105f6d477ea3dc929b
- HTTPCLIENT-DEC-012 sha256:58c67f769e1005593db92f21b67a53b537bc718dae1da292150eabe758b00397
- HTTPCLIENT-DEC-013 sha256:c192d4d4787fa08ae696957a471e85441d8b350ebe115d271553198c11724a4b
- HTTPCLIENT-DEC-013 sha256:c1e428a430e1ee560ec5fbab8e2baa4e8df7fa1be8dc03c35f62b8be44ed5835
- HTTPCLIENT-DEC-014 sha256:81e37fad9a73b7249ea62ba9d5cd90b754cb68abf2d25ae11a44c3b2e1f570af
- HTTPCLIENT-DEC-015 sha256:68f8acef8d28e36c4d4aac7a41389ad88bb0bb7575988aea21402e68a77835e2
- HTTPCLIENT-DEC-016 sha256:abed5656bcbc553f7866271dd3881a39aa6d31b1e33e0a4bc9fa5f428105fd40
- HTTPCLIENT-DEC-017 sha256:dc83d6dfa8316a43a44a04f0fec45f733b1037dbe617c4ce95e1ad442b20d45f
- HTTPCLIENT-DEC-018 sha256:588fb10a30c769f05ee4fe1fc82ddf25df91219e05fbdab23783cbdaf709fe08

[Specification decision register](docs/specification-decisions.md)

### Changed

- Make `SlogTelemetryObserver.Begin` the direct start implementation and keep
  `Start` as a behavior-preserving compatibility delegate.

- Adopt the checksum-verified `go-library-tools` v1.4.0 CLI and immutable
  shared workflow so bootstrap-first dependencies are checked against their
  public module identities before repository gates run.
- Adopt the checksum-verified `go-library-tools` v1.3.0 CLI, schema-v2 cohesion
  metadata, and repository-local cohesion gate while retaining package-owned
  source and evidence.
- Adopt the checksum-verified `go-library-tools` v1.2.0 CLI and immutable
  shared workflow so local and hosted gates enforce specification governance
  while retaining package-owned policy and verification evidence.

### Documentation

- Make the stable release, Go floor, canonical installation, package map,
  lifecycle ownership, support, and security-reporting routes explicit.
- Strengthen the vendor HTTP composition recipe with executable receipts for
  retries, cache reuse, admission, telemetry, response ownership, and unknown
  outcomes.
- Record the reviewed W3C Trace Context publication-history representation
  change as behavior-neutral because the seven-entry history and immutable
  2021 Recommendation remain unchanged.
- Link the module to the immutable v1.4.0 Golib ecosystem guidance.
- Record RFC 9110 Erratum 9162 as behavior-neutral because repeated HTTP field
  values remain separate and the selected redirect, retry, representation,
  resume, idempotency, attempt, and replay policies do not depend on universal
  comma-folding separator spelling.
- Link the module to the immutable v1.3.0 Golib ecosystem guidance.
- Replace the oversized README, archived monorepo link, and dated pre-release
  verdict with a package-owned documentation index and durable security
  assurance guidance.

## [1.0.0] - 2026-08-25

### Compatibility

- Regenerate the exported API baseline with the repository's Go 1.26
  toolchain so JSON-backed contracts retain their intended stable identity.

### Changed

- Exclude intentional nested modules from root local-proxy archives so local,
  bootstrap, CI, and public module checksums describe the same source
  boundary.

- Track the pinned documentation-tool lockfile so clean CI checkouts install
  the exact validated cspell dependency.

- Reconcile standalone dependency checksums against deterministic current
  module archives so CI, local verification, and release consumers resolve
  identical content.

- Harden standalone documentation validation with deterministic spelling and
  link checks, package-specific documentation gates, and repository-local
  contributor guidance.

### Documentation

- Link the package README to package-owned documentation.

- Link the conformance source matrix directly to the canonical specification
  decision register.
- Record HTTP, authentication, retry, caching, range, pagination, cookie,
  response, and trace-context decisions against pinned normative sources and
  executable conformance evidence.

### Fixed

- Remove a redundant token-bucket timestamp assignment so static analysis
  reflects the reservation state that is actually committed.
- Mark the deliberate nil-context boundary assertion explicitly so strict
  static analysis does not reject the defensive contract test.
- Keep conditional revalidation header filtering deterministic regardless of
  validation-header map iteration order.
- Reject persisted fixtures whose expiry precedes their recording time during
  both serialization and loading.
- Stop retries safely when a custom retry clock moves backwards instead of
  allowing elapsed-budget subtraction to overflow.
- Allow a finite slice pool to complete successfully when its input count is
  exactly equal to `MaximumRequests`.
- Validate cached and client-credential OAuth2 tokens with the same injected
  clock used by their source instead of rechecking them against ambient wall
  time in the request editor.

### Compatibility

- Pin the circuit-breaker module to its published source revision so clean
  consumers can resolve the HTTP client before the first tagged release.
- Added a pinned module export baseline so incompatible public API changes
  fail the canonical repository gate.

### Changed

- Publish the module from its standalone `github.com/faustbrian/go-http-client` identity while preserving its documented API and behavior.
- Replace the obsolete owned-module pseudo-version pin with the monorepo's
  local `v0.0.0` source-proxy coordinate; release tooling continues to emit
  the exact `v1.0.0` dependency version.
- Consolidate stale cache refresh and conditional revalidation onto one
  coalesced fetch path while preserving caller-supplied validators.
- Make cache capacity, freshness, invalidation, parser, and request-flight
  boundaries independently regression-tested at exact limits.
- Make fixture replay limits, persisted overrides, response policy, body
  capture, and canonicalization independently regression-tested.
- Make rate-limit defaults, admission bounds, window rollover, token refill,
  and reset parsing independently regression-tested at exact boundaries.
- Use a deterministic execution budget for default fuzz smoke campaigns while
  preserving explicit duration overrides for extended fuzzing.
- Normalized standalone module metadata against the canonical owned dependency
  graph, including complete checksums for clean consumer resolution.

### Security

- Reject padding-only and non-trailing-padding bearer tokens as malformed
  instead of accepting credentials without a token payload.
- Reject IPv6 authorities with an empty explicit port instead of interpreting
  them as the scheme default.
- Require HTTPS for trusted authentication origins by default, with an
  explicit insecure opt-in limited to local test endpoints.
- Verify that the insecure-origin opt-in permits HTTP only and still rejects
  non-HTTP credential origins.
- Reject direct-request origin userinfo and malformed ports before
  credential, session, scope, telemetry, or fixture origin policy uses them.
- Contain caller decoder and transfer-progress panics as typed secret-safe
  failures while preserving deterministic response-body closure.
- Close transformed request bodies when middleware short circuits before a
  physical transport, preventing blocked compression workers.

### Changed

- Expand the fuzz smoke gate with redirect credential-boundary and retry-policy
  targets plus a retained empty-method corpus case.
- Expand allocation benchmarks across request policy, pagination, pools,
  cache states and stampedes, limiter/breaker composition, body processing,
  request construction and serialization, policy scopes, and large fixtures.
- Clarify that `Client.HTTPClient()` bypasses operation identity, middleware,
  and target-URL egress policy.
- Pin current analyzer versions and keep pull-request and tag-release workflow
  prerequisites identical.

### Added

- Allow owned standard transports to configure the response-header timeout and
  disable environment proxy inheritance for direct-only egress contracts.
- Allow owned standard transports to configure TLS-handshake,
  idle-connection, and expect-continue timeouts for provider-specific
  connection-pool contracts.
- Reject standard-transport timeout controls when a caller-provided transport
  would otherwise silently ignore them.
- Allow retry policy to own an exact immutable delay sequence when provider
  contracts do not use exponential backoff.
- Add a context-aware cache for caller-owned OAuth2 token sources with
  coordinated refresh, independent token copies, client-bounded cancellation,
  and exact observed-token invalidation for provider-directed refreshes.
- Add public API, transport, typed integration, error, testing, security,
  compatibility, migration, performance, FAQ, and troubleshooting guides.
- Add executable GitHub REST and Ethereum JSON-RPC adoption examples that use
  deterministic local TLS servers and keep vendor types, status semantics, and
  protocol errors outside core.
- Add aggregate process-exit goroutine leak detection to normal, race, and
  uncached release-gate test execution.
- Add MIT licensing plus contribution, conduct, governance, security, support,
  issue, pull-request, attribution, and release policies for OSS operation.
- Add CI and local gates for format, vet, lint, tests, race detection, complete
  production coverage, fuzz smoke tests, benchmarks, docs, vulnerabilities,
  `GO-SAFETY-1`, and tagged GitHub releases.
- Fuzz hostile URLs, headers, authentication inputs and challenges, and bounded
  vendor error payload classification.
- Add live HTTP/1.1, HTTP/2, proxy, connection-reuse, and total-timeout
  integration coverage for the standard client contract.
- Add context-aware circuit outcome classification so caller cancellation is
  distinguishable from dependency-produced cancellation errors.
- Add an outbound HTTP client with finite total, connection, TLS handshake,
  response-header, idle-connection, and response-header-size limits.
- Add immutable egress policy for schemes, hosts, ports, origins, CIDRs,
  private address classes, metadata services, redirects, proxies, and
  connection-time DNS rebinding defense.
- Add immutable TLS policy for protocol minimums, private roots, fixed server
  names, client certificates, and rotating SHA-256 SPKI pins.
- Add opaque resource-specific policy scopes for origin, host, endpoint,
  credential, tenant, account, and caller-defined dimensions, with cache and
  coalescing identity separation.
- Add named versioned workload profiles with finite policy defaults,
  deterministic client and request overrides, and operation/attempt
  provenance inspection.
- Add optional operation/attempt telemetry, safe `slog` hooks, W3C Trace
  Context propagation, baggage allowlists, trust-boundary stripping, and
  closed low-cardinality metric labels.
- Add strict ordered scripted HTTP fixtures plus bounded sanitized recording,
  versioned persistence, explicit migration and expiry, stable failure modes,
  response trailers, and unused-interaction verification.
- Add explicit borrowed and owned transport lifecycles.
- Add deterministic client shutdown that cancels pending requests, closes
  active response bodies, and drains owned idle connection pools.
- Add typed transport errors that retain their cause without displaying URL
  credentials, query parameters, or fragments.
- Add immutable request specifications with same-origin URL resolution,
  non-aliasing request builds, and explicit metadata precedence.
- Add repeated, comma-delimited, space-delimited, pipe-delimited, deep-object,
  null, empty, omitted, and structurally custom query serialization.
- Add replayable byte and factory bodies plus explicitly one-shot streaming
  bodies with content metadata, `GetBody`, and typed open failures.
- Add canonical replayable form URL encoding with snapshotted values,
  deterministic key ordering, and preserved repeated-value order.
- Add deterministic bounded multipart request bodies with explicit part
  metadata, replay-derived retry safety, exact known lengths, streaming limit
  enforcement, and joined reader ownership.
- Add immutable layered request trailers with prohibited-field validation,
  independent request snapshots, replay preservation, and proven standard
  transport delivery.
- Add immutable operation and attempt middleware pipelines with explicit
  stages, registration layers, priorities, names, and resolved inspection.
- Add request and transport short-circuiting, response replacement, error
  recovery, completion hooks, cancellation propagation, and panic containment.
- Run attempt middleware for every physical `RoundTrip`, including redirects,
  while operation middleware runs once around the logical client call.
- Add immutable Basic, bearer, header API-key, explicit query API-key, and
  vendor-configurable HMAC request editors.
- Add origin-bound authentication middleware that reapplies credentials per
  attempt and strips sensitive headers across untrusted redirects.
- Add `golang.org/x/oauth2` token-source editors and a context-aware outbound
  client-credentials source with coordinated refresh and cancelable waiters.
- Send client-credentials token requests through the hardened standard
  transport while bypassing integration middleware, cookie jars, and
  integration retries.
- Add opt-in per-client cookie jars with a public-suffix default, same-origin
  redirect policy, explicit custom-jar ownership, and no ambient global jar.
- Add bounded session persistence loading, manual load/save operations, and
  save-on-close lifecycle with secret-safe typed errors.
- Add cryptographically random logical operation identity that remains stable
  across physical attempts and changes for every distinct client call.
- Add explicit endpoint idempotency middleware with caller and generated keys,
  entropy and length validation, provenance, redaction, and redirect policy.
- Order middleware by stage, priority, layer, and name so identity and
  idempotency policy can precede authentication across registration layers.
- Add bounded operation retry middleware with replay and method safety,
  explicit unsafe-endpoint opt-in, exponential jitter, `Retry-After`, and
  context-aware deterministic delay seams.
- Add typed, secret-safe retry exhaustion errors and bounded draining of every
  response discarded before another physical attempt.
- Add fixed-window, sliding-window, token-bucket, and bounded leaky-bucket
  admission controllers with context-aware maximum waits.
- Add per-attempt rate-limit middleware that observes RFC `Retry-After` and
  configurable vendor remaining/reset headers to defer future admission.
- Add logical-operation circuit-breaker middleware, HTTP outcome
  classification, fail-fast typed rejection, and a first-party
  `circuit-breaker` adapter without duplicating breaker state.
- Move initial limiter admission ahead of breaker admission while preserving
  exactly one reservation for every retry and redirect transport attempt.
- Add lazy typed pagination with resumable buffered state and finite page,
  item, byte, elapsed-time, empty-page, and continuation bounds.
- Add page-number, offset/limit, opaque-cursor, RFC Link-header, and custom
  continuation strategies with cycle detection and deterministic errors.
- Add typed bounded request pools for slices, generators, and channels with
  backpressure, stable keys, configurable result ordering, partial failures,
  cancellation, dynamic concurrency, and finite run-wide budgets.
- Add optional RFC-aware HTTP caching with finite in-memory storage, freshness
  and age calculation, validation, protected `Vary` identities, coalescing,
  bounded stale behavior, explicit controls, and same-origin invalidation.
- Add bounded streaming JSON response decoding with media-type validation,
  strict document boundaries, explicit empty semantics, and consume-and-close
  ownership.
- Add bounded caller-selected typed response codecs with explicit media-type
  allowlists, unread trailing-data policy, and the same consume-and-close
  ownership contract.
- Add shared declared response-length validation for JSON and custom codecs,
  including explicit-zero, unknown-length, and semantic-empty behavior.
- Add a public bounded response drain-and-close helper with exact-limit EOF
  detection and secret-safe typed read, close, and overflow failures.
- Add independent HTTP status classification with accepted-body preservation,
  bounded rejection draining, mandatory excerpt redaction, vendor mapping,
  request identity, and retryability metadata.
- Add explicit streaming gzip request and response policy with replay-safe
  request factories, deterministic worker shutdown, absolute decoded-size
  limits, and compressed-to-decompressed ratio protection.
- Add bounded response-to-writer transfers with explicit ownership, context
  cancellation, throttled progress, length checks, and constant-time SHA-256
  or SHA-512 validation.
- Add atomic response-to-file replacement with same-directory temporary files,
  restrictive modes, validation before rename, durable sync, and cleanup on
  failure.
- Add strict byte-range request and response policy with strong `If-Range`
  validators, `Content-Range` checks, and explicit continue, restart, or
  already-complete dispositions.
- Add resumable file downloads with persistent same-directory partials,
  validator-safe append, automatic full-response restart, append rollback,
  whole-file digest validation, and atomic publication.

[1.1.2]: https://github.com/faustbrian/go-http-client/releases/tag/v1.1.2
[1.1.0]: https://github.com/faustbrian/go-http-client/releases/tag/v1.1.0
[1.0.0]: https://github.com/faustbrian/go-http-client/releases/tag/v1.0.0

[2.0.4]: https://github.com/faustbrian/go-http-client/compare/v2.0.3...v2.0.4

[2.1.0]: https://github.com/faustbrian/go-http-client/compare/v2.0.4...v2.1.0

[3.0.0]: https://github.com/faustbrian/go-http-client/compare/v2.1.0...v3.0.0

[3.3.0]: https://github.com/faustbrian/go-http-client/compare/v3.2.0...v3.3.0
[3.2.0]: https://github.com/faustbrian/go-http-client/compare/v3.1.1...v3.2.0
[3.1.1]: https://github.com/faustbrian/go-http-client/compare/v3.1.0...v3.1.1
[3.1.0]: https://github.com/faustbrian/go-http-client/compare/v3.0.0...v3.1.0

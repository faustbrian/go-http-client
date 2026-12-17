# Specification conformance matrix

`manifest.tsv` pins every normative source used by the HTTP client decision
register. RFC sources use immutable RFC Editor text. W3C Trace Context uses a
dated Recommendation snapshot instead of the mutable latest-version URL.
SHA-256 digests make source drift explicit.

The canonical
[`docs/specification-decisions.md`](../docs/specification-decisions.md)
register records every material interpretation, consequence, and condition for
reconsideration behind this conformance matrix.

The module claims conformance only for behavior exposed by its public policy
surface and linked executable evidence. It does not implement an HTTP wire
stack; framing and protocol-version transport are delegated to Go's `net/http`.

Run the focused map and evidence check with:

```console
scripts/check-conformance.sh
```

For an update, download the exact manifest URL, verify provenance, calculate
`shasum -a 256`, review errata and successor specifications, update affected
decisions and tests, and then update the manifest. A digest change alone MUST
NOT silently change behavior.

## Upstream review history

### 2026-09-13

- The RFC 9111 errata response advanced from SHA-256
  `62a3ca9503a1ce4ec50c9d9da58a08a06060a36f72b796d1aedb6c757507863d`
  to `7726c1fc8af83c82e6f60fc9e65e90a293415520e8a022be3882be01672b3346`.
  Reported Erratum 9004 explains that `proxy-revalidate` governs stale-response
  revalidation and does not authorize shared-cache storage of authenticated
  responses. That matches the existing shared-cache decision; no behavior or
  decision binding changes.

### 2026-09-09

- The W3C Trace Context publication-history response advanced from SHA-256
  `210f1d71d5a667a18beea7c681e484088023ed8d839106f757b411c644cdfeaf`
  to `ab1a5ce3b8491194038e5b0b7c5a1b06bd2b1660d29b50caf841a46f7d687968`.
  The reviewed page still contains the same seven publication entries, with
  the 23 November 2021 Level 1 Recommendation as its newest entry. The
  immutable Recommendation source remains byte-identical, so the selected
  trace-context behavior, compatibility, and wire contract are unchanged.

### 2026-09-08

- The RFC 9110 errata response advanced from SHA-256
  `1f6790054c0cdb2f2a70a94fa2b9c73b09a4ee0578a32b4a3006ed0ecfaac86d`
  to `cec32fd170146656d933f627b512f2e027ae5c3592f5ec7760c3627493b30505`.
  No decision binding changed; the monitored errata page remains an
  informational input and the selected HTTP behavior is unchanged.

### 2026-09-03

- The RFC 9110 errata response advanced from SHA-256
  `38bd006c96f8963d58573f704c5313a5f81968b90738c03ade0b036ec7bbdf4b`
  to `1f6790054c0cdb2f2a70a94fa2b9c73b09a4ee0578a32b4a3006ed0ecfaac86d`.
  The reported Erratum 9162 proposes comma-space rather than comma when field
  lines are combined. This is behavior-neutral: HTTP client decision 002
  preserves separate field values and does not universally fold them, while
  decisions 003, 006, 007, 009, 010, 015, 017, and 018 do not depend on that
  separator spelling. The immutable RFC 9110 text remains byte-identical, so
  the selected behavior and decision bindings are unchanged.

## Decision matrix

| Decision | Source | Executable evidence | Differential status |
| --- | --- | --- | --- |
| HTTPCLIENT-DEC-001 | RFC 3986 5 | `TestNewRequestSpecResolvesSameOriginReference`, `TestNewRequestSpecRejectsUnsafeBaseOrReference`, `TestRequestURLValidationContracts` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-002 | RFC 9110 4 through 15 | `TestRequestSpecBuildsLayeredIndependentTrailers`, `TestRequestSpecTrailersReachStandardHTTPServer`, `TestRequestSpecRejectsUnsafeOrBodylessTrailers` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-003 | RFC 9110 4 through 15 | `TestAuthenticationMiddlewareReappliesOnlyWithinTrustedOrigin`, `TestSessionRedirectPolicyControlsCrossOriginCookies`, `TestIdempotencyRedirectPolicyPreservesOnlyMatchingOperationIdentity` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-004 | RFC 7617 2 | `TestCredentialEditorsApplyBasicBearerAndAPIKeys`, `TestAuthenticationMiddlewareReappliesOnlyWithinTrustedOrigin`, `TestAuthenticationRejectsCleartextCredentialTransport`, `TestBasicAuthRejectsASCIIControls`, `TestBasicAuthPreservesValidCredentialWireValues` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-005 | RFC 6749 2.3, 3.2, and 4.4 | `TestClientCredentialsTokenSourceCoordinatesRefreshAndBypassesMiddleware`, `TestClientCredentialsTokenSourceSupportsExplicitParameterAuthentication`, `TestCachedTokenSourceCoordinatesCancelableWaiters` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-006 | RFC 9110 4 through 15 | `TestRetryReplaysSafeRequestsWithDeterministicBackoff`, `TestRetryRequiresReplayableBodyAndExplicitUnsafeOptIn`; `scripts/check-retry-peer.sh` | maintained peer comparison |
| HTTPCLIENT-DEC-007 | RFC 9110 4 through 15 | `TestRetryUsesBoundedRetryAfterAndClosesDiscardedResponses`, `TestRetryAfterSelectsDelayWithinCaps`, `TestRateLimitObserversShareCanonicalRetryAfterParsing`, `TestRateLimitObservationExactBoundaries`, `TestRateLimitHeaderObservationMatrix` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-008 | RFC 9111 3 through 5 | `TestSharedCacheDoesNotReuseAuthorizationWithoutExplicitPermission`, `TestCacheMiddlewareHonorsOnlyIfCachedMaxStaleAndStaleIfError`, `TestCacheVaryMatchingNormalizesEquivalentHeaderLineLayout`, `TestCacheValidationDoesNotReplaceRepresentationDependentHeaders` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-009 | RFC 9110 4 through 15 | `TestDefaultTransportDisablesImplicitCompression`, `TestCompressionMiddlewareDecodesGzipWithExplicitMetadata`, `TestCompressionMiddlewareEnforcesAbsoluteAndRatioBounds`, `TestCompressionWorkerStopsWhenAttemptMiddlewareShortCircuits` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-010 | RFC 9110 4 through 15 | `TestWithRangeClonesRequestAndAppliesStrongValidator`, `TestValidateRangeResponseContinuesRestartsOrCompletes`, `TestRangePolicyRejectsUnsafeRequestsAndMismatchedResponses`, `TestRangePolicyParserAndValidatorBoundaries` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-011 | RFC 8288 2 and 3 | `TestLinkPaginatorParsesAndResolvesRFCLinks`, `TestCursorPaginatorPreservesOpaqueCursorExactly` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-012 | RFC 6265 5 and 8 | `TestSessionCookieJarsAreOptInAndIsolatedPerClient`, `TestSessionRedirectPolicyControlsCrossOriginCookies` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-013 | W3C-REC-20211123 3 | `TestW3CTraceContextIsValidatedAndInjectedOnTrustedAttempts`, `TestW3CTraceContextPrimitiveBoundaries` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-014 | RFC 8259 2 through 8 | `TestDecodeJSONResponseStreamsBoundedStrictDocumentAndCloses`, `TestDecodeJSONResponseRejectsMediaTypeLimitAndTrailingData`, `TestDecodeJSONResponseEmptyAndMalformedSemantics` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-015 | RFC 9110 4 through 15 | `TestIdempotencyKeyIsStableAcrossRetriesAndDistinctAcrossOperations`, `TestIdempotencyRedirectPolicyPreservesOnlyMatchingOperationIdentity`, `TestCallerContextIdempotencyKeyHasExplicitProvenance` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-016 | RFC 8288 2 and 3 | `TestCursorPaginatorPreservesOpaqueCursorExactly`, `TestLinkPaginatorParsesAndResolvesRFCLinks` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-017 | RFC 9110 4 through 15 | `TestPipelineExecutesNestedLifecycleInDeterministicOrder`, `TestPipelineRunsAttemptScopeForEveryAttempt`, `TestPipelineResponseReplacementClosesSupersededBody`, `TestPipelineContainsMiddlewareAndTransportPanics` | not assessed; standard-library delegation is not labeled as a protocol peer |
| HTTPCLIENT-DEC-018 | RFC 9110 4 through 15 | `TestRequestSpecBuildsIndependentReplayableByteBodies`, `TestRequestSpecStreamingBodyIsExplicitlyOneShot`, `TestClassifyResponseLeavesAcceptedBodyCallerOwned`, `TestPipelineResponseReplacementClosesSupersededBody`, `TestPipelineClosesResponsesReturnedWithErrors` | not assessed; standard-library delegation is not labeled as a protocol peer |

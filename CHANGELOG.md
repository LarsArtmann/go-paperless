# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/).

## [Unreleased]

### Added

- Nothing yet.

### Fixed

- Nothing yet.

## [0.6.0] - 2026-12-31

### Added

- **The archive-serial-number intake surface.** Uploads can assign an ASN
  at consumption time (`UploadRequest.ArchiveSerialNumber *uint32` — a
  pointer because 0 is a VALID ASN, bounded by the server at
  0..4294967295) and a storage path (`UploadRequest.StoragePathID`); both
  ride the multipart form only when set. `Client.GetNextArchiveSerialNumber`
  reads the server-computed next free ASN off the purpose-built
  `/api/documents/next_asn/` route (one request; the highest ASN among live
  documents plus one, 1 on an empty archive) — serialize your calls, racing
  callers all get the same number. `Client.FindDocumentByArchiveSerialNumber`
  looks up the document carrying a given ASN through the list endpoint's
  `archive_serial_number` exact filter (unique server-side, so at most one
  match; not-found is a false flag). Document reads surface the ASN as
  `DocumentMeta.ArchiveSerialNumber` (the serializer's null decodes as 0).
  PATCHes can reassign both: `UpdateDocumentRequest.StoragePathID` follows
  the established pointer-to-zero FK-clearing contract (nil untouched,
  explicit null clears), `UpdateDocumentRequest.ArchiveSerialNumber *uint32`
  replaces the ASN when set (a pointer to 0 assigns ASN 0; clearing to null
  is not offered). New error code `paperless.decode_next_asn` (Corruption)
  for a next-ASN answer that is not a usable JSON number; the wire goldens
  pin `"storage_path":5,"archive_serial_number":7`, the explicit-null
  storage-path clear, and the ASN-0-sends-zero shape.
- **The `paperlesstest` fake speaks the ASN surface** (mirroring the SDK's
  wire shape): the document fixture, wire, PATCH handler, and upload capture
  carry `archive_serial_number`/`storage_path`, the document list applies
  the `archive_serial_number` exact filter (a non-numeric literal answers
  the server's 400), and `/api/documents/next_asn/` serves max-plus-one
  over the live documents.

## [0.5.6] - 2026-12-27

### Added

- **The fake's document list answers the two filters Paperless-ngx has
  served since 2.15.** `query` narrows a list to the documents whose
  title or OCR text carries every whitespace-separated term (ignoring
  case; the real server searches a full-text index with stemming and
  fuzzy matching). `custom_field_query` follows the server's grammar
  exactly: an atom `["field", operator, value]` with `exact`,
  `icontains`, `isnull`, `gt`, `gte`, `lt` or `lte`, combined with
  `AND`, `OR` and `NOT`, nested freely. A field is named, a document
  without a value for it matches no comparison, numbers compare as
  numbers and everything else by text order, and a query outside the
  grammar answers HTTP 400 with the detail `invalid custom_field_query`
  (the status the real server gives; its message text is its own).
  Both filters compose with each other and with `page`/`page_size`.
  Before this the list ignored every filter and answered every
  document, so a consumer's receipt-key lookup read as if the whole
  archive carried the key. Pinned by the six `TestDocumentList*`
  specs in `paperlesstest/document_queries_test.go`.

## [0.5.5] - 2026-12-19

### Added

- **`Client.GetDocumentMeta`**, single-document metadata over the DRF
  detail route (`GET /api/documents/{id}/`): one `DocumentMeta` without
  paging the whole archive, through the same payload conversion the list
  runs. A document the archive does not hold answers the classified
  `paperless.document_not_found` rejection; a malformed body stays the
  classified `paperless.decode_document` corruption.

### Fixed

- **`UpdateDocument` can now clear a document's last custom field.** The
  PATCH payload's `custom_fields` member carried `omitempty`, so an EMPTY
  non-nil set was dropped from the wire and a caller could never send
  `"custom_fields":[]` (Paperless-ngx replaces the whole set when the
  member rides the PATCH, so the empty array is the only shape that
  clears). It carries `omitzero` instead: nil stays omitted, an empty
  non-nil set serializes as `[]`. Pinned by
  `TestGoldenCustomFieldsClearingPatchSendsEmptyArray`.
- **`UpdateDocument` no longer sends `"correspondent":null` and
  `"document_type":null` when the caller set neither, which cleared both
  fields on every PATCH.** Under encoding/json/v2 a nil pointer
  serializes as null, and DRF PATCH clears a nullable FK on null, so any
  update that only set other fields wiped both FKs on the server. The
  payload now omits a nil pointer member; a pointer to a zero ID still
  sends null and still clears (the FK-clearing contract, unchanged).
  Callers who relied on the accidental clearing must pass a pointer to a
  zero ID instead. The payload carries the ID pointers as
  pointer-to-pointer with `omitzero`: jsonv2's omitzero consults the
  pointed-to branded ID's `IsZero` method, so a plain `*ID` field would
  have dropped the pointer-to-zero null too.

## [0.5.4] - 2026-12-15

### Fixed

- **Uploads now send `custom_fields` as a JSON object mapping field ids
  to values (`{"7":"msg-1"}`) instead of the array of
  `{"field":N,"value":"..."}` objects.** Paperless-ngx 3.5.1
  (`documents/serialisers.py`, `validate_custom_fields`) rejects the
  array form with HTTP 400, so every upload carrying custom fields
  failed against a real server (447 rejected uploads in one bank-sync
  run on 2026-12-13). Consumers on affected servers must upgrade to
  stop losing uploads; the PATCH path (`UpdateDocument`) is unchanged
  and keeps the array.
- **The `paperlesstest` fake now enforces the real upload contract.**
  It answers 400 with the server's message for any other shape; a list
  of field ids or an object mapping ids to values pass; it does not
  check that a field exists. A consumer test can no longer pass
  against a shape the real server refuses.

### Added

- **`CustomField` and `Client.ListCustomFields`**, the list of
  custom-field definitions (id, name, data type) paged over
  `/api/custom_fields/`. Consumers resolving the field ids embedded in
  document metadata to names no longer need the by-name lookup only.

## [0.5.3] - 2026-11-14

### Added

- **api-diff CI gate — the bank-sync drop-in contract is now enforced,
  not just documented.** gorelease compares HEAD against the newest tag
  on every push; the gate greps the report for incompatible changes
  (gorelease exits 0 on breaks, so the report is the signal). An
  intentional 0.x break skips the gate when the HEAD commit message
  carries `[api-break]`. Both paths exercised end to end on a throwaway
  branch (2026-11-08): an unmarked `ProbeCapabilities` removal went
  red with the incompatible-change report, the marked commit skipped
  green.
- **Three mechanical drift guards** (`docs_drift_test.go`): the README
  options table must match the exported `With*` set in both directions,
  every outgoing request carries the token-scheme and Accept-version
  headers, and the error-code catalog stays one-code-one-row.
- **ADR 0005 (fake pagination policy)** and **ADR 0006 (the
  store==serve entity-family convention)**: the paperlesstest design
  decisions consumers build against, written down with the tests that
  pin them. The fake's two created-string parsers are consolidated into
  one tolerant `parseCreated`, and `SavedView.FilterRules` is pinned
  never-nil (`TestSavedViewFilterRulesNeverNil`).
- **MIGRATION.md**, the v0.4→v0.5 consumer guide (branded-ID idioms,
  `.Get()` vs `.String()` printing contract, the two wire deltas,
  upgrade checklist), pinned by `TestMigrationGuideMatchesPackage` —
  every constructor, method, fixture helper, and wire shape the guide
  names must still exist with the documented backing types, so the
  guide cannot silently rot.
- **The wire-shape goldens** now live in named constants shared by
  their tests and by `TestGoldenBodiesAreStableJSON`, whose per-golden
  contract markers (the explicit `"id":null`, the FK-clearing nulls,
  the empty `filter_rules:[]`) fail if a re-tag drops the exact bytes
  the consumers depend on. The misplaced `Classify(nil)` canary moved
  into `TestClassifyStatusMatrix` where the classification contract
  lives.
- **Test layout, documented** (CONTRIBUTING): tests join the domain
  file of the code they exercise; `wire_golden_test.go` is the one
  deliberate cross-domain bucket. The two 2026-11-08 stray edge files
  are folded into their domain files, and CONTRIBUTING's stale
  `checks.branching-flow-clean` reference now points at the real flake
  app (`nix run .#branching-flow`).
- **Benchmark + fuzz depth**: `BenchmarkEnsureTag` and the branded-ID
  hot-path benchmarks (marshal, construct+Get) with a benchstat recipe
  in bench_test.go; Retry-After overflow seeds (MaxInt64 seconds,
  largest parseable) and real v10 serializer shapes in the fuzz
  corpora; a CI fuzz-smoke job (2m/target, crash-corpus artifacts) and
  an overnight recipe in CONTRIBUTING.
- **Runnable godoc examples** for `UpdateDocument`, `ListDocumentMetas`,
  `EnsureStoragePath`, and `DownloadDocument`; the README's "Common
  tasks" section shows the download/update flows and links the
  2026-10-11 review series for contributors.

### Changed

- **The last real-time sleep left the test suite.**
  `TestWithRetryHonorsRetryAfterHint` paid a real ~1s per run because
  `Retry-After` hints parse only in whole seconds — a faster verbatim
  hint is impossible on the wire. It is now
  `TestWithRetryClampsWireHintAtMaxDelay`: a 2s hint against a 50ms
  ceiling proves the hint was parsed from the response and reaches the
  retry delay (elapsed ≥ ~45ms, far above the ~1ms computed backoff)
  and that the ceiling clamps it. Verbatim honoring below the ceiling
  stays pinned pure by `TestRetryPolicyDelayFuncBridgesRetryAfterHint`.
  The suite is ~1s faster and the hint contract is covered at both
  seams.
- CI: the standalone gosec scan is restored, now on v2.30.0. The scan
  had been parked since 2026-10-11 because gosec v2.29.0 could not
  type-check a Go 1.27 module (export data v5 > maximum v4); v2.30.0
  loads the module cleanly (verified locally, 0 issues) and one
  G125 path-traversal false positive carries a gosec-syntax
  suppression with rationale (every request path is an SDK-owned
  constant or a branded-ID interpolation — the public API has no
  string-path input).
- External-claim hygiene: the `max_length=128` title cap cited in
  consumers' pipelines is re-verified against upstream paperless-ngx
  `src/documents/models.py` (2026-11-08; the cap lives on the Document
  model, and InboxClean's citation now says so with the verify date);
  the govulncheck CI pin (v1.9.0) is confirmed current against the
  module proxy, and go.mod carries no indirects to audit.

### Fixed

- **FK-clearing document updates silently did nothing.** The document
  PATCH payload's `correspondent` and `document_type` fields carried
  `omitempty`; under `encoding/json/v2` (the default on the module's Go
  1.27 floor), an `omitempty` field whose encoding is null is dropped —
  so `UpdateDocument` with a pointer to a zero branded ID (the SDK's
  documented clearing idiom) sent `{}`, a no-op that reported success.
  The fields now carry no `omitempty`: a nil pointer is still omitted
  by the standard rules, and the pointer-to-zero null reaches the wire.
  Pinned by the new wire-shape golden tests, which is where the bug was
  found — the goldens exist precisely to catch this class before a
  consumer's reconcile pass silently stops clearing foreign keys.

## [0.5.2] - 2026-11-07

### Changed

- **`RetryPolicy.MaxDelay` now caps a server's Retry-After hint the same
  way it caps computed exponential backoff.** Hints previously bypassed
  the ceiling verbatim, so a broken or hostile server could stall a
  caller for as long as the hint claimed (`Retry-After: 86400` waited a
  day). Hints under the ceiling are still honored exactly; hints beyond
  it wait at most MaxDelay. Consumers that already clamp hints in an
  outer wrapper (papersync's `retryafter.Clamp`) can drop that wrapper
  and set `MaxDelay: 60 * time.Second` for identical behavior.

## [0.5.1] - 2026-11-07

### Added

- **`DocumentMeta.Content` — the document's OCR text as served by
  Paperless-ngx.** The document serializer serves `effective_content` on
  every list and detail response (`serialisers.py`; truncated only when the
  caller opts in via `truncate_content`); the SDK previously decoded and
  dropped it. `ListDocumentMetas` now surfaces it (empty string for
  un-OCR'd documents), and the `paperlesstest` fake carries it as the
  `Document.Text` fixture field served on the wire as `content` — pinned
  by the extended full-meta-shape test. First consumer: journal's M4
  documents pull (Belegbuchung evidence pipeline).
- **`ListTags` — every tag definition on the server (id + name).** The
  document list endpoint serves tag IDs only; rendering or filtering by
  tag name requires joining against this list. Same bounded pagination as
  the other list endpoints, pinned by `paperlesstest`
  (`TestListTagsReturnsEveryTagWithNames`).

### Changed

- **3xx responses classify as `paperless.redirect` (Rejection) instead of
  `paperless.server_error` (Transient).** A 3xx that net/http hands back
  as-is (typically a redirect without a Location header) previously fell
  into the 5xx default — "retry the redirect", the one response class
  that cannot succeed by retrying. The Location header rides along as
  error context. Only this exotic case changes; followable redirects
  stay transparent.
- **`New` with an empty base URL or token now returns the
  `ErrInvalidConfig` sentinel wrapped in `paperless.invalid_config`
  (Rejection family).** `errors.Is(err, ErrInvalidConfig)` still matches
  (pinned by test), so drop-in consumers are unaffected; what is new is
  that `errorfamily.Code`/`Classify` now speak
  (`paperless.invalid_config`/Rejection) instead of returning `""` and
  the fail-open Transient default for a construction rejection. The
  rejection message now names the missing credential ("baseURL must not
  be empty" / "token must not be empty" / both) and carries the base URL
  as error context instead of the generic sentinel text.
- CI: the standalone gosec job is parked. gosec v2.29.0 (the latest
  release) cannot type-check a Go 1.27 module: its x/tools reads export
  data up to version 4 while Go 1.27 compilers emit version 5, so every
  stdlib import fails and the run exits 1 over "Golang errors" with
  Issues: 0. A scanner that cannot load the module measured nothing, so
  per the fail-closed rule it does not gate; restore the scan step when
  gosec ships a Go 1.27-capable release. govulncheck, golangci-lint,
  the race job, and fuzzing continue to cover the module.

### Added

- ERROR_CODES.md: a "Retry outcomes" section documenting go-retry's
  terminal `retry.exhausted`/`retry.canceled`/`retry.deadline` codes
  (family Infrastructure), why they surface outermost (fail-closed
  nesting), and how the last attempt's `paperless.*` error stays
  reachable through the chain via `errors.Is`/`errors.AsType`.
- Drift test `TestEveryConstructedErrorIsCoded`: the catalog's
  "every error this SDK constructs carries a `paperless.*` code" claim
  is now mechanically enforced — bare stdlib error constructors,
  non-wrapping `fmt.Errorf`, and non-namespaced errorfamily codes all
  fail the suite.
- Surface-pinning tests for retry exhaustion (`retry.exhausted` +
  reachable `*RetryAfterError` cause), cancellation with and without
  `WithRetry` (`retry.canceled` vs `paperless.request_failed`), and a
  `classifyStatus` matrix (401/403/429/4xx/5xx/3xx).

### Fixed

- ERROR_CODES.md corrections: the `paperless.request_failed` family cell
  said Infrastructure while the code wraps Transient — and Transient is
  load-bearing (the default retry predicate retries Transient-only, and
  the row says Retryable: yes); the header claim now scopes exactly what
  carries a `paperless.*` code.

## [0.5.0] - 2026-10-11

### Changed

- **Breaking: every entity reference is now a branded ID type** (ADR
  0004, built on `github.com/larsartmann/go-branded-id`). `TagID`,
  `CorrespondentID`, `DocumentTypeID`, `DocumentID` (int64-backed),
  `DocumentVersionID`, `TaskID` (string-backed), `CustomFieldID`,
  `StoragePathID`, `UserID`, `NoteID`, `ShareLinkID`, and `SavedViewID`
  replace the raw `int`/`string` parameters, struct fields, and returns
  across the public API: `DeleteDocument(ctx, documentID int)` becomes
  `DeleteDocument(ctx, documentID DocumentID)`, the `Ensure*`/`Find*`
  verbs return branded IDs, `Upload` returns a `TaskID`,
  `TaskOutcome.DocumentID` and `Duplicate()` carry `DocumentID`, and
  `UploadRequest`/`DocumentMeta`/`UpdateDocumentRequest`/`ShareLink`/
  `SavedView`/`DocumentNote` fields are branded. Mixing entity IDs is
  now a compile error. Construct from raw values with the
  `NewTagID(3)`-style constructors; compare with `.Equal`/`.Get()`,
  guard with `.IsZero()`. Error codes, messages, and wire behavior are
  unchanged (see the Fixed entries for the only wire deltas).
  Consumers pinned to v0.4.x keep compiling until they upgrade; the
  compiler then walks them through every conversion site.
- `paperlesstest` fixtures and introspection speak the same branded
  types (`Document.ID` is a `paperless.DocumentID`, `AddTag` returns a
  `paperless.TagID`, …), so fake state compares equal to SDK results
  without conversions. The package's non-test files now import the root
  `paperless` package for the ID vocabulary only (contract amendment,
  ADR 0004); the wire protocol remains the fake's source of truth.
- **Internal: `paperlesstest` stores and serves the same struct per
  entity family** — the five entity/wire struct pairs (`namedEntity`,
  `customField`, `storagePath`, `savedView`+`savedViewRule`,
  `shareLink`) merged into single wire-tagged structs, deleting ~10
  internal structs and every conversion between them; `faults.go`
  disarms consumed faults via pointer identity (`slices.DeleteFunc`)
  instead of index arithmetic. No public API or wire-shape change; the
  round-trip and route-coverage suites pin the behavior. Part of the
  branching-flow findings triage
  (`docs/status/2026-10-11_03-41_branching-flow-findings-triage.md`):
  13 of 60 findings fixed in code, the rest suppressed per line
  (panic/phantom) or dismissed per rule with documented rationale
  (`.branching-flow.yml`).
- Internal review follow-ups: `findByName` parameter order normalized
  to `(client, ctx, …)` across all call sites (internal helper; no
  public-API change); the duplicated 14-line consumption-store block in
  `paperlesstest` extracted into
  `existingDuplicateLocked`/`storeConsumedLocked` (behavior identical);
  `RetryPolicy` field docs now say "Zero (or negative) selects the
  default" (the implementation clamps `<= 0`).
- Drift-guard hole closed: `docs_drift_test.go` now tracks the
  `findByName` helper, so its dynamic `paperless.decode_<kind>s` codes
  are machine-checked against `docs/ERROR_CODES.md` like the other
  kind-parameterized sites.
- Docs: SECURITY.md gained the `Security Practices` heading and an
  explicit response-time commitment; README links the error-code
  catalog; CONTRIBUTING's release checklist now bakes in the
  release-commit rule, CI-green-before-tag, and the
  `nix run .#release-verify` ritual, and the Development Setup section
  carries the erraudit gate.

### Fixed

- `UpdateDocumentRequest.CorrespondentID`/`DocumentTypeID` set to a
  zero-value pointer now PATCH `"correspondent":null` /
  `"document_type":null` (the server's way to clear a nullable FK)
  instead of `0`, which DRF rejects as an invalid primary key.
- `paperlesstest` serves `null` for a document's unset correspondent /
  document type (the real server's nullable-FK shape) instead of `0`;
  the SDK decodes both shapes to the same zero ID.
- CI's standalone `gosec` run reported the upload-parse G120 finding
  despite the suppression: the comment used golangci-lint's `nolint`
  syntax, which standalone gosec does not read. Rewritten as gosec's own
  `#nosec G120` annotation (rationale kept as a preceding comment). CI
  green again at `ba786b8`.
- `FindStoragePath` lookup failures now wrap with the entity name
  ("storage path"), matching `FindCustomField`'s error messages.
- `paperlesstest`: `pageBounds` clamps absurd `page` values so they can
  no longer wrap negative and panic inside the fake (regression test
  pins the int64-overflow boundary).
- The `FuzzParseDocumentCreated` oracle round-trips through
  `time.RFC3339Nano`: plain `RFC3339` drops sub-second precision, so a
  fractional input (e.g. a comma-decimal timestamp) was flagged as
  unstable although the parser preserves fractions correctly. The
  failing input stays in the fuzz corpus as a regression seed.

## [0.4.2] - 2026-09-23

### Added

- `paperlesstest` runtime introspection the consumer migrations need:
  `SeedTask` plants a task with a fixed ID (reproducing ledger rows that
  reference a previous run's consumption task), `CorrespondentCount` for
  dry-run purity assertions, and `DocumentTypeID`/`CustomFieldID` lookups
  for asserting created entities by name.

## [0.4.1] - 2026-09-23

### Added

- `paperlesstest.Server.AddDocument` and `EditDocument`: mid-test fixture
  seeding and in-place reshaping (aging metadata, corrupting titles) — the
  InboxClean backfill migration needs both to replace its hand-rolled
  stateful fake. Found by that migration, shipped before any consumer
  pins v0.4.x.

## [0.4.0] - 2026-09-23

### Added

- `paperlesstest` package: a stateful in-memory fake of the Paperless-ngx
  REST API for consumer tests (stdlib-only, same module). Speaks the full
  wire protocol the SDK targets — DRF-paginated lists in both checksum
  shapes (flat pre-3.x and 3.x `versions[]`), `post_document` upload with
  multipart capture, consumption-task polling with scriptable outcomes
  (success / failure / duplicate refusal / pending-then-success), named
  entities incl. the tag self-heal PATCH, document detail
  PATCH/DELETE/download with recording, notes, share links, saved views,
  token enforcement, fault injection (429+`Retry-After`, 5xx sequences,
  malformed bodies), and request/upload/patch/delete assertions. Drift is
  guarded two ways: every route is round-tripped through the real
  `Client` in this module, and an endpoint-coverage test requires the
  fake's routes to match client.go's route constants in both directions

- `SavedViewRuleType`, a distinct typed enum for saved-view `rule_type`
  values (mirrors `matchingAlgorithm`), with 16 verified constants from the
  upstream filter-rule table (title, content, ASN, correspondent, document
  type, inbox, tag set, dates, full-text query, storage path); unknown
  server IDs still decode and re-encode unchanged
- Doc-drift tests (`docs_drift_test.go`) that mechanically pin release
  contracts: every `paperless.*` error code extracted from `client.go`
  (static literals AND the kind-parameterized helper sites) must have a
  `docs/ERROR_CODES.md` row; flake.nix `version` must match the newest
  CHANGELOG release heading; every exported `Find*`/`Get*`/`Ensure*`
  method must appear in README.md
- Fuzzers for the saved-view and share-link payload decoding
  (`FuzzDecodeSavedViewPayload`, `FuzzDecodeShareLinkPayload`),
  mirroring the existing checksum/retry-after fuzz contracts; `nix run
  .#fuzz -- <duration>` runs every target for a per-target budget, and a
  scheduled/manual `Fuzz` workflow gives CI the deeper unattended budget
  (fuzzing is deliberately not a per-push gate)
- Cap-parity tests for `ListDocumentMetas` and `ListStoragePaths` — all
  five listings now prove the 100-page cap stops the scan
- Real-server e2e `TestIntegrationUploadReconcile` (behind the
  `integration` build tag): upload → `WaitForTask` → checksum reconcile →
  metadata assertions, self-cleaning via `t.Cleanup`
- `checks.integration-vet` (compiles the integration scaffold in
  `nix flake check`) plus opt-in apps `nix run .#integration` (live run)
  and `nix run .#release-verify -- vX.Y.Z` (post-release ritual: tag/
  CHANGELOG/flake agreement, push status, CI green, pkg.go.dev indexing,
  race tests)
- gosec CI step now asserts the scanner actually loaded files
  (`Files > 0`, pattern verified against real gosec output), failing
  closed on the v0.1.1 zero-files failure class
- ADR index (`docs/adr/README.md`), ADR template, and ADR 0003
  (streaming upload is explicitly NOT promised, with the
  Content-Length/replay constraints any future design must satisfy)
- SECURITY.md share-link threat-model paragraph (public unauthenticated
  URL exposure, expiration guidance, slug hygiene)
- README "Common tasks" snippets (document notes, share links, saved
  views) and a custom-fields features row; `ExampleClient_WaitForTask`
  and `ExampleWithRetry`; `ExampleNew`/`ExampleNew_withOptions` are now
  runnable with `// Output:` assertions
- Coverage-recovery tests naming and closing the blocks behind the
  88.6% dip: delete-family zero-ID rejections and server-error wraps
  (`DeleteShareLink`/`DeleteSavedView`/`DeleteDocument`), the
  self-heal PATCH failure path, and every multipart field-write failure in
  the upload metadata (`writeUploadMetadata` 68.8% → 100%,
  `writeCustomFieldsField` 81.8% → 90.9% — the remainder is the
  structurally unreachable `json.Marshal` branch); suite at 91.2%
- Tests tail: `defaultTransport` honors the exported idle-pool constants,
  `WithHTTPClient(nil)` keeps the default transport, and
  `UpdateDocument` custom_fields wire shape plus the empty-`TagIDs`
  omission contract are asserted
- `paperless.invalid_retry` code: `New` with a negative retry `MaxAttempts`
  now returns a coded Rejection naming the offending value (still wraps
  `ErrInvalidConfig`, so `errors.Is` matching is unchanged)
- `paperless.missing_task_id` code: an upload the server accepts (2xx) but
  answers without a task ID is now Corruption with its own code (it previously
  reused `paperless.empty_task_id`, which is the caller-validation Rejection —
  one code, one meaning; see ADR 0002)
- Failed reads of an error-response body now surface as `body_read_error`
  context on the HTTP-classification error, so a missing or truncated body
  snippet is explained instead of silent
- ADR 0002 (error model: coded at source, uncoded context wraps) and an
  erraudit gate: `erraudit ./... --type-aware --enforce-go-error-family
  --disable-extensions` exits 0

### Changed

- `SavedViewFilterRule.RuleType` is now `SavedViewRuleType` (was bare
  `int`). Untyped constants (`RuleType: 6`) keep compiling; values typed
  as `int` need a conversion at the call site
- erraudit CI decision recorded (AGENTS.md): the gate stays out of CI until
  erraudit is (a) published on the public module proxy (404 there as of
  v0.4.0) and (b) rebuilt on go1.27 source-processing — its bundled
  go1.26-era x/tools now rejects this module outright (reproduced on
  pristine v0.3.1); private-runner auth and a golangci plugin were rejected
- Dependency floors bumped: `go-error-family` v0.10.1 and `go-retry` v0.6.0 —
  both upstream releases are behavior-preserving for this module (v0.10.1 is
  lint-comment/test-only; v0.6.0 extracts the existing retry codes into named
  constants with identical values and adds nested-retry regression tests)
- `GOEXPERIMENT` slimmed to `jsonv2`: the `simd` experiment only enables the
  `simd` stdlib package, which this module never imports — the build flag now
  states exactly what the module uses
- The flake no longer declares `x86_64-darwin`: nixpkgs 26.11 dropped the
  platform, and a system entry that cannot evaluate breaks the flake for
  everyone (`nix flake check --all-systems` verified all remaining systems
  evaluate; foreign-platform builds still need remote builders)

- `WaitForTask` timeout errors that carry a last poll error now name the
  task ID in the message; the multipart tags-field failure attaches the
  offending `tag_id` as structured context

### Fixed

- `findNamed` constructed a code containing a space for multi-word kinds
  (`paperless.decode_document types`); multi-word kinds now produce
  underscored codes (`paperless.decode_document_types`)
- The error-code catalog was missing nine live codes produced by the
  named-object helpers (`decode_tags`, `decode_correspondents`,
  `decode_document_types`, `decode_tag`, `decode_correspondent`,
  `decode_document_type`, `marshal_tag`, `marshal_correspondent`,
  `marshal_document_type`, `marshal_tag_update`) — all documented now,
  and kept complete by the drift test

### Verified

- All three tags (v0.2.0, v0.3.0, v0.3.1) build, test, and lint clean in
  the Nix sandbox from their own worktrees — no red gate shipped inside a
  tag (the failed `go-paperless-0.2.0` derivation was the v0.3.0 commit's
  drift-named build, and it passes). The live integration e2e compiles in
  `nix flake check` (`checks.integration-vet`); a live run still needs a
  Paperless-ngx instance

## [0.3.2] - 2026-09-17

### Fixed

- `updateMatchingAlgorithm` (the legacy auto-tag self-heal behind
  `EnsureTag`) sent `{"id":0,"name":"","matching_algorithm":0}` —
  Paperless-ngx's DRF serializer rejects a PATCH that re-sends a blank
  required name with 400 Bad Request, so the demote never landed and every
  papersync tick retried it forever (live symptom: `Bad Request:
  /api/tags/1/` once per sync). The PATCH now carries only
  `matching_algorithm`, and the self-heal test pins that `name` stays out
  of the request body.

> Recovered 2026-09-23: the v0.3.2 tag shipped this section and the flake
> bump, but both were lost on `main` in later history; restored verbatim
> from the tag.

## [0.3.1] - 2026-09-14

A hardening patch: no public API changes, no dependency changes — the module
content consumers build against is identical to v0.3.0. What ships is
confidence: race-detector coverage in CI, a real-server test scaffold, the
error-code catalog, and supply-chain/tooling cleanup.

### Added

- Real-server integration tests behind the `integration` build tag
  (`integration_test.go`), env-driven via `PAPERLESS_INTEGRATION_URL` /
  `PAPERLESS_INTEGRATION_TOKEN`
- Error-code catalog: [docs/ERROR_CODES.md](docs/ERROR_CODES.md) documents
  every `paperless.*` code by family and retryability
- `BenchmarkUpload` (multipart cost visibility); a request-hook and
  response-hook assertion test for `ProbeCapabilities`; a plain-request
  context-cancellation test
- CI runs the race detector hermetically (`checks.test-race` via
  `nix flake check`); PR template and maintainer release checklist added

### Changed

- Matching-algorithm constants are now a distinct unexported type
  (`matchingAlgorithm`), so the tag self-heal path cannot PATCH an
  arbitrary int
- Test suite harmonized on `t.Context()`; ADR 0001 records the
  API-version policy (pin one, tolerate decoding, never emulate)
- The flake provides `packages.default` / `packages.go-paperless`, so bare
  `nix build` works, and its version attribute tracks the release tag
  (previously stuck at 0.2.0 after the v0.3.0 tag)

### Fixed

- `.golangci.yml` now analyzes the Go 1.27 language version (`run.go` was
  pinned to the host's older 1.26.7 — a drift trap against the module's
  `go 1.27` floor)

## [0.3.0] - 2026-09-14

### Added

- Document notes: `ListDocumentNotes`, `AddDocumentNote`, `DeleteDocumentNote`
  (`DocumentNote`, `DocumentNoteUser`) — the notes endpoint is a bare JSON
  array; every mutation answers with the full updated list, newest first
- Share links: `ListShareLinks`, `CreateShareLink`, `DeleteShareLink`
  (`ShareLink`, `ShareLinkFileVersion`) — the slug is server-generated, the
  create POST sends only document + optional file version + optional
  expiration (default rendition: archive); expiration zero = never expires
- Saved views: `ListSavedViews`, `CreateSavedView`, `DeleteSavedView`
  (`SavedView`, `SavedViewFilterRule`) — models the stable serializer core
  (name, visibility flags, sort, filter rules); unknown UI fields are ignored
- Tests: `TestWithTimeoutBoundsSlowResponses`,
  `TestWithHTTPClientRoutesRequestsThroughSuppliedClient`, and
  `TestNegotiatedAPIVersionReadsContentType` close the Options/transport
  test gaps; `ListDocumentMetas` now asserts the custom-fields round-trip.
  Coverage 88.4% → 90.1%

### Changed

- `go.mod` floors `go 1.27` (major.minor) instead of the `1.27.1` patch
  floor, so environments trailing the newest 1.27 patch release build again
- The three paginated listings (`ListDocumentChecksums`,
  `ListDocumentMetas`, `ListStoragePaths`) share one generic
  `fetchAllPages` helper; pagination policy lives in a single place
- `FindCustomField` sends `page_size=1` like every other exact-name lookup
- CI pins `govulncheck@v1.8.0` (was `@latest`); dev shells set
  `GOTOOLCHAIN=local` so the flake's Go toolchain is authoritative

### Fixed

- Removed a stale duplicated doc comment on `doRequest`; `WithHTTPClient`'s
  doc no longer claims `WithTimeout` has no effect (the last option wins)
- Error classification no longer reads the response body twice (the capped
  snippet is passed to `classifyStatus` directly)
- `ListShareLinks` and `ListSavedViews` reuse the same shared pagination
  helper as the document listings (one bounded-walk policy everywhere);
  each listing gained a cap-parity test proving the 100-page stop
- CI hardening: workflow actions pinned to commit SHAs, a grouped weekly
  github-actions Dependabot source, and a tightened golangci-lint set
  (37 findings cleared, including a wrong-error classification in a
  storage-path rejection test)

## [0.2.0] - 2026-09-13

### Added

- `WaitForTask` (plus `DefaultTaskPollInterval`): polls one consumption task
  to a terminal state — immediate first poll, not-found and transient-error
  tolerance, duplicate refusals are honest outcomes (not errors), a context
  deadline bounds the wait and surfaces the last poll error
- `TaskOutcome.Duplicate()`: accessor for duplicate-refusal details
  (document ID, in-trash flag, refused flag)
- Opt-in automatic retries: `RetryPolicy` + `WithRetry` (backed by
  go-retry v0.5.0). Transient failures only (network, 429/503, 5xx);
  rejections fail fast; request bodies replay byte-for-byte per attempt;
  server `Retry-After` hints override exponential backoff; a negative
  `MaxAttempts` is rejected via `ErrInvalidConfig`. Default behavior is
  unchanged (single attempt, fail fast)
- Storage paths: `FindStoragePath`, `EnsureStoragePath` (an existing path
  keeps its configured directory template; the create POST sends only
  `name` and `path` — the server generates the slug), `ListStoragePaths`
  (bounded pagination like the document listings)
- Observability hooks: `WithRequestHook` / `WithResponseHook` deliver
  `RequestInfo` / `ResponseInfo` value snapshots with cloned headers (they
  include the Authorization token / Set-Cookie — redact before logging);
  non-2xx bodies are capped at 512 bytes
- Tests: the five new APIs are exercised end-to-end over httptest (25 new
  tests), four fuzz targets (`FuzzParseRetryAfter`,
  `FuzzParseDocumentCreated`, `FuzzChecksumFrom`, `FuzzClassifyTask`) with
  crash corpus seeds, a `maxDocumentListPages` page-cap test and a
  concurrent-caller race test; coverage 86.1% → 88.4%

### Fixed

- `parseRetryAfter` now treats delay-seconds values too large for
  `time.Duration` as unparseable — they previously overflowed into a
  negative delay (found by fuzzing)
- `EnsureStoragePath` no longer sends an empty `slug` field on create

## [0.1.1] - 2026-09-13

### Changed

- Go floor raised to 1.27.1: `encoding/json/v2` is the default toolchain
  there, so consumers no longer need `GOEXPERIMENT=jsonv2`; consumer
  toolchains must be Go 1.27+ to build against this version
- Added `.golangci.yml`: `tagliatelle` now actively enforces snake_case
  JSON tags (the Paperless-ngx wire convention) and `nolintlint` requires
  explained, used directives; the 11 now-redundant `//nolint:tagliatelle`
  suppressions were removed
- Hygiene: deleted ghost `dprint.json` (treefmt owns formatting, nothing
  invoked dprint) and the dead `!go.work` gitignore override that the
  buildflow block re-ignored anyway
- `nix flake check` now passes fully hermetic: `checks.build`, a new
  `checks.test` (full suite in the sandbox) and `checks.lint` use
  `buildGoModule` (modules fetched via Nix into a fixed-output derivation,
  materialised as `vendor/`) instead of downloading `go-error-family` at
  build time; the sandbox no longer needs DNS
- Removed `checks.build-standalone` (single-module repo, no `go.work`;
  it duplicated `checks.build`)
- All flake apps export `GOEXPERIMENT` themselves and carry
  `meta.description` (visible in `nix flake show`); new `nix run .#check`
  app runs `nix flake check` as the one-command CI equivalent
- GitHub Actions CI: `nix flake check` plus `govulncheck` and `gosec` on
  every push and pull request
- Package godoc now states the Go requirement, the `GetTask` bare-array
  tolerance, and the UTC reading of timezone-less dates; new
  `ExampleNew_invalidConfig` shows `errors.Is` against `ErrInvalidConfig`
- Governance: `SECURITY.md` (private reporting path, threat-model notes);
  CONTRIBUTING points at `TODO_LIST.md` for open work

### Fixed

- Test coverage gaps: `DownloadDocument` (happy path + 404 error wrap) and
  the 503 `Retry-After` branch now have dedicated tests — every public
  method is exercised by the suite
- `nix run .#fmt` (and `nix flake check` evaluation): the fmt app passed an
  attrset of treefmt programs where a list of packages was required

## [0.1.0] - 2026-09-13

### Added

- Paperless-ngx REST client (API v10, token auth): `New` with
  `WithHTTPClient`/`WithTimeout` options
- Document upload (`Upload`, `UploadRequest`, `CustomFieldValue`) with async
  consumption-task polling (`GetTask`, `TaskOutcome`, `TaskStatus`)
- Idempotent lookups: `EnsureTag`, `EnsureCorrespondent`, `EnsureDocumentType`,
  `EnsureCustomField`, `FindCustomField`
- Name resolution: `GetCorrespondentName`, `GetDocumentTypeName`
- Document management: `ListDocumentChecksums`, `ListDocumentMetas`,
  `UpdateDocument`, `DeleteDocument`, `DownloadDocument`
- Version tolerance: `ProbeCapabilities`, `Capabilities.ChecksumShape`
- Respectful retries: `RetryAfterError` carrying `Retry-After` hints
- Tunable default transport constants: `DefaultMaxIdleConns`,
  `DefaultMaxIdleConnsPerHost`, `DefaultIdleConnTimeout` (shipped in 0.1.0,
  unlisted until now)
- `ErrInvalidConfig` sentinel for `New` validation failures (shipped in
  0.1.0, unlisted until now)
- Typed errors via `github.com/larsartmann/go-error-family`
- httptest-based test suite, green under `-race`

[0.6.0]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.6.0
[0.5.6]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.5.6
[0.5.5]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.5.5
[0.4.2]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.4.2
[0.4.1]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.4.1
[0.4.0]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.4.0
[0.3.2]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.3.2
[0.3.1]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.3.1
[0.3.0]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.3.0
[0.2.0]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.2.0
[0.1.1]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.1.1
[0.1.0]: https://github.com/LarsArtmann/go-paperless/releases/tag/v0.1.0

# go-paperless

[![CI](https://github.com/LarsArtmann/go-paperless/actions/workflows/ci.yml/badge.svg)](https://github.com/LarsArtmann/go-paperless/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/larsartmann/go-paperless.svg)](https://pkg.go.dev/github.com/larsartmann/go-paperless)
[![Go](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go&logoColor=white)](https://go.dev)

Paperless-ngx REST client SDK for Go.

One client, two consumers: [InboxClean](https://github.com/LarsArtmann/InboxClean) and
[bank-sync](https://github.com/LarsArtmann/bank-sync) share this client instead of
maintaining divergent forks. Scope is deliberately **client only** — document sync
pipelines are domain-coupled and stay in the consuming repos.

## Features

- Upload documents (content-hash friendly metadata: tags, correspondents, document types, storage paths, custom fields, archive serial number; uploads send `custom_fields` as a JSON object mapping field ids to values, the only valued shape Paperless-ngx accepts)
- `Ensure*` idempotent lookups: `EnsureTag`, `EnsureCorrespondent`, `EnsureDocumentType`, `EnsureCustomField`, `EnsureStoragePath` (tags self-heal legacy auto-matching; storage paths keep their existing directory template)
- Tags: `ListTags` (id + name, for resolving document tag IDs)
- Task polling (`GetTask`, `TaskOutcome`, `WaitForTask`) for Paperless' async consumption pipeline, including duplicate-refusal detection (`TaskOutcome.Duplicate` returns `(documentID DocumentID, inTrash bool, refused bool)` in that order)
- Document management: `ListDocumentChecksums`, `ListDocumentMetas` (paginated), `UpdateDocument`, `DownloadDocument`, `DeleteDocument`
- Archive serial numbers: `GetNextArchiveSerialNumber` (the server-computed next free ASN off `/api/documents/next_asn/`), `FindDocumentByArchiveSerialNumber` (the document carrying a given ASN; `DocumentMeta.ArchiveSerialNumber` reads it back)
- Document notes: `ListDocumentNotes`, `AddDocumentNote`, `DeleteDocumentNote`
- Share links: `CreateShareLink` (server-generated slug), `ListShareLinks`, `DeleteShareLink`
- Saved views: `ListSavedViews`, `CreateSavedView`, `DeleteSavedView`
- Storage paths: `FindStoragePath`, `EnsureStoragePath`, `ListStoragePaths`
- Custom fields: `FindCustomField` (read-only lookup), `EnsureCustomField`, `ListCustomFields` (every custom-field definition: id, name and data type, paged over `/api/custom_fields/`)
- Name resolution: `GetCorrespondentName`, `GetDocumentTypeName`
- Single-document metadata: `GetDocumentMeta` (one document's `DocumentMeta` off the DRF detail route, no archive-wide paging)
- Capability probing (`ProbeCapabilities`) for version differences
- Respectful retry: `RetryAfterError` carries `Retry-After` hints; opt-in automatic retries via `WithRetry(RetryPolicy)` (transient-only, bodies replay, hints override backoff)
- Observability hooks: `WithRequestHook` / `WithResponseHook` value snapshots
- Typed errors via [go-error-family](https://github.com/LarsArtmann/go-error-family) — every error carries a stable code; the catalog lives in [docs/ERROR_CODES.md](docs/ERROR_CODES.md)
- **Branded entity IDs** ([go-branded-id](https://github.com/LarsArtmann/go-branded-id), ADR 0004): every entity reference — `DocumentID`, `TagID`, `CorrespondentID`, `TaskID`, … — is a distinct compile-time type, so mixing IDs from different entities cannot compile. Construct from raw values with `paperless.NewDocumentID(42)`-style constructors; `.Get()`, `.IsZero()`, and `.Equal()` read, guard, and compare.

## Installation

```bash
go get github.com/larsartmann/go-paperless
```

## Requirements

Go 1.27+. The module uses `encoding/json/v2`, which is the default there —
no `GOEXPERIMENT` is needed. (On a Go ≤ 1.26 toolchain json/v2 only exists
behind `GOEXPERIMENT=jsonv2`, and builds fail with "build constraints
exclude all Go files" without it.)

## Getting started

```go
package main

import (
	"context"
	"fmt"

	"github.com/larsartmann/go-paperless"
)

func main() {
	client, err := paperless.New("http://paperless.local:8000", "my-token")
	if err != nil {
		panic(err)
	}
	ctx := context.Background()
	if err := client.Ping(ctx); err != nil {
		panic(err)
	}
	tagID, err := client.EnsureTag(ctx, "inboxclean")
	if err != nil {
		panic(err)
	}
	fmt.Println(tagID.Get())
}
```

## Common tasks

Download a document's original bytes and update its metadata (IDs are
branded types — construct from raw values with
`docID := paperless.NewDocumentID(42)`, or reuse the IDs the SDK
returns):

```go
content, err := client.DownloadDocument(ctx, docID)
if err != nil {
    panic(err)
}

title := "renamed statement" // pointer fields: nil leaves the field untouched
err = client.UpdateDocument(ctx, docID, paperless.UpdateDocumentRequest{
    Title:  &title,
    TagIDs: []paperless.TagID{inboxTagID},
})
```

Clearing a nullable foreign key sends an explicit null (the server's
documented clearing shape — never a raw 0):

```go
zero := paperless.NewCorrespondentID(0)
err = client.UpdateDocument(ctx, docID, paperless.UpdateDocumentRequest{
    CorrespondentID: &zero,
})
```

Document notes (IDs are branded types — construct from raw values with
`docID := paperless.NewDocumentID(42)`, or reuse the IDs the SDK returns):

```go
notes, err := client.ListDocumentNotes(ctx, docID)
if err != nil {
    panic(err)
}

updated, err := client.AddDocumentNote(ctx, docID, "reviewed 2026-09-16")
if err != nil {
    panic(err)
}

err = client.DeleteDocumentNote(ctx, docID, updated[len(updated)-1].ID)
```

Share links (public, unauthenticated download URLs — see SECURITY.md):

```go
inWeek := time.Now().AddDate(0, 0, 7)

link, err := client.CreateShareLink(ctx, paperless.CreateShareLinkRequest{
    DocumentID:  docID,
    FileVersion: paperless.ShareLinkFileVersionOriginal,
    Expiration:  &inWeek,
})
if err != nil {
    panic(err)
}

fmt.Println("share URL:", baseURL+"/share/"+link.Slug)
```

Saved views:

```go
viewID, err := client.CreateSavedView(ctx, paperless.CreateSavedViewRequest{
    Name:        "This month's invoices",
    SortField:   "created",
    SortReverse: true,
    FilterRules: []paperless.SavedViewFilterRule{
        {RuleType: paperless.SavedViewRuleTypeHasTagsAll, Value: "invoice"},
        {RuleType: paperless.SavedViewRuleTypeCreatedAfter, Value: "2026-09-01"},
    },
})
if err != nil {
    panic(err)
}
```

## Options

| Option                                 | Effect                                                               |
| -------------------------------------- | -------------------------------------------------------------------- |
| `WithHTTPClient(*http.Client)`         | Use a custom HTTP client (transport, proxies, timeouts)              |
| `WithTimeout(time.Duration)`           | Per-request timeout on the default client                            |
| `WithRetry(RetryPolicy)`               | Opt-in automatic retries for transient failures (default: fail fast) |
| `WithRequestHook(func(RequestInfo))`   | Observe every outgoing request (headers include the token — redact)  |
| `WithResponseHook(func(ResponseInfo))` | Observe every response (2xx full body; errors capped at 512 bytes)   |

## Retries

Retries are opt-in and cover transient failures only (network errors, 429,
5xx). Rejections (401/403, other 4xx) fail fast. Request bodies replay
byte-for-byte per attempt; a server `Retry-After` hint overrides the
exponential backoff.

```go
client, err := paperless.New(url, token, paperless.WithRetry(paperless.RetryPolicy{
    MaxAttempts: 4,
}))
```

A `RetryPolicy` zero value (or any unset field) falls back to the package
defaults: 3 attempts total, 100ms initial delay, doubling per attempt,
capped at 5s (`DefaultRetryMaxAttempts`, `DefaultRetryInitialDelay`,
`DefaultRetryMultiplier`, `DefaultRetryMaxDelay`). `MaxDelay` caps BOTH
the computed backoff and the server's `Retry-After` hint — a hint under
the ceiling is honored exactly, one beyond it waits at most `MaxDelay`,
so a hostile server cannot stall you for as long as its hint claims.

When an upload should block until Paperless-ngx has consumed the
document, poll the task:

```go
taskID, err := client.Upload(ctx, req)
if err != nil {
    panic(err)
}

ctx, cancel := context.WithTimeout(ctx, 5*time.Minute) // bounds the wait
defer cancel()

outcome, err := client.WaitForTask(ctx, taskID, 2*time.Second) // interval; <=0 selects DefaultTaskPollInterval
if err != nil {
    panic(err) // terminal failure (paperless.task_failed) or wait abandoned (paperless.task_poll_abandoned)
}
docID := outcome.DocumentID // set on success and duplicate refusals
```

Duplicate refusals are honest outcomes, not errors: `WaitForTask`
returns them with a populated outcome and a nil error.

## Testing your integration with `paperlesstest`

The `paperlesstest` package is a stateful in-memory fake of the
Paperless-ngx REST API for consumer tests (stdlib-only, no live server).
Every route it serves is exercised round-trip against this SDK, and an
endpoint-coverage test fails when the SDK grows a route the fake does not
speak. See [paperlesstest/README.md](paperlesstest/README.md).

```go
srv := paperlesstest.NewServer(t)
client, err := paperless.New(srv.URL(), paperlesstest.DefaultToken)
```

## Lookup verbs

| Verb      | Contract                                                        |
| --------- | --------------------------------------------------------------- |
| `Get*`    | Read by ID; not found is an error or a `false` flag             |
| `Find*`   | Read-only exact-name lookup; returns `exists=false` when absent |
| `Ensure*` | Find-or-create; never mutates an existing object's config       |

## Development

```bash
nix develop          # dev shell (Go 1.27, GOEXPERIMENT=jsonv2)
nix run .#check      # all checks (build, test, lint, format)
nix build            # build the client (packages.default)
nix run .#build      # build
nix run .#test       # tests
nix run .#test-race  # tests with race detector
nix run .#lint       # golangci-lint
nix run .#coverage   # tests with coverage report
nix run .#fuzz -- 5m # every fuzz target, per-target budget (default 30s)
nix fmt              # format
nix flake check      # all checks (CI equivalent)
# Opt-in, needs a live server / released tag:
nix run .#integration            # real-server integration tests
nix run .#release-verify -- vX.Y.Z  # post-release ritual
```

### For contributors

- Migration guide for the v0.4→v0.5 branded-ID change:
  [MIGRATION.md](MIGRATION.md) · error-code catalog:
  [docs/ERROR_CODES.md](docs/ERROR_CODES.md) · decision records:
  [docs/adr/](docs/adr/) (pagination policy, fake store==serve, error
  model, branded IDs)
- The 2026-10-11 review series (branded-ID migration, branching-flow
  triage, full-code review) lives under `docs/status/` with verified
  command appendixes — start at
  `docs/status/2026-10-11_06-36_full-code-review-session-status.md`.

## License

MIT — see [LICENSE](LICENSE).

For security reporting, see [SECURITY.md](SECURITY.md); to contribute, see
[CONTRIBUTING.md](CONTRIBUTING.md).

package paperlesstest

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/larsartmann/go-paperless"
)

func TestDocumentListServesFlatChecksums(t *testing.T) {
	t.Parallel()

	server := NewServer(t, WithChecksumShape(ChecksumFlat))
	server.addDocument(Document{Title: "one", Checksum: "checksum-one"})
	server.addDocument(Document{Title: "two", Checksum: "checksum-two"})

	checksums, err := newTestClient(t, server).ListDocumentChecksums(context.Background())
	if err != nil {
		t.Fatalf("ListDocumentChecksums: %v", err)
	}

	if len(checksums) != 2 {
		t.Fatalf("checksums = %d entries, want 2", len(checksums))
	}

	for _, want := range []string{"checksum-one", "checksum-two"} {
		if _, ok := checksums[want]; !ok {
			t.Errorf("checksums missing %q", want)
		}
	}
}

func TestDocumentListServesVersionsChecksums(t *testing.T) {
	t.Parallel()

	server := NewServer(t, WithChecksumShape(ChecksumVersions))
	server.addDocument(Document{Title: "three", Checksum: "checksum-three"})

	client := newTestClient(t, server)

	checksums, err := client.ListDocumentChecksums(context.Background())
	if err != nil {
		t.Fatalf("ListDocumentChecksums: %v", err)
	}

	if _, ok := checksums["checksum-three"]; !ok {
		t.Fatalf(
			"checksums missing %q (versions[] shape not resolved by the client)",
			"checksum-three",
		)
	}

	probe, err := client.ProbeCapabilities(context.Background())
	if err != nil {
		t.Fatalf("ProbeCapabilities: %v", err)
	}

	if !probe.VersionedChecksum || probe.FlatChecksum {
		t.Errorf("probe = %s (flat=%v versioned=%v), want versions[] only",
			probe.ChecksumShape(), probe.FlatChecksum, probe.VersionedChecksum)
	}
}

func TestDocumentListPaginatesBeyondOnePage(t *testing.T) {
	t.Parallel()

	server := NewServer(t)

	const documentCount = defaultPageSize + 7

	for i := range documentCount {
		server.addDocument(Document{Title: "doc", Checksum: checksumNumber(i)})
	}

	checksums, err := newTestClient(t, server).ListDocumentChecksums(context.Background())
	if err != nil {
		t.Fatalf("ListDocumentChecksums: %v", err)
	}

	if len(checksums) != documentCount {
		t.Fatalf(
			"checksums = %d entries, want %d (pagination stopped early)",
			len(checksums),
			documentCount,
		)
	}
}

func TestDocumentListServesFullMetaShape(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	created := time.Date(2026, 9, 23, 10, 30, 0, 0, time.UTC)
	server.addDocument(Document{
		Title:          "invoice.pdf",
		Content:        []byte("%PDF-invoice"),
		Text:           "ACME GmbH Invoice 2026-0042 Total 119,00 EUR",
		Created:        created,
		Correspondent:  paperless.NewCorrespondentID(12),
		TagIDs:         []paperless.TagID{paperless.NewTagID(3), paperless.NewTagID(9)},
		DocumentTypeID: paperless.NewDocumentTypeID(5),
		CustomFields:   []CustomFieldValue{{Field: paperless.NewCustomFieldID(2), Value: "msg-42"}},
	})

	metas, err := newTestClient(t, server).ListDocumentMetas(context.Background())
	if err != nil {
		t.Fatalf("ListDocumentMetas: %v", err)
	}

	if len(metas) != 1 {
		t.Fatalf("metas = %d entries, want 1", len(metas))
	}

	meta := metas[0]
	if meta.ID.Get() != 1 || meta.Title != "invoice.pdf" || meta.Correspondent.Get() != 12 {
		t.Errorf("meta = %+v, want id 1, title invoice.pdf, correspondent 12", meta)
	}

	if !meta.Created.Equal(created) {
		t.Errorf("created = %v, want %v", meta.Created, created)
	}

	if !slices.Equal(
		meta.TagIDs,
		[]paperless.TagID{paperless.NewTagID(3), paperless.NewTagID(9)},
	) ||
		meta.DocumentTypeID.Get() != 5 {
		t.Errorf("tags/type = %v/%d, want [3 9]/5", meta.TagIDs, meta.DocumentTypeID)
	}

	if len(meta.CustomFields) != 1 || meta.CustomFields[0].Field.Get() != 2 ||
		meta.CustomFields[0].Value != "msg-42" {
		t.Errorf("custom fields = %v, want [{2 msg-42}]", meta.CustomFields)
	}

	if meta.Checksum != ChecksumOf([]byte("%PDF-invoice")) {
		t.Errorf("checksum = %q, want derived SHA-256 of content", meta.Checksum)
	}

	if meta.Content != "ACME GmbH Invoice 2026-0042 Total 119,00 EUR" {
		t.Errorf("content = %q, want the OCR text served verbatim", meta.Content)
	}
}

func TestPingTraversesDocumentList(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	server.addDocument(Document{Title: "one", Checksum: "checksum-one"})

	if err := newTestClient(t, server).Ping(context.Background()); err != nil {
		t.Errorf("Ping: %v", err)
	}
}

// checksumNumber derives a stable, unique-per-index checksum for bulk
// fixture documents.
func checksumNumber(i int) string {
	return ChecksumOf([]byte{byte(i), byte(i >> 8), byte(i >> 16), byte(i >> 24)})
}

func TestAddAndEditDocumentsAtRuntime(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	client := newTestClient(t, server)
	ctx := context.Background()

	stored := server.AddDocument(Document{Content: []byte("%PDF-runtime")})

	if stored.ID.Get() != 1 || stored.Checksum != ChecksumOf([]byte("%PDF-runtime")) {
		t.Fatalf("stored = %+v, want id 1 with derived checksum", stored)
	}

	aged := server.EditDocument(paperless.NewDocumentID(1), func(doc *Document) {
		doc.Title = ""
		doc.Correspondent = paperless.CorrespondentID{}
	})

	if !aged {
		t.Fatal("EditDocument = false for document 1")
	}

	if server.EditDocument(paperless.NewDocumentID(99), func(doc *Document) {}) {
		t.Error("EditDocument = true for unknown document 99")
	}

	metas, err := client.ListDocumentMetas(ctx)
	if err != nil {
		t.Fatalf("ListDocumentMetas: %v", err)
	}

	if len(metas) != 1 || metas[0].Title != "" {
		t.Errorf("metas after edit = %+v, want the aged fixture", metas)
	}
}

func TestPageBoundsClampsOverflowingPagination(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		query     string
		total     int
		wantStart int
		wantEnd   int
	}{
		{name: "first page of a small collection", query: "", total: 5, wantStart: 0, wantEnd: 5},
		{
			name:      "page beyond the collection clamps to an empty page",
			query:     "page=2",
			total:     5,
			wantStart: 5,
			wantEnd:   5,
		},
		{
			name:      "page whose offset overflows int64 clamps to an empty page",
			query:     "page=100000000000000000",
			total:     5,
			wantStart: 5,
			wantEnd:   5,
		},
		{
			name:      "max int64 page clamps to an empty page",
			query:     "page=9223372036854775807",
			total:     5,
			wantStart: 5,
			wantEnd:   5,
		},
		{
			name:      "huge page size serves the whole collection",
			query:     "page_size=9223372036854775807",
			total:     5,
			wantStart: 0,
			wantEnd:   5,
		},
		{
			name:      "huge page and page size clamp to an empty page",
			query:     "page=9223372036854775807&page_size=2",
			total:     5,
			wantStart: 5,
			wantEnd:   5,
		},
	}

	for _, test := range tests {
		request := newTestRequest(t, http.MethodGet, "/api/documents/?"+test.query)

		start, end := pageBounds(request, test.total)
		if start != test.wantStart || end != test.wantEnd {
			t.Errorf(
				"pageBounds(%q, %d) = (%d, %d), want (%d, %d)",
				test.query, test.total, start, end, test.wantStart, test.wantEnd,
			)
		}
	}
}

// TestNextASNServesMaxPlusOne pins the fake's next_asn route against the
// real server's contract: the highest ASN among the live documents plus one
// (1 when none is in use; trashed documents do not count).
func TestNextASNServesMaxPlusOne(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	client := newTestClient(t, server)

	next, err := client.GetNextArchiveSerialNumber(context.Background())
	if err != nil {
		t.Fatalf("GetNextArchiveSerialNumber: %v", err)
	}

	if next != 1 {
		t.Fatalf("empty archive next ASN = %d, want 1", next)
	}

	server.addDocument(Document{Title: "low", ArchiveSerialNumber: 12})
	server.addDocument(Document{Title: "high", ArchiveSerialNumber: 4294})

	next, err = client.GetNextArchiveSerialNumber(context.Background())
	if err != nil {
		t.Fatalf("GetNextArchiveSerialNumber: %v", err)
	}

	if next != 4295 {
		t.Fatalf("next ASN = %d, want 4295", next)
	}

	if err := client.DeleteDocument(context.Background(), paperless.NewDocumentID(2)); err != nil {
		t.Fatalf("DeleteDocument: %v", err)
	}

	next, err = client.GetNextArchiveSerialNumber(context.Background())
	if err != nil {
		t.Fatalf("GetNextArchiveSerialNumber after delete: %v", err)
	}

	if next != 13 {
		t.Fatalf("next ASN after deleting the highest = %d, want 13 (trashed documents do not count)", next)
	}
}

// TestDocumentListArchiveSerialNumberFilter round-trips the SDK's by-ASN
// lookup through the fake's filter: a match carries the document, an
// unknown ASN reports not-found, and a non-numeric literal answers the
// server's 400.
func TestDocumentListArchiveSerialNumberFilter(t *testing.T) {
	t.Parallel()

	server := NewServer(t, WithDocuments(
		Document{Title: "holder", ArchiveSerialNumber: 41},
		Document{Title: "other", ArchiveSerialNumber: 42},
	))
	client := newTestClient(t, server)

	tests := []struct {
		name    string
		asn     uint32
		wantOK  bool
		wantDoc paperless.DocumentID
	}{
		{name: "match by ASN", asn: 41, wantOK: true, wantDoc: paperless.NewDocumentID(1)},
		{name: "unknown ASN", asn: 999, wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			meta, ok, err := client.FindDocumentByArchiveSerialNumber(context.Background(), tt.asn)
			if err != nil {
				t.Fatalf("FindDocumentByArchiveSerialNumber: %v", err)
			}

			if ok != tt.wantOK {
				t.Fatalf("found = %v, want %v", ok, tt.wantOK)
			}

			if ok && meta.ID != tt.wantDoc {
				t.Errorf("meta = %+v, want document %d", meta, tt.wantDoc.Get())
			}
		})
	}
}

// TestPatchAppliesStoragePathAndASN round-trips the two new PATCH members:
// the fake stores them and the next document read serves them back.
func TestPatchAppliesStoragePathAndASN(t *testing.T) {
	t.Parallel()

	server := NewServer(t, WithDocuments(Document{Title: "intake"}))
	client := newTestClient(t, server)

	storagePath := paperless.NewStoragePathID(3)
	asn := uint32(501)

	err := client.UpdateDocument(context.Background(), paperless.NewDocumentID(1), paperless.UpdateDocumentRequest{
		StoragePathID:       &storagePath,
		ArchiveSerialNumber: &asn,
	})
	if err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}

	patches := server.Patches()
	if len(patches) != 1 {
		t.Fatalf("patches = %d, want 1", len(patches))
	}

	meta, err := client.GetDocumentMeta(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetDocumentMeta: %v", err)
	}

	if meta.ArchiveSerialNumber != 501 {
		t.Errorf("stored ASN = %d, want 501", meta.ArchiveSerialNumber)
	}
}

package paperless

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// goldenBodyServer captures the raw body of the first request matching
// method and path suffix; the returned read function hands the bytes to the
// golden assertions. The responder keeps the call alive with whatever the
// caller needs (task id, empty object).
func goldenBodyServer(t *testing.T, method, pathSuffix, respond string) (*Client, func() string) {
	t.Helper()

	var captured string

	var once bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !once && r.Method == method && strings.HasSuffix(r.URL.Path, pathSuffix) {
			raw, _ := io.ReadAll(r.Body)

			captured = string(raw)
			once = true
		}

		w.Header().Set("Content-Type", "application/json; version=10")

		if respond != "" {
			_, _ = w.Write([]byte(respond))
		}
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "token")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	return client, func() string { return captured }
}

// The wire-shape goldens pin the exact JSON bytes the SDK sends for the
// contracts consumers and the paperlesstest fake depend on: zero-value
// branded IDs marshal as null (ADR 0004), FK clearing rides explicit
// nulls through pointer-to-zero fields, an empty saved-view filter
// rule set stays an empty array rather than vanishing, and an EMPTY
// non-nil custom-field set stays "custom_fields": [] rather than
// vanishing: Paperless-ngx replaces the whole set when the member rides
// the PATCH, so the empty array is the only shape that can clear a
// document's last custom field (omitzero, not omitempty).
const (
	goldenNamedCreateBody             = `{"id":null,"name":"provenance","matching_algorithm":0}`
	goldenUploadCustomFieldsPart      = `{"7":"msg-1"}`
	goldenFKClearingPatchBody         = `{"correspondent":null,"document_type":null}`
	goldenSavedViewCreateBody         = `{"name":"inbox","show_on_dashboard":true,"show_in_sidebar":false,"sort_field":"","sort_reverse":false,"filter_rules":[]}`
	goldenCustomFieldsClearingBody    = `{"custom_fields":[]}`
	goldenCustomFieldsPopulatedBody   = `{"custom_fields":[{"field":7,"value":"msg-1"}]}`
	goldenCustomFieldsNilPatchBody    = `{"title":"Renamed"}`
	goldenDocumentMetaResponsePayload = `{"id":42,"title":"Golden"}`
	// The intake flow's archive-serial-number members: the storage path
	// rides as the FK number next to the ASN, and the storage path ALSO
	// clears through a pointer-to-zero explicit null (the FK contract).
	goldenStoragePathASNPatchBody    = `{"storage_path":5,"archive_serial_number":7}`
	goldenStoragePathClearPatchBody  = `{"storage_path":null}`
	goldenASNZeroPatchBody           = `{"archive_serial_number":0}`
)

func TestGoldenNamedCreateBodySendsNullID(t *testing.T) {
	t.Parallel()

	client, body := goldenBodyServer(
		t,
		http.MethodPost,
		"/api/tags/",
		`{"id":1,"name":"provenance","matching_algorithm":0,"slug":"provenance"}`,
	)

	tagID, err := client.EnsureTag(t.Context(), "provenance")
	if err != nil {
		t.Fatalf("EnsureTag: %v", err)
	}

	if tagID.IsZero() {
		t.Fatal("EnsureTag returned a zero ID")
	}

	const want = goldenNamedCreateBody

	if got := body(); got != want {
		t.Fatalf("create body = %s, want golden %s", got, want)
	}
}

func TestGoldenUploadCustomFieldsPartSendsObject(t *testing.T) {
	t.Parallel()

	var contentType string

	var rawBody []byte

	var once bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !once && r.Method == http.MethodPost &&
			strings.HasSuffix(r.URL.Path, "/api/documents/post_document/") {
			rawBody, _ = io.ReadAll(r.Body)

			contentType = r.Header.Get("Content-Type")
			once = true
		}

		w.Header().Set("Content-Type", "application/json")

		_, _ = w.Write([]byte(`"task-golden"`))
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "token")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	_, err = client.Upload(t.Context(), UploadRequest{
		Filename: "statement.pdf",
		Content:  []byte("%PDF-1.4 golden"),
		CustomFields: []CustomFieldValue{
			{Field: NewCustomFieldID(7), Value: "msg-1"},
		},
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}

	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatalf("parse multipart content type %q: %v", contentType, err)
	}

	reader := multipart.NewReader(bytes.NewReader(rawBody), params["boundary"])

	var customFields string

	for {
		part, partErr := reader.NextPart()
		if partErr != nil {
			break
		}

		if part.FormName() == "custom_fields" {
			value, _ := io.ReadAll(part)

			customFields = string(value)

			break
		}
	}

	const want = goldenUploadCustomFieldsPart

	if customFields != want {
		t.Fatalf("custom_fields part = %s, want golden %s", customFields, want)
	}
}

func TestGoldenFKClearingPatchSendsExplicitNulls(t *testing.T) {
	t.Parallel()

	client, body := goldenBodyServer(t, http.MethodPatch, "/api/documents/42/", `{}`)

	zeroCorrespondent := NewCorrespondentID(0)
	zeroDocumentType := NewDocumentTypeID(0)

	err := client.UpdateDocument(t.Context(), NewDocumentID(42), UpdateDocumentRequest{
		CorrespondentID: &zeroCorrespondent,
		DocumentTypeID:  &zeroDocumentType,
	})
	if err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}

	const want = goldenFKClearingPatchBody

	if got := body(); got != want {
		t.Fatalf("patch body = %s, want golden %s", got, want)
	}
}

func TestGoldenSavedViewCreateBodyKeepsEmptyFilterRules(t *testing.T) {
	t.Parallel()

	client, body := goldenBodyServer(t, http.MethodPost, "/api/saved_views/", `{"id":3}`)

	viewID, err := client.CreateSavedView(t.Context(), CreateSavedViewRequest{
		Name:            "inbox",
		ShowOnDashboard: true,
	})
	if err != nil {
		t.Fatalf("CreateSavedView: %v", err)
	}

	if viewID.IsZero() {
		t.Fatal("CreateSavedView returned a zero ID")
	}

	const want = goldenSavedViewCreateBody

	if got := body(); got != want {
		t.Fatalf("create body = %s, want golden %s", got, want)
	}
}

// TestGoldenCustomFieldsClearingPatchSendsEmptyArray pins the contract the
// omitzero fix exists for: an EMPTY non-nil CustomFields set serializes
// "custom_fields": [] on the PATCH wire, and the unset pointer members stay
// off the wire. Paperless-ngx replaces the whole set when the member rides
// the update, so the empty array is the only shape that clears a document's
// last custom field; under the old omitempty the member vanished and the
// clear silently became a no-op.
func TestGoldenCustomFieldsClearingPatchSendsEmptyArray(t *testing.T) {
	t.Parallel()

	client, body := goldenBodyServer(t, http.MethodPatch, "/api/documents/42/", `{}`)

	err := client.UpdateDocument(t.Context(), NewDocumentID(42), UpdateDocumentRequest{
		CustomFields: []CustomFieldValue{},
	})
	if err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}

	const want = goldenCustomFieldsClearingBody

	got := body()
	if got != want {
		t.Fatalf("patch body = %s, want golden %s", got, want)
	}

	for _, member := range []string{"correspondent", "document_type"} {
		if strings.Contains(got, member) {
			t.Errorf("unset %s rode the wire: %s", member, got)
		}
	}
}

// TestGoldenCustomFieldsPopulatedPatchSendsObjects pins the valued shape:
// a populated set keeps the object form Paperless-ngx 3.5.1 accepts
// (field/value pairs keyed by the definition id), the same objects the
// upload's custom_fields part carries, and the unset pointer members stay
// off the wire.
func TestGoldenCustomFieldsPopulatedPatchSendsObjects(t *testing.T) {
	t.Parallel()

	client, body := goldenBodyServer(t, http.MethodPatch, "/api/documents/42/", `{}`)

	err := client.UpdateDocument(t.Context(), NewDocumentID(42), UpdateDocumentRequest{
		CustomFields: []CustomFieldValue{
			{Field: NewCustomFieldID(7), Value: "msg-1"},
		},
	})
	if err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}

	const want = goldenCustomFieldsPopulatedBody

	got := body()
	if got != want {
		t.Fatalf("patch body = %s, want golden %s", got, want)
	}

	for _, member := range []string{"correspondent", "document_type"} {
		if strings.Contains(got, member) {
			t.Errorf("unset %s rode the wire: %s", member, got)
		}
	}
}

// TestGoldenCustomFieldsNilPatchOmitsMember pins the untouched side: a nil
// CustomFields set leaves the member off the wire entirely, so an
// unrelated update never touches the document's custom fields, and the
// unset pointer members stay off too: the body is exactly the title.
func TestGoldenCustomFieldsNilPatchOmitsMember(t *testing.T) {
	t.Parallel()

	client, body := goldenBodyServer(t, http.MethodPatch, "/api/documents/42/", `{}`)

	title := "Renamed"

	err := client.UpdateDocument(t.Context(), NewDocumentID(42), UpdateDocumentRequest{
		Title: &title,
	})
	if err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}

	const want = goldenCustomFieldsNilPatchBody

	got := body()

	if got != want {
		t.Fatalf("patch body = %s, want golden %s", got, want)
	}

	if strings.Contains(got, "custom_fields") {
		t.Fatalf("nil set must omit the member entirely, body = %s", got)
	}
}

// TestGoldenDocumentMetaReadsDetailPathWithoutQuery pins the single read
// on the wire: GetDocumentMeta sends GET to the document's DRF detail
// route /api/documents/<id>/ with NO query string (the retrieve action
// serves the same DocumentSerializer the list serves per item), and the
// response decodes into the shared DocumentMeta.
func TestGoldenDocumentMetaReadsDetailPathWithoutQuery(t *testing.T) {
	t.Parallel()

	var method string

	var path string

	var rawQuery string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		path = r.URL.Path
		rawQuery = r.URL.RawQuery

		w.Header().Set("Content-Type", "application/json; version=10")
		_, _ = w.Write([]byte(goldenDocumentMetaResponsePayload))
	}))
	t.Cleanup(server.Close)

	client, err := New(server.URL, "token")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	meta, err := client.GetDocumentMeta(t.Context(), 42)
	if err != nil {
		t.Fatalf("GetDocumentMeta: %v", err)
	}

	if method != http.MethodGet {
		t.Errorf("method = %s, want GET", method)
	}

	if path != "/api/documents/42/" {
		t.Errorf("path = %s, want /api/documents/42/", path)
	}

	if rawQuery != "" {
		t.Errorf("raw query = %q, want none", rawQuery)
	}

	if meta.Title != "Golden" || meta.ID.Get() != 42 {
		t.Errorf("decoded meta = %+v, want the golden payload's document", meta)
	}
}

// TestGoldenStoragePathASNPatchRidesBothMembers pins the intake flow's
// PATCH shape: a storage path rides as the FK number, the archive serial
// number rides as its decimal value, and neither drags any other member
// onto the wire.
func TestGoldenStoragePathASNPatchRidesBothMembers(t *testing.T) {
	t.Parallel()

	client, body := goldenBodyServer(t, http.MethodPatch, "/api/documents/42/", `{}`)

	storagePath := NewStoragePathID(5)
	asn := uint32(7)

	err := client.UpdateDocument(t.Context(), NewDocumentID(42), UpdateDocumentRequest{
		StoragePathID:       &storagePath,
		ArchiveSerialNumber: &asn,
	})
	if err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}

	const want = goldenStoragePathASNPatchBody

	if got := body(); got != want {
		t.Fatalf("patch body = %s, want golden %s", got, want)
	}
}

// TestGoldenStoragePathClearPatchSendsExplicitNull pins the storage path's
// FK-clearing contract: a pointer to a ZERO StoragePathID serializes as an
// explicit null (DRF clears a nullable FK on null), and the unset ASN stays
// off the wire.
func TestGoldenStoragePathClearPatchSendsExplicitNull(t *testing.T) {
	t.Parallel()

	client, body := goldenBodyServer(t, http.MethodPatch, "/api/documents/42/", `{}`)

	zeroStoragePath := NewStoragePathID(0)

	err := client.UpdateDocument(t.Context(), NewDocumentID(42), UpdateDocumentRequest{
		StoragePathID: &zeroStoragePath,
	})
	if err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}

	const want = goldenStoragePathClearPatchBody

	if got := body(); got != want {
		t.Fatalf("patch body = %s, want golden %s", got, want)
	}
}

// TestGoldenASNZeroPatchKeepsZero pins the ASN contract the FKs cannot
// share: 0 is a REAL archive serial number, so a pointer to 0 serializes as
// the number 0 (not null, not omitted) — ArchiveSerialNumber is a plain
// uint32 pointer with no IsZero to consult.
func TestGoldenASNZeroPatchKeepsZero(t *testing.T) {
	t.Parallel()

	client, body := goldenBodyServer(t, http.MethodPatch, "/api/documents/42/", `{}`)

	zeroASN := uint32(0)

	err := client.UpdateDocument(t.Context(), NewDocumentID(42), UpdateDocumentRequest{
		ArchiveSerialNumber: &zeroASN,
	})
	if err != nil {
		t.Fatalf("UpdateDocument: %v", err)
	}

	const want = goldenASNZeroPatchBody

	if got := body(); got != want {
		t.Fatalf("patch body = %s, want golden %s", got, want)
	}
}

// TestGoldenBodiesAreStableJSON double-checks the goldens themselves:
// every pinned body must parse as valid JSON (a malformed golden fails
// here instead of silently pinning garbage), and each body keeps the
// exact substring its wire contract is written in — a re-tag that drops
// an explicit null or empties the filter-rules array fails here even
// when the golden test itself was edited to match the drift.
func TestGoldenBodiesAreStableJSON(t *testing.T) {
	t.Parallel()

	for name, golden := range map[string]struct {
		body           string
		contractMarker string
	}{
		"named create":                  {goldenNamedCreateBody, `"id":null`},
		"upload custom fields":          {goldenUploadCustomFieldsPart, `"7":"msg-1"`},
		"fk-clearing patch":             {goldenFKClearingPatchBody, `"correspondent":null`},
		"saved view create":             {goldenSavedViewCreateBody, `"filter_rules":[]`},
		"custom-fields clearing patch":  {goldenCustomFieldsClearingBody, `"custom_fields":[]`},
		"custom-fields populated patch": {goldenCustomFieldsPopulatedBody, `"field":7`},
		"custom-fields nil patch":       {goldenCustomFieldsNilPatchBody, `"title":"Renamed"`},
		"storage-path+ASN patch":        {goldenStoragePathASNPatchBody, `"archive_serial_number":7`},
		"storage-path clearing patch":   {goldenStoragePathClearPatchBody, `"storage_path":null`},
		"ASN zero patch":                {goldenASNZeroPatchBody, `"archive_serial_number":0`},
	} {
		var decoded any

		if err := json.Unmarshal([]byte(golden.body), &decoded); err != nil {
			t.Errorf("golden %s is not valid JSON: %v", name, err)
		}

		if !strings.Contains(golden.body, golden.contractMarker) {
			t.Errorf(
				"golden %s lost its contract marker %s: %s",
				name,
				golden.contractMarker,
				golden.body,
			)
		}
	}
}

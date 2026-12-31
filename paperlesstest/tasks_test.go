package paperlesstest

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	paperless "github.com/larsartmann/go-paperless"
)

func TestUploadReturnsTaskIDAndCapturesUpload(t *testing.T) {
	t.Parallel()

	server := NewServer(t)

	taskID, err := newTestClient(t, server).Upload(context.Background(), paperless.UploadRequest{
		Filename: "invoice.pdf",
		Content:  []byte("%PDF-invoice"),
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}

	if taskID.Get() == "" {
		t.Fatal("Upload returned an empty task ID")
	}

	uploads := server.Uploads()
	if len(uploads) != 1 {
		t.Fatalf("captured uploads = %d, want 1", len(uploads))
	}

	upload := uploads[0]
	if upload.Filename != "invoice.pdf" || string(upload.Content) != "%PDF-invoice" {
		t.Errorf(
			"captured upload = %q %q, want invoice.pdf %%PDF-invoice",
			upload.Filename,
			upload.Content,
		)
	}
}

func TestUploadTaskHappyPathRoundTrip(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	client := newTestClient(t, server)

	taskID, err := client.Upload(context.Background(), paperless.UploadRequest{
		Filename: "receipt.pdf",
		Content:  []byte("%PDF-receipt"),
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}

	outcome, err := client.WaitForTask(context.Background(), taskID, time.Millisecond)
	if err != nil {
		t.Fatalf("WaitForTask: %v", err)
	}

	if outcome.Status != paperless.TaskStatusSuccess {
		t.Errorf("status = %q, want success", outcome.Status)
	}

	if outcome.DocumentID.Get() <= 0 {
		t.Errorf("document ID = %d, want the stored document's ID", outcome.DocumentID)
	}

	checksums, listErr := client.ListDocumentChecksums(context.Background())
	if listErr != nil {
		t.Fatalf("ListDocumentChecksums: %v", listErr)
	}

	want := ChecksumOf([]byte("%PDF-receipt"))
	if _, ok := checksums[want]; !ok {
		t.Errorf("consumed document (checksum %q) missing from the document list", want)
	}
}

func TestUploadNaturalDuplicateRefusal(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	server.addDocument(Document{Title: "existing", Content: []byte("%PDF-same")})
	client := newTestClient(t, server)

	taskID, err := client.Upload(context.Background(), paperless.UploadRequest{
		Filename: "again.pdf",
		Content:  []byte("%PDF-same"),
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}

	outcome, err := client.WaitForTask(context.Background(), taskID, time.Millisecond)
	if err != nil {
		t.Fatalf("WaitForTask: %v (duplicate refusals are honest outcomes, not errors)", err)
	}

	duplicateID, inTrash, refused := outcome.Duplicate()
	if !refused {
		t.Fatalf("outcome %+v, want a duplicate refusal", outcome)
	}

	if duplicateID.Get() != 1 || inTrash {
		t.Errorf("duplicate = (id %d, inTrash %v), want (1, false)", duplicateID, inTrash)
	}
}

func TestTaskPollUnknownTaskAnswersNotFound(t *testing.T) {
	t.Parallel()

	server := NewServer(t)

	outcome, found, err := newTestClient(
		t,
		server,
	).GetTask(context.Background(), paperless.NewTaskID("task-missing"))
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}

	if found {
		t.Errorf("GetTask found = true, want false for an unknown task (outcome %+v)", outcome)
	}
}

func TestUploadAppliesFormMetadata(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	client := newTestClient(t, server)

	created := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

	taskID, err := client.Upload(context.Background(), paperless.UploadRequest{
		Filename:        "letter.pdf",
		Content:         []byte("%PDF-letter"),
		Title:           "The Letter",
		Created:         created,
		CorrespondentID: paperless.NewCorrespondentID(7),
		TagIDs:          []paperless.TagID{paperless.NewTagID(2), paperless.NewTagID(4)},
		DocumentTypeID:  paperless.NewDocumentTypeID(3),
		CustomFields: []paperless.CustomFieldValue{
			{Field: paperless.NewCustomFieldID(8), Value: "msg-99"},
		},
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}

	if _, err := client.WaitForTask(context.Background(), taskID, time.Millisecond); err != nil {
		t.Fatalf("WaitForTask: %v", err)
	}

	upload := server.Uploads()[0]
	if upload.Title != "The Letter" || upload.Created != "2026-09-01" ||
		upload.Correspondent != "7" {
		t.Errorf(
			"captured fields = title %q created %q correspondent %q",
			upload.Title,
			upload.Created,
			upload.Correspondent,
		)
	}

	if !slices.Equal(upload.Tags, []string{"2", "4"}) || upload.DocumentType != "3" {
		t.Errorf("captured tags/type = %v/%q, want [2 4]/3", upload.Tags, upload.DocumentType)
	}

	if upload.CustomFields != `{"8":"msg-99"}` {
		t.Errorf("captured custom_fields = %q", upload.CustomFields)
	}

	metas, err := client.ListDocumentMetas(context.Background())
	if err != nil {
		t.Fatalf("ListDocumentMetas: %v", err)
	}

	if len(metas) != 1 {
		t.Fatalf("metas = %d entries, want the consumed document", len(metas))
	}

	meta := metas[0]
	if meta.Title != "The Letter" || meta.Correspondent.Get() != 7 ||
		meta.DocumentTypeID.Get() != 3 {
		t.Errorf("stored meta = %+v, want title The Letter, correspondent 7, type 3", meta)
	}

	// The SDK sends created as a date-only form field, so the fake stores
	// midnight UTC of that date.
	wantCreated := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

	if !meta.Created.Equal(wantCreated) {
		t.Errorf("stored created = %v, want %v", meta.Created, wantCreated)
	}

	if !slices.Equal(meta.TagIDs, []paperless.TagID{paperless.NewTagID(2), paperless.NewTagID(4)}) {
		t.Errorf("stored tags = %v, want [2 4]", meta.TagIDs)
	}

	if len(meta.CustomFields) != 1 || meta.CustomFields[0].Field.Get() != 8 ||
		meta.CustomFields[0].Value != "msg-99" {
		t.Errorf("stored custom fields = %v, want [{8 msg-99}]", meta.CustomFields)
	}
}

func TestUploadWithoutTitleUsesFilename(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	client := newTestClient(t, server)

	taskID, err := client.Upload(context.Background(), paperless.UploadRequest{
		Filename: "scan.pdf",
		Content:  []byte("%PDF-scan"),
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}

	if _, err := client.WaitForTask(context.Background(), taskID, time.Millisecond); err != nil {
		t.Fatalf("WaitForTask: %v", err)
	}

	metas, err := client.ListDocumentMetas(context.Background())
	if err != nil {
		t.Fatalf("ListDocumentMetas: %v", err)
	}

	if len(metas) != 1 || metas[0].Title != "scan" {
		t.Errorf("stored title = %v, want \"scan\" (filename minus extension)", metas)
	}
}

func TestUploadRejectsLegacyCustomFieldArray(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	defer server.Close()

	response := postRawUpload(t, server, `[{"field":7,"value":"x"}]`)
	defer response.Body.Close()

	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for the legacy custom_fields array", response.StatusCode)
	}

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}

	if !strings.Contains(
		string(raw),
		"Custom fields must be a list of integers or an object mapping ids to values.",
	) {
		t.Errorf("body = %s, want the shape validation message", raw)
	}
}

func TestUploadRejectsNonIntegerCustomFieldID(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	defer server.Close()

	response := postRawUpload(t, server, `{"abc":"x"}`)
	defer response.Body.Close()

	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for a non-integer custom field id", response.StatusCode)
	}

	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}

	if !strings.Contains(string(raw), "Custom field id must be an integer: abc") {
		t.Errorf("body = %s, want the non-integer id validation message", raw)
	}
}

func TestUploadCustomFieldIDListAssignsEmptyValues(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	defer server.Close()

	response := postRawUpload(t, server, "[7,8]")
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 for the id-list custom_fields form", response.StatusCode)
	}

	documents := server.Documents()
	if len(documents) != 1 {
		t.Fatalf("documents = %d, want the consumed upload", len(documents))
	}

	want := []CustomFieldValue{
		{Field: paperless.NewCustomFieldID(7)},
		{Field: paperless.NewCustomFieldID(8)},
	}
	if !slices.Equal(documents[0].CustomFields, want) {
		t.Errorf(
			"stored custom fields = %v, want both ids with empty values",
			documents[0].CustomFields,
		)
	}
}

func TestUploadCustomFieldValuesLandInIDOrder(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	defer server.Close()

	client := newTestClient(t, server)

	taskID, err := client.Upload(context.Background(), paperless.UploadRequest{
		Filename: "fields.pdf",
		Content:  []byte("%PDF-fields"),
		CustomFields: []paperless.CustomFieldValue{
			{Field: paperless.NewCustomFieldID(9), Value: "beta"},
			{Field: paperless.NewCustomFieldID(3), Value: "alpha"},
		},
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}

	if _, err := client.WaitForTask(context.Background(), taskID, time.Millisecond); err != nil {
		t.Fatalf("WaitForTask: %v", err)
	}

	metas, err := client.ListDocumentMetas(context.Background())
	if err != nil {
		t.Fatalf("ListDocumentMetas: %v", err)
	}

	if len(metas) != 1 {
		t.Fatalf("metas = %d entries, want the consumed document", len(metas))
	}

	want := []paperless.CustomFieldValue{
		{Field: paperless.NewCustomFieldID(3), Value: "alpha"},
		{Field: paperless.NewCustomFieldID(9), Value: "beta"},
	}
	if !slices.Equal(metas[0].CustomFields, want) {
		t.Errorf(
			"stored custom fields = %v, want the values in id order %v",
			metas[0].CustomFields,
			want,
		)
	}
}

// postRawUpload posts one hand-built multipart upload straight to the fake
// (bypassing the SDK client) with the given raw custom_fields form field.
func postRawUpload(tb testing.TB, server *Server, customFields string) *http.Response {
	tb.Helper()

	var body bytes.Buffer

	writer := multipart.NewWriter(&body)

	file, err := writer.CreateFormFile("document", "raw.pdf")
	if err != nil {
		tb.Fatalf("CreateFormFile: %v", err)
	}

	if _, err := file.Write([]byte("%PDF-raw")); err != nil {
		tb.Fatalf("write document part: %v", err)
	}

	if err := writer.WriteField("custom_fields", customFields); err != nil {
		tb.Fatalf("write custom_fields part: %v", err)
	}

	if err := writer.Close(); err != nil {
		tb.Fatalf("close multipart writer: %v", err)
	}

	request, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		server.URL()+"/api/documents/post_document/",
		&body,
	)
	if err != nil {
		tb.Fatalf("build raw upload request: %v", err)
	}

	request.Header.Set("Content-Type", writer.FormDataContentType())

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		tb.Fatalf("POST raw upload: %v", err)
	}

	return response
}

// TestUploadAppliesStoragePathAndASN pins the intake flow's two newer
// upload fields end to end: the SDK's StoragePathID and ArchiveSerialNumber
// form fields are captured verbatim, and the consumed document carries both
// (the ASN readable back off the document serializer).
func TestUploadAppliesStoragePathAndASN(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	client := newTestClient(t, server)

	asn := uint32(77)

	taskID, err := client.Upload(context.Background(), paperless.UploadRequest{
		Filename:            "receipt.pdf",
		Content:             []byte("%PDF-receipt"),
		StoragePathID:       paperless.NewStoragePathID(5),
		ArchiveSerialNumber: &asn,
	})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}

	if _, err := client.WaitForTask(context.Background(), taskID, time.Millisecond); err != nil {
		t.Fatalf("WaitForTask: %v", err)
	}

	upload := server.Uploads()[0]
	if upload.StoragePath != "5" || upload.ArchiveSerialNumber != "77" {
		t.Errorf(
			"captured fields = storage_path %q archive_serial_number %q, want 5/77",
			upload.StoragePath,
			upload.ArchiveSerialNumber,
		)
	}

	meta, err := client.GetDocumentMeta(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetDocumentMeta: %v", err)
	}

	if meta.ArchiveSerialNumber != 77 {
		t.Errorf("stored ASN = %d, want 77", meta.ArchiveSerialNumber)
	}
}

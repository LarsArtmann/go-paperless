package paperlesstest

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/larsartmann/go-paperless"
)

// Upload is the parsed capture of one post_document multipart upload:
// every form field the SDK can send plus the file content.
type Upload struct {
	// Filename is the uploaded file's name (multipart filename).
	Filename string
	// Content is the uploaded file's bytes.
	Content []byte
	// Title is the raw "title" form field ("" when not sent).
	Title string
	// Created is the raw "created" form field (date-only, "" when not sent).
	Created string
	// Correspondent is the raw "correspondent" form field ("" when not sent).
	Correspondent string
	// DocumentType is the raw "document_type" form field ("" when not sent).
	DocumentType string
	// StoragePath is the raw "storage_path" form field ("" when not sent).
	StoragePath string
	// ArchiveSerialNumber is the raw "archive_serial_number" form field
	// ("" when not sent).
	ArchiveSerialNumber string
	// Tags are the raw "tags" form field values, one entry per repeated field.
	Tags []string
	// CustomFields is the raw "custom_fields" form field: a JSON list of
	// integer field ids or an object mapping field ids to values ("" when
	// not sent).
	CustomFields string
}

// Uploads returns a copy of every captured upload, oldest first.
func (s *Server) Uploads() []Upload {
	s.mu.Lock()
	defer s.mu.Unlock()

	return snapshotCopies(s.uploads, func(upload Upload) Upload {
		copied := upload
		copied.Content = slices.Clone(upload.Content)
		copied.Tags = slices.Clone(upload.Tags)

		return copied
	})
}

// TaskPlanKind selects the terminal outcome of a scripted consumption task.
type TaskPlanKind int

const (
	// TaskPlanSuccess resolves the task as consumed.
	TaskPlanSuccess TaskPlanKind = iota
	// TaskPlanFailure resolves the task as failed (a real failure, not a
	// duplicate refusal).
	TaskPlanFailure
	// TaskPlanDuplicate resolves the task as a duplicate refusal (the
	// server's postrun handler demotes these to failure status with a
	// duplicate_of result).
	TaskPlanDuplicate
)

// TaskPlan scripts the outcome of one upload's consumption task. The fake
// pops plans first-in-first-out as uploads arrive; once the script runs
// dry, uploads take the natural path (duplicate checksum refused, anything
// else consumed).
type TaskPlan struct {
	Kind TaskPlanKind
	// DocumentID is the document the task points at. For success: the
	// fixture document reported as consumed; zero means the upload is
	// consumed naturally (the fake stores it and reports the new ID).
	// For duplicate: the pre-existing document the upload duplicates.
	DocumentID paperless.DocumentID
	// Message is the failure reason served for TaskPlanFailure.
	Message string
	// InTrash refines TaskPlanDuplicate: the duplicate sits in the trash.
	InTrash bool
	// PendingPolls is how many task polls answer "pending" before the
	// terminal outcome is served.
	PendingPolls int
}

// WithTaskSuccess scripts the next upload's task to resolve as consumed,
// pointing at the fixture document documentID.
func WithTaskSuccess(documentID paperless.DocumentID) Option {
	return func(s *Server) {
		s.scriptTask(TaskPlan{Kind: TaskPlanSuccess, DocumentID: documentID})
	}
}

// WithTaskFailure scripts the next upload's task to fail with the given
// reason.
func WithTaskFailure(message string) Option {
	return func(s *Server) {
		s.scriptTask(TaskPlan{Kind: TaskPlanFailure, Message: message})
	}
}

// WithTaskDuplicate scripts the next upload's task as a duplicate refusal
// pointing at the pre-existing document documentID (inTrash marks a
// duplicate sitting in the trash).
func WithTaskDuplicate(documentID paperless.DocumentID, inTrash bool) Option {
	return func(s *Server) {
		s.scriptTask(
			TaskPlan{Kind: TaskPlanDuplicate, DocumentID: documentID, InTrash: inTrash},
		)
	}
}

// WithTaskPendingThenSuccess scripts the next upload's task to answer
// pendingPolls polls with "pending" before being consumed naturally (the
// upload is stored and the new document reported).
func WithTaskPendingThenSuccess(pendingPolls int) Option {
	return func(s *Server) {
		s.scriptTask(TaskPlan{Kind: TaskPlanSuccess, PendingPolls: pendingPolls})
	}
}

// ScriptTask queues one task outcome for the next upload, the runtime
// equivalent of the WithTask* options (usable mid-test, after construction).
func (s *Server) ScriptTask(plan TaskPlan) {
	s.scriptTask(plan)
}

// SeedTask plants a task with a GIVEN ID, reproducing server state a
// previous run left behind (e.g. a ledger row referencing a consumption
// task this test never uploads). The plan is served to every matching
// poll; PendingPolls applies as with scripted uploads.
func (s *Server) SeedTask(taskID paperless.TaskID, plan TaskPlan) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.tasks = append(s.tasks, &taskRecord{ID: taskID, plan: plan})
}

func (s *Server) scriptTask(plan TaskPlan) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.script = append(s.script, plan)
}

// taskRecord is one consumption task the fake has issued.
type taskRecord struct {
	ID paperless.TaskID
	// plan is the resolved outcome this task terminates with.
	plan TaskPlan
	// polls counts the task polls served (drives PendingPolls).
	polls int
}

// taskWire mirrors the Paperless-ngx v10 task object (TaskSerializerV10)
// subset the SDK decodes.
type taskWire struct {
	TaskID             paperless.TaskID       `json:"task_id"`
	Status             string                 `json:"status"`
	ResultData         taskResultWire         `json:"result_data"`
	RelatedDocumentIDs []paperless.DocumentID `json:"related_document_ids"`
}

// taskResultWire mirrors the free-form result_data dict: {"document_id": N}
// after successful consumption, {"duplicate_of": N, "duplicate_in_trash":
// B} for refused duplicates, {"error_message": "..."} for real failures.
type taskResultWire struct {
	DocumentID       *paperless.DocumentID `json:"document_id,omitempty"`
	DuplicateOf      *paperless.DocumentID `json:"duplicate_of,omitempty"`
	DuplicateInTrash bool                  `json:"duplicate_in_trash"`
	ErrorMessage     *string               `json:"error_message,omitempty"`
}

// routeUpload serves the post_document upload endpoint. It reports whether
// the request matched the route.
func (s *Server) routeUpload(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/documents/post_document/" {
		return false
	}

	if r.Method != http.MethodPost {
		s.methodNotAllowed(w, r, http.MethodPost)

		return true
	}

	s.handleUpload(w, r)

	return true
}

// handleUpload parses the multipart upload, captures it, resolves the
// task plan (scripted first, natural otherwise), and answers with the new
// task's UUID as a bare JSON string.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadFormMemory)

	// G120: bounded by MaxBytesReader + the 32 MiB cap; the fake serves
	// in-memory tests only. Standalone gosec honors #nosec, not nolint.
	err := r.ParseMultipartForm(maxUploadFormMemory) // #nosec G120
	if err != nil {
		s.t.Errorf("paperlesstest: parse upload multipart: %v", err)
		s.writeJSON(
			w,
			http.StatusBadRequest,
			map[string]string{detailKey: "invalid multipart form"},
		)

		return
	}

	file, header, err := r.FormFile("document")
	if err != nil {
		s.t.Errorf("paperlesstest: upload without document file: %v", err)
		s.writeJSON(w, http.StatusBadRequest, map[string]string{detailKey: "missing document file"})

		return
	}

	defer func() { _ = file.Close() }() //nolint:erraudit // cleanup only: the content is already buffered in memory

	content, readErr := io.ReadAll(file)
	if readErr != nil {
		s.t.Errorf("paperlesstest: read uploaded document: %v", readErr)
		s.writeJSON(
			w,
			http.StatusBadRequest,
			map[string]string{detailKey: "unreadable document file"},
		)

		return
	}

	customFields := r.FormValue("custom_fields")
	if message := invalidCustomFieldsMessage(customFields); message != "" {
		s.writeJSON(w, http.StatusBadRequest, map[string][]string{"custom_fields": {message}})

		return
	}

	upload := Upload{
		Filename:            header.Filename,
		Content:             content,
		Title:               r.FormValue("title"),
		Created:             r.FormValue("created"),
		Correspondent:       r.FormValue("correspondent"),
		DocumentType:        r.FormValue("document_type"),
		StoragePath:         r.FormValue("storage_path"),
		ArchiveSerialNumber: r.FormValue("archive_serial_number"),
		Tags:                r.MultipartForm.Value["tags"],
		CustomFields:        customFields,
	}

	s.mu.Lock()

	s.uploads = append(s.uploads, upload)
	task := s.createTaskLocked(upload)

	s.mu.Unlock()

	s.writeJSON(w, http.StatusOK, task.ID)
}

// maxUploadFormMemory bounds the multipart parsing buffer; test uploads are
// small, so 32 MiB (the net/http default suggestion) is generous.
const maxUploadFormMemory = 32 << 20

// createTaskLocked issues the next task record for an upload: the queued
// script plan when one is pending, the natural outcome otherwise. The
// caller must hold s.mu.
func (s *Server) createTaskLocked(upload Upload) *taskRecord {
	s.nextTaskNumber++

	record := &taskRecord{
		ID: paperless.NewTaskID(fmt.Sprintf("task-%d", s.nextTaskNumber)),
	}

	if scripted := s.popScriptLocked(); scripted != nil {
		record.plan = *scripted

		// A scripted success without a document pointer consumes the
		// upload naturally (storing it) while keeping the script's shape
		// (e.g. pending polls).
		if record.plan.Kind == TaskPlanSuccess && record.plan.DocumentID.IsZero() {
			record.plan.DocumentID = s.resolveConsumptionLocked(upload)
		}
	} else {
		record.plan = s.naturalPlanLocked(upload)
	}

	s.tasks = append(s.tasks, record)

	return record
}

// naturalPlanLocked resolves one upload through the natural consumption
// path: a duplicate checksum is refused (the plan points at the pre-existing
// document), anything else is consumed — the upload becomes a stored
// document carrying its form metadata. The caller must hold s.mu.
func (s *Server) naturalPlanLocked(upload Upload) TaskPlan {
	if duplicate := s.existingDuplicateLocked(upload); duplicate != nil {
		return TaskPlan{Kind: TaskPlanDuplicate, DocumentID: duplicate.ID}
	}

	return TaskPlan{Kind: TaskPlanSuccess, DocumentID: s.storeConsumedLocked(upload).ID}
}

// resolveConsumptionLocked resolves one upload's content to a document ID:
// a duplicate checksum maps to the pre-existing document, anything else is
// stored (carrying its form metadata) and maps to the new document. The
// caller must hold s.mu.
func (s *Server) resolveConsumptionLocked(upload Upload) paperless.DocumentID {
	if duplicate := s.existingDuplicateLocked(upload); duplicate != nil {
		return duplicate.ID
	}

	return s.storeConsumedLocked(upload).ID
}

// existingDuplicateLocked finds the stored document sharing the upload's
// content checksum, or nil. The caller must hold s.mu.
func (s *Server) existingDuplicateLocked(upload Upload) *Document {
	checksum := ChecksumOf(upload.Content)

	for _, doc := range s.documents {
		if doc.Checksum == checksum {
			return doc
		}
	}

	return nil
}

// storeConsumedLocked stores the upload as a consumed document carrying its
// form metadata. The caller must hold s.mu.
func (s *Server) storeConsumedLocked(upload Upload) *Document {
	return s.appendDocumentLocked(Document{
		Title:    consumptionTitle(upload),
		Content:  upload.Content,
		Checksum: ChecksumOf(upload.Content),
		//nolint:branching-flow // upload form-field wire string parsed at the boundary
		Created: parseCreated(upload.Created),
		//nolint:branching-flow // upload form-field wire string parsed at the boundary
		Correspondent: paperless.NewCorrespondentID(atoiOrZero(upload.Correspondent)),
		TagIDs:        atoiSlice(upload.Tags),
		//nolint:branching-flow // upload form-field wire string parsed at the boundary
		DocumentTypeID: paperless.NewDocumentTypeID(atoiOrZero(upload.DocumentType)),
		//nolint:branching-flow // upload form-field wire string parsed at the boundary
		StoragePathID: paperless.NewStoragePathID(atoiOrZero(upload.StoragePath)),
		//nolint:branching-flow // upload form-field wire string parsed at the boundary
		ArchiveSerialNumber: atou32OrZero(upload.ArchiveSerialNumber),
		//nolint:branching-flow // upload form-field wire string parsed at the boundary
		CustomFields: parseCustomFieldsJSON(upload.CustomFields),
	})
}

// popScriptLocked removes and returns the next scripted plan, or nil when
// the script has run dry. The caller must hold s.mu.
func (s *Server) popScriptLocked() *TaskPlan {
	if len(s.script) == 0 {
		return nil
	}

	plan := s.script[0]
	s.script = s.script[1:]

	return &plan
}

// routeTasks serves the consumption-task queue. It reports whether the
// request matched the route.
func (s *Server) routeTasks(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/tasks/" {
		return false
	}

	if s.rejectWrongMethod(w, r, http.MethodGet) {
		return true
	}

	taskID := paperless.NewTaskID(r.URL.Query().Get("task_id"))

	s.mu.Lock()
	defer s.mu.Unlock()

	results := []taskWire{}
	if payload := s.taskPayloadLocked(taskID); payload != nil {
		results = append(results, *payload)
	}

	s.writeJSON(w, http.StatusOK, envelope{Count: len(results), Results: results})

	return true
}

// taskPayloadLocked serves one task's current state for the task_id filter.
// Unknown tasks answer empty (the client keeps polling). The caller must
// hold s.mu.
func (s *Server) taskPayloadLocked(taskID paperless.TaskID) *taskWire {
	for _, task := range s.tasks {
		if !task.ID.Equal(taskID) {
			continue
		}

		task.polls++

		if task.plan.PendingPolls >= task.polls {
			return &taskWire{TaskID: task.ID, Status: "pending"}
		}

		return s.terminalTaskWireLocked(task)
	}

	return nil
}

// terminalTaskWireLocked serializes one task's terminal outcome. The caller
// must hold s.mu.
func (s *Server) terminalTaskWireLocked(task *taskRecord) *taskWire {
	documentID := task.plan.DocumentID

	switch task.plan.Kind {
	case TaskPlanSuccess:
		return &taskWire{
			TaskID:             task.ID,
			Status:             "success",
			ResultData:         taskResultWire{DocumentID: &documentID},
			RelatedDocumentIDs: []paperless.DocumentID{documentID},
		}
	case TaskPlanDuplicate:
		return &taskWire{
			TaskID: task.ID,
			Status: "failure",
			ResultData: taskResultWire{
				DuplicateOf:      &documentID,
				DuplicateInTrash: task.plan.InTrash,
			},
		}
	case TaskPlanFailure:
		message := task.plan.Message

		return &taskWire{
			TaskID:     task.ID,
			Status:     "failure",
			ResultData: taskResultWire{ErrorMessage: &message},
		}
	}

	return nil
}

// consumptionTitle derives the stored title: the upload's title field when
// present, else the filename minus its extension (the real server's
// behavior).
func consumptionTitle(upload Upload) string {
	if upload.Title != "" {
		return upload.Title
	}

	base := upload.Filename
	if slash := strings.LastIndexByte(base, '/'); slash >= 0 {
		base = base[slash+1:]
	}

	if dot := strings.LastIndexByte(base, '.'); dot > 0 {
		base = base[:dot]
	}

	return base
}

// atoiOrZero parses a decimal form field; garbage stores as 0 (the real
// server would reject the upload outright, which the malformed-payload
// faults cover more honestly).
func atoiOrZero(raw string) int {
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}

	return parsed
}

// atou32OrZero parses a decimal form field into an archive serial number;
// garbage stores as 0 (the real server would reject the upload).
func atou32OrZero(raw string) uint32 {
	parsed, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return 0
	}

	return uint32(parsed)
}

// atoiSlice parses repeated decimal form fields into tag IDs.
func atoiSlice(raw []string) []paperless.TagID {
	if len(raw) == 0 {
		return nil
	}

	tagIDs := make([]paperless.TagID, 0, len(raw))
	for _, value := range raw {
		tagIDs = append(tagIDs, paperless.NewTagID(atoiOrZero(value)))
	}

	return tagIDs
}

// customFieldsShapeMessage is the server's validation error for a
// custom_fields field that is neither a JSON list nor a JSON object.
const customFieldsShapeMessage = "Custom fields must be a list of integers " +
	"or an object mapping ids to values."

// invalidCustomFieldsMessage validates the custom_fields upload form field
// against the real server's contract: absent, a JSON list of integer field
// ids, or an object whose keys are integer field ids. It returns the
// server's validation error message, "" when the field is well-formed.
func invalidCustomFieldsMessage(raw string) string {
	if raw == "" {
		return ""
	}

	var fieldIDs []int
	if err := json.Unmarshal([]byte(raw), &fieldIDs); err == nil && fieldIDs != nil {
		return ""
	}

	var fieldValues map[string]any
	if err := json.Unmarshal([]byte(raw), &fieldValues); err != nil || fieldValues == nil {
		return customFieldsShapeMessage
	}

	for _, key := range slices.Sorted(maps.Keys(fieldValues)) {
		if _, err := strconv.Atoi(key); err != nil {
			return "Custom field id must be an integer: " + key
		}
	}

	return ""
}

// parseCustomFieldsJSON parses the custom_fields form field into stored
// values: an object maps integer field ids to their values (a string value
// is kept as-is, any other JSON value as its exact raw JSON text), a list of integers
// assigns each id an empty value. An absent field parses as none, and so
// does a shape invalidCustomFieldsMessage rejects (it never reaches
// consumption).
func parseCustomFieldsJSON(raw string) []CustomFieldValue {
	if raw == "" {
		return nil
	}

	var fieldIDs []int
	if err := json.Unmarshal([]byte(raw), &fieldIDs); err == nil && fieldIDs != nil {
		values := make([]CustomFieldValue, 0, len(fieldIDs))
		for _, fieldID := range fieldIDs {
			values = append(values, CustomFieldValue{Field: paperless.NewCustomFieldID(fieldID)})
		}

		return values
	}

	var fieldValues map[string]jsontext.Value
	if err := json.Unmarshal([]byte(raw), &fieldValues); err != nil || fieldValues == nil {
		return nil
	}

	values := make([]CustomFieldValue, 0, len(fieldValues))
	for _, key := range slices.Sorted(maps.Keys(fieldValues)) {
		fieldID, err := strconv.Atoi(key)
		if err != nil {
			return nil
		}

		values = append(values, CustomFieldValue{
			Field: paperless.NewCustomFieldID(fieldID),
			Value: customFieldValueText(fieldValues[key]),
		})
	}

	return values
}

// customFieldValueText renders one object-form custom-field value: a JSON
// string keeps its decoded text, any other JSON value contributes its exact
// raw JSON text (integer values stay literal, never float64 exponent text).
func customFieldValueText(value jsontext.Value) string {
	if len(value) > 0 && value[0] == '"' {
		var text string
		if err := json.Unmarshal(value, &text); err == nil {
			return text
		}
	}

	return string(value)
}

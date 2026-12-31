package paperlesstest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/larsartmann/go-paperless"
)

// CustomFieldValue is one custom-field value on a document fixture: the
// custom-field definition ID plus the value assigned to it. It mirrors the
// wire shape ({"field": N, "value": "..."}).
type CustomFieldValue struct {
	Field paperless.CustomFieldID `json:"field"`
	Value string                  `json:"value"`
}

// Document is a stored-document fixture. Seed documents via WithDocuments
// or AddDocument; uploads that succeed through the fake's natural (unscripted)
// consumption path create documents of this shape too.
//
// An empty Checksum is derived from Content (SHA-256 hex, the derivation
// the real server applies) when the document is stored; a Checksum set by
// the test is kept verbatim.
type Document struct {
	ID paperless.DocumentID
	// Title is the stored document title (the real server derives it from
	// the upload filename when the upload sends no title).
	Title string
	// Content is the stored original file bytes, served by the download
	// endpoint.
	Content []byte
	// Text is the document's OCR text, served as the wire `content` field
	// (the real server stores it beside the file as effective_content;
	// empty is a valid state — a document that has not been OCR'd).
	Text string
	// Checksum is the document's content checksum. Empty means "derive
	// from Content".
	Checksum string
	// Created is the document's creation date.
	Created time.Time
	// Correspondent is the assigned correspondent ID (zero = none).
	Correspondent paperless.CorrespondentID
	// TagIDs are the assigned tag IDs.
	TagIDs []paperless.TagID
	// DocumentTypeID is the assigned document type ID (zero = none).
	DocumentTypeID paperless.DocumentTypeID
	// StoragePathID is the assigned storage path ID (zero = none).
	StoragePathID paperless.StoragePathID
	// ArchiveSerialNumber is the document's physical-archive position
	// (0 = none; the real serializer serves null for those, the fake
	// serves the number).
	ArchiveSerialNumber uint32
	// CustomFields are the assigned custom-field values.
	CustomFields []CustomFieldValue
}

// ChecksumOf derives the content checksum the real Paperless-ngx assigns on
// consumption (SHA-256 hex).
func ChecksumOf(content []byte) string {
	sum := sha256.Sum256(content)

	return hex.EncodeToString(sum[:])
}

// snapshotCopies maps one store slice to independent copies: snapshot
// deep-copies each stored record (slice fields cloned), so mutating the
// returned slice never reaches fake state. Documents, Patches, and
// Uploads share it.
func snapshotCopies[S, T any](source []S, snapshot func(record S) T) []T {
	copies := make([]T, 0, len(source))
	for _, record := range source {
		copies = append(copies, snapshot(record))
	}

	return copies
}

// Documents returns a copy of every stored document fixture, oldest first.
// Mutating the copies does not affect the fake.
func (s *Server) Documents() []Document {
	s.mu.Lock()
	defer s.mu.Unlock()

	return snapshotCopies(s.documents, func(doc *Document) Document {
		copied := *doc //nolint:branching-flow // nil deref impossible: appendDocumentLocked only ever appends &stored
		copied.Content = slices.Clone(doc.Content)
		copied.TagIDs = slices.Clone(doc.TagIDs)
		copied.CustomFields = slices.Clone(doc.CustomFields)

		return copied
	})
}

// AddDocument stores one document fixture at runtime (the locking
// equivalent of WithDocuments for mid-test seeding) and returns the stored
// copy with its assigned ID and derived checksum.
func (s *Server) AddDocument(doc Document) Document {
	s.mu.Lock()
	defer s.mu.Unlock()

	return *s.appendDocumentLocked(doc)
}

// EditDocument applies edit to one stored document fixture in place and
// reports whether the document exists. Use it to reshape server state
// mid-test (aging metadata, corrupting titles). The edit function runs
// under the fake's lock — it must not call back into the server.
func (s *Server) EditDocument(id paperless.DocumentID, edit func(doc *Document)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc := s.findDocumentLocked(id)
	if doc == nil {
		return false
	}

	edit(doc)

	return true
}

// addDocument stores one document fixture, assigning an ID and a derived
// checksum when unset. It is the locking entry point for tests and options.
func (s *Server) addDocument(doc Document) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.appendDocumentLocked(doc)
}

// appendDocumentLocked stores one document fixture. The caller must hold
// s.mu.
func (s *Server) appendDocumentLocked(doc Document) *Document {
	if doc.ID.IsZero() {
		s.nextDocumentID = paperless.NewDocumentID(s.nextDocumentID.Get() + 1)
		doc.ID = s.nextDocumentID
	} else if doc.ID.Get() > s.nextDocumentID.Get() {
		s.nextDocumentID = doc.ID
	}

	if doc.Checksum == "" && doc.Content != nil {
		doc.Checksum = ChecksumOf(doc.Content)
	}

	stored := doc
	s.documents = append(s.documents, &stored)

	return &stored
}

// documentWire is the serialized document shape served on the wire. The
// checksum fields follow the server's ChecksumShape: flat field
// (pre-3.x) or versions[] array (3.x) — never both.
//
// The response and PATCH-update shapes diverge by design (partial update body vs full serializer).
type documentWire struct {
	ID            paperless.DocumentID      `json:"id"`
	Title         string                    `json:"title"`
	Correspondent paperless.CorrespondentID `json:"correspondent"`
	Created       string                    `json:"created"`
	Tags          []paperless.TagID         `json:"tags"`
	DocumentType  paperless.DocumentTypeID  `json:"document_type"`
	CustomFields  []CustomFieldValue        `json:"custom_fields"`
	// Content is the OCR text the real serializer always serves
	// (effective_content; empty string for un-OCR'd documents).
	Content string `json:"content"`
	// ArchiveSerialNumber mirrors the serializer's ASN (the real server
	// serves null when unset; the fake's uint32 fixture always serves a
	// number, which the SDK's null-tolerant decode reads the same way).
	ArchiveSerialNumber uint32 `json:"archive_serial_number"`
	// Checksum is the flat legacy checksum field; omitted in the versions[]
	// shape (paperless-ngx 3.x removed it from the serializer).
	Checksum string `json:"checksum,omitempty"`
	// Versions carries the checksum inside the document's version history;
	// omitted in the flat shape.
	Versions []versionWire `json:"versions,omitempty"`
}

// versionWire is one entry of the document's versions[] array.
type versionWire struct {
	ID       paperless.DocumentVersionID `json:"id"`
	Checksum string                      `json:"checksum"`
	IsRoot   bool                        `json:"is_root"`
}

// documentWireFor serializes one stored document under the server's
// checksum shape. The caller must hold s.mu.
func (s *Server) documentWireFor(doc *Document) documentWire {
	wire := documentWire{
		ID:                  doc.ID,
		Title:               doc.Title,
		Correspondent:       doc.Correspondent,
		Created:             doc.Created.Format(time.RFC3339),
		Tags:                doc.TagIDs,
		DocumentType:        doc.DocumentTypeID,
		CustomFields:        doc.CustomFields,
		Content:             doc.Text,
		ArchiveSerialNumber: doc.ArchiveSerialNumber,
	}

	if wire.Tags == nil {
		wire.Tags = []paperless.TagID{}
	}

	if wire.CustomFields == nil {
		wire.CustomFields = []CustomFieldValue{}
	}

	switch s.shape {
	case ChecksumVersions:
		if doc.Checksum != "" {
			wire.Versions = []versionWire{{
				ID:       paperless.NewDocumentVersionID(int(doc.ID.Get())),
				Checksum: doc.Checksum,
				IsRoot:   true,
			}}
		}
	case ChecksumFlat:
		wire.Checksum = doc.Checksum
	}

	return wire
}

// documentWires serializes the documents slice as wire payloads. The caller
// must hold s.mu.
func (s *Server) documentWires(documents []*Document) []documentWire {
	wires := make([]documentWire, 0, len(documents))
	for _, doc := range documents {
		wires = append(wires, s.documentWireFor(doc))
	}

	return wires
}

// envelope is the DRF pagination envelope every paginated list endpoint
// serves. Next/previous stay null: the SDK walks pages via the page query
// parameter and terminates on the short page, never on the links.
type envelope struct {
	Count    int     `json:"count"`
	Next     *string `json:"next"`
	Previous *string `json:"previous"`
	Results  any     `json:"results"`
}

// defaultPageSize mirrors the SDK's list scan page size (100); DRF also
// defaults to 100 when the client omits page_size.
const defaultPageSize = 100

// pageBounds resolves the DRF page/page_size query parameters into slice
// bounds for a collection of the given size.
func pageBounds(r *http.Request, total int) (int, int) {
	query := r.URL.Query()

	page := 1
	if parsed, err := strconv.Atoi(query.Get("page")); err == nil && parsed > 0 {
		page = parsed
	}

	size := defaultPageSize
	if parsed, err := strconv.Atoi(query.Get("page_size")); err == nil && parsed > 0 {
		size = parsed
	}

	start := (page - 1) * size
	if start < 0 || start > total {
		start = total
	}

	return start, min(start+size, total)
}

// writePage serves one paginated envelope; results returns the page's
// entries for the resolved bounds. The caller must hold s.mu when the
// closure reads server state.
func (s *Server) writePage(
	w http.ResponseWriter,
	r *http.Request,
	total int,
	results func(start, end int) any,
) {
	start, end := pageBounds(r, total)
	s.writeJSON(w, http.StatusOK, envelope{
		Count:   total,
		Results: results(start, end),
	})
}

// routeDocuments serves the document list, the next-ASN route, and the
// document detail endpoints. It reports whether the request matched one of
// the document routes.
func (s *Server) routeDocuments(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path == "/api/documents/next_asn/" {
		if s.rejectWrongMethod(w, r, http.MethodGet) {
			return true
		}

		s.mu.Lock()
		defer s.mu.Unlock()

		s.writeJSON(w, http.StatusOK, s.nextArchiveSerialNumberLocked())

		return true
	}

	if r.URL.Path == "/api/documents/" {
		if s.rejectWrongMethod(w, r, http.MethodGet) {
			return true
		}

		s.mu.Lock()
		defer s.mu.Unlock()

		// The server's filterset 400s a non-numeric archive_serial_number
		// literal (invalid int) with the field name as the error key — a
		// different body than the custom_field_query's detail string.
		if rawASN := r.URL.Query().Get("archive_serial_number"); rawASN != "" {
			if _, err := strconv.ParseUint(rawASN, 10, 64); err != nil {
				s.writeJSON(
					w,
					http.StatusBadRequest,
					map[string][]string{"archive_serial_number": {"invalid archive_serial_number"}},
				)

				return true
			}
		}

		matching, ok := s.filterDocuments(r)
		if !ok {
			s.writeJSON(
				w,
				http.StatusBadRequest,
				map[string]string{detailKey: invalidCustomFieldQueryDetail},
			)

			return true
		}

		s.writePage(w, r, len(matching), func(start, end int) any {
			return s.documentWires(matching[start:end])
		})

		return true
	}

	if strings.HasPrefix(r.URL.Path, "/api/documents/") {
		return s.routeDocumentDetail(w, r)
	}

	return false
}

// nextArchiveSerialNumberLocked computes the next ASN the real server's
// next_asn route answers: the highest archive serial number among the
// stored (non-deleted) documents plus one, 1 when none is in use. The
// caller must hold s.mu.
func (s *Server) nextArchiveSerialNumberLocked() uint32 {
	var highest uint32

	for _, doc := range s.documents {
		if doc.ArchiveSerialNumber > highest {
			highest = doc.ArchiveSerialNumber
		}
	}

	return highest + 1
}

// DocumentPatch records one PATCH a test made against a document detail
// route.
type DocumentPatch struct {
	// DocumentID is the patched document.
	DocumentID paperless.DocumentID
	// Body is the raw JSON patch payload as received.
	Body []byte
}

// Patches returns a copy of every recorded document patch, oldest first.
func (s *Server) Patches() []DocumentPatch {
	s.mu.Lock()
	defer s.mu.Unlock()

	return snapshotCopies(s.patches, func(patch DocumentPatch) DocumentPatch {
		copied := patch
		copied.Body = slices.Clone(patch.Body)

		return copied
	})
}

// DeletedDocuments returns the IDs of every document the fake has deleted
// via the detail route, oldest first.
func (s *Server) DeletedDocuments() []paperless.DocumentID {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.deletedDocuments)
}

// documentUpdateWire mirrors the writable subset of Paperless-ngx's
// document serializer: pointer fields apply only when the patch carries
// them, and TagIDs replaces the full tag set (DRF many-to-many PATCH
// semantics).
type documentUpdateWire struct {
	Title         *string                    `json:"title"`
	Created       *string                    `json:"created"`
	Correspondent *paperless.CorrespondentID `json:"correspondent"`
	Tags          []paperless.TagID          `json:"tags"`
	DocumentType  *paperless.DocumentTypeID  `json:"document_type"`
	StoragePath   *paperless.StoragePathID   `json:"storage_path"`
	// ArchiveSerialNumber applies only when the patch carries it; 0 is a
	// valid ASN (the wire number 0 decodes as a pointer to 0, distinct
	// from the nil "not sent" state).
	ArchiveSerialNumber *uint32            `json:"archive_serial_number"`
	CustomFields        []CustomFieldValue `json:"custom_fields"`
}

// routeDocumentDetail serves the per-document routes (PATCH/GET/DELETE on
// /api/documents/{id}/ and the download route). Unknown documents answer a
// legitimate 404 (no test failure — clients handle 404s).
func (s *Server) routeDocumentDetail(w http.ResponseWriter, r *http.Request) bool {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/documents/"), "/")
	segments := strings.Split(rest, "/")

	id, err := strconv.Atoi(segments[0])
	if err != nil {
		return false
	}

	documentID := paperless.NewDocumentID(int64(id))

	switch {
	case len(segments) == 1:
		return s.routeDocumentByID(w, r, documentID)
	case len(segments) == 2 && segments[1] == "notes":
		return s.routeDocumentNotes(w, r, documentID)
	case len(segments) == 2 && segments[1] == "download":
		if s.rejectWrongMethod(w, r, http.MethodGet) {
			return true
		}

		s.serveDocumentDownload(w, documentID)

		return true
	default:
		return false //art-dupl:accept unmatched-route fallthrough is the router contract, not shared logic
	}
}

// routeDocumentByID serves the PATCH/GET/DELETE surface of one document.
func (s *Server) routeDocumentByID(
	w http.ResponseWriter,
	r *http.Request,
	id paperless.DocumentID,
) bool {
	switch r.Method {
	case http.MethodPatch:
		s.handleDocumentPatch(w, r, id)

		return true
	case http.MethodDelete:
		s.handleDocumentDelete(w, id)

		return true
	case http.MethodGet:
		s.handleDocumentGet(w, id)

		return true
	default:
		s.methodNotAllowed(w, r, http.MethodGet, http.MethodPatch, http.MethodDelete)

		return true
	}
}

// routeDocumentNotes serves one document's notes routes under the fake's
// lock (the notes handlers read the document store directly).
func (s *Server) routeDocumentNotes(
	w http.ResponseWriter,
	r *http.Request,
	id paperless.DocumentID,
) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.notes == nil {
		s.notes = map[paperless.DocumentID][]noteEntity{}
	}

	return s.handleDocumentNotesLocked(w, r, id)
}

// handleDocumentPatch applies and records one metadata patch. The caller
// must not hold s.mu.
func (s *Server) handleDocumentPatch(
	w http.ResponseWriter,
	r *http.Request,
	id paperless.DocumentID,
) {
	raw := readBody(r)

	var patch documentUpdateWire
	if !s.decodeBody(w, r, "document patch", invalidPatchDetail, &patch) {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	doc := s.findDocumentLocked(id)
	if doc == nil {
		s.writeJSON(w, http.StatusNotFound, map[string]string{detailKey: notFoundDetail})

		return
	}

	if patch.Title != nil {
		doc.Title = *patch.Title
	}

	if patch.Created != nil {
		doc.Created = parseCreated(*patch.Created)
	}

	if patch.Correspondent != nil {
		doc.Correspondent = *patch.Correspondent
	}

	if patch.Tags != nil {
		doc.TagIDs = patch.Tags
	}

	if patch.DocumentType != nil {
		doc.DocumentTypeID = *patch.DocumentType
	}

	if patch.StoragePath != nil {
		doc.StoragePathID = *patch.StoragePath
	}

	if patch.ArchiveSerialNumber != nil {
		doc.ArchiveSerialNumber = *patch.ArchiveSerialNumber
	}

	if patch.CustomFields != nil {
		doc.CustomFields = patch.CustomFields
	}

	s.patches = append(s.patches, DocumentPatch{DocumentID: id, Body: slices.Clone(raw)})

	s.writeJSON(w, http.StatusOK, s.documentWireFor(doc))
}

// handleDocumentDelete removes one document and records the deletion.
func (s *Server) handleDocumentDelete(w http.ResponseWriter, id paperless.DocumentID) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.findDocumentLocked(id) == nil {
		s.writeJSON(w, http.StatusNotFound, map[string]string{detailKey: notFoundDetail})

		return
	}

	s.documents = slices.DeleteFunc(s.documents, func(doc *Document) bool {
		return doc.ID == id
	})

	s.deletedDocuments = append(s.deletedDocuments, id)

	w.WriteHeader(http.StatusNoContent)
}

// handleDocumentGet serves one document's serialized form.
func (s *Server) handleDocumentGet(w http.ResponseWriter, id paperless.DocumentID) {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc := s.findDocumentLocked(id)
	if doc == nil {
		s.writeJSON(w, http.StatusNotFound, map[string]string{detailKey: notFoundDetail})

		return
	}

	s.writeJSON(w, http.StatusOK, s.documentWireFor(doc))
}

// serveDocumentDownload serves one document's stored original bytes.
func (s *Server) serveDocumentDownload(w http.ResponseWriter, id paperless.DocumentID) {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc := s.findDocumentLocked(id)
	if doc == nil {
		s.writeJSON(w, http.StatusNotFound, map[string]string{detailKey: notFoundDetail})

		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)

	if _, err := w.Write(doc.Content); err != nil {
		s.t.Errorf("paperlesstest: write download body: %v", err)
	}
}

// findDocumentLocked locates one stored document by ID, or nil. The caller
// must hold s.mu.
func (s *Server) findDocumentLocked(id paperless.DocumentID) *Document {
	for _, doc := range s.documents {
		if doc.ID == id {
			return doc
		}
	}

	return nil
}

// parseCreated is the fake's single created-field parser, shared by the
// upload form path and the served JSON path: RFC 3339 and date-only both
// parse (mirroring the SDK's parser tolerance), anything else stores as
// the zero time. The SDK writes date-only on upload; the tolerance exists
// because the real server accepts both forms.
func parseCreated(raw string) time.Time {
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed
		}
	}

	return time.Time{}
}

// methodNotAllowed rejects a wrong method on a known path: the test code
// under development called the fake incorrectly, so the test fails.
func (s *Server) methodNotAllowed(w http.ResponseWriter, r *http.Request, allowed ...string) {
	s.t.Errorf(
		"paperlesstest: unexpected method %s on %s (allowed: %v)",
		r.Method,
		r.URL.Path,
		allowed,
	)
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	s.writeJSON(
		w,
		http.StatusMethodNotAllowed,
		map[string]string{detailKey: fmt.Sprintf("Method %q not allowed.", r.Method)},
	)
}

// rejectWrongMethod answers 405 via methodNotAllowed unless r carries the
// one method the route serves. It reports whether it rejected, collapsing
// a single-method guard to "if s.rejectWrongMethod(...) { return true }".
func (s *Server) rejectWrongMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return false
	}

	s.methodNotAllowed(w, r, method)

	return true
}

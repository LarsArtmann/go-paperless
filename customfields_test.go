package paperless

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListCustomFieldsPaginatesAndMaps(t *testing.T) {
	t.Parallel()

	var requestedPages []string

	entries := make([]string, 0, 100)

	entries = append(entries, `{"id":7,"name":"IBAN","data_type":"string"}`)
	for i := range 99 {
		entries = append(entries, fmt.Sprintf(
			`{"id":%d,"name":"Filler %d","data_type":"string"}`, 1000+i, i))
	}

	fullPage := `{"count":101,"next":"?page=2","previous":null,"results":[` +
		strings.Join(entries, ",") + `]}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPages = append(requestedPages, r.URL.Query().Get("page"))

		if got := r.URL.Query().Get("page_size"); got != "100" {
			t.Errorf("page_size = %q, want 100", got)
		}

		switch r.URL.Query().Get("page") {
		case "1":
			_, _ = w.Write([]byte(fullPage))
		case "2":
			_, _ = w.Write([]byte(`{"count":101,"next":null,"previous":"?page=1","results":[` +
				`{"id":8,"name":"Amount","data_type":"monetary"}]}`))
		default:
			t.Errorf("unexpected page %q", r.URL.Query().Get("page"))
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	client, err := New(server.URL, "token")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	fields, err := client.ListCustomFields(t.Context())
	if err != nil {
		t.Fatalf("ListCustomFields: %v", err)
	}

	if len(fields) != 101 {
		t.Fatalf("fields = %d, want 101 across two pages", len(fields))
	}

	if fields[0].ID.Get() != 7 || fields[0].Name != "IBAN" || fields[0].DataType != "string" {
		t.Fatalf("fields[0] = %+v, want the mapped first-page entry", fields[0])
	}

	if fields[100].ID.Get() != 8 || fields[100].Name != "Amount" ||
		fields[100].DataType != "monetary" {
		t.Fatalf("fields[100] = %+v, want the mapped second-page entry", fields[100])
	}

	if len(requestedPages) != 2 || requestedPages[0] != "1" || requestedPages[1] != "2" {
		t.Fatalf("requested pages = %v, want [1 2]", requestedPages)
	}
}

func TestListCustomFieldsEmptyArchive(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"count":0,"next":null,"previous":null,"results":[]}`))
	}))
	defer server.Close()

	client, err := New(server.URL, "token")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	fields, err := client.ListCustomFields(t.Context())
	if err != nil {
		t.Fatalf("ListCustomFields: %v", err)
	}

	if len(fields) != 0 {
		t.Fatalf("fields = %d, want 0 for an archive without custom fields", len(fields))
	}
}

func TestListCustomFieldsServerErrorPropagates(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client, err := New(server.URL, "token")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	fields, err := client.ListCustomFields(t.Context())
	if err == nil {
		t.Fatal("ListCustomFields error = nil, want the server error propagated")
	}

	if len(fields) != 0 {
		t.Fatalf("fields = %d, want 0 on error", len(fields))
	}
}

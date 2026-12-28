package paperlesstest

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/larsartmann/go-paperless"
)

// queryEnvelope is the part of a list page these tests read.
type queryEnvelope struct {
	Count   int `json:"count"`
	Results []struct {
		ID paperless.DocumentID `json:"id"`
	} `json:"results"`
}

// listPage is what one document list request answered: its status, the
// page's count and the page's document ids.
type listPage struct {
	status int
	count  int
	ids    []paperless.DocumentID
}

// listQuery performs one document list request with the given parameters.
func listQuery(t *testing.T, server *Server, params url.Values) listPage {
	t.Helper()

	request, err := http.NewRequestWithContext(
		t.Context(), http.MethodGet, server.URL()+"/api/documents/?"+params.Encode(), http.NoBody)
	if err != nil {
		t.Fatalf("build the list request: %v", err)
	}

	request.Header.Set("Authorization", "Token "+DefaultToken)

	response, err := server.http.Client().Do(request)
	if err != nil {
		t.Fatalf("list documents: %v", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read the list page: %v", err)
	}

	page := listPage{status: response.StatusCode}
	if page.status != http.StatusOK {
		return page
	}

	var envelope queryEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("decode the list page: %v", err)
	}

	page.count = envelope.Count

	for _, result := range envelope.Results {
		page.ids = append(page.ids, result.ID)
	}

	return page
}

// idsText renders document ids for a comparison's message.
func idsText(ids []paperless.DocumentID) string {
	texts := make([]string, 0, len(ids))

	for _, id := range ids {
		texts = append(texts, strconv.FormatInt(id.Get(), 10))
	}

	return "[" + strings.Join(texts, ",") + "]"
}

// expectIDs fails the test unless the page holds exactly the wanted ids.
func expectIDs(
	t *testing.T,
	label string,
	got []paperless.DocumentID,
	want ...paperless.DocumentID,
) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("%s: got %s, want %s", label, idsText(got), idsText(want))
	}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: got %s, want %s", label, idsText(got), idsText(want))
		}
	}
}

// seedQueryDocuments gives the fake three documents: a Wise receipt with
// an amount, a Qonto receipt with a larger amount, and a document with no
// custom field value.
func seedQueryDocuments(
	t *testing.T,
	server *Server,
) (paperless.DocumentID, paperless.DocumentID, paperless.DocumentID) {
	t.Helper()

	receiptField := server.AddCustomField("bank_sync_receipt", "string")
	amountField := server.AddCustomField("amount", "monetary")
	issued := time.Date(2026, time.March, 20, 9, 30, 0, 0, time.UTC)

	wise := server.AddDocument(Document{
		Title:   "Wise receipt",
		Text:    "SWIFT payout proof",
		Created: issued,
		CustomFields: []CustomFieldValue{
			{Field: receiptField, Value: "wise/receipt/1"},
			{Field: amountField, Value: "100.00"},
		},
	})
	qonto := server.AddDocument(Document{
		Title:   "Qonto receipt",
		Text:    "Rechnung November",
		Created: issued,
		CustomFields: []CustomFieldValue{
			{Field: receiptField, Value: "qonto/receipt/2"},
			{Field: amountField, Value: "250.50"},
		},
	})
	plain := server.AddDocument(Document{Title: "Contract", Text: "rent", Created: issued})

	return wise.ID, qonto.ID, plain.ID
}

func TestDocumentListSearchMatchesTitleAndText(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	wise, qonto, plain := seedQueryDocuments(t, server)

	page := listQuery(t, server, url.Values{"query": {"wise"}})
	if page.status != http.StatusOK || page.count != 1 {
		t.Fatalf("title search: status %d, count %d, want 200 and 1", page.status, page.count)
	}

	expectIDs(t, "title search", page.ids, wise)

	expectIDs(t, "two terms of the OCR text, ignoring case",
		listQuery(t, server, url.Values{"query": {"RECHNUNG november"}}).ids, qonto)
	expectIDs(t, "one term of the OCR text",
		listQuery(t, server, url.Values{"query": {"payout"}}).ids, wise)
	expectIDs(t, "a document without custom field values is searched too",
		listQuery(t, server, url.Values{"query": {"rent"}}).ids, plain)
	expectIDs(t, "a term two titles share",
		listQuery(t, server, url.Values{"query": {"receipt"}}).ids, wise, qonto)

	page = listQuery(t, server, url.Values{"query": {"zzz"}})
	if page.status != http.StatusOK || page.count != 0 || len(page.ids) != 0 {
		t.Fatalf("no match: status %d, count %d, ids %s, want 200 and nothing",
			page.status, page.count, idsText(page.ids))
	}

	page = listQuery(t, server, nil)
	if page.count != 3 || len(page.ids) != 3 {
		t.Fatalf(
			"an unfiltered list holds every document: count %d, ids %s",
			page.count,
			idsText(page.ids),
		)
	}
}

func TestDocumentListSearchComposesWithPaging(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	seedQueryDocuments(t, server)

	page := listQuery(t, server, url.Values{"query": {"receipt"}, "page_size": {"1"}})
	if page.status != http.StatusOK || page.count != 2 || len(page.ids) != 1 {
		t.Fatalf("filtered page: status %d, count %d, ids %s, want 200, count 2, one id",
			page.status, page.count, idsText(page.ids))
	}
}

func TestDocumentListCustomFieldQueryAtoms(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	wise, qonto, plain := seedQueryDocuments(t, server)

	tests := []struct {
		label string
		query string
		want  []paperless.DocumentID
	}{
		{
			label: "exact",
			query: `["bank_sync_receipt","exact","wise/receipt/1"]`,
			want:  []paperless.DocumentID{wise},
		},
		{
			label: "icontains",
			query: `["bank_sync_receipt","icontains","QONTO"]`,
			want:  []paperless.DocumentID{qonto},
		},
		{
			label: "isnull true",
			query: `["bank_sync_receipt","isnull","true"]`,
			want:  []paperless.DocumentID{plain},
		},
		{
			label: "isnull false",
			query: `["bank_sync_receipt","isnull","false"]`,
			want:  []paperless.DocumentID{wise, qonto},
		},
		{
			label: "gt as numbers",
			query: `["amount","gt","150"]`,
			want:  []paperless.DocumentID{qonto},
		},
		{
			label: "gte as a JSON number",
			query: `["amount","gte",250.5]`,
			want:  []paperless.DocumentID{qonto},
		},
		{
			label: "lte as numbers",
			query: `["amount","lte","100.00"]`,
			want:  []paperless.DocumentID{wise},
		},
		{label: "lt matches nothing", query: `["amount","lt","1"]`, want: nil},
		{label: "exact is whole", query: `["bank_sync_receipt","exact","wise"]`, want: nil},
		{
			label: "a field the archive does not know matches nothing",
			query: `["no_such_field","exact","x"]`,
			want:  nil,
		},
		{
			label: "an unknown field is null on every document",
			query: `["no_such_field","isnull","true"]`,
			want:  []paperless.DocumentID{wise, qonto, plain},
		},
	}

	for _, test := range tests {
		page := listQuery(t, server, url.Values{"custom_field_query": {test.query}})
		if page.status != http.StatusOK {
			t.Fatalf("%s: status %d, want 200", test.label, page.status)
		}

		if page.count != len(test.want) {
			t.Fatalf("%s: count %d, want %d", test.label, page.count, len(test.want))
		}

		expectIDs(t, test.label, page.ids, test.want...)
	}
}

func TestDocumentListCustomFieldQueryCombinators(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	wise, qonto, plain := seedQueryDocuments(t, server)

	tests := []struct {
		label string
		query string
		want  []paperless.DocumentID
	}{
		{
			label: "OR",
			query: `["OR",[["bank_sync_receipt","exact","wise/receipt/1"],` +
				`["bank_sync_receipt","exact","qonto/receipt/2"]]]`,
			want: []paperless.DocumentID{wise, qonto},
		},
		{
			label: "AND",
			query: `["AND",[["amount","gte","200"],["bank_sync_receipt","isnull","false"]]]`,
			want:  []paperless.DocumentID{qonto},
		},
		{
			label: "NOT",
			query: `["NOT",[["bank_sync_receipt","exact","wise/receipt/1"]]]`,
			want:  []paperless.DocumentID{qonto, plain},
		},
		{
			label: "nested",
			query: `["OR",[["AND",[["amount","gt","200"],["bank_sync_receipt","isnull","false"]]],` +
				`["bank_sync_receipt","exact","wise/receipt/1"]]]`,
			want: []paperless.DocumentID{wise, qonto},
		},
	}

	for _, test := range tests {
		page := listQuery(t, server, url.Values{"custom_field_query": {test.query}})
		if page.status != http.StatusOK {
			t.Fatalf("%s: status %d, want 200", test.label, page.status)
		}

		if page.count != len(test.want) {
			t.Fatalf("%s: count %d, want %d", test.label, page.count, len(test.want))
		}

		expectIDs(t, test.label, page.ids, test.want...)
	}
}

func TestDocumentListComposesSearchAndCustomFieldQuery(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	_, qonto, _ := seedQueryDocuments(t, server)

	page := listQuery(t, server, url.Values{
		"query":              {"receipt"},
		"custom_field_query": {`["amount","gt","150"]`},
	})
	if page.status != http.StatusOK || page.count != 1 {
		t.Fatalf("composed filters: status %d, count %d, want 200 and 1", page.status, page.count)
	}

	expectIDs(t, "composed filters", page.ids, qonto)
}

func TestDocumentListRejectsAMalformedCustomFieldQuery(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	seedQueryDocuments(t, server)

	for _, query := range []string{
		`"bank_sync_receipt"`,
		`["bank_sync_receipt","exact"]`,
		`["bank_sync_receipt","near","x"]`,
		`["bank_sync_receipt","isnull","maybe"]`,
		`["AND","exact"]`,
		`["NOT",[]]`,
		`["OR",[["amount"]]]`,
		`[["amount"],"exact","x"]`,
		`["amount","exact",["x"]]`,
		`{}`,
		`not json`,
	} {
		page := listQuery(t, server, url.Values{"custom_field_query": {query}})
		if page.status != http.StatusBadRequest {
			t.Errorf("query %s: status %d, want 400", query, page.status)
		}
	}
}

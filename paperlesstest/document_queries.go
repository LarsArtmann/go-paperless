package paperlesstest

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/larsartmann/go-paperless"
)

// The document list's two filters, as Paperless-ngx serves them since
// 2.15: `query`, the search text, and `custom_field_query`, a structured
// query over custom-field values. The fake has no search index, so `query`
// is a simplified search: every whitespace-separated term must occur,
// ignoring case, in the document's title or its OCR text (the real server
// searches a full-text index with stemming and fuzzy matching).
// `custom_field_query` follows the server's grammar exactly:
//
//	atom       ["field", operator, value]
//	operator   "exact" | "icontains" | "isnull" | "gt" | "gte" | "lt" | "lte"
//	combinator ["AND", [node, ...]] | ["OR", [node, ...]] | ["NOT", [node, ...]]
//
// The value of an atom is text ("isnull" takes "true" or "false"); a JSON
// number or boolean reads as its literal. A document without a value for
// the field matches no comparison and satisfies "isnull" "true".

// customFieldQueryOperators are the operators an atom may carry.
const (
	queryExact     = "exact"
	queryIcontains = "icontains"
	queryIsnull    = "isnull"
	queryGt        = "gt"
	queryGte       = "gte"
	queryLt        = "lt"
	queryLte       = "lte"
)

// The combinators, and the atom's (empty) keyword.
const (
	queryAtom = ""
	queryAll  = "AND"
	queryAny  = "OR"
	queryNone = "NOT"
)

// The element counts of a well-formed node.
const (
	atomElementCount       = 3
	combinatorElementCount = 2
)

// customFieldQuery is one parsed node of a custom field query: an atom (a
// field name, an operator and a value) or a combinator over other nodes.
type customFieldQuery struct {
	// Kind is queryAtom, queryAll, queryAny or queryNone.
	Kind string
	// Field is the atom's custom field, by name.
	Field string
	// Operator is the atom's operator.
	Operator string
	// Value is the atom's compared value as text.
	Value string
	// Terms are a combinator's operands.
	Terms []customFieldQuery
}

// parseCustomFieldQuery parses one query. The second result is false for a
// query outside the grammar.
func parseCustomFieldQuery(raw string) (customFieldQuery, bool) {
	var elements []jsontext.Value
	if err := json.Unmarshal([]byte(raw), &elements); err != nil || len(elements) == 0 {
		return customFieldQuery{}, false
	}

	return parseCustomFieldQueryNode(elements)
}

// parseCustomFieldQueryNode parses one node from its JSON elements.
func parseCustomFieldQueryNode(elements []jsontext.Value) (customFieldQuery, bool) {
	head, ok := queryScalar(elements[0])
	if !ok {
		return customFieldQuery{}, false
	}

	switch head {
	case queryAll, queryAny, queryNone:
		return parseCustomFieldQueryCombinator(head, elements)
	default:
		return parseCustomFieldQueryAtom(head, elements)
	}
}

// parseCustomFieldQueryCombinator parses ["AND"|"OR"|"NOT", [node, ...]].
func parseCustomFieldQueryCombinator(
	kind string,
	elements []jsontext.Value,
) (customFieldQuery, bool) {
	if len(elements) != combinatorElementCount {
		return customFieldQuery{}, false
	}

	var operands []jsontext.Value
	if err := json.Unmarshal(elements[1], &operands); err != nil || len(operands) == 0 {
		return customFieldQuery{}, false
	}

	node := customFieldQuery{Kind: kind, Terms: make([]customFieldQuery, 0, len(operands))}

	for _, operand := range operands {
		var nested []jsontext.Value
		if err := json.Unmarshal(operand, &nested); err != nil || len(nested) == 0 {
			return customFieldQuery{}, false
		}

		term, ok := parseCustomFieldQueryNode(nested)
		if !ok {
			return customFieldQuery{}, false
		}

		node.Terms = append(node.Terms, term)
	}

	return node, true
}

// parseCustomFieldQueryAtom parses ["field", operator, value].
func parseCustomFieldQueryAtom(field string, elements []jsontext.Value) (customFieldQuery, bool) {
	if field == "" || len(elements) != atomElementCount {
		return customFieldQuery{}, false
	}

	operator, ok := queryScalar(elements[1])
	if !ok || !isCustomFieldQueryOperator(operator) {
		return customFieldQuery{}, false
	}

	value, ok := queryScalar(elements[2])
	if !ok {
		return customFieldQuery{}, false
	}

	if operator == queryIsnull && !isQueryNullValue(value) {
		return customFieldQuery{}, false
	}

	return customFieldQuery{Kind: queryAtom, Field: field, Operator: operator, Value: value}, true
}

// isCustomFieldQueryOperator says whether an atom may carry the operator.
func isCustomFieldQueryOperator(operator string) bool {
	switch operator {
	case queryExact, queryIcontains, queryIsnull, queryGt, queryGte, queryLt, queryLte:
		return true
	default:
		return false
	}
}

// isQueryNullValue says whether a value is one of the two "isnull" compares
// with.
func isQueryNullValue(value string) bool {
	return strings.EqualFold(value, "true") || strings.EqualFold(value, "false")
}

// queryScalar reads one JSON element as text: a string as itself, a number
// or boolean as its literal. The second result is false for anything else.
func queryScalar(element jsontext.Value) (string, bool) {
	if len(element) > 0 && element[0] == '"' {
		var text string
		if err := json.Unmarshal(element, &text); err != nil {
			return "", false
		}

		return text, true
	}

	if len(element) == 0 || strings.ContainsAny(string(element), "[{]") {
		return "", false
	}

	return string(element), true
}

// customFieldResolver names a custom field: its ID when the archive knows
// the name.
type customFieldResolver func(name string) (paperless.CustomFieldID, bool)

// matches says whether a document satisfies the node.
func (q customFieldQuery) matches(doc *Document, resolve customFieldResolver) bool {
	fails := func(term customFieldQuery) bool { return !term.matches(doc, resolve) }
	satisfies := func(term customFieldQuery) bool { return term.matches(doc, resolve) }

	switch q.Kind {
	case queryAll:
		return !slices.ContainsFunc(q.Terms, fails)
	case queryAny:
		return slices.ContainsFunc(q.Terms, satisfies)
	case queryNone:
		return !slices.ContainsFunc(q.Terms, satisfies)
	default:
		return q.matchesAtom(doc, resolve)
	}
}

// matchesAtom compares the document's value of the field with the atom. A
// document without a value matches no comparison and satisfies
// "isnull" "true".
func (q customFieldQuery) matchesAtom(doc *Document, resolve customFieldResolver) bool {
	fieldID, known := resolve(q.Field)
	if !known {
		return q.Operator == queryIsnull && strings.EqualFold(q.Value, "true")
	}

	for _, assigned := range doc.CustomFields {
		if assigned.Field != fieldID {
			continue
		}

		if q.Operator == queryIsnull {
			return strings.EqualFold(q.Value, "false")
		}

		return compareCustomFieldValues(assigned.Value, q.Operator, q.Value)
	}

	return q.Operator == queryIsnull && strings.EqualFold(q.Value, "true")
}

// compareCustomFieldValues compares a stored value with the atom's: as
// numbers when both read as numbers, else by text order (ISO dates and
// text compare correctly).
func compareCustomFieldValues(stored, operator, value string) bool {
	relation := strings.Compare(stored, value)

	storedNumber, storedErr := strconv.ParseFloat(stored, 64)

	valueNumber, valueErr := strconv.ParseFloat(value, 64)
	if storedErr == nil && valueErr == nil {
		relation = cmp.Compare(storedNumber, valueNumber)
	}

	switch operator {
	case queryExact:
		return stored == value
	case queryIcontains:
		return strings.Contains(strings.ToLower(stored), strings.ToLower(value))
	case queryGt:
		return relation > 0
	case queryGte:
		return relation >= 0
	case queryLt:
		return relation < 0
	case queryLte:
		return relation <= 0
	default:
		return false
	}
}

// matchesSearch says whether a document satisfies the simplified search:
// every term occurs, ignoring case, in the title or the OCR text.
func (doc *Document) matchesSearch(query string) bool {
	haystack := strings.ToLower(doc.Title + "\n" + doc.Text)

	for term := range strings.FieldsSeq(strings.ToLower(query)) {
		if !strings.Contains(haystack, term) {
			return false
		}
	}

	return true
}

// filterDocuments keeps the documents a list request asks for, in the
// fake's own order. The second result is false for a malformed custom
// field query, which the caller answers with 400. The caller must hold
// s.mu.
func (s *Server) filterDocuments(r *http.Request) ([]*Document, bool) {
	filters := parseDocumentListFilters(r)

	if !filters.active() {
		return s.documents, true
	}

	if filters.rawQuery != "" {
		parsed, ok := parseCustomFieldQuery(filters.rawQuery)
		if !ok {
			return nil, false
		}

		filters.query = parsed
	}

	asn, asnSet, ok := parseASNFilter(filters.rawASN)
	if !ok {
		return nil, false
	}

	filters.asn, filters.asnSet = asn, asnSet

	matching := make([]*Document, 0, len(s.documents))

	for _, doc := range s.documents {
		if !filters.matches(s, doc) {
			continue
		}

		matching = append(matching, doc)
	}

	return matching, true
}

// documentListFilter carries the list endpoint's parsed filters: the
// simplified search, the custom-field query (parsed from rawQuery), and
// the exact archive-serial-number filter (asnSet when the parameter rode
// the request).
type documentListFilter struct {
	search  string
	rawQuery string
	query   customFieldQuery
	rawASN  string
	asn     uint64
	asnSet  bool
}

// active reports whether any filter parameter rode the request.
func (f documentListFilter) active() bool {
	return f.search != "" || f.rawQuery != "" || f.rawASN != ""
}

// parseDocumentListFilters reads the three filter parameters the fake
// serves (the real server's full filterset is deliberately out of scope).
func parseDocumentListFilters(r *http.Request) documentListFilter {
	return documentListFilter{
		search:   r.URL.Query().Get("query"),
		rawQuery: r.URL.Query().Get("custom_field_query"),
		rawASN:   r.URL.Query().Get("archive_serial_number"),
	}
}

// matches says whether one document passes every active filter. The caller
// must hold s.mu.
func (f documentListFilter) matches(s *Server, doc *Document) bool {
	if f.search != "" && !doc.matchesSearch(f.search) {
		return false
	}

	if f.rawQuery != "" && !f.query.matches(doc, s.customFieldID) {
		return false
	}

	if f.asnSet && uint64(doc.ArchiveSerialNumber) != f.asn {
		return false
	}

	return true
}

// parseASNFilter parses the list endpoint's archive_serial_number query
// parameter (the server's INT_KWARGS filter family; the exact lookup the
// SDK's FindDocumentByArchiveSerialNumber sends). set is false when the
// parameter is absent; ok is false for a non-numeric literal — the route
// rejects that with 400 before filtering reaches here, so the false return
// only matches nothing.
func parseASNFilter(rawASN string) (uint64, bool, bool) {
	if rawASN == "" {
		return 0, false, true
	}

	parsed, err := strconv.ParseUint(rawASN, 10, 64)
	if err != nil {
		return 0, false, false
	}

	return parsed, true, true
}

// matchesListFilters is folded into documentListFilter.matches above.
func (f documentListFilter) matches2(s *Server, doc *Document) bool {
	if f.search != "" && !doc.matchesSearch(f.search) {
		return false
	}

	if f.rawQuery != "" && !f.query.matches(doc, s.customFieldID) {
		return false
	}

	if f.asnSet && uint64(doc.ArchiveSerialNumber) != f.asn {
		return false
	}

	return true
}

// customFieldID resolves a custom field's name to its ID. The caller must
// hold s.mu.
func (s *Server) customFieldID(name string) (paperless.CustomFieldID, bool) {
	for _, field := range s.customFields {
		if field.Name == name {
			return field.ID, true
		}
	}

	return paperless.CustomFieldID{}, false
}

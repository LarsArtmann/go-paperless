package paperless

import "context"

// CustomField is one custom-field definition on the server, in the public
// shape consumers use to resolve the field IDs embedded in document metadata
// to their names and data types.
type CustomField struct {
	ID       CustomFieldID
	Name     string
	DataType string
}

// ListCustomFields returns every custom-field definition on the server,
// paginating through /api/custom_fields/ the same bounded way as the other
// list endpoints. An archive without custom fields yields an empty slice.
func (c *Client) ListCustomFields(ctx context.Context) ([]CustomField, error) {
	payloads, listErr := fetchAllPages[customFieldPayload](ctx, c, pathCustomFields, "custom field")
	if listErr != nil {
		return nil, listErr
	}

	fields := make([]CustomField, 0, len(payloads))
	for _, payload := range payloads {
		fields = append(fields, CustomField(payload))
	}

	return fields, nil
}

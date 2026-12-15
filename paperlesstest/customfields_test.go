package paperlesstest

import (
	"context"
	"testing"
)

func TestListCustomFieldsReturnsRegisteredFields(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	client := newTestClient(t, server)
	ctx := context.Background()

	provenance, err := client.EnsureCustomField(ctx, "provenance")
	if err != nil {
		t.Fatalf("EnsureCustomField provenance: %v", err)
	}

	// EnsureCustomField only ever creates string fields, so the monetary
	// field goes in through the fake's direct store helper.
	amount := server.AddCustomField("amount", "monetary")

	fields, err := client.ListCustomFields(ctx)
	if err != nil {
		t.Fatalf("ListCustomFields: %v", err)
	}

	if len(fields) != 2 {
		t.Fatalf("fields = %d, want 2", len(fields))
	}

	if fields[0].ID.Get() != provenance.Get() || fields[0].Name != "provenance" ||
		fields[0].DataType != "string" {
		t.Errorf("fields[0] = %+v, want the EnsureCustomField-created string field", fields[0])
	}

	if fields[1].ID.Get() != amount.Get() || fields[1].Name != "amount" ||
		fields[1].DataType != "monetary" {
		t.Errorf("fields[1] = %+v, want the directly added monetary field", fields[1])
	}
}

func TestListCustomFieldsEmptyFake(t *testing.T) {
	t.Parallel()

	server := NewServer(t)
	client := newTestClient(t, server)

	fields, err := client.ListCustomFields(context.Background())
	if err != nil {
		t.Fatalf("ListCustomFields: %v", err)
	}

	if len(fields) != 0 {
		t.Fatalf("fields = %d, want 0 on a fresh fake", len(fields))
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/generation"
)

// lifecycleFakeRows is a db.Rows over fixed scan-order values matching
// scanGenerationLifecycleRow's destination list.
type lifecycleFakeRows struct {
	rows [][]any
	idx  int
}

func (r *lifecycleFakeRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.idx++
	return true
}

func (r *lifecycleFakeRows) Scan(dest ...any) error {
	values := r.rows[r.idx-1]
	if len(dest) != len(values) {
		return fmt.Errorf("scan destinations = %d, values = %d", len(dest), len(values))
	}
	for i, value := range values {
		switch d := dest[i].(type) {
		case *string:
			*d = value.(string)
		case *bool:
			*d = value.(bool)
		case *int64:
			*d = value.(int64)
		case *sql.NullTime:
			*d = sql.NullTime{}
		default:
			return fmt.Errorf("unsupported scan destination %T at %d", dest[i], i)
		}
	}
	return nil
}

func (r *lifecycleFakeRows) Err() error   { return nil }
func (r *lifecycleFakeRows) Close() error { return nil }

type lifecycleFakeQueryer struct{ rows [][]any }

func (q lifecycleFakeQueryer) QueryContext(_ context.Context, _ string, _ ...any) (db.Rows, error) {
	return &lifecycleFakeRows{rows: q.rows}, nil
}

func lifecycleRow(generationID, status string, isActive bool) []any {
	return []any{
		"scope-1", generationID, "repository", "github", "git",
		"gen-current", isActive, "push", "", status,
		nil, nil, nil, nil,
		int64(1), int64(0), int64(0), int64(0), int64(1), int64(0), int64(0),
		"", "", "", nil, "", "",
	}
}

// TestListGenerationLifecycleCompletedFilterAlignsRowStatus pins
// #13588: scope_generations stores completed runs as 'active'/'superseded'
// and the SQL alias matches them for status='completed' (#13451), but
// the returned rows must report the status the caller filtered on —
// silently handing back rows labeled "active" reads as an unfiltered
// list. IsActive still distinguishes the current generation.
func TestListGenerationLifecycleCompletedFilterAlignsRowStatus(t *testing.T) {
	t.Parallel()

	store := NewStatusStore(lifecycleFakeQueryer{rows: [][]any{
		lifecycleRow("gen-current", "active", true),
		lifecycleRow("gen-old", "superseded", false),
	}})
	page, err := store.ListGenerationLifecycle(context.Background(), generation.LifecycleFilter{
		Status: "completed",
		Limit:  10,
	})
	if err != nil {
		t.Fatalf("ListGenerationLifecycle() error = %v", err)
	}
	if len(page.Records) != 2 {
		t.Fatalf("records = %d, want 2", len(page.Records))
	}
	for _, record := range page.Records {
		if record.Status != "completed" {
			t.Fatalf("record %s status = %q, want completed (the filtered status)", record.GenerationID, record.Status)
		}
	}
	if !page.Records[0].IsActive || page.Records[1].IsActive {
		t.Fatalf("IsActive must still distinguish current from historical: %+v", page.Records)
	}

	// Unfiltered and active-filtered reads keep the stored status.
	for _, filterStatus := range []string{"", "active"} {
		page, err := store.ListGenerationLifecycle(context.Background(), generation.LifecycleFilter{
			Status: filterStatus,
			Limit:  10,
		})
		if err != nil {
			t.Fatalf("ListGenerationLifecycle(%q) error = %v", filterStatus, err)
		}
		if got := page.Records[0].Status; got != "active" {
			t.Fatalf("filter %q: status = %q, want stored %q", filterStatus, got, "active")
		}
		if got := page.Records[1].Status; got != "superseded" {
			t.Fatalf("filter %q: status = %q, want stored %q", filterStatus, got, "superseded")
		}
	}
}

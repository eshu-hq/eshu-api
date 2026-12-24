// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package decisionsstore

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestDecisionStoreUpsertAndList(t *testing.T) {
	t.Parallel()

	database := newDecisionTestDB()
	store := NewDecisionStore(database)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Microsecond)
	d := ProjectionDecisionRow{
		DecisionID:        "d-1",
		DecisionType:      "project_workloads",
		RepositoryID:      "repository:r_payments",
		SourceRunID:       "run-001",
		WorkItemID:        "wi-001",
		Subject:           "repository:r_payments",
		ConfidenceScore:   0.9,
		ConfidenceReason:  "high confidence",
		ProvenanceSummary: map[string]any{"fact_count": 3},
		CreatedAt:         now,
	}

	if err := store.UpsertDecision(ctx, d); err != nil {
		t.Fatalf("UpsertDecision: %v", err)
	}

	rows, err := store.ListDecisions(ctx, DecisionFilter{
		RepositoryID: "repository:r_payments",
		SourceRunID:  "run-001",
		Limit:        100,
	})
	if err != nil {
		t.Fatalf("ListDecisions: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("len = %d, want 1", len(rows))
	}
	if rows[0].DecisionID != "d-1" {
		t.Errorf("DecisionID = %q", rows[0].DecisionID)
	}
	if rows[0].ConfidenceScore != 0.9 {
		t.Errorf("ConfidenceScore = %f", rows[0].ConfidenceScore)
	}
}

func TestDecisionStoreUpsertOverwrites(t *testing.T) {
	t.Parallel()

	database := newDecisionTestDB()
	store := NewDecisionStore(database)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Microsecond)
	d := ProjectionDecisionRow{
		DecisionID:        "d-upsert",
		DecisionType:      "project_workloads",
		RepositoryID:      "repository:r_api",
		SourceRunID:       "run-002",
		WorkItemID:        "wi-002",
		Subject:           "repository:r_api",
		ConfidenceScore:   0.6,
		ConfidenceReason:  "initial",
		ProvenanceSummary: map[string]any{},
		CreatedAt:         now,
	}

	if err := store.UpsertDecision(ctx, d); err != nil {
		t.Fatalf("first UpsertDecision: %v", err)
	}

	d.ConfidenceScore = 0.9
	d.ConfidenceReason = "updated"
	if err := store.UpsertDecision(ctx, d); err != nil {
		t.Fatalf("second UpsertDecision: %v", err)
	}

	rows, err := store.ListDecisions(ctx, DecisionFilter{
		RepositoryID: "repository:r_api",
		SourceRunID:  "run-002",
		Limit:        100,
	})
	if err != nil {
		t.Fatalf("ListDecisions: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("len = %d, want 1", len(rows))
	}
	if rows[0].ConfidenceScore != 0.9 {
		t.Errorf("ConfidenceScore = %f, want 0.9 after upsert", rows[0].ConfidenceScore)
	}
	if rows[0].ConfidenceReason != "updated" {
		t.Errorf("ConfidenceReason = %q, want updated", rows[0].ConfidenceReason)
	}
}

func TestDecisionStoreFilterByType(t *testing.T) {
	t.Parallel()

	database := newDecisionTestDB()
	store := NewDecisionStore(database)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, dt := range []string{"project_workloads", "project_entities"} {
		d := ProjectionDecisionRow{
			DecisionID:        "d-filter-" + dt,
			DecisionType:      dt,
			RepositoryID:      "repository:r_filter",
			SourceRunID:       "run-filter",
			WorkItemID:        "wi-filter-" + dt,
			Subject:           "repository:r_filter",
			ConfidenceScore:   0.7,
			ConfidenceReason:  "test",
			ProvenanceSummary: map[string]any{},
			CreatedAt:         now,
		}
		if err := store.UpsertDecision(ctx, d); err != nil {
			t.Fatalf("UpsertDecision(%s): %v", dt, err)
		}
	}

	dtype := "project_workloads"
	rows, err := store.ListDecisions(ctx, DecisionFilter{
		RepositoryID: "repository:r_filter",
		SourceRunID:  "run-filter",
		DecisionType: &dtype,
		Limit:        100,
	})
	if err != nil {
		t.Fatalf("ListDecisions: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("len = %d, want 1", len(rows))
	}
	if rows[0].DecisionType != "project_workloads" {
		t.Errorf("DecisionType = %q", rows[0].DecisionType)
	}
}

func TestDecisionStoreEvidenceInsertAndList(t *testing.T) {
	t.Parallel()

	database := newDecisionTestDB()
	store := NewDecisionStore(database)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Microsecond)
	factID := "fact-1"
	evidence := []ProjectionDecisionEvidenceRow{
		{
			EvidenceID:   "ev-1",
			DecisionID:   "d-ev-test",
			FactID:       &factID,
			EvidenceKind: "input",
			Detail:       map[string]any{"fact_type": "file_fact"},
			CreatedAt:    now,
		},
		{
			EvidenceID:   "ev-2",
			DecisionID:   "d-ev-test",
			FactID:       nil,
			EvidenceKind: "input",
			Detail:       map[string]any{"fact_type": "entity_fact"},
			CreatedAt:    now,
		},
	}

	if err := store.InsertEvidence(ctx, evidence); err != nil {
		t.Fatalf("InsertEvidence: %v", err)
	}

	rows, err := store.ListEvidence(ctx, "d-ev-test")
	if err != nil {
		t.Fatalf("ListEvidence: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("len = %d, want 2", len(rows))
	}
	if *rows[0].FactID != "fact-1" {
		t.Errorf("FactID = %q", *rows[0].FactID)
	}
	if rows[1].FactID != nil {
		t.Errorf("FactID should be nil for ev-2")
	}
}

func TestDecisionStoreEmptyEvidenceInsert(t *testing.T) {
	t.Parallel()

	database := newDecisionTestDB()
	store := NewDecisionStore(database)
	ctx := context.Background()

	// Should be a no-op, not an error.
	if err := store.InsertEvidence(ctx, nil); err != nil {
		t.Fatalf("InsertEvidence(nil): %v", err)
	}
}

func TestDecisionStoreListDecisionsDefaultLimit(t *testing.T) {
	t.Parallel()

	database := newDecisionTestDB()
	store := NewDecisionStore(database)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Microsecond)
	// Insert 3 decisions, request limit=0 should clamp to 1.
	for i := range 3 {
		d := ProjectionDecisionRow{
			DecisionID:        fmt.Sprintf("d-limit-%d", i),
			DecisionType:      "project_entities",
			RepositoryID:      "repository:r_limit",
			SourceRunID:       "run-limit",
			WorkItemID:        fmt.Sprintf("wi-limit-%d", i),
			Subject:           "repository:r_limit",
			ConfidenceScore:   0.6,
			ConfidenceReason:  "test",
			ProvenanceSummary: map[string]any{},
			CreatedAt:         now.Add(time.Duration(i) * time.Second),
		}
		if err := store.UpsertDecision(ctx, d); err != nil {
			t.Fatalf("UpsertDecision: %v", err)
		}
	}

	rows, err := store.ListDecisions(ctx, DecisionFilter{
		RepositoryID: "repository:r_limit",
		SourceRunID:  "run-limit",
		Limit:        0,
	})
	if err != nil {
		t.Fatalf("ListDecisions: %v", err)
	}
	if len(rows) != 1 {
		t.Errorf("len = %d, want 1 (limit clamped to 1)", len(rows))
	}
}

func TestDecisionStoreSchemaSQL(t *testing.T) {
	t.Parallel()

	sql := DecisionSchemaSQL()
	if !strings.Contains(sql, "CREATE TABLE IF NOT EXISTS projection_decisions") {
		t.Error("missing projection_decisions table")
	}
	if !strings.Contains(sql, "CREATE TABLE IF NOT EXISTS projection_decision_evidence") {
		t.Error("missing projection_decision_evidence table")
	}
	if !strings.Contains(sql, "projection_decisions_repo_run_idx") {
		t.Error("missing repo_run index")
	}
	if !strings.Contains(sql, "projection_decision_evidence_decision_idx") {
		t.Error("missing evidence decision index")
	}
}

// -- test helpers --

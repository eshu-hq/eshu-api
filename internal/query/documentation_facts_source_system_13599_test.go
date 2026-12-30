// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"database/sql/driver"
	"reflect"
	"strings"
	"testing"
)

// TestBuildDocumentationFactsFleetLateralPrunesSourceSystem13599 pins the
// #13599 Part A selector fix: when source_system is set on an unscoped
// documentation facts or search read, buildDocumentationFactsFleetLateralSQL
// prunes the outer ingestion_scopes subquery by ingestion_scopes.source_system
// and replaces the index-defeating OR predicate on fact_records with a direct
// fact_records.source_system equality check.
func TestBuildDocumentationFactsFleetLateralPrunesSourceSystem13599(t *testing.T) {
	t.Parallel()

	for _, sourceSystem := range []string{"github", "confluence", "git"} {
		t.Run(sourceSystem, func(t *testing.T) {
			t.Parallel()

			sqlText, args := buildDocumentationFactsSQL(documentationFactFilter{
				SourceSystem: sourceSystem,
				Limit:        2,
			})

			for _, want := range []string{
				"CROSS JOIN LATERAL",
				"ingestion_scopes.scope_kind IN ('documentation_source', 'documentation', 'repository')",
				"ingestion_scopes.source_system = $1",
				"fact_records.source_system = $1",
			} {
				if !strings.Contains(sqlText, want) {
					t.Fatalf("SQL missing %q:\n%s", want, sqlText)
				}
			}
			if strings.Contains(sqlText, "OR fact_records.payload->>'source_system'") {
				t.Fatalf("SQL still carries index-defeating OR payload source_system predicate:\n%s", sqlText)
			}
			wantArgs := []any{sourceSystem, 3, 3, 0}
			if !reflect.DeepEqual(args, wantArgs) {
				t.Fatalf("args = %#v, want %#v", args, wantArgs)
			}
		})
	}
}

func TestBuildDocumentationFactsFleetLateralWithoutSourceSystemDoesNotPruneScopeSource13599(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		filter documentationFactFilter
	}{
		{"text query only", documentationFactFilter{Query: "runbook", Limit: 5}},
		{"space_key only", documentationFactFilter{SpaceKey: "OPS", Limit: 5}},
		{"document_class only", documentationFactFilter{DocumentClass: "runbook", Limit: 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			sqlText, _ := buildDocumentationFactsSQL(tc.filter)
			if !strings.Contains(sqlText, "CROSS JOIN LATERAL") {
				t.Fatalf("expected fleet lateral SQL:\n%s", sqlText)
			}
			if strings.Contains(sqlText, "ingestion_scopes.source_system") {
				t.Fatalf("filter without source_system unexpectedly pruned ingestion_scopes.source_system:\n%s", sqlText)
			}
		})
	}
}

func TestContentReaderDocumentationFactsSourceSystemBehavioral13599(t *testing.T) {
	t.Parallel()

	t.Run("zero-row source_system returns empty page without scanning unpruned scopes", func(t *testing.T) {
		t.Parallel()

		db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{
			{
				columns: []string{"payload"},
				rows:    nil,
			},
		})
		model, err := NewContentReader(db).DocumentationFacts(context.Background(), documentationFactFilter{
			SourceSystem: "github",
			Limit:        2,
		})
		if err != nil {
			t.Fatalf("DocumentationFacts() error = %v", err)
		}
		if len(model.Facts) != 0 {
			t.Fatalf("len(Facts) = %d, want 0", len(model.Facts))
		}
		if len(recorder.queries) != 1 {
			t.Fatalf("queries = %d, want 1", len(recorder.queries))
		}
		if !strings.Contains(recorder.queries[0], "ingestion_scopes.source_system = $1") {
			t.Fatalf("dispatched query missing outer source_system prune:\n%s", recorder.queries[0])
		}
		if strings.Contains(recorder.queries[0], "OR fact_records.payload->>'source_system'") {
			t.Fatalf("dispatched query still carries OR payload predicate:\n%s", recorder.queries[0])
		}
	})

	t.Run("matching source_system decodes returned documentation fact rows", func(t *testing.T) {
		t.Parallel()

		db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{
			{
				columns: []string{"payload"},
				rows: [][]driver.Value{
					{[]byte(`{"fact_id":"f-1","fact_kind":"documentation_document","scope_id":"scope:conf-1","generation_id":"gen:1","source_system":"confluence","payload":{"document_id":"doc-1","title":"Runbook"}}`)},
				},
			},
		})
		model, err := NewContentReader(db).DocumentationFacts(context.Background(), documentationFactFilter{
			SourceSystem: "confluence",
			Limit:        2,
		})
		if err != nil {
			t.Fatalf("DocumentationFacts() error = %v", err)
		}
		if len(model.Facts) != 1 {
			t.Fatalf("len(Facts) = %d, want 1", len(model.Facts))
		}
		if got := model.Facts[0]["source_system"]; got != "confluence" {
			t.Fatalf("source_system = %#v, want confluence", got)
		}
		if len(recorder.queries) != 1 {
			t.Fatalf("queries = %d, want 1", len(recorder.queries))
		}
		if !strings.Contains(recorder.queries[0], "ingestion_scopes.source_system = $1") {
			t.Fatalf("dispatched query missing outer source_system prune:\n%s", recorder.queries[0])
		}
	})
}

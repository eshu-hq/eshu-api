// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codeshaping"
)

// TestDeadCodeCandidateRowsBindTheGrantInTheShippedSQL moved out of
// codequery/auth_scoped_code_dead_code_grant_test.go at the #6060
// CodeHandler move: it drives the real root *ContentReader over a recording
// SQL fake, which cannot move to codequery without recreating ContentReader
// there.
func TestDeadCodeCandidateRowsBindTheGrantInTheShippedSQL(t *testing.T) {
	t.Parallel()

	t.Run("scoped", func(t *testing.T) {
		t.Parallel()

		db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{{
			columns: []string{
				"entity_id", "entity_name", "entity_type", "repo_id", "relative_path",
				"language", "start_line", "end_line", "metadata",
			},
		}})
		reader := NewContentReader(db)
		if _, err := reader.DeadCodeCandidateRows(context.Background(), codeshaping.DeadCodeCandidateQuery{
			Label:                "Function",
			Limit:                10,
			AllowedRepositoryIDs: []string{codeGrantGrantedRepo},
		}); err != nil {
			t.Fatalf("DeadCodeCandidateRows() error = %v, want nil", err)
		}
		if len(recorder.queries) != 1 {
			t.Fatalf("query count = %d, want 1", len(recorder.queries))
		}
		if want := "AND repo_id = ANY($"; !strings.Contains(recorder.queries[0], want) {
			t.Fatalf("candidate SQL is missing %q; a scoped caller's grant is bound but never applied:\n%s", want, recorder.queries[0])
		}
		if strings.Contains(recorder.queries[0], "($1 = '' OR") || strings.Contains(recorder.queries[0], "= '' OR") {
			t.Fatalf("candidate SQL must omit empty optional OR predicates so generic plans stay indexable:\n%s", recorder.queries[0])
		}
		// The grant argument must land ahead of LIMIT/OFFSET.
		bound := fmt.Sprintf("%s", recorder.args[0][1])
		if !strings.Contains(bound, codeGrantGrantedRepo) {
			t.Fatalf("grant argument = %q, want the encoded Postgres array carrying %q", bound, codeGrantGrantedRepo)
		}
	})

	t.Run("unscoped", func(t *testing.T) {
		t.Parallel()

		db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{{
			columns: []string{
				"entity_id", "entity_name", "entity_type", "repo_id", "relative_path",
				"language", "start_line", "end_line", "metadata",
			},
		}})
		reader := NewContentReader(db)
		if _, err := reader.DeadCodeCandidateRows(context.Background(), codeshaping.DeadCodeCandidateQuery{
			Label: "Function",
			Limit: 10,
		}); err != nil {
			t.Fatalf("DeadCodeCandidateRows() error = %v, want nil", err)
		}
		if strings.Contains(recorder.queries[0], "ANY(") {
			t.Fatalf("unscoped candidate SQL gained a grant clause:\n%s", recorder.queries[0])
		}
		if strings.Contains(recorder.queries[0], "= '' OR") {
			t.Fatalf("unscoped candidate SQL must omit empty OR predicates:\n%s", recorder.queries[0])
		}
		if got, want := len(recorder.args[0]), 3; got != want {
			t.Fatalf("argument count = %d, want %d for an unscoped scan (entity_type, limit, offset)", got, want)
		}
	})

	t.Run("all_8_filter_combinations_exact_placeholders_930", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name        string
			repoID      string
			language    string
			grants      []string
			wantClauses []string
			wantLimit   string
			wantArgCnt  int
		}{
			{"none", "", "", nil, []string{"entity_type = $1"}, "LIMIT $2 OFFSET $3", 3},
			{"grant_only", "", "", []string{"r1"}, []string{"entity_type = $1", "repo_id = ANY($2)"}, "LIMIT $3 OFFSET $4", 4},
			{"lang_only", "", "Go", nil, []string{"entity_type = $1", "lower(coalesce(language, '')) = $2"}, "LIMIT $3 OFFSET $4", 4},
			{"lang_and_grant", "", "Go", []string{"r1"}, []string{"entity_type = $1", "lower(coalesce(language, '')) = $2", "repo_id = ANY($3)"}, "LIMIT $4 OFFSET $5", 5},
			{"repo_only", "repo-1", "", nil, []string{"repo_id = $1", "entity_type = $2"}, "LIMIT $3 OFFSET $4", 4},
			{"repo_and_grant", "repo-1", "", []string{"r1"}, []string{"repo_id = $1", "entity_type = $2", "repo_id = ANY($3)"}, "LIMIT $4 OFFSET $5", 5},
			{"repo_and_lang", "repo-1", "Go", nil, []string{"repo_id = $1", "entity_type = $2", "lower(coalesce(language, '')) = $3"}, "LIMIT $4 OFFSET $5", 5},
			{"all_three", "repo-1", "Go", []string{"r1"}, []string{"repo_id = $1", "entity_type = $2", "lower(coalesce(language, '')) = $3", "repo_id = ANY($4)"}, "LIMIT $5 OFFSET $6", 6},
		}

		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{{
					columns: []string{
						"entity_id", "entity_name", "entity_type", "repo_id", "relative_path",
						"language", "start_line", "end_line", "metadata",
					},
				}})
				_, err := NewContentReader(db).DeadCodeCandidateRows(context.Background(), codeshaping.DeadCodeCandidateQuery{
					RepoID:               tc.repoID,
					Language:             tc.language,
					Label:                "Function",
					Limit:                25,
					Offset:               5,
					AllowedRepositoryIDs: tc.grants,
				})
				if err != nil {
					t.Fatalf("DeadCodeCandidateRows() error = %v", err)
				}
				sqlText := recorder.queries[0]
				if strings.Contains(sqlText, "= '' OR") {
					t.Fatalf("SQL must not contain empty-string OR guard:\n%s", sqlText)
				}
				for _, want := range append(tc.wantClauses, tc.wantLimit) {
					if !strings.Contains(sqlText, want) {
						t.Fatalf("SQL missing %q:\n%s", want, sqlText)
					}
				}
				if got := len(recorder.args[0]); got != tc.wantArgCnt {
					t.Fatalf("args count = %d, want %d: %#v", got, tc.wantArgCnt, recorder.args[0])
				}
			})
		}
	})
}

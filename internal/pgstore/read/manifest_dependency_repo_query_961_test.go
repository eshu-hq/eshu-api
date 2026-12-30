// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgread

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

const repoIDPredicateSubstr = "fact.payload->>'repo_id' = split_part(regexp_replace($1::text, '^git-repository-scope:', ''), '@', 1)"

type recordedManifestCall struct {
	query string
	args  []any
}

type recordingManifestQueryer struct {
	calls        []recordedManifestCall
	deltaTargets [][]any
}

func (r *recordingManifestQueryer) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, errors.New("unexpected write")
}

func (r *recordingManifestQueryer) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	r.calls = append(r.calls, recordedManifestCall{query: query, args: append([]any(nil), args...)})
	if query == deltaOverlayTargetsQuery && len(r.deltaTargets) > 0 {
		return &sliceRows{rows: r.deltaTargets}, nil
	}
	return &sliceRows{}, nil
}

func (r *recordingManifestQueryer) QueryRowContext(_ context.Context, query string, args ...any) db.Row {
	r.calls = append(r.calls, recordedManifestCall{query: query, args: append([]any(nil), args...)})
	return emptyManifestRow{}
}

func (r *recordingManifestQueryer) BeginReadOnlyRepeatableRead(context.Context) (db.Transaction, error) {
	return r, nil
}

func (*recordingManifestQueryer) Commit() error   { return nil }
func (*recordingManifestQueryer) Rollback() error { return nil }

type emptyManifestRow struct{}

func (emptyManifestRow) Scan(dest ...any) error {
	if len(dest) == 3 {
		if s, ok := dest[0].(*string); ok {
			*s = ""
		}
		if s, ok := dest[1].(*string); ok {
			*s = ""
		}
		if nt, ok := dest[2].(*sql.NullTime); ok {
			*nt = sql.NullTime{}
		}
		return nil
	}
	return sql.ErrNoRows
}

type sliceRows struct {
	rows [][]any
	idx  int
}

func (s *sliceRows) Next() bool {
	if s.idx >= len(s.rows) {
		return false
	}
	s.idx++
	return true
}

func (s *sliceRows) Scan(dest ...any) error {
	row := s.rows[s.idx-1]
	for i := range dest {
		switch ptr := dest[i].(type) {
		case *string:
			*ptr, _ = row[i].(string)
		case *time.Time:
			*ptr, _ = row[i].(time.Time)
		}
	}
	return nil
}

func (*sliceRows) Err() error   { return nil }
func (*sliceRows) Close() error { return nil }

func TestRepositoryManifestDependencyQuerySelection961(t *testing.T) {
	t.Parallel()

	canon := repositoryManifestDependencyQuery("git-repository-scope:repository:r_example")
	if canon != listActiveRepositoryManifestDependencyFactsByRepoIDQuery {
		t.Fatalf("canonical scope did not select repo_id-anchored query")
	}
	if !strings.Contains(canon, repoIDPredicateSubstr) {
		t.Fatalf("canonical query missing leading payload->>'repo_id' predicate:\n%s", canon)
	}
	if got := manifestDependencyReadLabel(canon); got != manifestDependencyReadRepository {
		t.Fatalf("canonical query label = %q, want %q", got, manifestDependencyReadRepository)
	}
	base, err := deriveDeltaOverlayBaseQuery(canon, repositoryManifestDeltaOverlayScopeParam)
	if err != nil {
		t.Fatalf("deriveDeltaOverlayBaseQuery(canonical): %v", err)
	}
	if !strings.Contains(base, repoIDPredicateSubstr) {
		t.Fatalf("derived base query dropped payload->>'repo_id' predicate:\n%s", base)
	}

	for _, legacyScope := range []string{"repo-manifest-full", "git-repository-scope:org/repo"} {
		if got := repositoryManifestDependencyQuery(legacyScope); got != listActiveRepositoryManifestDependencyFactsQuery {
			t.Fatalf("scope %q did not preserve scope-only query", legacyScope)
		}
	}
}

func TestListActiveRepositoryManifestDependencyFactsWiring961(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		scopeID        string
		staticSnapshot bool
		withDeltaBase  bool
		wantRepoIDPred bool
	}{
		{
			name:           "canonical_with_delta_base",
			scopeID:        "git-repository-scope:repository:r_example",
			withDeltaBase:  true,
			wantRepoIDPred: true,
		},
		{
			name:           "canonical_ref_scoped",
			scopeID:        "git-repository-scope:repository:r_example@main",
			wantRepoIDPred: true,
		},
		{
			name:           "canonical_impact_static_snapshot",
			scopeID:        "git-repository-scope:repository:r_example",
			staticSnapshot: true,
			withDeltaBase:  true,
			wantRepoIDPred: true,
		},
		{
			name:           "non_canonical_git_scope",
			scopeID:        "git-repository-scope:org/repo",
			wantRepoIDPred: false,
		},
		{
			name:           "legacy_bare_scope",
			scopeID:        "repo-manifest-full",
			wantRepoIDPred: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := &recordingManifestQueryer{}
			if tc.withDeltaBase {
				rec.deltaTargets = [][]any{{
					tc.scopeID, "gen-delta-2", "sha-base-1", "sha-base-1",
					`["gen-base-1"]`,
				}}
			}
			store := NewFactStore(rec)
			store.impactStaticSnapshot = tc.staticSnapshot
			if _, _, _, err := store.ListActiveRepositoryManifestDependencyFacts(
				context.Background(), tc.scopeID, nil, "", 11, false,
			); err != nil {
				t.Fatalf("ListActiveRepositoryManifestDependencyFacts: %v", err)
			}

			var factQueries []string
			for _, c := range rec.calls {
				if strings.Contains(c.query, "FROM fact_records AS fact") {
					factQueries = append(factQueries, c.query)
				}
			}
			wantCount := 1
			if tc.withDeltaBase {
				wantCount = 2
			}
			if len(factQueries) != wantCount {
				t.Fatalf("fact query count = %d, want %d", len(factQueries), wantCount)
			}
			wantRaw := listActiveRepositoryManifestDependencyFactsQuery
			if tc.wantRepoIDPred {
				wantRaw = listActiveRepositoryManifestDependencyFactsByRepoIDQuery
			}
			wantActive, wantBase, err := store.prepareRepositoryManifestQueries(wantRaw)
			if err != nil {
				t.Fatalf("prepareRepositoryManifestQueries: %v", err)
			}
			if factQueries[0] != wantActive {
				t.Fatalf("active query mismatch:\ngot:\n%s\nwant:\n%s", factQueries[0], wantActive)
			}
			if !strings.Contains(factQueries[0], "AND scope.active_generation_id = fact.generation_id") || strings.Contains(factQueries[0], "active_delta") {
				t.Fatalf("active query missing active_generation_id join or unexpectedly contains active_delta:\n%s", factQueries[0])
			}
			if tc.withDeltaBase {
				if factQueries[1] != wantBase {
					t.Fatalf("base query mismatch:\ngot:\n%s\nwant:\n%s", factQueries[1], wantBase)
				}
				if !strings.Contains(factQueries[1], "active_delta") || !strings.Contains(factQueries[1], "fact.generation_id = ANY($6::text[])") {
					t.Fatalf("base query missing active_delta/ANY($6) rewrite:\n%s", factQueries[1])
				}
			}
			for i, q := range factQueries {
				if got := strings.Contains(q, repoIDPredicateSubstr); got != tc.wantRepoIDPred {
					t.Fatalf("query[%d] has repo_id predicate = %v, want %v:\n%s", i, got, tc.wantRepoIDPred, q)
				}
				if tc.staticSnapshot && !strings.Contains(q, "fact.scope_id NOT LIKE 'image://derived/%'") {
					t.Fatalf("query[%d] missing static snapshot predicate:\n%s", i, q)
				}
			}
		})
	}
}

func TestListActivePackageManifestDependencyFactsByScopesWiring961(t *testing.T) {
	t.Parallel()

	scopes := []string{
		"git-repository-scope:repository:r_example",
		"git-repository-scope:repository:r_example@main",
		"git-repository-scope:org/repo",
		"repo-manifest-full",
	}
	rec := &recordingManifestQueryer{
		deltaTargets: [][]any{
			{"git-repository-scope:repository:r_example", "gen-d1", "sha-b1", "sha-b1", `["gen-b1"]`},
			{"repo-manifest-full", "gen-d2", "sha-b2", "sha-b2", `["gen-b2"]`},
		},
	}
	store := NewFactStore(rec)
	if _, err := store.ListActivePackageManifestDependencyFactsByScopes(context.Background(), scopes); err != nil {
		t.Fatalf("ListActivePackageManifestDependencyFactsByScopes: %v", err)
	}

	seen := make(map[string][]string)
	for _, c := range rec.calls {
		if !strings.Contains(c.query, "FROM fact_records AS fact") {
			continue
		}
		var scopeArg string
		for _, arg := range c.args {
			if s, ok := arg.(string); ok && (strings.HasPrefix(s, "git-repository-scope:") || s == "repo-manifest-full") {
				scopeArg = s
				break
			}
		}
		if scopeArg == "" {
			t.Fatalf("missing scope arg in call args: %#v", c.args)
		}
		seen[scopeArg] = append(seen[scopeArg], c.query)
	}

	legacyActive, legacyBase, err := store.prepareRepositoryManifestQueries(listActiveRepositoryManifestDependencyFactsQuery)
	if err != nil {
		t.Fatalf("prepareRepositoryManifestQueries(legacy): %v", err)
	}
	canonActive, canonBase, err := store.prepareRepositoryManifestQueries(listActiveRepositoryManifestDependencyFactsByRepoIDQuery)
	if err != nil {
		t.Fatalf("prepareRepositoryManifestQueries(canon): %v", err)
	}

	want := map[string]struct {
		calls      int
		wantRepoID bool
		activeSQL  string
		baseSQL    string
	}{
		"git-repository-scope:repository:r_example":      {calls: 2, wantRepoID: true, activeSQL: canonActive, baseSQL: canonBase},
		"git-repository-scope:repository:r_example@main": {calls: 1, wantRepoID: true, activeSQL: canonActive},
		"git-repository-scope:org/repo":                  {calls: 1, wantRepoID: false, activeSQL: legacyActive},
		"repo-manifest-full":                             {calls: 2, wantRepoID: false, activeSQL: legacyActive, baseSQL: legacyBase},
	}
	for scope, exp := range want {
		got := seen[scope]
		if len(got) != exp.calls {
			t.Fatalf("scope %q query calls = %d, want %d", scope, len(got), exp.calls)
		}
		if got[0] != exp.activeSQL {
			t.Fatalf("scope %q active query mismatch:\ngot:\n%s\nwant:\n%s", scope, got[0], exp.activeSQL)
		}
		if !strings.Contains(got[0], "AND scope.active_generation_id = fact.generation_id") || strings.Contains(got[0], "active_delta") {
			t.Fatalf("scope %q active query has wrong shape:\n%s", scope, got[0])
		}
		if exp.calls == 2 {
			if got[1] != exp.baseSQL {
				t.Fatalf("scope %q base query mismatch:\ngot:\n%s\nwant:\n%s", scope, got[1], exp.baseSQL)
			}
			if !strings.Contains(got[1], "active_delta") || !strings.Contains(got[1], "fact.generation_id = ANY($6::text[])") {
				t.Fatalf("scope %q base query missing active_delta/ANY($6):\n%s", scope, got[1])
			}
		}
		for i, q := range got {
			if hasRepoID := strings.Contains(q, repoIDPredicateSubstr); hasRepoID != exp.wantRepoID {
				t.Fatalf("scope %q call[%d] hasRepoID = %v, want %v", scope, i, hasRepoID, exp.wantRepoID)
			}
		}
	}
}

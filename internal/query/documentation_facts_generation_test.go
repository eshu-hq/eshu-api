// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"database/sql/driver"
	"encoding/json"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// #7128: GET /api/v0/documentation/facts and MCP list_documentation_facts share
// buildDocumentationFactsSQL. With no generation_id the read must bind to the
// scope's active generation instead of every retained generation.

func TestBuildDocumentationFactsSQLBindsActiveGenerationByDefault(t *testing.T) {
	t.Parallel()

	query, args := buildDocumentationFactsSQL(documentationFactFilter{
		FactKind: "documentation_section",
		ScopeID:  "docs-scope",
		Limit:    10,
	})

	want := "fact_records.generation_id = (SELECT active_generation_id FROM ingestion_scopes WHERE scope_id = $2)"
	if !strings.Contains(query, want) {
		t.Fatalf("default read must bind the active generation with %q, got:\n%s", want, query)
	}
	// The scalar subquery reuses the scope_id parameter: no extra bind value.
	if got, wantArgs := args[:2], []any{"documentation_section", "docs-scope"}; !equalDocumentationAnySlice(got, wantArgs) {
		t.Fatalf("args = %#v, want prefix %#v", args, wantArgs)
	}
	if got, want := len(args), 4; got != want {
		t.Fatalf("len(args) = %d, want %d (kind, scope, limit, offset): %#v", got, want, args)
	}
}

func TestBuildDocumentationFactsSQLKeepsExplicitGeneration(t *testing.T) {
	t.Parallel()

	query, args := buildDocumentationFactsSQL(documentationFactFilter{
		FactKind:     "documentation_section",
		ScopeID:      "docs-scope",
		GenerationID: "gen-old",
		Limit:        10,
	})

	if !strings.Contains(query, "fact_records.generation_id = $3") {
		t.Fatalf("explicit generation must stay a parameter equality, got:\n%s", query)
	}
	if strings.Contains(query, "SELECT active_generation_id") || strings.Contains(query, "active_generation_id") {
		t.Fatalf("explicit generation must not add an active binding, got:\n%s", query)
	}
	if got := args[2]; got != "gen-old" {
		t.Fatalf("args[2] = %#v, want gen-old", got)
	}
}

func TestDocumentationFactBindingFormForEveryFilterClass(t *testing.T) {
	t.Parallel()

	grantScope := []string{"scope-a"}
	grantRepo := []string{"repository:r_1"}
	for _, tc := range []struct {
		name   string
		filter documentationFactFilter
		want   string
	}{
		// scope_id reads: scalar subquery, whatever else is set.
		{"scope only", documentationFactFilter{ScopeID: "s"}, "active_scope"},
		{"scope with blank generation", documentationFactFilter{ScopeID: "s", GenerationID: "  "}, "active_scope"},
		{"scope with kind", documentationFactFilter{ScopeID: "s", FactKind: "documentation_source"}, "active_scope"},
		{"scope with payload filters", documentationFactFilter{ScopeID: "s", SourceID: "x", Query: "q"}, "active_scope"},
		{"scope with scoped token", documentationFactFilter{ScopeID: "s", AllowedScopeIDs: grantScope}, "active_scope"},
		{"scope with repo grant", documentationFactFilter{ScopeID: "s", AllowedRepositoryIDs: grantRepo}, "active_scope"},
		// explicit generation: the exact read, with or without a scope or grant.
		{"explicit", documentationFactFilter{ScopeID: "s", GenerationID: "g"}, "explicit"},
		{"explicit without scope", documentationFactFilter{SourceID: "src", GenerationID: "g"}, "explicit"},
		{"explicit with scoped token", documentationFactFilter{ScopeID: "s", GenerationID: "g", AllowedScopeIDs: grantScope}, "explicit"},
		{"explicit kind-only", documentationFactFilter{FactKind: "documentation_source", GenerationID: "g"}, "explicit"},
		// anchor-only reads with a selective predicate: INNER JOIN.
		{"repo", documentationFactFilter{Repository: "repository:r_1"}, "active_join"},
		{"target", documentationFactFilter{TargetKind: "service", TargetID: "svc"}, "active_join"},
		{"service", documentationFactFilter{ServiceID: "svc"}, "active_join"},
		{"source id", documentationFactFilter{SourceID: "src"}, "active_join"},
		{"document id", documentationFactFilter{DocumentID: "doc"}, "active_join"},
		{"section id", documentationFactFilter{SectionID: "sec"}, "active_join"},
		{"blank scope with source id", documentationFactFilter{ScopeID: "  ", SourceID: "src"}, "active_join"},
		{"source kind with source id", documentationFactFilter{FactKind: "documentation_source", SourceID: "src"}, "active_join"},
		{"source kind with text", documentationFactFilter{FactKind: "documentation_source", Query: "q"}, "active_join"},
		{"source kind with repo", documentationFactFilter{FactKind: "documentation_source", Repository: "repository:r_1"}, "active_join"},
		// kind-only source page, no scoped token: per-row PK probe.
		{"source kind alone", documentationFactFilter{FactKind: "documentation_source"}, "active_probe"},
		{"source kind blank scope", documentationFactFilter{FactKind: "documentation_source", ScopeID: "  "}, "active_probe"},
		{"source kind with cursor and limit", documentationFactFilter{FactKind: "documentation_source", Limit: 10, Offset: 20}, "active_probe"},
		// scoped tokens need the scope payload, so they always join.
		{"source kind with scope grant", documentationFactFilter{FactKind: "documentation_source", AllowedScopeIDs: grantScope}, "active_join"},
		{"source kind with repo grant", documentationFactFilter{FactKind: "documentation_source", AllowedRepositoryIDs: grantRepo}, "active_join"},
		{"repo with scope grant", documentationFactFilter{Repository: "repository:r_1", AllowedScopeIDs: grantScope}, "active_join"},
		{"blank grant does not count", documentationFactFilter{FactKind: "documentation_source", AllowedScopeIDs: []string{"  "}}, "active_probe"},
	} {
		if got := documentationFactBindingForm(tc.filter); got != tc.want {
			t.Errorf("%s: binding form = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestDocumentationFactsSQLFollowsBindingForm pins that the builder derives its
// SQL from documentationFactBindingForm and from nothing else, for every form.
func TestDocumentationFactsSQLFollowsBindingForm(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name         string
		filter       documentationFactFilter
		wantContains []string
		wantAbsent   []string
	}{
		{
			name:         "active_scope",
			filter:       documentationFactFilter{ScopeID: "s", Limit: 5},
			wantContains: []string{"(SELECT active_generation_id FROM ingestion_scopes WHERE scope_id = $"},
			wantAbsent:   []string{"JOIN ingestion_scopes", "SELECT s.active_generation_id"},
		},
		{
			name:         "active_join",
			filter:       documentationFactFilter{SourceID: "src", Limit: 5},
			wantContains: []string{"\nJOIN ingestion_scopes ON ingestion_scopes.scope_id = fact_records.scope_id AND ingestion_scopes.active_generation_id = fact_records.generation_id"},
			wantAbsent:   []string{"LEFT JOIN", "SELECT s.active_generation_id", "SELECT active_generation_id"},
		},
		{
			name:         "active_probe",
			filter:       documentationFactFilter{FactKind: "documentation_source", Limit: 5},
			wantContains: []string{"(SELECT s.active_generation_id FROM ingestion_scopes s WHERE s.scope_id = fact_records.scope_id) = fact_records.generation_id"},
			wantAbsent:   []string{"JOIN ingestion_scopes"},
		},
		{
			name:         "explicit",
			filter:       documentationFactFilter{ScopeID: "s", GenerationID: "g", Limit: 5},
			wantContains: []string{"fact_records.generation_id = $"},
			wantAbsent:   []string{"active_generation_id", "JOIN ingestion_scopes"},
		},
	} {
		query, _ := buildDocumentationFactsSQL(tc.filter)
		for _, fragment := range tc.wantContains {
			if !strings.Contains(query, fragment) {
				t.Errorf("%s: SQL missing %q:\n%s", tc.name, fragment, query)
			}
		}
		for _, fragment := range tc.wantAbsent {
			if strings.Contains(query, fragment) {
				t.Errorf("%s: SQL must not contain %q:\n%s", tc.name, fragment, query)
			}
		}
	}
}

func TestBuildDocumentationFactsSQLAnchorOnlyJoinsActiveGeneration(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		filter       documentationFactFilter
		wantBranches int
	}{
		{documentationFactFilter{Repository: "repository:r_1", SourceID: "doc-source:git:repository:r_1", Limit: 10}, 4},
		{documentationFactFilter{Repository: "repository:r_1", Limit: 10, AllowedScopeIDs: []string{"scope-a"}}, 4},
		{documentationFactFilter{SourceID: "doc-source:git:repository:r_1", Limit: 10, AllowedScopeIDs: []string{"scope-a"}}, 1},
	} {
		query, _ := buildDocumentationFactsSQL(tc.filter)
		branches := strings.Split(query, "UNION ALL")
		if len(branches) != tc.wantBranches || strings.Contains(query, "LEFT JOIN") {
			t.Fatalf("branches=%d (want %d), has LEFT JOIN=%v:\n%s", len(branches), tc.wantBranches, strings.Contains(query, "LEFT JOIN"), query)
		}
		for i, branch := range branches {
			assertDocumentationFactsActiveBindingWithoutScope(t, branch)
			if got := strings.Count(branch, "JOIN ingestion_scopes"); got != 1 {
				t.Fatalf("branch %d must join ingestion_scopes exactly once, got %d:\n%s", i, got, branch)
			}
		}
	}
}

func TestBuildDocumentationFactsSQLProbeFormKeepsOrderedEarlyStop(t *testing.T) {
	t.Parallel()

	// fact_kind=source with nothing else is served by an ordered scan of the
	// documentation_source partial index that stops after LIMIT rows. A join
	// would replace it with a sort of every source row (measured on QA in
	// (#7128), so this read probes the scope by
	// primary key per candidate row instead.
	query, _ := buildDocumentationFactsSQL(documentationFactFilter{
		FactKind: "documentation_source",
		Limit:    10,
	})
	if !strings.Contains(query, "SELECT s.active_generation_id FROM ingestion_scopes s") ||
		!strings.Contains(query, "= fact_records.generation_id") {
		t.Fatalf("kind-only read must bind the active generation, got:\n%s", query)
	}
	if strings.Contains(query, "JOIN ingestion_scopes") {
		t.Fatalf("kind-only read must not join ingestion_scopes, got:\n%s", query)
	}

	// The same read under a scoped token needs the scope payload for the
	// authorization predicates, so it takes the single INNER JOIN.
	scoped, _ := buildDocumentationFactsSQL(documentationFactFilter{
		FactKind:        "documentation_source",
		Limit:           10,
		AllowedScopeIDs: []string{"scope-a"},
	})
	if got := strings.Count(scoped, "JOIN ingestion_scopes"); got != 1 || strings.Contains(scoped, "LEFT JOIN") {
		t.Fatalf("scoped kind-only read must INNER JOIN ingestion_scopes once, got:\n%s", scoped)
	}
}

func TestBuildDocumentationFactsSQLInlinesOnlyTheSourceKindLiteral(t *testing.T) {
	t.Parallel()

	// A generic plan cannot prove the documentation_source partial index
	// predicate from `fact_kind = $n`, so the source page uses the constant.
	query, args := buildDocumentationFactsSQL(documentationFactFilter{FactKind: "documentation_source", Limit: 10})
	if !strings.Contains(query, "fact_records.fact_kind = 'documentation_source'") {
		t.Fatalf("source page must inline its kind literal, got:\n%s", query)
	}
	if len(args) != 2 {
		t.Fatalf("args = %#v, want only limit and offset", args)
	}
	other, otherArgs := buildDocumentationFactsSQL(documentationFactFilter{FactKind: "documentation_section", ScopeID: "s", Limit: 10})
	if !strings.Contains(other, "fact_records.fact_kind = $1") || otherArgs[0] != "documentation_section" {
		t.Fatalf("other kinds must stay parameters, got:\n%s\n%#v", other, otherArgs)
	}
}

func TestBuildDocumentationFactsSQLScopedTokenWithScopeStillBindsActive(t *testing.T) {
	t.Parallel()

	query, _ := buildDocumentationFactsSQL(documentationFactFilter{
		ScopeID:         "docs-scope",
		Limit:           10,
		AllowedScopeIDs: []string{"docs-scope"},
	})
	if !strings.Contains(query, "SELECT active_generation_id FROM ingestion_scopes WHERE scope_id = $") {
		t.Fatalf("scope read under a scoped token must bind the active generation, got:\n%s", query)
	}
}

func TestBuildDocumentationFactsSQLExplicitGenerationWithoutScopeKeepsUnboundRead(t *testing.T) {
	t.Parallel()

	query, _ := buildDocumentationFactsSQL(documentationFactFilter{
		SourceID:     "doc-source:git:repository:r_1",
		GenerationID: "gen-old",
		Limit:        10,
	})
	if strings.Contains(query, "active_generation_id") {
		t.Fatalf("explicit generation must not bind the active generation, got:\n%s", query)
	}
	if !strings.Contains(query, "fact_records.generation_id = $") {
		t.Fatalf("explicit generation predicate missing:\n%s", query)
	}
}

// assertDocumentationFactsActiveBindingWithoutScope asserts an anchor-only read
// restricts rows to each scope's active generation through ingestion_scopes.
func assertDocumentationFactsActiveBindingWithoutScope(t *testing.T, query string) {
	t.Helper()
	if !strings.Contains(query, "ingestion_scopes.active_generation_id = fact_records.generation_id") &&
		!strings.Contains(query, "s.active_generation_id = fact_records.generation_id") {
		t.Fatalf("anchor-only read must bind rows to the scope's active generation, got:\n%s", query)
	}
}

// --- read model (ContentReader) ------------------------------------------------

func factRowJSON(generationID string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"fact_id":       "fact:1",
		"fact_kind":     "documentation_document",
		"scope_id":      "docs-scope",
		"generation_id": generationID,
		"payload":       map[string]any{"document_id": "doc:1"},
	})
	return raw
}

func TestContentReaderDocumentationFactsActiveScopeLabelsBoundGenerationWithoutExtraRead(t *testing.T) {
	t.Parallel()

	// One queued result: a second query would fail the fake driver.
	db := openContentReaderTestDB(t, []contentReaderQueryResult{{
		columns:       []string{"payload"},
		rows:          [][]driver.Value{{factRowJSON("gen-active")}},
		queryContains: []string{"SELECT active_generation_id FROM ingestion_scopes"},
	}})
	got, err := NewContentReader(db).DocumentationFacts(t.Context(), documentationFactFilter{
		ScopeID: "docs-scope",
		Limit:   10,
	})
	if err != nil {
		t.Fatalf("DocumentationFacts() error = %v", err)
	}
	if got.Binding.GenerationID != "gen-active" || !got.Binding.IsActive {
		t.Fatalf("Binding = %#v, want active gen-active", got.Binding)
	}
	if got.EmptyReason != "" || got.Freshness.State != "" {
		t.Fatalf("non-empty page must carry no empty reason or freshness override, got %#v", got)
	}
}

func TestContentReaderDocumentationFactsAnchorOnlyIsActiveByConstruction(t *testing.T) {
	t.Parallel()

	db := openContentReaderTestDB(t, []contentReaderQueryResult{
		unresolvedDocRepoScopeResult(),
		{
			columns: []string{"payload"},
			rows:    [][]driver.Value{{factRowJSON("gen-a")}},
		},
	})
	got, err := NewContentReader(db).DocumentationFacts(t.Context(), documentationFactFilter{
		Repository: "repository:r_1",
		Limit:      10,
	})
	if err != nil {
		t.Fatalf("DocumentationFacts() error = %v", err)
	}
	if got.Binding.GenerationID != "" || !got.Binding.IsActive {
		t.Fatalf("Binding = %#v, want empty generation and is_active", got.Binding)
	}
}

func TestContentReaderDocumentationFactsEmptyScopeExplainsScopeState(t *testing.T) {
	t.Parallel()

	activeGen := driver.Value("gen-active")
	for _, tc := range []struct {
		name          string
		diagnostic    contentReaderQueryResult
		wantReason    string
		wantFreshness querycontract.FreshnessState
		wantCause     querycontract.FreshnessCause
		wantGen       string
		wantActive    bool
	}{
		{
			name: "scope not found",
			diagnostic: contentReaderQueryResult{
				columns: []string{"status", "active_generation_id"},
			},
			wantReason: "scope_not_found",
		},
		{
			name: "failed scope has no active generation",
			diagnostic: contentReaderQueryResult{
				columns: []string{"status", "active_generation_id"},
				rows:    [][]driver.Value{{"failed", nil}},
			},
			wantReason:    "no_active_generation",
			wantFreshness: querycontract.FreshnessUnavailable,
			wantCause:     querycontract.FreshnessCauseDeadLetteredDomain,
		},
		{
			name: "pending scope has no active generation",
			diagnostic: contentReaderQueryResult{
				columns: []string{"status", "active_generation_id"},
				rows:    [][]driver.Value{{"pending", nil}},
			},
			wantReason:    "no_active_generation",
			wantFreshness: querycontract.FreshnessBuilding,
			wantCause:     querycontract.FreshnessCausePendingRepoGeneration,
		},
		{
			name: "active generation with no matching facts",
			diagnostic: contentReaderQueryResult{
				columns: []string{"status", "active_generation_id"},
				rows:    [][]driver.Value{{"active", activeGen}},
			},
			wantReason: "no_rows",
			wantGen:    "gen-active",
			wantActive: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tc.diagnostic.queryContains = []string{"FROM ingestion_scopes", "scope_id = $1"}
			tc.diagnostic.wantArgs = []driver.Value{"docs-scope"}
			db := openContentReaderTestDB(t, []contentReaderQueryResult{
				{columns: []string{"payload"}},
				tc.diagnostic,
			})
			got, err := NewContentReader(db).DocumentationFacts(t.Context(), documentationFactFilter{
				ScopeID: "docs-scope",
				Limit:   10,
			})
			if err != nil {
				t.Fatalf("DocumentationFacts() error = %v", err)
			}
			if got.EmptyReason != tc.wantReason {
				t.Fatalf("EmptyReason = %q, want %q", got.EmptyReason, tc.wantReason)
			}
			if got.Freshness.State != tc.wantFreshness || got.Freshness.Cause != tc.wantCause {
				t.Fatalf("Freshness = %#v, want state %q cause %q", got.Freshness, tc.wantFreshness, tc.wantCause)
			}
			if tc.wantFreshness != "" && got.Freshness.Detail == "" {
				t.Fatalf("a non-fresh page must explain itself in Freshness.Detail, got %#v", got.Freshness)
			}
			if got.Binding.GenerationID != tc.wantGen || got.Binding.IsActive != tc.wantActive {
				t.Fatalf("Binding = %#v, want gen %q active %v", got.Binding, tc.wantGen, tc.wantActive)
			}
		})
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadcode_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/codequery"
	"github.com/eshu-hq/eshu-api/internal/query/codequery/deadcode"
	"github.com/eshu-hq/eshu-api/internal/query/codeshaping"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/codeprovenance"
)

func TestHandleDeadCodeLanguageFilterPushesPredicateIntoCandidateScan(t *testing.T) {
	t.Parallel()

	var languageParams []any
	handler := &codequery.CodeHandler{
		Profile: querycontract.ProfileLocalAuthoritative,
		Neo4j: graph.FakeGraphReader{
			RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				if !strings.Contains(cypher, "toLower(coalesce(e.language, f.language, '')) = $language") {
					t.Fatalf("candidate cypher missing language predicate:\n%s", cypher)
				}
				languageParams = append(languageParams, params["language"])
				if strings.Contains(cypher, "e:SqlFunction") {
					t.Fatalf("go language scan should not query SQL routines:\n%s", cypher)
				}
				return nil, nil
			},
		},
		Content: fakeDeadCodeContentStore{},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/dead-code",
		bytes.NewBufferString(`{"repo_id":"repo-1","language":"go","limit":10}`),
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	for _, got := range languageParams {
		if got != "go" {
			t.Fatalf("language param = %#v, want go", got)
		}
	}
	if got, want := len(languageParams), 1; got != want {
		t.Fatalf("language param count = %d, want %d", got, want)
	}
}

func TestHandleDeadCodeContentCandidateScanReceivesLanguagePredicate(t *testing.T) {
	t.Parallel()

	content := &contentCandidateDeadCodeStore{
		fakeDeadCodeContentStore: fakeDeadCodeContentStore{},
	}
	handler := &codequery.CodeHandler{
		Profile: querycontract.ProfileLocalAuthoritative,
		Neo4j: graph.FakeGraphReader{
			RunFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
				t.Fatalf("dead-code candidate scan should use content read model: cypher=%s params=%#v", cypher, params)
				return nil, nil
			},
		},
		Content: content,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/dead-code",
		bytes.NewBufferString(`{"repo_id":"repo-1","language":"go","limit":10}`),
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	if got, want := content.candidateLabels, []string{"Function", "Class", "Struct", "Interface"}; !slices.Equal(got, want) {
		t.Fatalf("candidate labels = %#v, want %#v", got, want)
	}
	if got, want := content.candidateLanguages, []string{"go", "go", "go", "go"}; !slices.Equal(got, want) {
		t.Fatalf("candidate languages = %#v, want %#v", got, want)
	}
}

func TestDeadCodeIncomingEntityIDsGroupsContentLookupsByRepository(t *testing.T) {
	t.Parallel()

	store := &repoGroupedIncomingStore{
		incomingByRepo: map[string]map[string]bool{
			"repo-1": {"live-go": true},
			"repo-2": {"live-rust": true},
		},
	}
	analyzer := newDeadCodeTestAnalyzer(store, nil)

	incoming, err := analyzer.DeadCodeIncomingEntityIDs(context.Background(), []map[string]any{
		{"entity_id": "live-go", "repo_id": "repo-1"},
		{"entity_id": "dead-go", "repo_id": "repo-1"},
		{"entity_id": "live-rust", "repo_id": "repo-2"},
	})
	if err != nil {
		t.Fatalf("deadCodeIncomingEntityIDs() error = %v, want nil", err)
	}
	if _, ok := incoming["live-go"]; !ok {
		t.Fatalf("incoming = %#v, want live-go", incoming)
	}
	if _, ok := incoming["live-rust"]; !ok {
		t.Fatalf("incoming = %#v, want live-rust", incoming)
	}
	if _, ok := incoming["dead-go"]; ok {
		t.Fatalf("incoming[dead-go] present, want absent")
	}
	if got, want := store.calls, map[string][]string{
		"repo-1": {"dead-go", "live-go"},
		"repo-2": {"live-rust"},
	}; !equalStringSliceMaps(got, want) {
		t.Fatalf("calls = %#v, want %#v", got, want)
	}
}

func TestDeadCodeIncomingEntityIDsPrefersMaterializedReachabilityRows(t *testing.T) {
	t.Parallel()

	store := &materializedReachabilityIncomingStore{
		incomingByRepo: map[string]map[string]deadcode.DeadCodeIncomingEdge{
			"repo-1": {
				"live-go": {
					MaxConfidence: codeprovenance.Confidence(codeprovenance.MethodSCIP),
					Method:        codeprovenance.MethodSCIP,
				},
			},
		},
		legacyByRepo: map[string]map[string]deadcode.DeadCodeIncomingEdge{
			"repo-1": {
				"dead-go": {
					MaxConfidence: codeprovenance.LegacyConfidence,
					Method:        codeprovenance.MethodUnspecified,
				},
			},
		},
	}
	analyzer := newDeadCodeTestAnalyzer(store, nil)

	incoming, err := analyzer.DeadCodeIncomingEntityIDs(context.Background(), []map[string]any{
		{"entity_id": "live-go", "repo_id": "repo-1"},
		{"entity_id": "dead-go", "repo_id": "repo-1"},
	})
	if err != nil {
		t.Fatalf("deadCodeIncomingEntityIDs() error = %v, want nil", err)
	}
	if got, want := incoming["live-go"].Method, codeprovenance.MethodSCIP; got != want {
		t.Fatalf("incoming[live-go].Method = %q, want %q", got, want)
	}
	if got, want := incoming["dead-go"].Method, codeprovenance.MethodUnspecified; got != want {
		t.Fatalf("incoming[dead-go].Method = %q, want %q", got, want)
	}
	if got, want := store.reachabilityCalls, 1; got != want {
		t.Fatalf("reachability calls = %d, want %d", got, want)
	}
	if got, want := store.legacyCalls, 1; got != want {
		t.Fatalf("legacy incoming calls = %d, want %d", got, want)
	}
	if got, want := store.legacyEntityIDs, []string{"dead-go"}; !slices.Equal(got, want) {
		t.Fatalf("legacy entity IDs = %#v, want %#v", got, want)
	}
}

func TestFilterDeadCodeResultsBatchesSQLGraphIncomingProbes(t *testing.T) {
	t.Parallel()

	var incomingCalls int
	graph := graph.FakeGraphReader{
		RunIncomingFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			incomingCalls++
			if !strings.Contains(cypher, "UNWIND $entity_ids AS entity_id") {
				t.Fatalf("incoming cypher missing batched entity id unwind:\n%s", cypher)
			}
			ids, ok := params["entity_ids"].([]string)
			if !ok {
				t.Fatalf("params[entity_ids] type = %T, want []string", params["entity_ids"])
			}
			if got, want := ids, []string{"sql-live", "sql-dead"}; !slices.Equal(got, want) {
				t.Fatalf("params[entity_ids] = %#v, want %#v", got, want)
			}
			return []map[string]any{{"incoming_entity_id": "sql-live"}}, nil
		},
	}
	analyzer := newDeadCodeTestAnalyzer(fakeDeadCodeContentStore{}, graph)
	results, err := analyzer.FilterDeadCodeResultsWithoutIncomingEdges(context.Background(), []map[string]any{
		{"entity_id": "sql-live", "labels": []any{"SqlFunction"}, "repo_id": "repo-1"},
		{"entity_id": "sql-dead", "labels": []any{"SqlFunction"}, "repo_id": "repo-1"},
	}, "SqlFunction")
	if err != nil {
		t.Fatalf("filterDeadCodeResultsWithoutIncomingEdges() error = %v, want nil", err)
	}
	if got, want := incomingCalls, 1; got != want {
		t.Fatalf("incoming graph calls = %d, want %d", got, want)
	}
	if got, want := len(results), 1; got != want {
		t.Fatalf("len(results) = %d, want %d results=%#v", got, want, results)
	}
	if got, want := querycontract.StringVal(results[0], "entity_id"), "sql-dead"; got != want {
		t.Fatalf("results[0].entity_id = %q, want %q", got, want)
	}
}

func equalIntSlices(got, want []int) bool {
	return slices.Equal(got, want)
}

func equalStringSliceMaps(got, want map[string][]string) bool {
	if len(got) != len(want) {
		return false
	}
	for key, wantValues := range want {
		if !slices.Equal(got[key], wantValues) {
			return false
		}
	}
	return true
}

type batchingDeadCodeContentStore struct {
	fakeDeadCodeContentStore
	singleCalls *int
	batchCalls  *int
	batchIDs    *[]string
}

type contentCandidateDeadCodeStore struct {
	fakeDeadCodeContentStore
	rows               []map[string]any
	candidateCalls     int
	candidateRepoID    string
	candidateLabels    []string
	candidateLanguages []string
}

type repoGroupedIncomingStore struct {
	content.FakePortContentStore
	incomingByRepo map[string]map[string]bool
	calls          map[string][]string
}

type materializedReachabilityIncomingStore struct {
	content.FakePortContentStore
	incomingByRepo    map[string]map[string]deadcode.DeadCodeIncomingEdge
	legacyByRepo      map[string]map[string]deadcode.DeadCodeIncomingEdge
	legacyEntityIDs   []string
	reachabilityCalls int
	legacyCalls       int
}

func (s *repoGroupedIncomingStore) DeadCodeIncomingEntityIDs(
	_ context.Context,
	repoID string,
	entityIDs []string,
) (map[string]deadcode.DeadCodeIncomingEdge, error) {
	if s.calls == nil {
		s.calls = make(map[string][]string)
	}
	ids := append([]string(nil), entityIDs...)
	sort.Strings(ids)
	s.calls[repoID] = append(s.calls[repoID], ids...)
	incoming := make(map[string]deadcode.DeadCodeIncomingEdge)
	for _, entityID := range entityIDs {
		if s.incomingByRepo[repoID][entityID] {
			incoming[entityID] = deadcode.DeadCodeIncomingEdge{
				MaxConfidence: codeprovenance.LegacyConfidence,
				Method:        codeprovenance.MethodUnspecified,
			}
		}
	}
	return incoming, nil
}

func (s *materializedReachabilityIncomingStore) CodeReachabilityIncomingEntityIDs(
	_ context.Context,
	repoID string,
	entityIDs []string,
	_ []string,
) (map[string]deadcode.DeadCodeIncomingEdge, error) {
	s.reachabilityCalls++
	incoming := make(map[string]deadcode.DeadCodeIncomingEdge)
	for _, entityID := range entityIDs {
		if edge, ok := s.incomingByRepo[repoID][entityID]; ok {
			incoming[entityID] = edge
		}
	}
	return incoming, nil
}

func (s *materializedReachabilityIncomingStore) DeadCodeIncomingEntityIDs(
	_ context.Context,
	repoID string,
	entityIDs []string,
) (map[string]deadcode.DeadCodeIncomingEdge, error) {
	s.legacyCalls++
	s.legacyEntityIDs = append(s.legacyEntityIDs, entityIDs...)
	sort.Strings(s.legacyEntityIDs)
	incoming := make(map[string]deadcode.DeadCodeIncomingEdge)
	for _, entityID := range entityIDs {
		if edge, ok := s.legacyByRepo[repoID][entityID]; ok {
			incoming[entityID] = edge
		}
	}
	return incoming, nil
}

func (f *contentCandidateDeadCodeStore) DeadCodeCandidateRows(
	_ context.Context,
	query codeshaping.DeadCodeCandidateQuery,
) ([]map[string]any, error) {
	repoID, label, language, limit, offset := query.RepoID, query.Label, query.Language, query.Limit, query.Offset
	f.candidateCalls++
	f.candidateRepoID = repoID
	f.candidateLabels = append(f.candidateLabels, label)
	f.candidateLanguages = append(f.candidateLanguages, language)
	if language != "" {
		filtered := f.rows[:0]
		for _, row := range f.rows {
			if strings.EqualFold(querycontract.StringVal(row, "language"), language) {
				filtered = append(filtered, row)
			}
		}
		f.rows = filtered
	}
	if label != "Function" {
		return nil, nil
	}
	if offset >= len(f.rows) {
		return nil, nil
	}
	end := offset + limit
	if end > len(f.rows) {
		end = len(f.rows)
	}
	return f.rows[offset:end], nil
}

func (f *batchingDeadCodeContentStore) GetEntityContent(ctx context.Context, entityID string) (*deadcode.EntityContent, error) {
	*f.singleCalls++
	return f.fakeDeadCodeContentStore.GetEntityContent(ctx, entityID)
}

func (f *batchingDeadCodeContentStore) GetEntityContents(
	_ context.Context,
	entityIDs []string,
) (map[string]*deadcode.EntityContent, error) {
	*f.batchCalls++
	*f.batchIDs = append((*f.batchIDs)[:0], entityIDs...)
	entities := make(map[string]*deadcode.EntityContent, len(entityIDs))
	for _, entityID := range entityIDs {
		entity, ok := f.entities[entityID]
		if !ok {
			continue
		}
		cloned := entity
		entities[entityID] = &cloned
	}
	return entities, nil
}

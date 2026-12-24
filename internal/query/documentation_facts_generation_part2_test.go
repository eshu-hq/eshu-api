// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"database/sql/driver"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestContentReaderDocumentationFactsExplicitGenerationLabelsLifecycle(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		rows          [][]driver.Value
		wantFreshness querycontract.FreshnessState
		wantCause     querycontract.FreshnessCause
		wantActive    bool
	}{
		{"active", [][]driver.Value{{"docs-scope", "active"}}, "", "", true},
		{"superseded", [][]driver.Value{{"docs-scope", "superseded"}}, querycontract.FreshnessStale, "", false},
		{"completed", [][]driver.Value{{"docs-scope", "completed"}}, querycontract.FreshnessStale, "", false},
		{"failed", [][]driver.Value{{"docs-scope", "failed"}}, querycontract.FreshnessStale, "", false},
		{"pending", [][]driver.Value{{"docs-scope", "pending"}}, querycontract.FreshnessBuilding, querycontract.FreshnessCausePendingRepoGeneration, false},
		{"unknown generation", nil, querycontract.FreshnessUnavailable, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db := openContentReaderTestDB(t, []contentReaderQueryResult{
				{columns: []string{"payload"}, rows: [][]driver.Value{{factRowJSON("gen-old")}}},
				{
					columns:       []string{"scope_id", "status"},
					rows:          tc.rows,
					queryContains: []string{"FROM scope_generations", "generation_id = $1"},
					wantArgs:      []driver.Value{"gen-old"},
				},
			})
			got, err := NewContentReader(db).DocumentationFacts(t.Context(), documentationFactFilter{
				ScopeID:      "docs-scope",
				GenerationID: "gen-old",
				Limit:        10,
			})
			if err != nil {
				t.Fatalf("DocumentationFacts() error = %v", err)
			}
			if got.Freshness.State != tc.wantFreshness || got.Freshness.Cause != tc.wantCause {
				t.Fatalf("Freshness = %#v, want state %q cause %q", got.Freshness, tc.wantFreshness, tc.wantCause)
			}
			if tc.wantFreshness != "" && got.Freshness.Detail == "" {
				t.Fatalf("a non-fresh page must explain itself in Freshness.Detail, got %#v", got.Freshness)
			}
			if got.Binding.GenerationID != "gen-old" || got.Binding.IsActive != tc.wantActive {
				t.Fatalf("Binding = %#v, want gen-old active %v", got.Binding, tc.wantActive)
			}
			if got.EmptyReason != "" {
				t.Fatalf("EmptyReason = %q, want empty for an explicit read", got.EmptyReason)
			}
			if len(got.Facts) != 1 {
				t.Fatalf("explicit read must still return the generation's rows, got %d", len(got.Facts))
			}
		})
	}
}

func TestContentReaderDocumentationFactsRecordsEmptyPageEvent(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	db := openContentReaderTestDB(t, []contentReaderQueryResult{
		{columns: []string{"payload"}},
		{columns: []string{"status", "active_generation_id"}, rows: [][]driver.Value{{"failed", nil}}},
	})
	reader := NewContentReader(db)
	reader.tracer = provider.Tracer("documentation-facts-test")

	if _, err := reader.DocumentationFacts(t.Context(), documentationFactFilter{ScopeID: "docs-scope", Limit: 10}); err != nil {
		t.Fatalf("DocumentationFacts() error = %v", err)
	}
	var reason string
	for _, span := range recorder.Ended() {
		for _, event := range span.Events() {
			if event.Name != "documentation.empty_page" {
				continue
			}
			for _, attr := range event.Attributes {
				if string(attr.Key) == "reason" {
					reason = attr.Value.AsString()
				}
			}
		}
	}
	if reason != "no_active_generation" {
		t.Fatalf("documentation.empty_page reason = %q, want no_active_generation", reason)
	}
}

// --- handler --------------------------------------------------------------------

func documentationFactsGET(t *testing.T, store fakePortContentStore, target string) (map[string]any, *ResponseEnvelope) {
	t.Helper()
	handler := &DocumentationHandler{Content: store, Profile: ProfileProduction}
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("Accept", EnvelopeMIMEType)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", w.Code, w.Body.String())
	}
	var resp ResponseEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	return resp.Data.(map[string]any), &resp
}

func TestDocumentationFactsHandlerLabelsActiveBinding(t *testing.T) {
	t.Parallel()

	data, resp := documentationFactsGET(t, fakePortContentStore{
		documentationFactsModel: documentationFactListReadModel{
			Facts:   []map[string]any{{"fact_id": "f1"}},
			Binding: querycontract.DocumentationFactGenerationBinding{GenerationID: "gen-active", IsActive: true},
		},
	}, "/api/v0/documentation/facts?scope_id=docs-scope")

	binding, ok := data["generation_binding"].(map[string]any)
	if !ok {
		t.Fatalf("generation_binding = %#v, want object", data["generation_binding"])
	}
	if binding["mode"] != "active" || binding["generation_id"] != "gen-active" || binding["is_active"] != true {
		t.Fatalf("generation_binding = %#v, want active/gen-active/true", binding)
	}
	if resp.Truth.Freshness.State != querycontract.FreshnessFresh {
		t.Fatalf("truth.freshness.state = %q, want fresh", resp.Truth.Freshness.State)
	}
	if states := data["states"].([]any); len(states) != 0 {
		t.Fatalf("states = %#v, want none for a non-empty page", states)
	}
}

func TestDocumentationFactsHandlerLabelsExplicitSupersededGenerationStale(t *testing.T) {
	t.Parallel()

	data, resp := documentationFactsGET(t, fakePortContentStore{
		documentationFactsModel: documentationFactListReadModel{
			Facts:   []map[string]any{{"fact_id": "f1"}},
			Binding: querycontract.DocumentationFactGenerationBinding{GenerationID: "gen-old", IsActive: false},
			Freshness: querycontract.DocumentationFactFreshness{
				State:  querycontract.FreshnessStale,
				Detail: "generation gen-old is superseded for scope docs-scope",
			},
		},
	}, "/api/v0/documentation/facts?scope_id=docs-scope&generation_id=gen-old")

	binding, ok := data["generation_binding"].(map[string]any)
	if !ok {
		t.Fatalf("generation_binding = %#v, want object", data["generation_binding"])
	}
	if binding["mode"] != "explicit" || binding["generation_id"] != "gen-old" || binding["is_active"] != false {
		t.Fatalf("generation_binding = %#v, want explicit/gen-old/false", binding)
	}
	if resp.Truth.Freshness.State != querycontract.FreshnessStale {
		t.Fatalf("truth.freshness.state = %q, want stale", resp.Truth.Freshness.State)
	}
	if !strings.Contains(resp.Truth.Freshness.Detail, "superseded") {
		t.Fatalf("truth.freshness.detail = %q, want superseded explanation", resp.Truth.Freshness.Detail)
	}
	if resp.Truth.Freshness.Cause != "" {
		t.Fatalf("stale generation must not invent a freshness cause, got %q", resp.Truth.Freshness.Cause)
	}
}

func TestDocumentationFactsHandlerExplainsEmptyScopePages(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		model      documentationFactListReadModel
		wantStates []string
		wantState  querycontract.FreshnessState
		wantCause  querycontract.FreshnessCause
	}{
		{
			name:       "scope not found",
			model:      documentationFactListReadModel{EmptyReason: "scope_not_found"},
			wantStates: []string{"no_documentation_facts", "scope_not_found"},
			wantState:  querycontract.FreshnessFresh,
		},
		{
			name: "no active generation after dead letter",
			model: documentationFactListReadModel{
				EmptyReason: "no_active_generation",
				Freshness: querycontract.DocumentationFactFreshness{
					State:  querycontract.FreshnessUnavailable,
					Cause:  querycontract.FreshnessCauseDeadLetteredDomain,
					Detail: "scope has no active generation",
				},
			},
			wantStates: []string{"no_documentation_facts", "no_active_generation"},
			wantState:  querycontract.FreshnessUnavailable,
			wantCause:  querycontract.FreshnessCauseDeadLetteredDomain,
		},
		{
			name: "no active generation yet",
			model: documentationFactListReadModel{
				EmptyReason: "no_active_generation",
				Freshness: querycontract.DocumentationFactFreshness{
					State:  querycontract.FreshnessBuilding,
					Cause:  querycontract.FreshnessCausePendingRepoGeneration,
					Detail: "scope has no active generation",
				},
			},
			wantStates: []string{"no_documentation_facts", "no_active_generation"},
			wantState:  querycontract.FreshnessBuilding,
			wantCause:  querycontract.FreshnessCausePendingRepoGeneration,
		},
		{
			name:       "active generation holds no matching facts",
			model:      documentationFactListReadModel{EmptyReason: "no_rows"},
			wantStates: []string{"no_documentation_facts"},
			wantState:  querycontract.FreshnessFresh,
		},
		{
			name:       "empty page without a proven reason",
			model:      documentationFactListReadModel{},
			wantStates: []string{"no_documentation_facts"},
			wantState:  querycontract.FreshnessFresh,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			data, resp := documentationFactsGET(t, fakePortContentStore{documentationFactsModel: tc.model},
				"/api/v0/documentation/facts?scope_id=docs-scope")
			var states []string
			for _, s := range data["states"].([]any) {
				states = append(states, s.(string))
			}
			if strings.Join(states, ",") != strings.Join(tc.wantStates, ",") {
				t.Fatalf("states = %v, want %v", states, tc.wantStates)
			}
			if data["missing_evidence"] != true {
				t.Fatalf("missing_evidence = %#v, want true", data["missing_evidence"])
			}
			if resp.Truth.Freshness.State != tc.wantState || resp.Truth.Freshness.Cause != tc.wantCause {
				t.Fatalf("truth.freshness = %#v, want state %q cause %q", resp.Truth.Freshness, tc.wantState, tc.wantCause)
			}
		})
	}
}

func TestDocumentationFactsHandlerAlwaysEmitsGenerationBinding(t *testing.T) {
	t.Parallel()

	// A store that reports nothing about the binding must still yield the field,
	// with the mode the request implies.
	data, _ := documentationFactsGET(t, fakePortContentStore{},
		"/api/v0/documentation/facts?repo=repository:r_1")
	binding, ok := data["generation_binding"].(map[string]any)
	if !ok || binding["mode"] != "active" {
		t.Fatalf("generation_binding = %#v, want an active-mode object", data["generation_binding"])
	}
}

func TestDocumentationFactsHandlerRecordsGenerationBindingSpanAttribute(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target string
		want   string
	}{
		{"scope", "/api/v0/documentation/facts?scope_id=docs-scope", "active_scope"},
		{"anchor", "/api/v0/documentation/facts?repo=repository:r_1", "active_join"},
		{"kind only", "/api/v0/documentation/facts?fact_kind=source", "active_probe"},
		{"explicit", "/api/v0/documentation/facts?scope_id=docs-scope&generation_id=g1", "explicit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			previous := queryHandlerTracer
			queryHandlerTracer = provider.Tracer("documentation-facts-binding-test")
			t.Cleanup(func() { queryHandlerTracer = previous })

			documentationFactsGET(t, fakePortContentStore{}, tc.target)

			var got string
			for _, span := range recorder.Ended() {
				if span.Name() != "query.documentation_facts" {
					continue
				}
				for _, attr := range span.Attributes() {
					if string(attr.Key) == "eshu.documentation.generation_binding" {
						got = attr.Value.AsString()
					}
				}
			}
			if got != tc.want {
				t.Fatalf("eshu.documentation.generation_binding = %q, want %q", got, tc.want)
			}
		})
	}
}

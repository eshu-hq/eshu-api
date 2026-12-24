// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGraphSummaryPacketTruthEnvelopePresent(t *testing.T) {
	t.Parallel()

	reader := &graphSummaryRecordingReader{
		single: func(_ string, _ map[string]any) (map[string]any, error) {
			return map[string]any{"count": int64(0), "c": int64(0)}, nil
		},
		multi: func(_ string, _ map[string]any) ([]map[string]any, error) { return nil, nil },
	}
	handler := &InfraHandler{Profile: ProfileProduction, Neo4j: reader}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/v0/ecosystem/graph-summary", strings.NewReader(`{"repo_id":"repo-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/eshu.envelope+json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body=%s", got, want, w.Body.String())
	}
	var envelope map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	truth, ok := envelope["truth"].(map[string]any)
	if !ok {
		t.Fatalf("truth envelope missing; body=%s", w.Body.String())
	}
	if got := truth["capability"]; got != "platform_impact.graph_summary_packet" {
		t.Fatalf("truth.capability = %#v, want platform_impact.graph_summary_packet", got)
	}
}

func TestGraphSummaryPacketUnsupportedOnLocalLightweightProfile(t *testing.T) {
	t.Parallel()

	reader := &graphSummaryRecordingReader{
		single: func(_ string, _ map[string]any) (map[string]any, error) {
			t.Fatal("graph summary packet must not query the graph when the capability is unsupported")
			return nil, nil
		},
		multi: func(_ string, _ map[string]any) ([]map[string]any, error) {
			t.Fatal("graph summary packet must not query the graph when the capability is unsupported")
			return nil, nil
		},
	}
	handler := &InfraHandler{Profile: ProfileLocalLightweight, Neo4j: reader}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/v0/ecosystem/graph-summary", strings.NewReader(`{"repo_id":"repo-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/eshu.envelope+json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusNotImplemented; got != want {
		t.Fatalf("status = %d, want %d; body=%s", got, want, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "unsupported_capability") {
		t.Fatalf("body = %s, want unsupported_capability", w.Body.String())
	}
}

// callGraphMetricEdgeRow builds one call-graph edge row for the packet tests.
// Twin of the same-named helper in codequery
// (code_call_graph_metrics_aggregation_test.go): a _test.go symbol is not
// importable across the package boundary, and this pure row builder has no
// shared-state semantics to drift (#6060).
func callGraphMetricEdgeRow(
	sourceID string,
	sourcePath string,
	sourceLanguage string,
	sourceName string,
	sourceLine int,
	targetID string,
	targetPath string,
	targetLanguage string,
	targetName string,
	targetLine int,
) map[string]any {
	return map[string]any{
		"source_id":         sourceID,
		"source_path":       sourcePath,
		"source_language":   sourceLanguage,
		"source_name":       sourceName,
		"source_start_line": sourceLine,
		"source_end_line":   sourceLine + 1,
		"target_id":         targetID,
		"target_path":       targetPath,
		"target_language":   targetLanguage,
		"target_name":       targetName,
		"target_start_line": targetLine,
		"target_end_line":   targetLine + 1,
	}
}

func TestGraphSummaryPacketOffsetPaginationAndLanguagesLimit(t *testing.T) {
	t.Parallel()

	if !strings.Contains(graphSummaryRepoLanguagesCypher, "LIMIT 100") {
		t.Fatalf("graphSummaryRepoLanguagesCypher missing LIMIT 100:\n%s", graphSummaryRepoLanguagesCypher)
	}

	reader := &graphSummaryRecordingReader{
		single: func(_ string, _ map[string]any) (map[string]any, error) {
			return map[string]any{"count": int64(0)}, nil
		},
		multi: func(cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "[call:CALLS]") {
				return []map[string]any{
					callGraphMetricEdgeRow("fn-1", "one.go", "go", "One", 1, "fn-2", "two.go", "go", "Two", 1),
					callGraphMetricEdgeRow("fn-1", "one.go", "go", "One", 1, "fn-3", "three.go", "go", "Three", 1),
					callGraphMetricEdgeRow("fn-2", "two.go", "go", "Two", 1, "fn-3", "three.go", "go", "Three", 1),
				}, nil
			}
			return nil, nil
		},
	}
	handler := &InfraHandler{Profile: ProfileProduction, Neo4j: reader}
	mux := http.NewServeMux()
	handler.Mount(mux)

	for _, bad := range []string{`{"repo_id":"repo-1","offset":-1}`, `{"repo_id":"repo-1","offset":1001}`} {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/ecosystem/graph-summary", strings.NewReader(bad))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body=%s status=%d, want 400", bad, w.Code)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v0/ecosystem/graph-summary", strings.NewReader(`{"repo_id":"repo-1","limit":1,"offset":1}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, want 200; body=%s", w.Code, w.Body.String())
	}
	data := decodeGraphSummaryData(t, w.Body.Bytes())
	hot := data["hot_entities"].([]any)
	if len(hot) != 1 {
		t.Fatalf("hot_entities len=%d, want 1", len(hot))
	}
	if data["count"] != float64(1) || data["limit"] != float64(1) || data["offset"] != float64(1) || data["truncated"] != true || data["next_offset"] != float64(2) {
		t.Fatalf("unexpected pagination fields: %#v", data)
	}
	pm, ok := data["pagination"].(map[string]any)
	if !ok || pm["mode"] != "offset" || pm["has_more"] != true {
		t.Fatalf("pagination = %#v", data["pagination"])
	}
	nextArgs := pm["next_args"].(map[string]any)
	if nextArgs["offset"] != float64(2) {
		t.Fatalf("pagination.next_args = %#v, want offset=2", nextArgs)
	}
}

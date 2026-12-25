// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cicd

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestCICDListRunCorrelationsRequiresProviderForProviderRunID(t *testing.T) {
	t.Parallel()

	handler := &Handler{Correlations: &recordingRunCorrelationStore{}}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v0/ci-cd/run-correlations?provider_run_id=12345&limit=10",
		nil,
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusBadRequest; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
}

func TestCICDListRunCorrelationsPassesProviderRunDisambiguator(t *testing.T) {
	t.Parallel()

	store := &recordingRunCorrelationStore{}
	handler := &Handler{Correlations: store}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v0/ci-cd/run-correlations?provider=github_actions&provider_run_id=12345&limit=10",
		nil,
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
	if got, want := store.lastFilter.Provider, "github_actions"; got != want {
		t.Fatalf("Provider = %q, want %q", got, want)
	}
	if got, want := store.lastFilter.ProviderRunID, "12345"; got != want {
		t.Fatalf("ProviderRunID = %q, want %q", got, want)
	}
}

func TestRunCorrelationQueryExcludesTombstones(t *testing.T) {
	t.Parallel()

	if !strings.Contains(listRunCorrelationsQuery, "fact.is_tombstone = FALSE") {
		t.Fatalf("listRunCorrelationsQuery must exclude tombstone facts:\n%s", listRunCorrelationsQuery)
	}
}

func TestRunCorrelationQueryFiltersProviderWithRunID(t *testing.T) {
	t.Parallel()

	for _, want := range []string{
		"fact.payload->>'provider' = $5",
		"fact.payload->>'run_id' = $6",
	} {
		if !strings.Contains(listRunCorrelationsQuery, want) {
			t.Fatalf("listRunCorrelationsQuery missing %q:\n%s", want, listRunCorrelationsQuery)
		}
	}
}

func TestRunCorrelationQueryFiltersImageRef(t *testing.T) {
	t.Parallel()

	if !strings.Contains(listRunCorrelationsQuery, "fact.payload->>'image_ref' = $8") {
		t.Fatalf("listRunCorrelationsQuery must filter image_ref:\n%s", listRunCorrelationsQuery)
	}
}

func TestCICDListRunCorrelationsLogsWarningOnCountFailureAndDegradesToLowerBound(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	store := &recordingRunCorrelationStore{
		rows: []querycontract.CICDRunCorrelationRow{
			{CorrelationID: "correlation-1", Provider: "github_actions", RunID: "run-1", RepositoryID: "repo-api"},
			{CorrelationID: "correlation-2", Provider: "github_actions", RunID: "run-2", RepositoryID: "repo-api"},
		},
	}
	aggStore := &stubRunCorrelationAggregateStore{
		countErr: errors.New("postgres reader timeout during count"),
	}
	handler := &Handler{
		Correlations: store,
		Aggregates:   aggStore,
		Logger:       logger,
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/ci-cd/run-correlations?repository_id=repo-api&limit=1", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", w.Code, w.Body.String())
	}
	var resp struct {
		Truncated  bool `json:"truncated"`
		Pagination struct {
			Accuracy string `json:"total_count_accuracy"`
			HasMore  bool   `json:"has_more"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.Truncated || !resp.Pagination.HasMore || resp.Pagination.Accuracy != "lower_bound" {
		t.Fatalf("expected degraded lower_bound pagination: %+v", resp)
	}
	logs := logBuf.String()
	for _, want := range []string{"WARN", "cicd_run_correlation_count", "lower_bound", "postgres reader timeout during count"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("expected %q in structured warning log, got:\n%s", want, logs)
		}
	}
}

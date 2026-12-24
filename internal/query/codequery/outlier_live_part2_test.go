// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

//go:build live_nornicdb_convention_outlier

// Live proof for the #6839 convention-outlier read surface: the shipped
// cohort builders run against live graph backends and the positive fixture
// qualifies end to end through the findings route, with per-read client
// latency logged. See liveOutlierLatency for why plan inspection is out of
// reach on the pinned build.
//
// Run against the retained proof NornicDB (seed prefix co:, no collision
// with the wb: seeds):
//
//	cd go && go test ./internal/query/codequery -tags live_nornicdb_convention_outlier \
//	  -run 'TestLiveNornicDBConventionOutlier|TestLiveOutlierBackendParity' -count=1 -v
//
// Backend parity runs the same test twice, once per container:
//
//	ESHU_LIVE_GRAPH_BACKEND=nornicdb ESHU_NEO4J_URI=bolt://localhost:17687 ...
//	ESHU_LIVE_GRAPH_BACKEND=neo4j ESHU_NEO4J_URI=bolt://127.0.0.1:27687 ...
package codequery

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func liveOutlierFingerprints(t *testing.T, handler *CodeHandler) []string {
	t.Helper()

	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/code/divergence/findings",
		bytes.NewBufferString(`{"repo_id":"repo-co-live","kind":"convention_outlier"}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var envelope struct {
		Data struct {
			Findings []struct {
				Fingerprint string `json:"fingerprint"`
			} `json:"findings"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	fingerprints := make([]string, 0, len(envelope.Data.Findings))
	for _, finding := range envelope.Data.Findings {
		fingerprints = append(fingerprints, finding.Fingerprint)
	}
	return fingerprints
}

// TestLiveOutlierBackendParity runs the same findings proof on the backend
// named by ESHU_LIVE_GRAPH_BACKEND: identical canonical findings on
// NornicDB and Neo4j-compat.
func TestLiveOutlierBackendParity(t *testing.T) {
	backendName := strings.TrimSpace(strings.ToLower(os.Getenv("ESHU_LIVE_GRAPH_BACKEND")))
	if backendName != "nornicdb" && backendName != "neo4j" {
		t.Fatal("ESHU_LIVE_GRAPH_BACKEND is required (nornicdb|neo4j)")
	}
	database := "nornic"
	graphBackend := GraphBackendNornicDB
	if backendName == "neo4j" {
		database = "neo4j"
		graphBackend = GraphBackendNeo4j
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	driver := liveOutlierOpenDriver(ctx, t)
	defer func() { _ = driver.Close(context.Background()) }()
	liveOutlierSeedGraph(ctx, t, driver, database)

	handler := &CodeHandler{
		Profile:      ProfileLocalAuthoritative,
		GraphBackend: graphBackend,
		Neo4j:        newLiveNornicDBReader(driver, database),
		Content:      outlierFixtureStore{membersByID: liveOutlierMembersByID()},
	}
	canonical := liveOutlierCanonicalFindings(t, handler)
	want := []string{
		"parallel_implementation.convention_outlier|interface|co:iface-a|co:guard|0.67|0.70|true|[co:m-b1]|[]",
		"parallel_implementation.convention_outlier|package|api|co:guard|0.80|0.90|false|[co:h-5]|[co:h-5>co:wrap]",
		"parallel_implementation.convention_outlier|package|impl|co:guard|0.67|0.70|true|[co:m-b1]|[]",
		"parallel_implementation.convention_outlier|router|widgets|co:guard|0.80|0.90|false|[co:h-5]|[co:h-5>co:wrap]",
	}
	if len(canonical) != len(want) {
		t.Fatalf("backend %s findings = %d, want %d: %v", backendName, len(canonical), len(want), canonical)
	}
	for i := range want {
		if canonical[i] != want[i] {
			t.Errorf("backend %s finding %d = %q, want %q", backendName, i, canonical[i], want[i])
		}
	}
}

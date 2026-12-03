// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// openLazyCodeGraphForBoot opens the shared graph handle over a
// loopback Neo4j env. Open validates without dialing, so the
// handle is real (non-nil Reader and Backend) while no connection
// is ever attempted.
func openLazyCodeGraphForBoot(t *testing.T) *coreserve.CodeGraph {
	t.Helper()
	graph, err := coreserve.OpenCodeGraph(context.Background(), bootEnv(map[string]string{
		"ESHU_NEO4J_URI":      "bolt://127.0.0.1:1",
		"ESHU_NEO4J_USERNAME": "reader",
		"ESHU_NEO4J_PASSWORD": "pw",
	}), slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatalf("OpenCodeGraph: %v", err)
	}
	t.Cleanup(func() { _ = graph.Close(context.Background()) })
	if graph.Reader() == nil {
		t.Fatal("Reader() = nil, want the shared executor")
	}
	return graph
}

// bootServeCompare runs one shared-key call-chain compare POST through srv.
func bootServeCompare(srv *api.Server, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCodeCallChainCompareComputeWiresHandler pins the wired
// lane: ON over complete stores attaches the compare mount, logs
// the wired line with no error, and the slash twin answers the
// library mux's 404 without touching the graph or the core.
func TestApplyCodeCallChainCompareComputeWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	src := &compareCountingSource{handler: http.NewServeMux(), stores: &codeStores{graph: openLazyCodeGraphForBoot(t)}}
	if err := applyCodeCallChainCompareCompute(srv, bootEnv(map[string]string{api.CodeCallChainCompareComputeEnvVar: "1"}), src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("source calls = %d, want 1", src.calls.Load())
	}
	if strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Fatalf("logs = %s, want no error on the wired lane", logs.String())
	}
	if !strings.Contains(logs.String(), "code-graph call-chain compare compute lane wired") {
		t.Errorf("logs = %s, want the wired line", logs.String())
	}
	rec := bootServeCompare(srv, "/api/v0/code/call-chain/compare/", `{"a":{},"b":{}}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404 with no core contact", rec.Code, rec.Body.String())
	}
}

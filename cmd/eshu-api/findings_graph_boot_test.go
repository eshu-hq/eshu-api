// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Posture-summary graph boot (eshu-hq/eshu-api#271): the graph opens
// only under the secrets/IAM flag, through the shared memoized runtime
// (one graph_read closer, no second driver), derives the findings span
// name, refuses an invalid graph config before any pool opens, and
// leaves the summary on the local 503 when the graph is absent.

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// findingsFakeGraphRuntime is a graph runtime over a complete graph
// environment whose source is built on fake sessions.
func findingsFakeGraphRuntime(b *boot, get func(string) string, fake *fakeGraphFactory) (*graphReadRuntime, *int) {
	rt := newGraphReadRuntime(b, get)
	opens := 0
	rt.openSource = func(cfg graphread.Config) (*graphread.Source, error) {
		opens++
		return graphread.NewSource(fake, cfg)
	}
	return rt, &opens
}

// findingsServeSummary issues one shared-key posture-summary GET
// through the server's full handler.
func findingsServeSummary(srv *api.Server, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v0/secrets-iam/posture-summary?scope_id=S", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, req)
	return rec
}

// TestApplyFindingsComputeSecretsIAMOpensTheSharedGraph pins the ON
// boot with a configured graph: the shared source opens once, one
// graph_read closer is registered, the lane is wired graph-ready, and
// the runner it lends records the findings span name, not impact's.
func TestApplyFindingsComputeSecretsIAMOpensTheSharedGraph(t *testing.T) {
	t.Parallel()

	get := bootEnv(graphEnv(map[string]string{findingsread.DSNEnv: findingsReaderDSN}))
	b := &boot{}
	fake := &fakeGraphFactory{rows: []map[string]any{{"total": int64(0)}}}
	graph, opens := findingsFakeGraphRuntime(b, get, fake)
	var logs bytes.Buffer
	srv := api.NewServer("key")
	src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 2)}}
	if err := applyFindingsCompute(srv, get, "key", graph, src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) {
		t.Fatalf("logs = %s, want db_ready and graph_ready true", logs.String())
	}
	if *opens != 1 || graph.source == nil {
		t.Fatalf("source opens = %d, want the shared source opened once", *opens)
	}
	if names := closerNames(b); len(names) != 1 || names[0] != graphReadPoolCloser {
		t.Fatalf("closers = %v, want exactly the one %s closer", names, graphReadPoolCloser)
	}

	q, ready, err := findingsOpenGraph(graph, true, discardLog())
	if err != nil || !ready || q == nil {
		t.Fatalf("second ask = (%v, %v, %v), want the memoized runner", q, ready, err)
	}
	if *opens != 1 {
		t.Fatalf("source opens after a second ask = %d, want still 1", *opens)
	}
	rec := &storespans.RecordingStoreSpans{}
	ctx := storespans.WithStoreSpanRecorder(context.Background(), rec)
	if _, err := q.Run(ctx, "MATCH (n) RETURN count(n) AS total", nil); err != nil {
		t.Fatalf("Run: %v", err)
	}
	spans := rec.Snapshot()
	if len(spans) != 1 || spans[0].Name != graphread.FindingsSpanName {
		t.Fatalf("spans = %v, want one %s span", spans, graphread.FindingsSpanName)
	}
}

// TestApplyFindingsComputeInvalidGraphRefusesBeforeThePool pins that
// an invalid graph config refuses the boot without echoing the password,
// before the reader source is asked.
func TestApplyFindingsComputeInvalidGraphRefusesBeforeThePool(t *testing.T) {
	t.Parallel()

	get := bootEnv(graphEnv(map[string]string{findingsread.DSNEnv: findingsReaderDSN, graphread.EnvDatabase: "system"}))
	src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 2)}}
	srv := api.NewServer("key")
	err := applyFindingsCompute(srv, get, "key", newGraphReadRuntime(&boot{}, get), src.source, &supplyChainChainSource{}, discardLog())
	if err == nil || !strings.Contains(err.Error(), "findings compute") || strings.Contains(err.Error(), "pw") {
		t.Fatalf("err = %v, want a refusal without the password", err)
	}
	if src.calls != 0 {
		t.Fatalf("reader source asked %d times, want 0: the graph refuses first", src.calls)
	}
}

// TestApplyFindingsComputeAbsentGraphKeepsSummaryOn503 pins the
// degraded boot: a ready reader with no graph configuration boots,
// names the missing graph, wires graph not-ready, and the summary
// answers the local 503.
func TestApplyFindingsComputeAbsentGraphKeepsSummaryOn503(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{findingsread.DSNEnv: findingsReaderDSN})
	var logs bytes.Buffer
	srv := api.NewServer("key")
	src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 2)}}
	if err := applyFindingsCompute(srv, get, "key", newGraphReadRuntime(&boot{}, get), src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(logs.String(), graphread.EnvURI) || !strings.Contains(logs.String(), `"graph_ready":false`) || !strings.Contains(logs.String(), `"db_ready":true`) {
		t.Fatalf("logs = %s, want the missing graph named, graph_ready false, db_ready true", logs.String())
	}
	rec := findingsServeSummary(srv, "key")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "findings compute is not configured") {
		t.Fatalf("summary = %d %q, want the local not-configured 503", rec.Code, rec.Body.String())
	}
}

// TestFindingsOpenGraphKeepsCallerDeadlineRaw pins the booted findings
// runner's deadline policy (docs/decisions/secrets-iam-graph-errors.md,
// "Deadlines inside the graph leg"; eshu-hq/eshu-api#713): an expired
// plain caller deadline comes back as a raw context.DeadlineExceeded,
// as pinned core's reader returns it, on both the findings runner and
// the shared QueryRunner it derives from. Neither opens a session.
func TestFindingsOpenGraphKeepsCallerDeadlineRaw(t *testing.T) {
	t.Parallel()

	get := bootEnv(graphEnv(nil))
	fake := &fakeGraphFactory{}
	graph, _ := findingsFakeGraphRuntime(&boot{}, get, fake)
	q, ready, err := findingsOpenGraph(graph, true, discardLog())
	if err != nil || !ready || q == nil {
		t.Fatalf("findingsOpenGraph = (%v, %v, %v), want the findings runner", q, ready, err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	var coreErr *graphread.CoreGraphError
	_, err = q.Run(ctx, "MATCH (n) RETURN count(n) AS total", nil)
	if !errors.Is(err, context.DeadlineExceeded) || errors.As(err, &coreErr) {
		t.Fatalf("findings runner err = %v (%T), want a raw context.DeadlineExceeded", err, err)
	}
	_, err = graph.source.QueryRunner().Run(ctx, "MATCH (n) RETURN count(n) AS total", nil)
	if !errors.Is(err, context.DeadlineExceeded) || errors.As(err, &coreErr) {
		t.Fatalf("shared runner err = %v (%T), want a raw context.DeadlineExceeded", err, err)
	}
	if opened, _, _ := fake.counts(); opened != 0 {
		t.Fatalf("sessions opened = %d, want 0", opened)
	}
}

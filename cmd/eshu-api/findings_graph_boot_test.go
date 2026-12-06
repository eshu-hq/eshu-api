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

	get := bootEnv(graphEnv(map[string]string{api.SecretsIAMComputeEnvVar: "1"}))
	b := &boot{}
	fake := &fakeGraphFactory{rows: []map[string]any{{"total": int64(0)}}}
	graph, opens := findingsFakeGraphRuntime(b, get, fake)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	flags := api.FindingsFlagsFromEnv(get)
	src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 2)}}
	if err := applyFindingsCompute(srv, get, "key", flags, graph, src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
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

	q, ready, err := findingsOpenGraph(graph, true, api.SecretsIAMComputeEnvVar, discardLog())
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

// TestApplyFindingsLanesGraphOnlyUnderSecretsIAMOrIaC pins that a complete
// graph environment is never read or opened by the documentation or
// dead flags alone, and is opened under the secrets/IAM flag and the
// IaC flag (GET /api/v0/iac/resources, eshu-hq/eshu-api#230).
func TestApplyFindingsLanesGraphOnlyUnderSecretsIAMOrIaC(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		flag string
		open bool
	}{
		{api.DocumentationComputeEnvVar, false},
		{api.IaCComputeEnvVar, true},
		{api.IaCDeadComputeEnvVar, false},
		{api.AWSRuntimeDriftComputeEnvVar, false},
		{api.SecretsIAMComputeEnvVar, true},
		{api.TerraformDriftComputeEnvVar, false},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			t.Parallel()
			vars := graphEnv(map[string]string{tc.flag: "true"})
			delete(vars, api.DeltaUnionComputeEnvVar)
			get := bootEnv(vars)
			b := &boot{}
			srv := api.NewServer("http://core.invalid", "key")
			b.api = srv
			graph, opens := findingsFakeGraphRuntime(b, get, &fakeGraphFactory{})
			if err := applyFindingsLanes(b, srv, get, "key", graph, &supplyChainChainSource{}, discardLog()); err != nil {
				t.Fatalf("err = %v", err)
			}
			if graph.loadBuilt != tc.open || (*opens == 1) != tc.open {
				t.Fatalf("graph load %v opens %d, want opened = %v", graph.loadBuilt, *opens, tc.open)
			}
			hasGraphCloser := false
			for _, name := range closerNames(b) {
				hasGraphCloser = hasGraphCloser || name == graphReadPoolCloser
			}
			if hasGraphCloser != tc.open {
				t.Fatalf("closers = %v, want graph_read registered = %v", closerNames(b), tc.open)
			}
		})
	}
}

// TestApplyFindingsComputeInvalidGraphRefusesBeforeThePool pins that
// an invalid graph config under the secrets/IAM flag refuses the boot
// under the flag name, without echoing the password, before the reader
// source is asked.
func TestApplyFindingsComputeInvalidGraphRefusesBeforeThePool(t *testing.T) {
	t.Parallel()

	get := bootEnv(graphEnv(map[string]string{api.SecretsIAMComputeEnvVar: "1", graphread.EnvDatabase: "system"}))
	src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 2)}}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyFindingsCompute(srv, get, "key", api.FindingsFlagsFromEnv(get), newGraphReadRuntime(&boot{}, get), src.source, &supplyChainChainSource{}, discardLog())
	if err == nil || !strings.Contains(err.Error(), api.SecretsIAMComputeEnvVar) || strings.Contains(err.Error(), "pw") {
		t.Fatalf("err = %v, want a refusal under the flag without the password", err)
	}
	if src.calls != 0 {
		t.Fatalf("reader source asked %d times, want 0: the graph refuses first", src.calls)
	}
}

// TestApplyFindingsComputeAbsentGraphKeepsSummaryOn503 pins the
// degraded boot: the secrets/IAM flag with a ready reader and no graph
// configuration boots, names the missing graph, wires graph not-ready,
// and the summary answers the local 503 — never the relay, never the
// library's nil-graph 500.
func TestApplyFindingsComputeAbsentGraphKeepsSummaryOn503(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{api.SecretsIAMComputeEnvVar: "1"})
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	flags := api.FindingsFlagsFromEnv(get)
	srv.WithFindingsFlags(flags)
	src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 2)}}
	if err := applyFindingsCompute(srv, get, "key", flags, newGraphReadRuntime(&boot{}, get), src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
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

	get := bootEnv(graphEnv(map[string]string{api.SecretsIAMComputeEnvVar: "1"}))
	fake := &fakeGraphFactory{}
	graph, _ := findingsFakeGraphRuntime(&boot{}, get, fake)
	q, ready, err := findingsOpenGraph(graph, true, api.SecretsIAMComputeEnvVar, discardLog())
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

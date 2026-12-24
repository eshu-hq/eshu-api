// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Findings boot (findings drive PR1, #271, #444, #369): the six flags read
// once, the OFF boot that opens nothing, the enforcement guard, the
// missing-DSN degraded boot (local 503, never the relay, never a nil-DB
// library), the ready reader, the filtered Getenv, and the graph step the
// secrets/IAM flag switches on (findings_graph_boot_test.go holds the
// posture-summary graph boot proofs).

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
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// findingsServe issues one shared-key secrets/IAM list GET through the
// server's full handler.
func findingsServe(srv *api.Server, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v0/secrets-iam/posture-gaps?scope_id=S&limit=10", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, req)
	return rec
}

// TestApplyFindingsLanesAbsentConfigOpensNothing pins the presence gate:
// with neither findings DSN nor graph URI set, boot leaves the lazy
// reader runtime unwarmed, opens no pool, and never asks the graph.
func TestApplyFindingsLanesAbsentConfigOpensNothing(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{
		findingsread.DSNEnv: "",
		graphread.EnvURI:    "",
	}}
	b := &boot{}
	graph := newGraphReadRuntime(b, env.get)
	srv := api.NewServer("key")
	b.api = srv
	if err := applyFindingsLanes(b, srv, env.get, "key", graph, &supplyChainChainSource{}, discardLog()); err != nil {
		t.Fatalf("absent config: err = %v", err)
	}
	for key := range env.keys() {
		if key != findingsread.DSNEnv && key != graphread.EnvURI {
			t.Errorf("absent config read %q; only %s and %s may be read", key, findingsread.DSNEnv, graphread.EnvURI)
		}
	}
	if b.findingsReader == nil || b.findingsReader.built || b.findingsReader.db != nil || len(b.pools) != 0 || graph.loadBuilt || graph.source != nil {
		t.Fatalf("absent config reader=%v built=%v db=%v pools=%v graph load=%v: want unwarmed lazy runtime and zero pools",
			b.findingsReader != nil,
			b.findingsReader != nil && b.findingsReader.built,
			b.findingsReader != nil && b.findingsReader.db != nil,
			closerNames(b), graph.loadBuilt)
	}
}

// TestApplyFindingsComputeNoEnforcementStaysUnmounted pins that with
// no shared key and no scoped-token file, boot mounts no library and
// never asks the reader (an unenforced mux would answer anonymously).
func TestApplyFindingsComputeNoEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{findingsread.DSNEnv: findingsReaderDSN})
	src := &countingFindingsSource{}
	var logs bytes.Buffer
	srv := api.NewServer("")
	if err := applyFindingsCompute(srv, get, "", newGraphReadRuntime(&boot{}, get), src.source, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the lane unmounted", err)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want one error naming the enforcement source", logs.String())
	}
	if src.calls != 0 {
		t.Errorf("reader source asked %d times, want 0", src.calls)
	}
}

// TestApplyFindingsComputeRefusesABrokenScopedRegistry pins that a
// broken scoped-token registry refuses the boot.
func TestApplyFindingsComputeRefusesABrokenScopedRegistry(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{findingsread.DSNEnv: findingsReaderDSN, scopedTokensFileEnv: "/nonexistent/scoped-tokens.json"})
	srv := api.NewServer("key")
	err := applyFindingsCompute(srv, get, "key", newGraphReadRuntime(&boot{}, get), (&countingFindingsSource{}).source, &supplyChainChainSource{}, discardLog())
	if err == nil || !strings.Contains(err.Error(), "scoped-token chain") {
		t.Fatalf("err = %v, want a refusal naming the scoped-token chain", err)
	}
}

// TestApplyFindingsComputeMissingDSNServesLocal503 pins the degraded
// boot: graph configured with no reader DSN boots, names the missing
// piece, mounts the library db_ready=false, and PG-legged routes answer
// the local 503.
func TestApplyFindingsComputeMissingDSNServesLocal503(t *testing.T) {
	t.Parallel()

	get := bootEnv(graphEnv(nil))
	b := &boot{}
	srv := api.NewServer("key")
	b.api = srv
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	var logs bytes.Buffer
	if err := applyFindingsLanes(b, srv, get, "key", newGraphReadRuntime(b, get), &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(logs.String(), findingsread.DSNEnv) || !strings.Contains(logs.String(), `"db_ready":false`) {
		t.Fatalf("logs = %s, want the missing DSN named and db_ready=false", logs.String())
	}
	rec := findingsServe(srv, "key")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "findings compute is not configured") {
		t.Fatalf("serve = %d %q, want the local not-configured 503", rec.Code, rec.Body.String())
	}
}

// TestApplyFindingsComputeReadyReaderWiresDBReady pins that a probed
// reader lends its pool to the mux (db_ready=true) and a missing piece
// leaves the PG legs unready.
func TestApplyFindingsComputeReadyReaderWiresDBReady(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		src  *countingFindingsSource
		want string
	}{
		"ready":   {&countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 2)}}, `"db_ready":true`},
		"missing": {&countingFindingsSource{missing: []string{"schema probe for the findings reader role: absent (missing: table fact_records)"}}, `"db_ready":false`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			get := bootEnv(map[string]string{findingsread.DSNEnv: findingsReaderDSN})
			graph := newGraphReadRuntime(&boot{}, get)
			var logs bytes.Buffer
			srv := api.NewServer("key")
			if err := applyFindingsCompute(srv, get, "key", graph, tc.src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("err = %v", err)
			}
			if !strings.Contains(logs.String(), tc.want) || !strings.Contains(logs.String(), `"graph_ready":false`) {
				t.Errorf("logs = %s, want %s and graph_ready=false", logs.String(), tc.want)
			}
			if tc.src.calls != 1 || graph.loadBuilt || graph.openBuilt || graph.source != nil {
				t.Errorf("source calls %d, graph load %v open %v: want one source call and no graph load", tc.src.calls, graph.loadBuilt, graph.openBuilt)
			}
		})
	}
}

// TestFindingsGateGetenvIsTheCensusAllowList pins the filtered Getenv
// the mux mirrors: the secrets/IAM census contributes the empty set,
// so even the router-construction keys the census probe observed read
// empty, while the unfiltered environment still holds them.
func TestFindingsGateGetenvIsTheCensusAllowList(t *testing.T) {
	t.Parallel()

	if keys := findingsGetenvKeys(); len(keys) != 0 {
		t.Fatalf("allow-list = %v, want the empty secrets/IAM census set", keys)
	}
	vars := map[string]string{
		"ESHU_STATUS_SUMMARY_READ_ENABLED":      "true",
		"ESHU_INFRA_SEARCH_KEY_READ":            "x",
		"ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ": "true",
		findingsread.DSNEnv:                     findingsReaderDSN,
	}
	gated := findingsGateGetenv(bootEnv(vars))
	for k := range vars {
		if got := gated(k); got != "" {
			t.Errorf("gated getenv(%q) = %q, want empty", k, got)
		}
	}
}

// TestFindingsOpenGraphStep pins the graph step: absent never asks the
// graph; invalid config refuses without echoing the password; configured
// opens the shared source.
func TestFindingsOpenGraphStep(t *testing.T) {
	t.Parallel()

	log := discardLog()
	get := bootEnv(graphEnv(map[string]string{graphread.EnvDatabase: "system"}))
	graph := newGraphReadRuntime(&boot{}, get)
	if q, ready, err := findingsOpenGraph(graph, false, log); q != nil || ready || err != nil || graph.loadBuilt {
		t.Fatalf("absent = (%v, %v, %v), load %v: want nothing asked", q, ready, err, graph.loadBuilt)
	}
	if _, _, err := findingsOpenGraph(graph, true, log); err == nil || !strings.Contains(err.Error(), "findings compute") || strings.Contains(err.Error(), "pw") {
		t.Fatalf("invalid = %v, want a refusal without the password", err)
	}
	absent := newGraphReadRuntime(&boot{}, bootEnv(nil))
	if q, ready, err := findingsOpenGraph(absent, true, log); q != nil || ready || err != nil {
		t.Fatalf("absent = (%v, %v, %v), want not-ready without error", q, ready, err)
	}
	b := &boot{}
	configured := newGraphReadRuntime(b, bootEnv(graphEnv(nil)))
	q, ready, err := findingsOpenGraph(configured, true, log)
	if err != nil || !ready || q == nil {
		t.Fatalf("configured = (%v, %v, %v), want the shared runner", q, ready, err)
	}
	t.Cleanup(func() { _ = configured.source.Close(context.Background()) })
}

// countingFindingsSource is the seam-counting fake reader source.
type countingFindingsSource struct {
	reader  *findingsReader
	missing []string
	err     error
	calls   int
}

func (c *countingFindingsSource) source() (*findingsReader, []string, error) {
	c.calls++
	if c.err != nil {
		return nil, nil, c.err
	}
	if len(c.missing) > 0 {
		return nil, c.missing, nil
	}
	return c.reader, nil, nil
}

// TestFindingsMuxReceivesTheFilteredGetenv pins the wiring, not just
// the helper: the router construction keys the census probe observed
// must never reach the unfiltered environment through the mux build.
func TestFindingsMuxReceivesTheFilteredGetenv(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	getenv := func(k string) string {
		seen[k] = true
		return ""
	}
	scoped := &coreserve.ScopedTokenAuth{EnforcementConfigured: true}
	if _, err := buildFindingsMuxForFlag(scoped, getenv, "k", nil, nil, nil, slog.Default()); err != nil {
		t.Fatalf("buildFindingsMuxForFlag: %v", err)
	}
	for _, k := range []string{"ESHU_STATUS_SUMMARY_READ_ENABLED", "ESHU_INFRA_SEARCH_KEY_READ", "ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ"} {
		if seen[k] {
			t.Errorf("mux build read %q from the unfiltered environment", k)
		}
	}
}

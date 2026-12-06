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

// findingsFlagNames are the six flags, in boot order.
var findingsFlagNames = []string{
	api.DocumentationComputeEnvVar, api.SecretsIAMComputeEnvVar,
	api.IaCComputeEnvVar, api.IaCDeadComputeEnvVar,
	api.TerraformDriftComputeEnvVar, api.AWSRuntimeDriftComputeEnvVar,
}

// findingsServe issues one shared-key secrets/IAM list GET through the
// server's full handler.
func findingsServe(srv *api.Server, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v0/secrets-iam/posture-gaps?scope_id=S&limit=10", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, req)
	return rec
}

// TestApplyFindingsLanesOffOpensNothing pins the dark boot: every flag
// off reads the six flags and nothing else, leaves the lazy reader
// runtime unwarmed, opens no pool, and never asks the graph.
func TestApplyFindingsLanesOffOpensNothing(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{findingsread.DSNEnv: findingsReaderDSN}}
	b := &boot{}
	graph := newGraphReadRuntime(b, env.get)
	srv := api.NewServer("http://core.invalid", "key")
	b.api = srv
	if err := applyFindingsLanes(b, srv, env.get, "key", graph, &supplyChainChainSource{}, discardLog()); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	allowed := map[string]bool{}
	for _, n := range findingsFlagNames {
		allowed[n] = true
	}
	for key := range env.keys() {
		if !allowed[key] {
			t.Errorf("OFF read %q; only the six flags may be read", key)
		}
	}
	if b.findingsReader == nil || b.findingsReader.built || b.findingsReader.db != nil || len(b.pools) != 0 || graph.loadBuilt || graph.source != nil {
		t.Fatalf("OFF reader=%v built=%v db=%v pools=%v graph load=%v: want unwarmed lazy runtime and zero pools",
			b.findingsReader != nil,
			b.findingsReader != nil && b.findingsReader.built,
			b.findingsReader != nil && b.findingsReader.db != nil,
			closerNames(b), graph.loadBuilt)
	}
}

// TestApplyFindingsLanesEachFlagOpensTheReader pins that any one of
// the six flags builds the shared reader runtime (one pool for the
// five families), and the reader only once.
func TestApplyFindingsLanesEachFlagOpensTheReader(t *testing.T) {
	t.Parallel()

	for _, flag := range findingsFlagNames {
		t.Run(flag, func(t *testing.T) {
			t.Parallel()
			get := bootEnv(map[string]string{flag: "true"})
			b := &boot{}
			srv := api.NewServer("http://core.invalid", "key")
			b.api = srv
			var logs bytes.Buffer
			if err := applyFindingsLanes(b, srv, get, "key", newGraphReadRuntime(b, get), &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("err = %v", err)
			}
			if b.findingsReader == nil || !b.findingsReader.built {
				t.Fatal("an ON flag must build the shared reader runtime once")
			}
			if !strings.Contains(logs.String(), flag) || !strings.Contains(logs.String(), `"db_ready":false`) {
				t.Errorf("logs = %s, want the flag named and db_ready=false (no DSN)", logs.String())
			}
		})
	}
}

// TestApplyFindingsComputeNoEnforcementStaysUnmounted pins that ON with
// no shared key and no scoped-token file mounts no library and never
// asks the reader (an unenforced mux would answer anonymously).
func TestApplyFindingsComputeNoEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{api.SecretsIAMComputeEnvVar: "1"})
	src := &countingFindingsSource{}
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "")
	flags := api.FindingsFlagsFromEnv(get)
	srv.WithFindingsFlags(flags)
	if err := applyFindingsCompute(srv, get, "", flags, newGraphReadRuntime(&boot{}, get), src.source, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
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
// broken scoped-token registry refuses the boot under the ON flag.
func TestApplyFindingsComputeRefusesABrokenScopedRegistry(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{api.SecretsIAMComputeEnvVar: "1", scopedTokensFileEnv: "/nonexistent/scoped-tokens.json"})
	flags := api.FindingsFlagsFromEnv(get)
	srv := api.NewServer("http://core.invalid", "key")
	err := applyFindingsCompute(srv, get, "key", flags, newGraphReadRuntime(&boot{}, get), (&countingFindingsSource{}).source, &supplyChainChainSource{}, discardLog())
	if err == nil || !strings.Contains(err.Error(), "scoped-token chain") {
		t.Fatalf("err = %v, want a refusal naming the scoped-token chain", err)
	}
}

// TestApplyFindingsComputeMissingDSNServesLocal503 pins the degraded
// boot: ON with no reader DSN boots, names the missing piece, mounts
// the library not-ready, and a flipped route answers the local 503 —
// never the relay, never the library's nil-DB 500.
func TestApplyFindingsComputeMissingDSNServesLocal503(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{api.SecretsIAMComputeEnvVar: "1"})
	b := &boot{}
	srv := api.NewServer("http://core.invalid", "key")
	b.api = srv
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
	if len(b.pools) != 0 {
		t.Errorf("closers = %v, want no pool without a DSN", closerNames(b))
	}
}

// TestApplyFindingsComputeReadyReaderWiresDBReady pins that a probed
// reader lends its pool to the mux (db_ready=true) and a missing piece
// leaves the PG legs unready. The secrets/IAM flag asks the graph
// config; with none set the graph stays not-ready and nothing opens.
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
			get := bootEnv(map[string]string{api.SecretsIAMComputeEnvVar: "1"})
			graph := newGraphReadRuntime(&boot{}, get)
			var logs bytes.Buffer
			srv := api.NewServer("http://core.invalid", "key")
			flags := api.FindingsFlagsFromEnv(get)
			if err := applyFindingsCompute(srv, get, "key", flags, graph, tc.src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("err = %v", err)
			}
			if !strings.Contains(logs.String(), tc.want) || !strings.Contains(logs.String(), `"graph_ready":false`) {
				t.Errorf("logs = %s, want %s and graph_ready=false", logs.String(), tc.want)
			}
			if tc.src.calls != 1 || !graph.loadBuilt || graph.openBuilt || graph.source != nil {
				t.Errorf("source calls %d, graph load %v open %v: want one source call, the config read, no open", tc.src.calls, graph.loadBuilt, graph.openBuilt)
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

// TestFindingsOpenGraphStep pins the graph step: only the secrets/IAM
// flag needs the graph; unneeded never asks the graph; needed with an
// invalid config refuses under the flag without echoing the password;
// needed and absent leaves the graph not-ready; needed and configured
// opens the shared source.
func TestFindingsOpenGraphStep(t *testing.T) {
	t.Parallel()

	for flags, want := range map[api.FindingsFlags]bool{
		{}:                                   false,
		{Documentation: true}:                false,
		{IaCDead: true}:                      false,
		{TerraformDrift: true}:               false,
		{AWSRuntimeDrift: true}:              false,
		{Documentation: true, IaCDead: true}: false,
		{Documentation: true, TerraformDrift: true}:                                       false,
		{Documentation: true, IaCDead: true, TerraformDrift: true, AWSRuntimeDrift: true}: false,
		{SecretsIAM: true}: true,
		{IaC: true}:        true,
		{Documentation: true, SecretsIAM: true, IaC: true, IaCDead: true, TerraformDrift: true, AWSRuntimeDrift: true}: true,
	} {
		if got := findingsNeedsGraph(flags); got != want {
			t.Errorf("findingsNeedsGraph(%+v) = %v, want %v", flags, got, want)
		}
	}
	log := discardLog()
	get := bootEnv(graphEnv(map[string]string{graphread.EnvDatabase: "system"}))
	graph := newGraphReadRuntime(&boot{}, get)
	if q, ready, err := findingsOpenGraph(graph, false, api.SecretsIAMComputeEnvVar, log); q != nil || ready || err != nil || graph.loadBuilt {
		t.Fatalf("unneeded = (%v, %v, %v), load %v: want nothing asked", q, ready, err, graph.loadBuilt)
	}
	if _, _, err := findingsOpenGraph(graph, true, api.SecretsIAMComputeEnvVar, log); err == nil || !strings.Contains(err.Error(), api.SecretsIAMComputeEnvVar) || strings.Contains(err.Error(), "pw") {
		t.Fatalf("invalid = %v, want a refusal under the flag without the password", err)
	}
	absent := newGraphReadRuntime(&boot{}, bootEnv(nil))
	if q, ready, err := findingsOpenGraph(absent, true, api.SecretsIAMComputeEnvVar, log); q != nil || ready || err != nil {
		t.Fatalf("absent = (%v, %v, %v), want not-ready without error", q, ready, err)
	}
	b := &boot{}
	configured := newGraphReadRuntime(b, bootEnv(graphEnv(nil)))
	q, ready, err := findingsOpenGraph(configured, true, api.SecretsIAMComputeEnvVar, log)
	if err != nil || !ready || q == nil {
		t.Fatalf("configured = (%v, %v, %v), want the shared runner", q, ready, err)
	}
	t.Cleanup(func() { _ = configured.source.Close(context.Background()) })
}

// TestFindingsFlagLabel pins the refusal label: the ON flag names,
// joined in boot order.
func TestFindingsFlagLabel(t *testing.T) {
	t.Parallel()

	if got := findingsFlagLabel(api.FindingsFlags{SecretsIAM: true}); got != api.SecretsIAMComputeEnvVar {
		t.Errorf("label = %q", got)
	}
	want := api.DocumentationComputeEnvVar + "," + api.IaCDeadComputeEnvVar + "," + api.TerraformDriftComputeEnvVar + "," + api.AWSRuntimeDriftComputeEnvVar
	if got := findingsFlagLabel(api.FindingsFlags{Documentation: true, IaCDead: true, TerraformDrift: true, AWSRuntimeDrift: true}); got != want {
		t.Errorf("label = %q, want %q", got, want)
	}
	if got := findingsFlagLabel(api.FindingsFlags{TerraformDrift: true}); got != api.TerraformDriftComputeEnvVar {
		t.Errorf("terraform drift label = %q, want %q", got, api.TerraformDriftComputeEnvVar)
	}
	if got := findingsFlagLabel(api.FindingsFlags{AWSRuntimeDrift: true}); got != api.AWSRuntimeDriftComputeEnvVar {
		t.Errorf("aws drift label = %q, want %q", got, api.AWSRuntimeDriftComputeEnvVar)
	}
}

// TestApplyFindingsComputeAWSRuntimeDriftOpensPGOnlyNoGraph pins the
// #369 PG-only boot: AWSRuntimeDrift=true alone opens PG only (never
// reads or opens the graph runtime even when a complete graph env is
// present), sets db_ready=true and graph_ready=false, and without a
// reader DSN answers local 503 for POST /api/v0/aws/runtime-drift/findings.
func TestApplyFindingsComputeAWSRuntimeDriftOpensPGOnlyNoGraph(t *testing.T) {
	t.Parallel()

	vars := graphEnv(map[string]string{api.AWSRuntimeDriftComputeEnvVar: "1"})
	delete(vars, api.DeltaUnionComputeEnvVar)
	get := bootEnv(vars)
	b := &boot{}
	graph := newGraphReadRuntime(b, get)
	src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 2)}}
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	flags := api.FindingsFlagsFromEnv(get)
	srv.WithFindingsFlags(flags)
	if err := applyFindingsCompute(srv, get, "key", flags, graph, src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(logs.String(), `"db_ready":true`) || !strings.Contains(logs.String(), `"graph_ready":false`) || !strings.Contains(logs.String(), api.AWSRuntimeDriftComputeEnvVar) {
		t.Fatalf("logs = %s, want db_ready=true, graph_ready=false, and %s", logs.String(), api.AWSRuntimeDriftComputeEnvVar)
	}
	if src.calls != 1 || graph.loadBuilt || graph.openBuilt || graph.source != nil {
		t.Fatalf("source calls %d, graph load %v open %v: want 1 PG source call and zero graph runtime calls", src.calls, graph.loadBuilt, graph.openBuilt)
	}

	// Missing DSN on AWSRuntimeDrift=true alone boots degraded and serves local 503.
	b2 := &boot{}
	srv2 := api.NewServer("http://core.invalid", "key")
	b2.api = srv2
	get2 := bootEnv(map[string]string{api.AWSRuntimeDriftComputeEnvVar: "true"})
	if err := applyFindingsLanes(b2, srv2, get2, "key", newGraphReadRuntime(b2, get2), &supplyChainChainSource{}, discardLog()); err != nil {
		t.Fatalf("missing DSN err = %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/aws/runtime-drift/findings", strings.NewReader(`{"account_id":"123456789012"}`))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv2.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "findings compute is not configured") {
		t.Fatalf("missing DSN serve = %d %q, want local 503", rec.Code, rec.Body.String())
	}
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
	if _, err := buildFindingsMuxForFlag(scoped, getenv, "k", nil, nil, nil, slog.Default(), "flag"); err != nil {
		t.Fatalf("buildFindingsMuxForFlag: %v", err)
	}
	for _, k := range []string{"ESHU_STATUS_SUMMARY_READ_ENABLED", "ESHU_INFRA_SEARCH_KEY_READ", "ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ"} {
		if seen[k] {
			t.Errorf("mux build read %q from the unfiltered environment", k)
		}
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

type investigationsLaneCase struct {
	lane api.WaveComputeLane
	path string
}

var investigationsLaneCases = []investigationsLaneCase{
	{api.WaveLaneInvestigationsDeployableUnit, "/api/v0/investigations/deployable-unit/packet?scope_id=s1&generation_id=g1"},
	{api.WaveLaneInvestigationsDrift, "/api/v0/investigations/drift/packet?scope_id=aws-1"},
	{api.WaveLaneInvestigationsServices, "/api/v0/investigations/services/payments"},
	{api.WaveLaneInvestigationsSupplyChainImpact, "/api/v0/investigations/supply-chain/impact/packet?finding_id=f1"},
}

func investigationsReadyEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	if _, ok := vars[pgpools.ReadDSNEnv]; !ok {
		vars[pgpools.ReadDSNEnv] = "postgres://eshu_api_read:pw@127.0.0.1:1/eshu?sslmode=disable"
	}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

// wireTestInvestigationsBoot stages the one cohesive read pool
// (#889) shared by the findings, impact, supply-chain, and evidence
// readers when the env carries a parseable read DSN, and returns the
// shared DB handle every lane must bind.
func wireTestInvestigationsBoot(t *testing.T, getenv func(string) string) (*boot, *api.Server, *graphReadRuntime, *sql.DB) {
	t.Helper()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	shared := statusFakePool(t, 2)
	if getenv != nil && strings.HasPrefix(getenv(pgpools.ReadDSNEnv), "postgres://") {
		b.pgPools = stagedPGRead(shared)
	}
	b.findingsReader = newFindingsReaderRuntime(b, srv, getenv, nil)
	b.impactReader = newImpactReaderRuntime(b, srv, getenv, nil)
	b.supplyChainReader = newSupplyChainReaderRuntime(b, srv, getenv, nil)

	graph := newGraphReadRuntime(b, getenv)
	return b, srv, graph, shared
}

// investigationsReadersUnbuilt reports whether no investigations
// reader source has built yet (the cohesive "opened nothing" check).
func investigationsReadersUnbuilt(b *boot) bool {
	if b == nil {
		return true
	}
	if b.findingsReader != nil && b.findingsReader.built {
		return false
	}
	if b.impactReader != nil && b.impactReader.built {
		return false
	}
	if b.supplyChainReader != nil && b.supplyChainReader.built {
		return false
	}
	return !evidenceRuntimeFor(waveLaneBootDeps{Boot: b}).built
}

func TestInvestigationsBootRegisteredInInit(t *testing.T) {
	t.Parallel()
	for _, tc := range investigationsLaneCases {
		if waveLaneWirers[tc.lane] == nil {
			t.Errorf("waveLaneWirers[%s] is nil; want registered in init()", tc.lane)
		}
	}
}

func TestInvestigationsBootUnconfiguredOpensNothing(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{
		pgpools.ReadMaxConnsEnv: "4",
		graphread.EnvMaxConns:   "4",
	}}
	b, _, graph, _ := wireTestInvestigationsBoot(t, env.get)
	srv := api.NewServer("key")
	b.api = srv

	wirers := map[api.WaveComputeLane]waveLaneWirer{}
	for _, tc := range investigationsLaneCases {
		wirers[tc.lane] = waveLaneWirers[tc.lane]
	}
	if err := applyWaveComputeLanes(srv, wirers, waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: env.get, APIKey: "key", Graph: graph,
	}); err != nil {
		t.Fatalf("unconfigured boot err = %v", err)
	}
	if !investigationsReadersUnbuilt(b) || graph.loadBuilt || graph.openBuilt || len(b.pools) != 0 {
		t.Fatalf("unconfigured opened stores: readersUnbuilt=%v loadBuilt=%v openBuilt=%v pools=%d",
			investigationsReadersUnbuilt(b), graph.loadBuilt, graph.openBuilt, len(b.pools))
	}
	h := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range investigationsLaneCases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveBootReq(http.MethodGet, tc.path, "", "Bearer key"))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unconfigured %s = %d %q, want local unconfigured 503", tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestInvestigationsBootInvalidProfileRefusesAllFour(t *testing.T) {
	t.Parallel()
	for _, tc := range investigationsLaneCases {
		t.Run(string(tc.lane), func(t *testing.T) {
			t.Parallel()
			vars := investigationsReadyEnv(map[string]string{
				contentQueryProfileEnv: "staging",
			})
			b, srv, graph, _ := wireTestInvestigationsBoot(t, bootEnv(vars))
			err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{tc.lane: waveLaneWirers[tc.lane]}, waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: "key", Graph: graph,
			})
			if err == nil || !strings.Contains(err.Error(), contentQueryProfileEnv) || !strings.Contains(err.Error(), string(tc.lane)) {
				t.Fatalf("err = %v, want refusal naming %s and %s", err, contentQueryProfileEnv, tc.lane)
			}
			if !investigationsReadersUnbuilt(b) || graph.loadBuilt {
				t.Fatalf("invalid profile touched stores: readersUnbuilt=%v graphLoaded=%v", investigationsReadersUnbuilt(b), graph.loadBuilt)
			}
		})
	}
}

func TestInvestigationsBootFailClosed503ZeroCoreCalls(t *testing.T) {
	t.Parallel()

	// 1. Missing apiKey on all four lanes returns missing without opening stores.
	for _, tc := range investigationsLaneCases {
		t.Run("missing_apikey/"+string(tc.lane), func(t *testing.T) {
			t.Parallel()
			vars := investigationsReadyEnv(nil)
			b, srv, graph, _ := wireTestInvestigationsBoot(t, bootEnv(vars))
			h, missing, err := waveLaneWirers[tc.lane](waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: "", Graph: graph,
			})
			if err != nil || h != nil || len(missing) != 1 || !strings.Contains(missing[0], "enforcement source") {
				t.Fatalf("missing apiKey = (%v, %v, %v), want missing enforcement source", h, missing, err)
			}
			if !investigationsReadersUnbuilt(b) || graph.loadBuilt {
				t.Fatalf("missing apiKey touched stores: readersUnbuilt=%v graphLoaded=%v", investigationsReadersUnbuilt(b), graph.loadBuilt)
			}
		})
	}

	// 2. Unset DSN / absent graph fail closed with local 503 and zero core calls (zero panics on #240/#241).
	for _, tc := range investigationsLaneCases {
		t.Run("missing_stores_503/"+string(tc.lane), func(t *testing.T) {
			t.Parallel()
			vars := map[string]string{}
			b, _, graph, _ := wireTestInvestigationsBoot(t, bootEnv(vars))
			srv := api.NewServer("key")
			b.api = srv
			log, buf := bootLog()
			if err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{tc.lane: waveLaneWirers[tc.lane]}, waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: "key", Graph: graph, Log: log,
			}); err != nil {
				t.Fatalf("missing stores must not refuse boot: %v", err)
			}
			if !investigationsReadersUnbuilt(b) {
				t.Fatal("missing stores built a reader, want none")
			}
			if !strings.Contains(buf.String(), `"level":"ERROR"`) {
				t.Errorf("logs = %s, want ERROR line", buf.String())
			}
			rec := httptest.NewRecorder()
			srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, tc.path, "", "Bearer key"))
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("status=%d body=%q, want local unconfigured 503", rec.Code, rec.Body.String())
			}
		})
	}

	// 3. Explicit boxed-nil / nil-runtime / nil-graph / nil-opened branches never panic.
	t.Run("nil_runtime_and_nil_db_guards", func(t *testing.T) {
		t.Parallel()
		// #240 nil reader / nil DB / reader error.
		boom := errors.New("evidence boom")
		evEnv := bootEnv(map[string]string{pgpools.ReadDSNEnv: "postgres://ev:pw@127.0.0.1:1/eshu?sslmode=disable"})
		for name, fn := range map[string]func(waveLaneBootDeps) (*evidenceReader, []string, error){
			"nil_reader": func(waveLaneBootDeps) (*evidenceReader, []string, error) { return nil, nil, nil },
			"nil_db":     func(waveLaneBootDeps) (*evidenceReader, []string, error) { return &evidenceReader{}, nil, nil },
		} {
			h, m, err := wireInvestigationsDeployableUnitWith(waveLaneBootDeps{APIKey: "k", Getenv: evEnv}, fn, localquery.NewCoreServeMux)
			if err != nil || h != nil || len(m) != 1 {
				t.Fatalf("#240 %s = (%v, %v, %v), want missing", name, h, m, err)
			}
		}
		if _, _, err := wireInvestigationsDeployableUnitWith(
			waveLaneBootDeps{APIKey: "k", Getenv: evEnv},
			func(waveLaneBootDeps) (*evidenceReader, []string, error) { return nil, nil, boom },
			localquery.NewCoreServeMux,
		); !errors.Is(err, boom) {
			t.Fatalf("#240 err = %v, want %v", err, boom)
		}

		// #241 nil boot and reader error.
		if h, m, err := wireInvestigationsDriftCompute(waveLaneBootDeps{APIKey: "k", Getenv: bootEnv(nil)}); err != nil || h != nil || len(m) != 1 {
			t.Fatalf("#241 nil boot = (%v, %v, %v), want missing", h, m, err)
		}
		// Cohesive boot (#889): the lane sees a never-opened read
		// pool as a missing piece; the malformed DSN itself
		// refuses in pgpools.LoadConfig at pool open.
		badFindEnv := bootEnv(map[string]string{pgpools.ReadDSNEnv: ":::bad"})
		bDriftErr := &boot{findingsReader: newFindingsReaderRuntime(&boot{}, nil, badFindEnv, nil)}
		if h, m, err := wireInvestigationsDriftCompute(waveLaneBootDeps{Boot: bDriftErr, APIKey: "k", Getenv: badFindEnv}); err != nil || h != nil || len(m) != 1 {
			t.Fatalf("#241 unopened pool = (%v, %v, %v), want missing", h, m, err)
		}
		badSrv := api.NewServer("k")
		if _, err := openPGPools(&boot{api: badSrv}, badSrv, badFindEnv, nil); err == nil {
			t.Fatal("#241 bad DSN must refuse at pg pool open")
		}

		// #242 and #243 nil graph, invalid graph URI, missing runtime, missing PG DSN (graph ready), open error, open nil.
		readyGraphEnv := bootEnv(graphEnv(nil))
		for _, lane := range []api.WaveComputeLane{api.WaveLaneInvestigationsServices, api.WaveLaneInvestigationsSupplyChainImpact} {
			w := waveLaneWirers[lane]
			// Nil graph -> missing.
			if h, m, err := w(waveLaneBootDeps{APIKey: "k", Getenv: readyGraphEnv}); err != nil || h != nil || len(m) != 1 {
				t.Fatalf("%s nil graph = (%v, %v, %v), want missing", lane, h, m, err)
			}
			// Invalid graph URI with valid PG DSNs refuses boot without opening PG.
			badGraphVars := investigationsReadyEnv(map[string]string{graphread.EnvURI: ":::bad"})
			bBadGraph, srvBadGraph, gBadGraph, _ := wireTestInvestigationsBoot(t, bootEnv(badGraphVars))
			if _, _, err := w(waveLaneBootDeps{Boot: bBadGraph, Server: srvBadGraph, APIKey: "k", Getenv: bootEnv(badGraphVars), Graph: gBadGraph}); err == nil || !investigationsReadersUnbuilt(bBadGraph) {
				t.Fatalf("%s invalid graph URI = (err=%v, readersUnbuilt=%v), want error before any reader builds", lane, err, investigationsReadersUnbuilt(bBadGraph))
			}
			// Absent graph URI (all ESHU_API_GRAPH_READ_* unset) with valid PG DSNs returns missing without opening PG.
			noGraphVars := investigationsReadyEnv(nil)
			for _, k := range []string{graphBackendEnvVar, graphread.EnvURI, graphread.EnvUsername, graphread.EnvPassword, graphread.EnvDatabase} {
				delete(noGraphVars, k)
			}
			bNoGraph, srvNoGraph, gNoGraph, _ := wireTestInvestigationsBoot(t, bootEnv(noGraphVars))
			if h, m, err := w(waveLaneBootDeps{Boot: bNoGraph, Server: srvNoGraph, APIKey: "k", Getenv: bootEnv(noGraphVars), Graph: gNoGraph}); err != nil || h != nil || len(m) != 1 || !strings.Contains(m[0], graphread.EnvURI) || !investigationsReadersUnbuilt(bNoGraph) {
				t.Fatalf("%s absent graph URI = (%v, %v, %v, readersUnbuilt=%v), want missing %s before any reader builds", lane, h, m, err, investigationsReadersUnbuilt(bNoGraph), graphread.EnvURI)
			}
			// Absent graph URI with remaining ESHU_API_GRAPH_READ_* set and valid PG DSNs returns missing (DERIVED-1 presence gate) without opening PG.
			halfGraphVars := investigationsReadyEnv(nil)
			delete(halfGraphVars, graphread.EnvURI)
			bHalfGraph, srvHalfGraph, gHalfGraph, _ := wireTestInvestigationsBoot(t, bootEnv(halfGraphVars))
			if h, m, err := w(waveLaneBootDeps{Boot: bHalfGraph, Server: srvHalfGraph, APIKey: "k", Getenv: bootEnv(halfGraphVars), Graph: gHalfGraph}); err != nil || h != nil || len(m) != 1 || !strings.Contains(m[0], graphread.EnvURI) || !investigationsReadersUnbuilt(bHalfGraph) {
				t.Fatalf("%s missing graph URI with partial config = (%v, %v, %v, readersUnbuilt=%v), want missing %s before any reader builds", lane, h, m, err, investigationsReadersUnbuilt(bHalfGraph), graphread.EnvURI)
			}
			// Valid graph + nil boot -> missing reader runtime.
			goodGraph := newGraphReadRuntime(&boot{}, readyGraphEnv)
			if h, m, err := w(waveLaneBootDeps{APIKey: "k", Getenv: readyGraphEnv, Graph: goodGraph}); err != nil || h != nil || len(m) != 1 {
				t.Fatalf("%s nil boot = (%v, %v, %v), want missing", lane, h, m, err)
			}
			// Valid graph + unset PG DSN -> missing PG without opening Neo4j.
			bNoPG, srvNoPG, gNoPG, _ := wireTestInvestigationsBoot(t, readyGraphEnv)
			if h, m, err := w(waveLaneBootDeps{Boot: bNoPG, Server: srvNoPG, APIKey: "k", Getenv: readyGraphEnv, Graph: gNoPG}); err != nil || h != nil || len(m) != 1 || gNoPG.openBuilt {
				t.Fatalf("%s unset PG = (%v, %v, %v, openBuilt=%v), want missing without opening graph", lane, h, m, err, gNoPG.openBuilt)
			}
			// Valid graph + unparseable PG DSN -> the pool never
			// opens (LoadConfig refusal in production), so the
			// lane reports the reader pool missing.
			badPGVars := graphEnv(map[string]string{pgpools.ReadDSNEnv: ":::bad"})
			bBadPG, srvBadPG, gBadPG, _ := wireTestInvestigationsBoot(t, bootEnv(badPGVars))
			if h, m, err := w(waveLaneBootDeps{Boot: bBadPG, Server: srvBadPG, APIKey: "k", Getenv: bootEnv(badPGVars), Graph: gBadPG}); err != nil || h != nil || len(m) != 1 {
				t.Fatalf("%s bad PG DSN = (%v, %v, %v), want missing reader pool", lane, h, m, err)
			}
			// Valid graph + ready PG + graph.open error -> error.
			readyAll := bootEnv(investigationsReadyEnv(nil))
			bOpenErr, srvOpenErr, gOpenErr, _ := wireTestInvestigationsBoot(t, readyAll)
			gOpenErr.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, boom }
			if _, _, err := w(waveLaneBootDeps{Boot: bOpenErr, Server: srvOpenErr, APIKey: "k", Getenv: readyAll, Graph: gOpenErr}); !errors.Is(err, boom) {
				t.Fatalf("%s graph open err = %v, want %v", lane, err, boom)
			}
			// Valid graph + ready PG + graph.open returns (nil, nil) -> missing.
			bOpenNil, srvOpenNil, gOpenNil, _ := wireTestInvestigationsBoot(t, readyAll)
			gOpenNil.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, nil }
			if h, m, err := w(waveLaneBootDeps{Boot: bOpenNil, Server: srvOpenNil, APIKey: "k", Getenv: readyAll, Graph: gOpenNil}); err != nil || h != nil || len(m) != 1 {
				t.Fatalf("%s graph open nil = (%v, %v, %v), want missing", lane, h, m, err)
			}
		}
	})
}

func TestInvestigationsBootWiredDepsAndSupplyChainAllowlist(t *testing.T) {
	t.Parallel()

	vars := investigationsReadyEnv(map[string]string{
		supplyChainWinnersGateEnv: "true",
		supplyChainRollupGateEnv:  "false",
		"UNRELATED_SECRET_TOKEN":  "hunter2",
		contentQueryProfileEnv:    "production",
	})
	get := bootEnv(vars)

	capture := func(got *localquery.CoreServeDeps) investigationsMuxBuilder {
		return func(deps localquery.CoreServeDeps) (http.Handler, error) {
			*got = deps
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }), nil
		}
	}

	// Cohesive boot (#889): every investigations lane binds the
	// one shared read pool staged on the boot.
	b, srv, graph, sharedDB := wireTestInvestigationsBoot(t, get)
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: get, APIKey: "secret-key", Graph: graph}

	// #240 PG-only, empty Getenv.
	var d240 localquery.CoreServeDeps
	if h, m, err := wireInvestigationsDeployableUnitWith(deps, evidenceReaderFor, capture(&d240)); err != nil || len(m) != 0 || h == nil {
		t.Fatalf("#240 = (%v, %v, %v)", h, m, err)
	}
	assertCommonInvestigationsDeps(t, "#240", d240, false)
	if d240.DB != sharedDB {
		t.Fatalf("#240 must bind the shared read pool (got %p, want %p)", d240.DB, sharedDB)
	}
	if d240.Getenv(supplyChainWinnersGateEnv) != "" || d240.Getenv("UNRELATED_SECRET_TOKEN") != "" {
		t.Errorf("#240 Getenv must block all keys")
	}

	// #241 PG-only, empty Getenv.
	var d241 localquery.CoreServeDeps
	if h, m, err := wireInvestigationsDriftWith(deps, capture(&d241)); err != nil || len(m) != 0 || h == nil {
		t.Fatalf("#241 = (%v, %v, %v)", h, m, err)
	}
	assertCommonInvestigationsDeps(t, "#241", d241, false)
	if d241.DB != sharedDB {
		t.Fatalf("#241 must bind the shared read pool (got %p, want %p)", d241.DB, sharedDB)
	}
	if d241.Getenv(supplyChainRollupGateEnv) != "" || d241.Getenv("UNRELATED_SECRET_TOKEN") != "" {
		t.Errorf("#241 Getenv must block all keys")
	}

	// #242 dual-store, empty Getenv.
	var d242 localquery.CoreServeDeps
	if h, m, err := wireInvestigationsServicesWith(deps, capture(&d242)); err != nil || len(m) != 0 || h == nil {
		t.Fatalf("#242 = (%v, %v, %v)", h, m, err)
	}
	assertCommonInvestigationsDeps(t, "#242", d242, true)
	if d242.DB != sharedDB {
		t.Fatalf("#242 must bind the shared read pool (got %p, want %p)", d242.DB, sharedDB)
	}
	if d242.Getenv(supplyChainWinnersGateEnv) != "" || d242.Getenv("UNRELATED_SECRET_TOKEN") != "" {
		t.Errorf("#242 Getenv must block all keys")
	}

	// #243 dual-store, allowlists ONLY winners + rollup gates.
	var d243 localquery.CoreServeDeps
	if h, m, err := wireInvestigationsSupplyChainImpactWith(deps, capture(&d243)); err != nil || len(m) != 0 || h == nil {
		t.Fatalf("#243 = (%v, %v, %v)", h, m, err)
	}
	assertCommonInvestigationsDeps(t, "#243", d243, true)
	if d243.DB != sharedDB {
		t.Fatalf("#243 must bind the shared read pool (got %p, want %p)", d243.DB, sharedDB)
	}
	if got := d243.Getenv(supplyChainWinnersGateEnv); got != "true" {
		t.Errorf("#243 Getenv(%s) = %q, want true", supplyChainWinnersGateEnv, got)
	}
	if got := d243.Getenv(supplyChainRollupGateEnv); got != "false" {
		t.Errorf("#243 Getenv(%s) = %q, want false", supplyChainRollupGateEnv, got)
	}
	if got := d243.Getenv("UNRELATED_SECRET_TOKEN"); got != "" {
		t.Errorf("#243 Getenv(UNRELATED_SECRET_TOKEN) = %q, want empty", got)
	}

	// Production wirers (real localquery.NewCoreServeMux) succeed end-to-end.
	for _, tc := range investigationsLaneCases {
		h, m, err := waveLaneWirers[tc.lane](deps)
		if err != nil || len(m) != 0 || h == nil {
			t.Fatalf("real wirer %s = (%v, %v, %v), want ready mux", tc.lane, h, m, err)
		}
	}

	// Mux build error wraps flag name on all four lanes.
	muxErr := errors.New("mux build failed")
	failBuild := func(localquery.CoreServeDeps) (http.Handler, error) { return nil, muxErr }
	if _, _, err := wireInvestigationsDeployableUnitWith(deps, evidenceReaderFor, failBuild); !errors.Is(err, muxErr) {
		t.Errorf("#240 mux err = %v", err)
	}
	if _, _, err := wireInvestigationsDriftWith(deps, failBuild); !errors.Is(err, muxErr) {
		t.Errorf("#241 mux err = %v", err)
	}
	if _, _, err := wireInvestigationsServicesWith(deps, failBuild); !errors.Is(err, muxErr) {
		t.Errorf("#242 mux err = %v", err)
	}
	if _, _, err := wireInvestigationsSupplyChainImpactWith(deps, failBuild); !errors.Is(err, muxErr) {
		t.Errorf("#243 mux err = %v", err)
	}

	// Defaulting nil Getenv/Log cleanly.
	norm := normalizeInvestigationsDeps(waveLaneBootDeps{})
	if norm.Getenv == nil || norm.Log == nil {
		t.Fatal("normalizeInvestigationsDeps must default Getenv and Log")
	}
}

func assertCommonInvestigationsDeps(t *testing.T, label string, d localquery.CoreServeDeps, wantGraph bool) {
	t.Helper()
	if d.DB == nil {
		t.Errorf("%s: DB is nil", label)
	}
	if wantGraph {
		if d.Graph == nil || d.GraphBackend != localquery.GraphBackendNeo4j {
			t.Errorf("%s: Graph=%v GraphBackend=%q, want non-nil neo4j", label, d.Graph, d.GraphBackend)
		}
	} else if d.Graph != nil {
		t.Errorf("%s: Graph = %v, want nil (PG-only)", label, d.Graph)
	}
	if d.GraphDriven {
		t.Errorf("%s: GraphDriven = true, want false", label)
	}
	if d.Profile != localquery.QueryProfile("production") {
		t.Errorf("%s: Profile = %q, want production", label, d.Profile)
	}
	if d.ScopedTokenResolver != nil || d.GovernanceAudit != nil {
		t.Errorf("%s: ScopedTokenResolver=%v GovernanceAudit=%v, want both nil", label, d.ScopedTokenResolver, d.GovernanceAudit)
	}
	if !d.AuthEnforcementConfigured || d.APIKey != "secret-key" {
		t.Errorf("%s: auth enforcement=%v apiKey=%q", label, d.AuthEnforcementConfigured, d.APIKey)
	}
}

func TestInvestigationsBootLazyPrimaryLineOverflowRefused(t *testing.T) {
	t.Parallel()
	share := poolbudget.PrimaryPerReplicaShare()

	for _, tc := range investigationsLaneCases {
		t.Run(string(tc.lane), func(t *testing.T) {
			t.Parallel()
			vars := investigationsReadyEnv(nil)
			b, srv, graph, _ := wireTestInvestigationsBoot(t, bootEnv(vars))
			// Reserve share-1 on wavePrimaryPools so opening any 2-conn reader overflows share.
			b.wavePrimaryPools = append(b.wavePrimaryPools, primaryLineTerm{name: "prior wave pool", conns: share - 1})
			err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{tc.lane: waveLaneWirers[tc.lane]}, waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: bootEnv(vars), APIKey: "key", Graph: graph,
			})
			if err == nil || !strings.Contains(err.Error(), "primary-line pool budget") || !strings.Contains(err.Error(), string(tc.lane)) {
				t.Fatalf("%s overflow err = %v, want primary-line refusal naming %s", tc.lane, err, tc.lane)
			}
		})
	}
}

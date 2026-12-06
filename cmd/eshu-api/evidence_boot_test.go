// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/evidenceread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/statusread"
)

const evidenceBundleStatusTestDSN = "postgres://stuser:stsecret@sthost.invalid:5432/stdb?sslmode=disable"

var allEvidenceWaveLanes = []api.WaveComputeLane{
	api.WaveLaneEvidenceAdmissionDecisions,
	api.WaveLaneEvidenceBundle,
	api.WaveLaneEvidenceRelationships,
	api.WaveLaneEvidenceCitations,
}

func TestEvidenceBootRegistersAllFourWirersAndOffOpensNothing(t *testing.T) {
	t.Parallel()

	for _, lane := range allEvidenceWaveLanes {
		if waveLaneWirers[lane] == nil {
			t.Fatalf("waveLaneWirers[%s] = nil, want registered wirer from init()", lane)
		}
	}

	var coreHits atomic.Int32
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer core.Close()

	env := &recordingEnv{vars: map[string]string{
		evidenceread.DSNEnv:    evidenceBootTestDSN,
		statusread.DSNEnv:      evidenceBundleStatusTestDSN,
		graphread.EnvURI:       "bolt://graph.invalid:7687",
		contentQueryProfileEnv: "staging",
		statusSummaryReadEnv:   "true",
		statusSummaryStaleEnv:  "junk",
	}}
	srv := api.NewServer(core.URL, "key")
	b := &boot{api: srv}
	b.statusReader = newStatusReaderRuntime(b, srv, env.get, discardLog())
	b.statusGraph = newStatusGraphRuntime(b, env.get, nil, discardLog())
	b.statusReader.open = func(statusread.Config, statusread.OpenOptions) (*sql.DB, error) {
		t.Fatal("statusReader.open must not run when all evidence flags are OFF")
		return nil, nil
	}
	b.statusGraph.open = func(graphread.Config) (*graphread.StatusRunner, error) {
		t.Fatal("statusGraph.open must not run when all evidence flags are OFF")
		return nil, nil
	}

	if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: env.get, APIKey: "key", Log: discardLog(),
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes OFF = %v", err)
	}
	for _, forbidden := range []string{
		evidenceread.DSNEnv, statusread.DSNEnv, graphread.EnvURI,
		contentQueryProfileEnv, statusSummaryReadEnv, statusSummaryStaleEnv,
	} {
		if env.keys()[forbidden] {
			t.Fatalf("OFF read forbidden env key %s", forbidden)
		}
	}
	if len(b.pools) != 0 || len(b.wavePrimaryPools) != 0 {
		t.Fatalf("OFF opened pools=%d wavePrimaryPools=%d, want 0/0", len(b.pools), len(b.wavePrimaryPools))
	}

	h := srv.Handler(api.DefaultV0Sunset)
	for _, req := range []*http.Request{
		waveBootReq(http.MethodGet, "/api/v0/evidence/admission-decisions", "", "Bearer key"),
		waveBootReq(http.MethodGet, "/api/v0/evidence/bundle", "", "Bearer key"),
		waveBootReq(http.MethodGet, "/api/v0/evidence/relationships/rel-1", "", "Bearer key"),
		waveBootReq(http.MethodPost, "/api/v0/evidence/citations", `{"handles":[]}`, "Bearer key"),
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("OFF %s %s = %d, want 202 core forward", req.Method, req.URL.Path, rec.Code)
		}
	}
	if coreHits.Load() != 4 {
		t.Fatalf("OFF core hits = %d, want 4", coreHits.Load())
	}
}

func TestEvidenceBootInvalidQueryProfileRefusesBoot(t *testing.T) {
	t.Parallel()

	for _, lane := range allEvidenceWaveLanes {
		t.Run(string(lane), func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("http://core.invalid", "key")
			b := &boot{api: srv}
			env := bootEnv(map[string]string{api.WaveComputeEnvVar(lane): "true", contentQueryProfileEnv: "local_lightweight"})
			err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key"})
			if err == nil || !strings.Contains(err.Error(), contentQueryProfileEnv) || !strings.Contains(err.Error(), api.WaveComputeEnvVar(lane)) {
				t.Fatalf("invalid profile err = %v, want refusal naming %s and %s", err, contentQueryProfileEnv, api.WaveComputeEnvVar(lane))
			}
			if len(b.pools) != 0 || len(b.wavePrimaryPools) != 0 {
				t.Fatalf("refusal opened pools=%d wavePrimaryPools=%d", len(b.pools), len(b.wavePrimaryPools))
			}
		})
	}
}

func TestEvidenceBootPGSharedPoolAndMuxAcrossThreeLanes(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	srv := api.NewServer(core.URL, "key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	var openCalls, probeCalls, muxCalls atomic.Int32
	stubDB := newCorrStubDB(t, 2)
	deps := waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: bootEnv(map[string]string{
			api.EvidenceAdmissionDecisionsComputeEnvVar: "1",
			api.EvidenceRelationshipsComputeEnvVar:      "true",
			api.EvidenceCitationsComputeEnvVar:          "1",
			evidenceread.DSNEnv:                         evidenceBootTestDSN,
			contentQueryProfileEnv:                      "production",
		}),
		APIKey: "key",
		Log:    discardLog(),
	}

	readerRT := evidenceRuntimeFor(deps)
	readerRT.open = func(evidenceread.Config, evidenceread.OpenOptions) (*sql.DB, error) {
		openCalls.Add(1)
		return stubDB, nil
	}
	readerRT.probe = func(context.Context, *sql.DB) (evidenceread.Report, error) {
		probeCalls.Add(1)
		return evidenceread.Report{Verdict: evidenceread.VerdictCompatible}, nil
	}
	muxRT := evidenceMuxRuntimeFor(b)
	muxRT.newMux = func(c coreserve.CoreServeDeps) (http.Handler, error) {
		muxCalls.Add(1)
		if c.DB != stubDB || c.Graph != nil || c.GraphDriven || c.Profile != evidenceQueryProfile {
			t.Errorf("unexpected PG CoreServeDeps: DB=%v Graph=%v GraphDriven=%v Profile=%q", c.DB, c.Graph, c.GraphDriven, c.Profile)
		}
		if c.ScopedTokenResolver != nil || c.GovernanceAudit != nil || !c.AuthEnforcementConfigured {
			t.Errorf("unexpected PG auth/audit deps: scoped=%v audit=%v enforced=%v", c.ScopedTokenResolver, c.GovernanceAudit, c.AuthEnforcementConfigured)
		}
		if got := c.Getenv(statusSummaryReadEnv); got != "" {
			t.Errorf("PG mux Getenv leaked %s=%q, want empty", statusSummaryReadEnv, got)
		}
		return coreserve.NewCoreServeMux(c)
	}

	if err := applyWaveComputeLanes(srv, waveLaneWirers, deps); err != nil {
		t.Fatalf("applyWaveComputeLanes = %v", err)
	}
	if openCalls.Load() != 1 || probeCalls.Load() != 1 || muxCalls.Load() != 1 {
		t.Fatalf("open=%d probe=%d mux=%d, want 1/1/1 shared across #221/#223/#409", openCalls.Load(), probeCalls.Load(), muxCalls.Load())
	}
	if got := countClosersNamed(b, evidenceReadPoolCloser); got != 1 {
		t.Fatalf("evidence_read_pool closers = %d, want 1", got)
	}

	// Verify real coreserve mux handles validation requests locally with zero core calls (no boxed-nil panic or 501).
	h := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct {
		method, path, body string
		wantCode           int
	}{
		{http.MethodGet, "/api/v0/evidence/admission-decisions", "", http.StatusBadRequest},
		{http.MethodPost, "/api/v0/evidence/citations", `{"handles":[]}`, http.StatusBadRequest},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveBootReq(tc.method, tc.path, tc.body, "Bearer key"))
		if rec.Code != tc.wantCode {
			t.Fatalf("%s %s = %d %q, want %d", tc.method, tc.path, rec.Code, rec.Body.String(), tc.wantCode)
		}
	}
}

func TestEvidenceBootPGFailClosedAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("missing apiKey and missing DSN fail closed 503 with zero core hits", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			apiKey  string
			vars    map[string]string
			wantLog string
		}{
			{"empty_api_key", "", map[string]string{api.EvidenceAdmissionDecisionsComputeEnvVar: "1", evidenceread.DSNEnv: evidenceBootTestDSN}, "enforcement source"},
			{"missing_dsn", "key", map[string]string{api.EvidenceRelationshipsComputeEnvVar: "1"}, evidenceread.DSNEnv},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				core := screamingCore(t)
				defer core.Close()
				log, buf := bootLog()
				srv := api.NewServer(core.URL, tc.apiKey)
				b := &boot{api: srv}
				if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
					Boot: b, Server: srv, Getenv: bootEnv(tc.vars), APIKey: tc.apiKey, Log: log,
				}); err != nil {
					t.Fatalf("boot error = %v", err)
				}
				if !strings.Contains(buf.String(), tc.wantLog) {
					t.Errorf("logs = %s, want %q", buf.String(), tc.wantLog)
				}
				if tc.apiKey != "" {
					rec := httptest.NewRecorder()
					srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/evidence/relationships/rel-1", "", "Bearer "+tc.apiKey))
					if rec.Code != http.StatusServiceUnavailable {
						t.Fatalf("status = %d, want local 503", rec.Code)
					}
				}
			})
		}
	})

	t.Run("nil DB guard and mux error and nil boot/deps defaults", func(t *testing.T) {
		t.Parallel()

		// Defensive guard when cached evidenceReader carries a nil DB.
		bNilDB := &boot{}
		depsNilDB := waveLaneBootDeps{Boot: bNilDB, Getenv: bootEnv(nil), APIKey: "key"}
		rt := evidenceRuntimeFor(depsNilDB)
		rt.built = true
		rt.reader = &evidenceReader{DB: nil}
		h, missing, err := wireEvidencePGCompute(depsNilDB)
		if err != nil || h != nil || len(missing) != 1 || !strings.Contains(missing[0], "source returned none") {
			t.Fatalf("nil DB guard = (%v, %v, %v), want missing", h, missing, err)
		}

		// Invalid evidenceread DSN refuses boot cleanly.
		_, _, err = wireEvidencePGCompute(waveLaneBootDeps{
			Boot:   &boot{},
			Getenv: bootEnv(map[string]string{evidenceread.DSNEnv: ":::bogus:::"}),
			APIKey: "key",
		})
		if err == nil || !strings.Contains(err.Error(), evidenceread.DSNEnv) {
			t.Fatalf("invalid DSN err = %v, want refusal naming %s", err, evidenceread.DSNEnv)
		}

		// PG mux build failure propagates error.
		boom := errors.New("mux init boom")
		bErr := &boot{}
		depsErr := waveLaneBootDeps{Boot: bErr, Getenv: bootEnv(nil), APIKey: "key"}
		rtErr := evidenceRuntimeFor(depsErr)
		rtErr.built = true
		rtErr.reader = &evidenceReader{DB: newCorrStubDB(t, 2)}
		evidenceMuxRuntimeFor(bErr).newMux = func(coreserve.CoreServeDeps) (http.Handler, error) {
			return nil, boom
		}
		if _, _, err := wireEvidencePGCompute(depsErr); !errors.Is(err, boom) {
			t.Fatalf("mux err = %v, want %v", err, boom)
		}

		// Nil boot + nil log with isolated empty env constructs uncached runtime without panicking.
		if h, missing, err := wireEvidencePGCompute(waveLaneBootDeps{Getenv: bootEnv(nil)}); err != nil || h != nil || len(missing) != 1 {
			t.Fatalf("nil deps PG = (%v, %v, %v), want missing apiKey", h, missing, err)
		}
		if h, missing, err := wireEvidenceBundleCompute(waveLaneBootDeps{Getenv: bootEnv(nil)}); err != nil || h != nil || len(missing) != 1 {
			t.Fatalf("nil deps bundle = (%v, %v, %v), want missing apiKey", h, missing, err)
		}
		if _, g, l := normalizeEvidenceDeps(waveLaneBootDeps{}); g == nil || l == nil {
			t.Fatalf("normalizeEvidenceDeps(zero): getenvNil=%t logNil=%t, want both non-nil", g == nil, l == nil)
		}
	})
}

func newReadyBundleBoot(t *testing.T, vars map[string]string) (*api.Server, *boot, func(string) string) {
	t.Helper()
	env := bootEnv(vars)
	core := screamingCore(t)
	t.Cleanup(core.Close)
	srv := api.NewServer(core.URL, "key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	sr := newStatusReaderRuntime(b, srv, env, discardLog())
	sr.open = func(statusread.Config, statusread.OpenOptions) (*sql.DB, error) { return statusFakePool(t, 2), nil }
	sr.probe = func(context.Context, *sql.DB) (statusread.Report, error) {
		return statusread.Report{Verdict: statusread.VerdictCompatible}, nil
	}
	b.statusReader = sr
	b.statusGraph = &statusGraphRuntime{b: b, built: true, query: fakeBootGraphQuery{}}
	return srv, b, env
}

func TestEvidenceBundleDualStoreGateSummaryEnvAndRefusals(t *testing.T) {
	t.Parallel()

	t.Run("requires both statusReader and statusGraph (no silent repository_count=0)", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name        string
			readerReady bool
			graphReady  bool
			nilRuntimes bool
			wantMissing string
		}{
			{"nil_runtimes", false, false, true, "status reader"},
			{"reader_ready_graph_unready", true, false, false, graphread.EnvURI},
			{"graph_ready_reader_unready", false, true, false, statusread.DSNEnv},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				core := screamingCore(t)
				defer core.Close()
				log, buf := bootLog()
				srv := api.NewServer(core.URL, "key")
				b := &boot{api: srv}
				if !tc.nilRuntimes {
					sr := &statusReaderRuntime{built: true}
					if tc.readerReady {
						sr.reader = &statusReader{DB: statusFakePool(t, 2)}
					} else {
						sr.missing = []string{"reader pool (" + statusread.DSNEnv + ")"}
					}
					sg := &statusGraphRuntime{built: true}
					if tc.graphReady {
						sg.query = fakeBootGraphQuery{}
					} else {
						sg.missing = []string{"graph read (" + graphread.EnvURI + ")"}
					}
					b.statusReader, b.statusGraph = sr, sg
				}
				if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
					Boot: b, Server: srv, Getenv: bootEnv(map[string]string{api.EvidenceBundleComputeEnvVar: "true"}), APIKey: "key", Log: log,
				}); err != nil {
					t.Fatalf("boot error = %v", err)
				}
				if !strings.Contains(buf.String(), tc.wantMissing) {
					t.Errorf("logs = %s, want missing %q", buf.String(), tc.wantMissing)
				}
				rec := httptest.NewRecorder()
				srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/evidence/bundle", "", "Bearer key"))
				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					t.Fatalf("%s: got %d %q, want fail-closed local 503 (never degraded 200)", tc.name, rec.Code, rec.Body.String())
				}
			})
		}
	})

	t.Run("forwards status summary env gates and refuses invalid stale-after", func(t *testing.T) {
		t.Parallel()
		srv, b, env := newReadyBundleBoot(t, map[string]string{
			api.EvidenceBundleComputeEnvVar: "true",
			statusread.DSNEnv:               evidenceBundleStatusTestDSN,
			statusSummaryReadEnv:            "true",
			statusSummaryStaleEnv:           "2m",
			"UNRELATED_SECRET_ENV":          "never-forward",
		})
		var captured coreserve.CoreServeDeps
		var muxBuilds atomic.Int32
		evidenceMuxRuntimeFor(b).newMux = func(c coreserve.CoreServeDeps) (http.Handler, error) {
			muxBuilds.Add(1)
			captured = c
			return coreserve.NewCoreServeMux(c)
		}
		deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key", Log: discardLog()}
		if err := applyWaveComputeLanes(srv, waveLaneWirers, deps); err != nil {
			t.Fatalf("ready bundle boot = %v", err)
		}
		if captured.DB == nil || captured.Graph == nil || captured.APIKey != "key" || !captured.AuthEnforcementConfigured {
			t.Fatalf("bundle deps must wire DB, Graph, APIKey, and AuthEnforcementConfigured: DB=%v Graph=%v key=%q enforced=%v",
				captured.DB != nil, captured.Graph != nil, captured.APIKey, captured.AuthEnforcementConfigured)
		}
		if captured.GraphBackend != coreserve.GraphBackendNeo4j || captured.GraphDriven || captured.Profile != evidenceQueryProfile {
			t.Fatalf("unexpected bundle deps: backend=%q driven=%v profile=%q", captured.GraphBackend, captured.GraphDriven, captured.Profile)
		}
		if captured.ScopedTokenResolver != nil || captured.GovernanceAudit != nil {
			t.Fatalf("bundle deps must keep ScopedTokenResolver=nil and GovernanceAudit=nil")
		}
		if captured.Getenv(statusSummaryReadEnv) != "true" || captured.Getenv(statusSummaryStaleEnv) != "2m" || captured.Getenv("UNRELATED_SECRET_ENV") != "" {
			t.Fatalf("statusGateGetenv mismatch: read=%q stale=%q unrelated=%q",
				captured.Getenv(statusSummaryReadEnv), captured.Getenv(statusSummaryStaleEnv), captured.Getenv("UNRELATED_SECRET_ENV"))
		}
		// Calling wirer a second time on same *boot hits cache.
		if _, _, err := wireEvidenceBundleCompute(deps); err != nil || muxBuilds.Load() != 1 {
			t.Fatalf("second resolve err=%v builds=%d, want nil/1", err, muxBuilds.Load())
		}

		// Invalid ESHU_STATUS_SUMMARY_STALE_AFTER refuses boot.
		for _, badStale := range []string{"junk", "1ns"} {
			srvBad, bBad, envBad := newReadyBundleBoot(t, map[string]string{
				api.EvidenceBundleComputeEnvVar: "true",
				statusread.DSNEnv:               evidenceBundleStatusTestDSN,
				statusSummaryReadEnv:            "true",
				statusSummaryStaleEnv:           badStale,
			})
			err := applyWaveComputeLanes(srvBad, waveLaneWirers, waveLaneBootDeps{
				Boot: bBad, Server: srvBad, Getenv: envBad, APIKey: "key", Log: discardLog(),
			})
			if err == nil || !strings.Contains(err.Error(), api.EvidenceBundleComputeEnvVar) {
				t.Fatalf("bad stale %q: err = %v, want refusal naming %s", badStale, err, api.EvidenceBundleComputeEnvVar)
			}
		}
	})

	t.Run("invalid statusReader DSN or statusGraph config refuses boot", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			vars map[string]string
		}{
			{"bad_status_dsn", map[string]string{api.EvidenceBundleComputeEnvVar: "1", statusread.DSNEnv: ":::bogus:::"}},
			{"bad_graph_uri", map[string]string{api.EvidenceBundleComputeEnvVar: "1", graphread.EnvURI: ":::bogus:::", graphBackendEnvVar: "neo4j"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				env := bootEnv(tc.vars)
				srv := api.NewServer("http://core.invalid", "key")
				b := &boot{api: srv}
				b.statusReader = newStatusReaderRuntime(b, srv, env, discardLog())
				b.statusGraph = newStatusGraphRuntime(b, env, nil, discardLog())
				if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
					Boot: b, Server: srv, Getenv: env, APIKey: "key", Log: discardLog(),
				}); err == nil {
					t.Fatalf("%s: boot succeeded, want refusal", tc.name)
				}
			})
		}
	})
}

func TestEvidenceBundleLazyStatusWarmPreservesWaveTelemetryAndChecksBudget(t *testing.T) {
	t.Parallel()

	t.Run("lazy statusReader reuses waveTelemetry warmed by #221", func(t *testing.T) {
		t.Parallel()
		srv, b, env := newReadyBundleBoot(t, map[string]string{
			api.EvidenceAdmissionDecisionsComputeEnvVar: "1",
			api.EvidenceBundleComputeEnvVar:             "1",
			evidenceread.DSNEnv:                         evidenceBootTestDSN,
			statusread.DSNEnv:                           evidenceBundleStatusTestDSN,
		})
		deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key", Log: discardLog()}
		evRT := evidenceRuntimeFor(deps)
		evRT.open = func(evidenceread.Config, evidenceread.OpenOptions) (*sql.DB, error) { return newCorrStubDB(t, 2), nil }
		evRT.probe = func(context.Context, *sql.DB) (evidenceread.Report, error) {
			return evidenceread.Report{Verdict: evidenceread.VerdictCompatible}, nil
		}
		if err := applyWaveComputeLanes(srv, waveLaneWirers, deps); err != nil {
			t.Fatalf("applyWaveComputeLanes = %v", err)
		}
		if b.waveTelemetry == nil || b.statusReader.tel != b.waveTelemetry {
			t.Fatalf("statusReader.tel = %p, want shared b.waveTelemetry %p", b.statusReader.tel, b.waveTelemetry)
		}
		if got := countClosersNamed(b, otelProvidersCloser); got != 1 {
			t.Fatalf("otel_providers closers = %d, want 1", got)
		}
	})

	t.Run("lazy statusReader warm overflowing primary-line budget refuses boot", func(t *testing.T) {
		t.Parallel()
		halfPlus := poolbudget.PrimaryPerReplicaShare()/2 + 1
		srv, b, env := newReadyBundleBoot(t, map[string]string{
			api.EvidenceBundleComputeEnvVar: "true",
			statusread.DSNEnv:               evidenceBundleStatusTestDSN,
			statusread.MaxConnsEnv:          "63",
		})
		b.wavePrimaryPools = []primaryLineTerm{{name: evidenceProbeRole, conns: halfPlus}}
		b.statusReader.open = func(statusread.Config, statusread.OpenOptions) (*sql.DB, error) {
			return statusFakePool(t, halfPlus), nil
		}
		err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{Boot: b, Server: srv, Getenv: env, APIKey: "key", Log: discardLog()})
		if err == nil || !strings.Contains(err.Error(), "primary-line pool budget") || !strings.Contains(err.Error(), "status reader") {
			t.Fatalf("overflow err = %v, want primary-line refusal naming status reader", err)
		}
	})
}

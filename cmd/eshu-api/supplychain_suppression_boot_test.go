// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Supply-chain suppression boot legs (eshu-hq/eshu-api#443): the
// OFF dark default (writer env unread, source never asked, chain
// never built), the ON unmounted and unconfigured shapes, the
// boot refusals, the shared-chain memo, the telemetry reuse
// order, the seam failures, and the four read×suppression flag
// combinations through the real build().

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/supplywrite"
)

// errSuppressionSourceBoom is the fixed writer refusal the
// boot-refusal leg feeds the apply.
var errSuppressionSourceBoom = errors.New("suppression writer refused")

// countingSuppressionSource answers writer, missing, and err and
// counts its calls, so the apply legs can pin when the boot asks
// for the writer pool.
type countingSuppressionSource struct {
	calls   atomic.Int32
	writer  *supplyChainSuppressionWriter
	missing []string
	err     error
}

func (c *countingSuppressionSource) source() (*supplyChainSuppressionWriter, []string, error) {
	c.calls.Add(1)
	return c.writer, c.missing, c.err
}

// missingSuppressionSource is a writer source with no pool behind
// it, the no-DSN boot.
func missingSuppressionSource() supplyChainSuppressionWriterSource {
	return (&countingSuppressionSource{missing: []string{"writer pool (" + supplywrite.DSNEnv + ")"}}).source
}

const bootSuppressionBody = `{"suppression_id":"s1","justification":"accepted_risk","authored_at":"2026-01-01T00:00:00Z","reason":"r","scope":{"cve_id":"CVE-2026-0001"}}`

// bootServeSuppression runs one suppression POST through handler
// with key (no credential when empty).
func bootServeSuppression(handler http.Handler, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/supply-chain/impact/suppressions", strings.NewReader(bootSuppressionBody))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// bootServeSuppressionSrv is bootServeSuppression through srv's
// production handler.
func bootServeSuppressionSrv(srv *api.Server, key string) *httptest.ResponseRecorder {
	return bootServeSuppression(srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })), key)
}

// TestApplySupplyChainSuppressionOffReadsOnlyFlag pins the dark
// default: with the flag off only the flag variable is read (the
// writer DSN and ceiling stay unread even when set), the source
// is never asked, the shared chain never builds, and the route
// keeps its core write-through.
func TestApplySupplyChainSuppressionOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: map[string]string{
		api.SupplyChainSuppressionComputeEnvVar: "",
		supplywrite.DSNEnv:                      suppressionWriterDSN,
		supplywrite.MaxConnsEnv:                 "9",
	}}
	src := &countingSuppressionSource{}
	chains := &supplyChainChainSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applySupplyChainSuppressionCompute(srv, env.get, "key", src.source, chains, discardLog()); err != nil {
		t.Fatalf("OFF: err = %v, want nil", err)
	}
	for _, key := range env.read {
		if key != api.SupplyChainSuppressionComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if src.calls.Load() != 0 || chains.built {
		t.Fatalf("OFF asked the source %d times and built the chain %v, want neither", src.calls.Load(), chains.built)
	}
	rec := bootServeSuppressionSrv(srv, "key")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits.Load() != 1 {
		t.Errorf("OFF serve = %d %q with %d core hits, want the relayed core answer", rec.Code, rec.Body.String(), hits.Load())
	}
}

// TestApplySupplyChainSuppressionOnAcceptsNilLog pins the logger
// default: a nil log still wires the lane, and the unconfigured
// lane answers its local 503 with zero core contact.
func TestApplySupplyChainSuppressionOnAcceptsNilLog(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	srv := api.NewServer(core.URL, "key")
	env := bootEnv(map[string]string{api.SupplyChainSuppressionComputeEnvVar: "true"})
	if err := applySupplyChainSuppressionCompute(srv, env, "key", missingSuppressionSource(), nil, nil); err != nil {
		t.Fatalf("ON nil log: err = %v, want nil", err)
	}
	if rec := bootServeSuppressionSrv(srv, "key"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ON nil log serve = %d %q, want the local 503", rec.Code, rec.Body.String())
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
}

// TestApplySupplyChainSuppressionOnWithoutEnforcementStaysUnmounted
// pins the dev-mode guard, mirrored from the read lane: ON with
// no shared key and no scoped-token file must not attach a writer
// mux, one error line names the missing enforcement source, the
// writer source is never asked (no pool opens), and callers get
// the gate's standing 401.
func TestApplySupplyChainSuppressionOnWithoutEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	srv := api.NewServer("http://core.invalid", "")
	src := &countingSuppressionSource{}
	env := bootEnv(map[string]string{api.SupplyChainSuppressionComputeEnvVar: "1"})
	if err := applySupplyChainSuppressionCompute(srv, env, "", src.source, nil, log); err != nil {
		t.Fatalf("ON unmounted: err = %v, want nil (the lane answers its 503)", err)
	}
	if !strings.Contains(logBuf.String(), "unconfigured") || !strings.Contains(logBuf.String(), "enforcement") {
		t.Errorf("log = %q, want one line naming the missing enforcement source", logBuf.String())
	}
	if src.calls.Load() != 0 {
		t.Errorf("source calls = %d, want 0 (no writer pool opens without enforcement)", src.calls.Load())
	}
	for _, key := range []string{"", "anything"} {
		if rec := bootServeSuppressionSrv(srv, key); rec.Code != http.StatusUnauthorized {
			t.Errorf("key %q: status = %d, want the dest standing 401", key, rec.Code)
		}
	}
}

// TestApplySupplyChainSuppressionOnRefusesBrokenScopedRegistry
// pins that a configured-but-broken scoped-token registry refuses
// the apply naming the suppression flag and the scoped-token
// chain, with the read flag nowhere on.
func TestApplySupplyChainSuppressionOnRefusesBrokenScopedRegistry(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	vars := map[string]string{
		api.SupplyChainSuppressionComputeEnvVar: "1",
		scopedTokensFileEnv:                     "/nonexistent/scoped-tokens.json",
	}
	err := applySupplyChainSuppressionCompute(srv, bootEnv(vars), "key", missingSuppressionSource(), nil, discardLog())
	if err == nil || !strings.Contains(err.Error(), "scoped-token chain") || !strings.Contains(err.Error(), api.SupplyChainSuppressionComputeEnvVar) {
		t.Fatalf("err = %v, want a refusal naming the suppression flag and the scoped-token chain", err)
	}
}

// TestApplySupplyChainSuppressionOnDegenerateSources pins the two
// degenerate sources through the apply: a nil source and a source
// that returns nothing both leave the upsert answering the dest
// local 503 with zero core calls — never the library nil-store
// answer, never a forward — and one error line names the missing
// piece. No mux is built in either case.
func TestApplySupplyChainSuppressionOnDegenerateSources(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		source supplyChainSuppressionWriterSource
		want   string
	}{
		"nil source":          {nil, "supply-chain suppression writer (no source in this build)"},
		"source returns none": {(&countingSuppressionSource{}).source, "supply-chain suppression writer (source returned none)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			core, hits := countingCore(t)
			var logBuf bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logBuf, nil))
			srv := api.NewServer(core.URL, "key")
			env := bootEnv(map[string]string{api.SupplyChainSuppressionComputeEnvVar: "true"})
			if err := applySupplyChainSuppressionCompute(srv, env, "key", tc.source, nil, log); err != nil {
				t.Fatalf("ON degenerate source: err = %v, want nil (the lane answers its 503)", err)
			}
			if !strings.Contains(logBuf.String(), tc.want) {
				t.Errorf("log = %q, want one line naming %q", logBuf.String(), tc.want)
			}
			if !strings.Contains(logBuf.String(), `"msg":"supply-chain suppression compute lane wired","flag":"ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE","write_ready":false`) {
				t.Errorf("log = %q, want the wired write_ready=false line", logBuf.String())
			}
			rec := bootServeSuppressionSrv(srv, "key")
			if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "persist vulnerability suppression") {
				t.Errorf("serve = %d %q, want the dest local 503, never the library store answer", rec.Code, rec.Body.String())
			}
			if hits.Load() != 0 {
				t.Errorf("core hits = %d, want 0", hits.Load())
			}
		})
	}
}

// TestApplySupplyChainSuppressionOnSourceErrorRefusesBoot pins
// that a writer source refusal (invalid configuration, budget
// overflow) refuses the boot naming the suppression flag.
func TestApplySupplyChainSuppressionOnSourceErrorRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	src := &countingSuppressionSource{err: errSuppressionSourceBoom}
	env := bootEnv(map[string]string{api.SupplyChainSuppressionComputeEnvVar: "true"})
	err := applySupplyChainSuppressionCompute(srv, env, "key", src.source, nil, discardLog())
	if !errors.Is(err, errSuppressionSourceBoom) || !strings.Contains(err.Error(), api.SupplyChainSuppressionComputeEnvVar) {
		t.Fatalf("err = %v, want the wrapped refusal naming the suppression flag", err)
	}
}

// TestApplySupplyChainSuppressionOnReadyServesLocally pins the
// wired lane end to end at boot over a dead writer DB: the real
// library mux answers — its fixed store-error 500 on a valid
// upsert, its 400 on an invalid one — with zero core-origin calls.
func TestApplySupplyChainSuppressionOnReadyServesLocally(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	db, err := sql.Open("pgx", suppressionWriterDSN)
	if err != nil {
		t.Fatalf("open dead writer DB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	src := &countingSuppressionSource{writer: &supplyChainSuppressionWriter{DB: db}}
	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, nil))
	srv := api.NewServer(core.URL, "key")
	env := bootEnv(map[string]string{api.SupplyChainSuppressionComputeEnvVar: "true"})
	if err := applySupplyChainSuppressionCompute(srv, env, "key", src.source, nil, log); err != nil {
		t.Fatalf("ON ready: err = %v, want nil", err)
	}
	if !strings.Contains(logBuf.String(), `"msg":"supply-chain suppression compute lane wired","flag":"ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE","write_ready":true`) {
		t.Fatalf("log = %q, want the wired write_ready=true line", logBuf.String())
	}
	rec := bootServeSuppressionSrv(srv, "key")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "persist vulnerability suppression") {
		t.Fatalf("ON ready serve = %d %q, want the library fixed-body 500 over the dead writer", rec.Code, rec.Body.String())
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
}

// TestSupplyChainChainSourceMemoizesOneBuild pins the shared
// auth chain: the read apply builds the chain once through the
// boot's source, and the suppression apply reuses that identical
// result — proven by handing the second apply an environment
// whose scoped-token registry is broken, which a rebuild would
// refuse.
func TestSupplyChainChainSourceMemoizesOneBuild(t *testing.T) {
	t.Parallel()

	chains := &supplyChainChainSource{}
	srv := api.NewServer("http://core.invalid", "key")
	readEnv := bootEnv(map[string]string{api.SupplyChainComputeEnvVar: "true"})
	if err := applySupplyChainComputeChained(srv, readEnv, "key", missingSupplySource(t), chains, discardLog()); err != nil {
		t.Fatalf("read chained apply: err = %v, want nil", err)
	}
	if !chains.built || chains.scoped == nil {
		t.Fatalf("chains = %+v, want one built chain", chains)
	}
	first := chains.scoped
	brokenEnv := bootEnv(map[string]string{
		api.SupplyChainSuppressionComputeEnvVar: "true",
		scopedTokensFileEnv:                     "/nonexistent/scoped-tokens.json",
	})
	if err := applySupplyChainSuppressionCompute(srv, brokenEnv, "key", missingSuppressionSource(), chains, discardLog()); err != nil {
		t.Fatalf("suppression chained apply rebuilt the chain: err = %v, want reuse of the first build", err)
	}
	if chains.scoped != first {
		t.Fatal("the memoized chain result changed across applies")
	}
}

// TestSupplyChainSuppressionWriterRuntimeDefaultsNilLog pins the
// logger default: a nil log still wires the production seams and
// the pool opens.
func TestSupplyChainSuppressionWriterRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newSupplyChainSuppressionWriterRuntime(b, srv, suppressionWriterEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	if rt.probe == nil || rt.open == nil || rt.buildTelemetry == nil {
		t.Fatal("the runtime must wire the production probe, open, and telemetry seams")
	}
	rt.probe = (&suppressionProbeCalls{report: supplywrite.Report{Verdict: supplywrite.VerdictCompatible}}).probe
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	writer, missing, err := rt.source()
	if err != nil || len(missing) != 0 || writer == nil || writer.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a writer with a pool", writer, missing, err)
	}
}

// TestSupplyChainSuppressionWriterProbeClosedReasons pins the
// closed reason vocabulary through the source: a connect failure
// and a canceled probe each leave one missing piece naming the
// closed reason while the pool still opens for the drain.
func TestSupplyChainSuppressionWriterProbeClosedReasons(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"connect failure": {fmt.Errorf("probe: %w", reasonErr{"not_primary"}), "reason=connect_not_primary"},
		"canceled":        {context.Canceled, "reason=canceled"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(nil))
			rt.probe = (&suppressionProbeCalls{err: tc.err}).probe
			writer, missing, err := rt.source()
			if err != nil || writer != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", writer, missing, err, tc.want)
			}
			if rt.db == nil {
				t.Fatal("the pool must still open and record its closer on a failed probe")
			}
			if got := strings.Join(closerNames(b), ","); !strings.Contains(got, supplyChainSuppressionWritePoolCloser) {
				t.Fatalf("closers = %s, want the opened pool recorded for the drain", got)
			}
		})
	}
}

// TestSupplyChainSuppressionWriterReusesBootTelemetry pins the
// telemetry order: the auth library's providers, else the
// mutation runtime's, else the collector-failure reader's, else
// the supply-chain reader's; reuse records no telemetry closer of
// its own and never builds a second owned set.
func TestSupplyChainSuppressionWriterReusesBootTelemetry(t *testing.T) {
	t.Parallel()

	for name, attach := range map[string]func(*boot, *telemetry){
		"auth library":     func(b *boot, tel *telemetry) { b.libraryAuth = &libraryAuth{telemetry: tel} },
		"mutation writer":  func(b *boot, tel *telemetry) { b.adminMutation = &adminMutationRuntime{tel: tel} },
		"collector reader": func(b *boot, tel *telemetry) { b.collectorFailureReader = &collectorFailureReaderRuntime{tel: tel} },
		"supply reader":    func(b *boot, tel *telemetry) { b.supplyChainReader = &supplyChainReaderRuntime{tel: tel} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(nil))
			tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { tel.shutdown(context.Background()) })
			attach(b, tel)
			built := false
			rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
				built = true
				return nil, errors.New("must not build owned telemetry on reuse")
			}
			writer, missing, err := rt.source()
			if err != nil || writer == nil || len(missing) != 0 || built {
				t.Fatalf("source = (%v, %v, %v), built %v: want reuse of the attached telemetry", writer, missing, err, built)
			}
			for _, c := range b.pools {
				if c.name == otelProvidersCloser {
					t.Fatal("reused telemetry must not record its own closer")
				}
			}
		})
	}
}

// errSuppressionSeamBoom is the fixed seam failure the
// boot-refusal legs feed.
var errSuppressionSeamBoom = errors.New("suppression seam refused")

// TestSupplyChainSuppressionWriterBootRefusals pins that seam
// failures refuse the boot: a telemetry build error (before any
// pool opens) and a pool open error.
func TestSupplyChainSuppressionWriterBootRefusals(t *testing.T) {
	t.Parallel()

	t.Run("telemetry", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, opens := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errSuppressionSeamBoom }
		_, _, err := rt.source()
		if !errors.Is(err, errSuppressionSeamBoom) || !strings.Contains(err.Error(), "otel providers") || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want the wrapped telemetry error before any open", err, opens.Load())
		}
	})

	t.Run("open", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestSuppressionWriterRuntime(t, suppressionWriterEnv(nil))
		rt.open = func(supplywrite.Config, supplywrite.OpenOptions) (*sql.DB, error) { return nil, errSuppressionSeamBoom }
		if _, _, err := rt.source(); !errors.Is(err, errSuppressionSeamBoom) {
			t.Fatalf("err = %v, want the open error", err)
		}
	})
}

// TestSupplyChainFlagMatrixAtBoot pins all four read×suppression
// flag combinations through the real build(): each lane's
// terminal follows only its own flag. With every DSN blank, read
// ON serves the static scanner contract locally, suppression ON
// answers the local 503, and each OFF lane relays to core; no
// pool opens in any combination.
func TestSupplyChainFlagMatrixAtBoot(t *testing.T) {
	for _, tc := range []struct {
		name       string
		read       string
		suppress   string
		scannerHit bool // scanner GET reaches core
		suppStatus int
		suppHit    bool // suppression POST reaches core
	}{
		{"read off suppression off", "", "", true, http.StatusOK, true},
		{"read on suppression off", "true", "", false, http.StatusOK, true},
		{"read off suppression on", "", "true", true, http.StatusServiceUnavailable, false},
		{"read on suppression on", "true", "true", false, http.StatusServiceUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var coreHits atomic.Int64
			core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				coreHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"relayed":true}`)
			}))
			defer core.Close()
			env := supplyLiveEnv("", nil)
			env[api.SupplyChainComputeEnvVar] = tc.read
			env[api.SupplyChainSuppressionComputeEnvVar] = tc.suppress
			env[supplywrite.DSNEnv] = ""
			env[supplywrite.MaxConnsEnv] = ""
			b, _ := bootRetireLane(t, core.URL, env)
			if b.supplyChainReader.db != nil || b.supplyChainSuppressionWriter.db != nil {
				t.Fatal("a blank DSN must open no pool in any combination")
			}
			before := coreHits.Load()
			scanner := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/vulnerability-scanner/contract", "")
			if hit := coreHits.Load() == before+1; hit != tc.scannerHit {
				t.Errorf("scanner: core hit = %v (status %d), want hit %v", hit, scanner.Code, tc.scannerHit)
			}
			before = coreHits.Load()
			supp := bootServeSuppression(b.handler, "key")
			if supp.Code != tc.suppStatus {
				t.Errorf("suppression: status = %d %q, want %d", supp.Code, supp.Body.String(), tc.suppStatus)
			}
			if hit := coreHits.Load() == before+1; hit != tc.suppHit {
				t.Errorf("suppression: core hit = %v, want %v", hit, tc.suppHit)
			}
		})
	}
}

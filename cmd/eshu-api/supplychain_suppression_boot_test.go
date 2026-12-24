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

// TestApplySupplyChainSuppressionAbsentDSNSkipsSource pins DERIVED-1:
// with the writer DSN unset (even with stray MAX_CONNS), source is never
// asked, the shared chain never builds, and calls answer local 503.
func TestApplySupplyChainSuppressionAbsentDSNSkipsSource(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{
		supplywrite.DSNEnv:      "",
		supplywrite.MaxConnsEnv: "9",
	}}
	src := &countingSuppressionSource{}
	chains := &supplyChainChainSource{}
	srv := api.NewServer("key")
	if err := applySupplyChainSuppressionCompute(srv, env.get, "key", src.source, chains, discardLog()); err != nil {
		t.Fatalf("absent DSN: err = %v, want nil", err)
	}
	if src.calls.Load() != 0 || chains.built {
		t.Fatalf("absent DSN asked the source %d times and built the chain %v, want neither", src.calls.Load(), chains.built)
	}
	rec := bootServeSuppressionSrv(srv, "key")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "supply-chain compute is not configured") {
		t.Errorf("absent DSN serve = %d %q, want local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestApplySupplyChainSuppressionOnAcceptsNilLog pins the logger
// default: a nil log still wires the lane, and the unconfigured
// lane answers its local 503 with zero core contact.
func TestApplySupplyChainSuppressionOnAcceptsNilLog(t *testing.T) {
	t.Parallel()

	_, hits := countingCore(t)
	srv := api.NewServer("key")
	env := bootEnv(map[string]string{supplywrite.DSNEnv: suppressionWriterDSN})
	if err := applySupplyChainSuppressionCompute(srv, env, "key", missingSuppressionSource(), nil, nil); err != nil {
		t.Fatalf("nil log: err = %v, want nil", err)
	}
	if rec := bootServeSuppressionSrv(srv, "key"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil log serve = %d %q, want the local 503", rec.Code, rec.Body.String())
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
}

// TestApplySupplyChainSuppressionOnWithoutEnforcementStaysUnmounted
// pins the dev-mode guard: with no shared key and no scoped-token file,
// no writer mux attaches, source is never asked, and callers get 401.
func TestApplySupplyChainSuppressionOnWithoutEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	srv := api.NewServer("")
	src := &countingSuppressionSource{}
	env := bootEnv(map[string]string{supplywrite.DSNEnv: suppressionWriterDSN})
	if err := applySupplyChainSuppressionCompute(srv, env, "", src.source, nil, log); err != nil {
		t.Fatalf("unmounted: err = %v, want nil (the lane answers its 503)", err)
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
// the apply naming the scoped-token chain.
func TestApplySupplyChainSuppressionOnRefusesBrokenScopedRegistry(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	vars := map[string]string{
		supplywrite.DSNEnv:  suppressionWriterDSN,
		scopedTokensFileEnv: "/nonexistent/scoped-tokens.json",
	}
	err := applySupplyChainSuppressionCompute(srv, bootEnv(vars), "key", missingSuppressionSource(), nil, discardLog())
	if err == nil || !strings.Contains(err.Error(), "scoped-token chain") {
		t.Fatalf("err = %v, want a refusal naming the scoped-token chain", err)
	}
}

// TestApplySupplyChainSuppressionOnDegenerateSources pins the two
// degenerate sources through the apply.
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

			_, hits := countingCore(t)
			var logBuf bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logBuf, nil))
			srv := api.NewServer("key")
			env := bootEnv(map[string]string{supplywrite.DSNEnv: suppressionWriterDSN})
			if err := applySupplyChainSuppressionCompute(srv, env, "key", tc.source, nil, log); err != nil {
				t.Fatalf("degenerate source: err = %v, want nil (the lane answers its 503)", err)
			}
			if !strings.Contains(logBuf.String(), tc.want) {
				t.Errorf("log = %q, want one line naming %q", logBuf.String(), tc.want)
			}
			if !strings.Contains(logBuf.String(), `"msg":"supply-chain suppression compute lane wired","lane":"supply_chain_suppression","write_ready":false`) {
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
// that a writer source refusal refuses the boot.
func TestApplySupplyChainSuppressionOnSourceErrorRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	src := &countingSuppressionSource{err: errSuppressionSourceBoom}
	env := bootEnv(map[string]string{supplywrite.DSNEnv: suppressionWriterDSN})
	err := applySupplyChainSuppressionCompute(srv, env, "key", src.source, nil, discardLog())
	if !errors.Is(err, errSuppressionSourceBoom) || !strings.Contains(err.Error(), "supply-chain suppression compute") {
		t.Fatalf("err = %v, want the wrapped refusal", err)
	}
}

// TestApplySupplyChainSuppressionOnReadyServesLocally pins the
// wired lane end to end at boot over a dead writer DB.
func TestApplySupplyChainSuppressionOnReadyServesLocally(t *testing.T) {
	t.Parallel()

	_, hits := countingCore(t)
	db, err := sql.Open("pgx", suppressionWriterDSN)
	if err != nil {
		t.Fatalf("open dead writer DB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	src := &countingSuppressionSource{writer: &supplyChainSuppressionWriter{DB: db}}
	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, nil))
	srv := api.NewServer("key")
	env := bootEnv(map[string]string{supplywrite.DSNEnv: suppressionWriterDSN})
	if err := applySupplyChainSuppressionCompute(srv, env, "key", src.source, nil, log); err != nil {
		t.Fatalf("ready: err = %v, want nil", err)
	}
	if !strings.Contains(logBuf.String(), `"msg":"supply-chain suppression compute lane wired","lane":"supply_chain_suppression","write_ready":true`) {
		t.Fatalf("log = %q, want the wired write_ready=true line", logBuf.String())
	}
	rec := bootServeSuppressionSrv(srv, "key")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "persist vulnerability suppression") {
		t.Fatalf("ready serve = %d %q, want the library fixed-body 500 over the dead writer", rec.Code, rec.Body.String())
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
}

// TestSupplyChainChainSourceMemoizesOneBuild pins the shared
// auth chain across read and suppression applies.
func TestSupplyChainChainSourceMemoizesOneBuild(t *testing.T) {
	t.Parallel()

	chains := &supplyChainChainSource{}
	srv := api.NewServer("key")
	readEnv := bootEnv(nil)
	if err := applySupplyChainComputeChained(srv, readEnv, "key", missingSupplySource(t), chains, discardLog()); err != nil {
		t.Fatalf("read chained apply: err = %v, want nil", err)
	}
	if !chains.built || chains.scoped == nil {
		t.Fatalf("chains = %+v, want one built chain", chains)
	}
	first := chains.scoped
	brokenEnv := bootEnv(map[string]string{
		supplywrite.DSNEnv:  suppressionWriterDSN,
		scopedTokensFileEnv: "/nonexistent/scoped-tokens.json",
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

	srv := api.NewServer("key")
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

// TestSupplyChainBlankDSNsOpenZeroPoolsAtBoot pins that with every DSN
// blank, build() opens zero pools, the static scanner contract serves
// locally, and the unconfigured suppression route answers local 503.
func TestSupplyChainBlankDSNsOpenZeroPoolsAtBoot(t *testing.T) {
	env := supplyLiveEnv("", nil)
	env[supplywrite.DSNEnv] = ""
	env[supplywrite.MaxConnsEnv] = ""
	b, _ := bootRetireLane(t, env)
	if b.supplyChainReader.db != nil || b.supplyChainSuppressionWriter.db != nil {
		t.Fatal("a blank DSN must open no pool")
	}
	scanner := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/vulnerability-scanner/contract", "")
	if scanner.Code != http.StatusOK {
		t.Errorf("scanner: status = %d %q, want 200", scanner.Code, scanner.Body.String())
	}
	supp := bootServeSuppression(b.handler, "key")
	if supp.Code != http.StatusServiceUnavailable {
		t.Errorf("suppression: status = %d %q, want 503", supp.Code, supp.Body.String())
	}
}

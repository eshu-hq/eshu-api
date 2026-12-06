// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/freshnessread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

const freshnessBootTestDSN = "postgres://fruser:frsecret@frhost.invalid:5432/frdb?sslmode=disable"

type countingFreshnessSource struct {
	calls   atomic.Int32
	reader  *freshnessReader
	missing []string
	err     error
}

func (c *countingFreshnessSource) source() (*freshnessReader, []string, error) {
	c.calls.Add(1)
	return c.reader, c.missing, c.err
}

func missingFreshnessSource() freshnessReaderSource {
	return (&countingFreshnessSource{missing: []string{"reader pool (" + freshnessread.DSNEnv + ")"}}).source
}

func TestApplyFreshnessComputeOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	src := &countingFreshnessSource{}
	env := &recordingEnv{vars: map[string]string{api.FreshnessComputeEnvVar: ""}}
	srv := api.NewServer(core.URL, "key")
	if err := applyFreshnessCompute(srv, env.get, "key", src.source, discardLog()); err != nil {
		t.Fatalf("OFF: err = %v, want nil", err)
	}
	if src.calls.Load() != 0 {
		t.Errorf("source calls = %d, want 0 while flag OFF", src.calls.Load())
	}
	for _, key := range env.read {
		if key != api.FreshnessComputeEnvVar {
			t.Errorf("OFF read %q; only %s may be read", key, api.FreshnessComputeEnvVar)
		}
	}
	for _, path := range []string{
		"/api/v0/freshness/changed-since",
		"/api/v0/freshness/generations",
		"/api/v0/freshness/services/changed-since",
	} {
		rec := bootServeSupply(srv, "key", path)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Errorf("OFF %s = %d %q, want core relay", path, rec.Code, rec.Body.String())
		}
	}
	if hits.Load() != 3 {
		t.Errorf("OFF core hits = %d, want 3", hits.Load())
	}
}

func TestApplyFreshnessComputeOnMissingEnfStaysUnmounted(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, nil))
	src := &countingFreshnessSource{}
	srv := api.NewServer("http://core.invalid", "")
	env := bootEnv(map[string]string{api.FreshnessComputeEnvVar: "1"})
	if err := applyFreshnessCompute(srv, env, "", src.source, log); err != nil {
		t.Fatalf("ON without enforcement = %v, want nil", err)
	}
	if src.calls.Load() != 0 {
		t.Errorf("source calls = %d, want 0 without shared key", src.calls.Load())
	}
	if !strings.Contains(logBuf.String(), "unconfigured") || !strings.Contains(logBuf.String(), "shared key") {
		t.Errorf("log = %q, want unconfigured message naming shared key", logBuf.String())
	}
	for _, key := range []string{"", "anything"} {
		rec := bootServeSupply(srv, key, "/api/v0/freshness/generations")
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("key %q: status = %d, want 401", key, rec.Code)
		}
	}
}

func TestApplyFreshnessComputeProfileRefusal(t *testing.T) {
	t.Parallel()

	src := &countingFreshnessSource{missing: []string{"reader pool"}}
	for _, bad := range []string{"local_lightweight", "staging"} {
		srv := api.NewServer("http://core.invalid", "key")
		env := bootEnv(map[string]string{
			api.FreshnessComputeEnvVar: "true",
			g2PureQueryProfileEnv:      bad,
		})
		err := applyFreshnessCompute(srv, env, "key", src.source, discardLog())
		if err == nil || !strings.Contains(err.Error(), api.FreshnessComputeEnvVar) ||
			!strings.Contains(err.Error(), g2PureQueryProfileEnv) ||
			!strings.Contains(err.Error(), string(freshnessQueryProfile)) {
			t.Fatalf("profile %q err = %v, want refusal naming flag, profile var, and production", bad, err)
		}
		if src.calls.Load() != 0 {
			t.Fatalf("profile %q called reader source", bad)
		}
	}
	for _, okVal := range []string{"", "production", " production "} {
		srv := api.NewServer("http://core.invalid", "key")
		env := bootEnv(map[string]string{
			api.FreshnessComputeEnvVar: "true",
			g2PureQueryProfileEnv:      okVal,
		})
		if err := applyFreshnessCompute(srv, env, "key", missingFreshnessSource(), discardLog()); err != nil {
			t.Fatalf("profile %q err = %v, want nil", okVal, err)
		}
	}
}

func TestApplyFreshnessComputeMissingPieceFailsClosed(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, nil))
	srv := api.NewServer(core.URL, "key")
	env := bootEnv(map[string]string{api.FreshnessComputeEnvVar: "true"})
	if err := applyFreshnessCompute(srv, env, "key", missingFreshnessSource(), log); err != nil {
		t.Fatalf("missing reader err = %v, want nil (fail-closed 503)", err)
	}
	if !strings.Contains(logBuf.String(), freshnessread.DSNEnv) || !strings.Contains(logBuf.String(), `"db_ready":false`) {
		t.Errorf("log = %s, want missing DSN and db_ready=false", logBuf.String())
	}
	for _, target := range []string{
		"/api/v0/freshness/changed-since?bad=1",
		"/api/v0/freshness/generations?status=bogus",
		"/api/v0/freshness/services/changed-since",
	} {
		rec := bootServeSupply(srv, "key", target)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d %q, want 503", target, rec.Code, rec.Body.String())
		}
	}
}

func TestApplyFreshnessComputeReadyWiresMux(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	tel, err := telemetryBuilder(bootEnv(nil), discardLog())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tel.shutdown(context.Background()) })

	src := &countingFreshnessSource{
		reader: &freshnessReader{
			DB:          newCorrStubDB(t, 2),
			Instruments: tel.instruments,
		},
	}
	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, nil))
	srv := api.NewServer(core.URL, "key")
	env := bootEnv(map[string]string{
		api.FreshnessComputeEnvVar: "true",
		freshnessLedgerReadEnvVar:  "true",
	})
	if err := applyFreshnessCompute(srv, env, "key", src.source, log); err != nil {
		t.Fatalf("ready reader err = %v, want nil", err)
	}
	if !strings.Contains(logBuf.String(), `"db_ready":true`) || !strings.Contains(logBuf.String(), `"library":true`) {
		t.Errorf("log = %s, want db_ready=true library=true", logBuf.String())
	}
	// Missing query param reaches real coreserve validation (400), never relaying.
	rec := bootServeSupply(srv, "key", "/api/v0/freshness/changed-since")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ready mux 400 check = %d %q, want 400", rec.Code, rec.Body.String())
	}
}

func TestApplyFreshnessComputeReaderErrorRefuses(t *testing.T) {
	t.Parallel()

	boom := errors.New("freshness reader broken")
	src := &countingFreshnessSource{err: boom}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyFreshnessCompute(srv, bootEnv(map[string]string{api.FreshnessComputeEnvVar: "1"}), "key", src.source, discardLog())
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want wrapped %v", err, boom)
	}
}

func TestFreshnessGateGetenvAllowlist(t *testing.T) {
	t.Parallel()

	full := bootEnv(map[string]string{
		freshnessLedgerReadEnvVar: "true",
		"ESHU_QUERY_PROFILE":      "local_lightweight",
		"ESHU_API_KEY":            "secret",
		"ESHU_GOVERNANCE_MODE":    "hosted_single_tenant",
		"ESHU_DATABASE_URL":       "postgres://secret",
		"ESHU_NEO4J_URI":          "bolt://secret",
	})
	gated := freshnessGateGetenv(full)
	if got := gated(freshnessLedgerReadEnvVar); got != "true" {
		t.Fatalf("ledger flag = %q, want true", got)
	}
	for _, key := range []string{
		"ESHU_QUERY_PROFILE",
		"ESHU_API_KEY",
		"ESHU_GOVERNANCE_MODE",
		"ESHU_DATABASE_URL",
		"ESHU_NEO4J_URI",
		"",
	} {
		if got := gated(key); got != "" {
			t.Errorf("gated(%q) = %q, want empty", key, got)
		}
	}
	if got := freshnessGateGetenv(nil)(freshnessLedgerReadEnvVar); got != "" {
		t.Errorf("nil getenv ledger = %q, want empty", got)
	}
}

func TestFreshnessReaderBootSharesOnePoolAndTelemetry(t *testing.T) {
	t.Parallel()

	t.Run("unset DSN returns missing without opening or reserving", func(t *testing.T) {
		t.Parallel()
		b := &boot{api: api.NewServer("http://core.invalid", "key")}
		rt := newFreshnessReaderRuntime(b, b.api, bootEnv(nil), discardLog())
		r, missing, err := rt.source()
		if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], freshnessread.DSNEnv) {
			t.Fatalf("unset = (%v, %v, %v), want missing %s", r, missing, err, freshnessread.DSNEnv)
		}
		if len(b.wave5PrimaryPools) != 0 || len(b.pools) != 0 {
			t.Fatalf("unset mutated boot: pools=%d wave5Pools=%d", len(b.pools), len(b.wave5PrimaryPools))
		}
	})

	t.Run("nil boot returns errorless missing without panicking", func(t *testing.T) {
		t.Parallel()
		rt := newFreshnessReaderRuntime(nil, nil, bootEnv(nil), nil)
		r, missing, err := rt.source()
		if err != nil || r != nil || len(missing) != 1 {
			t.Fatalf("nil boot unset = (%v, %v, %v), want missing", r, missing, err)
		}
	})

	t.Run("opens once, reserves wave5 pool, owns telemetry, and memoizes", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://core.invalid", "key")
		b := &boot{api: srv}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		stubDB := newCorrStubDB(t, 2)
		var openCalls, probeCalls atomic.Int32
		rt := newFreshnessReaderRuntime(b, srv, bootEnv(map[string]string{freshnessread.DSNEnv: freshnessBootTestDSN}), discardLog())
		rt.open = func(cfg freshnessread.Config, opts freshnessread.OpenOptions) (*sql.DB, error) {
			openCalls.Add(1)
			if cfg.MaxConns() != freshnessread.DefaultMaxConns {
				t.Errorf("MaxConns = %d, want %d", cfg.MaxConns(), freshnessread.DefaultMaxConns)
			}
			_ = opts.Connector(corrStubConnector{})
			return stubDB, nil
		}
		rt.probe = func(context.Context, *sql.DB) (freshnessread.Report, error) {
			probeCalls.Add(1)
			return freshnessread.Report{Verdict: freshnessread.VerdictCompatible}, nil
		}

		r1, m1, err1 := rt.source()
		r2, m2, err2 := rt.source()
		if err1 != nil || len(m1) != 0 || r1 == nil || r1.DB != stubDB || r1.Instruments == nil {
			t.Fatalf("first source = (%v, %v, %v), want ready reader", r1, m1, err1)
		}
		if err2 != nil || len(m2) != 0 || r2 != r1 {
			t.Fatalf("second source = (%v, %v, %v), want memoized %p", r2, m2, err2, r1)
		}
		if openCalls.Load() != 1 || probeCalls.Load() != 1 {
			t.Fatalf("open=%d probe=%d, want 1 and 1", openCalls.Load(), probeCalls.Load())
		}
		if b.wave5Telemetry == nil || countClosersNamed(b, otelProvidersCloser) != 1 || countClosersNamed(b, freshnessReadPoolCloser) != 1 {
			t.Fatalf("closers/telemetry wrong: wave5Tel=%v otelClosers=%d poolClosers=%d",
				b.wave5Telemetry != nil, countClosersNamed(b, otelProvidersCloser), countClosersNamed(b, freshnessReadPoolCloser))
		}
		if !slices.Equal(b.wave5PrimaryPools, []primaryLineTerm{{name: freshnessProbeRole, conns: 2}}) {
			t.Fatalf("wave5PrimaryPools = %+v, want [{freshness reader 2}]", b.wave5PrimaryPools)
		}
	})

	t.Run("reuses prior post-services telemetry without second otel closer", func(t *testing.T) {
		t.Parallel()
		existingTel, err := telemetryBuilder(bootEnv(nil), discardLog())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { existingTel.shutdown(context.Background()) })
		srv := api.NewServer("http://core.invalid", "key")
		b := &boot{
			api:            srv,
			servicesReader: &servicesReaderRuntime{tel: existingTel},
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		stubDB := newCorrStubDB(t, 2)
		rt := newFreshnessReaderRuntime(b, srv, bootEnv(map[string]string{freshnessread.DSNEnv: freshnessBootTestDSN}), discardLog())
		rt.open = func(freshnessread.Config, freshnessread.OpenOptions) (*sql.DB, error) { return stubDB, nil }
		rt.probe = func(context.Context, *sql.DB) (freshnessread.Report, error) {
			return freshnessread.Report{Verdict: freshnessread.VerdictCompatible}, nil
		}
		r, m, err := rt.source()
		if err != nil || len(m) != 0 || r == nil || rt.tel != existingTel {
			t.Fatalf("reuse = (%v, %v, %v), want reused tel %p (got %p)", r, m, err, existingTel, rt.tel)
		}
		if countClosersNamed(b, otelProvidersCloser) != 0 {
			t.Fatalf("unexpected extra otel closer")
		}
	})

	t.Run("probe failure, absent, incompatible degrade cleanly without refusing boot", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			report  freshnessread.Report
			err     error
			wantSub string
		}{
			{"probe_err", freshnessread.Report{}, errors.New("dial tcp refused"), "failed (reason="},
			{"absent", freshnessread.Report{Verdict: freshnessread.VerdictAbsent, Missing: []string{"table scope_generations"}}, nil, "absent (missing: table scope_generations)"},
			{"incompatible", freshnessread.Report{Verdict: freshnessread.VerdictIncompatible, Missing: []string{"schema public"}}, nil, "incompatible (missing: schema public)"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				b := &boot{api: api.NewServer("http://core.invalid", "key")}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
				stubDB := newCorrStubDB(t, 2)
				rt := newFreshnessReaderRuntime(b, b.api, bootEnv(map[string]string{freshnessread.DSNEnv: freshnessBootTestDSN}), discardLog())
				rt.open = func(freshnessread.Config, freshnessread.OpenOptions) (*sql.DB, error) { return stubDB, nil }
				rt.probe = func(context.Context, *sql.DB) (freshnessread.Report, error) { return tc.report, tc.err }
				r, missing, err := rt.source()
				if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.wantSub) {
					t.Fatalf("%s: got (%v, %v, %v), want substring %q", tc.name, r, missing, err, tc.wantSub)
				}
			})
		}
	})

	t.Run("refusals: invalid DSN, primary-line overflow, telemetry err, open err", func(t *testing.T) {
		t.Parallel()
		if _, _, err := newFreshnessReaderRuntime(&boot{}, nil, bootEnv(map[string]string{
			freshnessread.DSNEnv: "postgres://u:frsecret@h:badport/db",
		}), discardLog()).source(); err == nil || strings.Contains(err.Error(), "frsecret") {
			t.Fatalf("bad DSN err = %v", err)
		}

		overBoot := &boot{
			wave5PrimaryPools: []primaryLineTerm{{name: "prior wave5", conns: poolbudget.PrimaryPerReplicaShare()}},
		}
		if _, _, err := newFreshnessReaderRuntime(overBoot, nil, bootEnv(map[string]string{
			freshnessread.DSNEnv: freshnessBootTestDSN,
		}), discardLog()).source(); err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
			t.Fatalf("overflow err = %v", err)
		}

		boom := errors.New("otel boom")
		telRT := newFreshnessReaderRuntime(&boot{}, nil, bootEnv(map[string]string{
			freshnessread.DSNEnv: freshnessBootTestDSN,
		}), discardLog())
		telRT.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, boom }
		if _, _, err := telRT.source(); !errors.Is(err, boom) {
			t.Fatalf("tel err = %v, want %v", err, boom)
		}

		openBoom := errors.New("open boom")
		openRT := newFreshnessReaderRuntime(&boot{}, nil, bootEnv(map[string]string{
			freshnessread.DSNEnv: freshnessBootTestDSN,
		}), discardLog())
		openRT.open = func(freshnessread.Config, freshnessread.OpenOptions) (*sql.DB, error) { return nil, openBoom }
		if _, _, err := openRT.source(); !errors.Is(err, openBoom) {
			t.Fatalf("open err = %v, want %v", err, openBoom)
		}
	})

	t.Run("freshnessLaneReader defensive branches", func(t *testing.T) {
		t.Parallel()
		if _, missing, err := freshnessLaneReader(nil); err != nil || len(missing) != 1 {
			t.Fatalf("nil source = (%v, %v)", missing, err)
		}
		if _, missing, err := freshnessLaneReader(func() (*freshnessReader, []string, error) { return nil, nil, nil }); err != nil || len(missing) != 1 {
			t.Fatalf("nil reader = (%v, %v)", missing, err)
		}
	})
}

func TestApplyWave5LanesWiresFreshness(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()

	srv := newServer(core.URL, "key", discardLog())
	apiSrv := api.NewServer(core.URL, "key")
	b := &boot{api: apiSrv}
	t.Setenv(api.FreshnessComputeEnvVar, "true")
	t.Setenv(freshnessread.DSNEnv, "")
	if err := srv.applyWave5Lanes(b, apiSrv, nil); err != nil {
		t.Fatalf("applyWave5Lanes(ON, missing DSN) = %v, want nil", err)
	}
	if b.freshnessReader == nil {
		t.Fatal("expected b.freshnessReader initialized")
	}
	rec := bootServeSupply(apiSrv, "key", "/api/v0/freshness/changed-since?bad=1")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing DSN status = %d %q, want 503", rec.Code, rec.Body.String())
	}

	t.Setenv(g2PureQueryProfileEnv, "local_lightweight")
	if err := srv.applyWave5Lanes(&boot{}, api.NewServer(core.URL, "key"), nil); err == nil {
		t.Fatal("expected profile refusal in applyWave5Lanes")
	}

	t.Setenv(g2PureQueryProfileEnv, "")
	if err := applyFreshnessCompute(api.NewServer(core.URL, "key"), nil, "key", nil, discardLog()); err != nil {
		t.Fatalf("applyFreshnessCompute(nil getenv, flag ON) = %v, want nil", err)
	}
}

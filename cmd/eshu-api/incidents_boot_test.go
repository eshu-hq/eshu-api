// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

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
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/incidentread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

const incidentReaderTestDSN = "postgres://inc_role:sentpw@127.0.0.1:1/eshu?sslmode=disable"

var errIncidentSeamBoom = errors.New("incident seam refused")

type testConnectReasonErr string

func (e testConnectReasonErr) Error() string  { return string(e) }
func (e testConnectReasonErr) Reason() string { return string(e) }

type incidentProbeCalls struct {
	calls  atomic.Int32
	report incidentread.Report
	err    error
}

func (c *incidentProbeCalls) probe(context.Context, *sql.DB) (incidentread.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

func incidentEnv(extra map[string]string) func(string) string {
	vars := map[string]string{
		api.IncidentComputeEnvVar: "1",
		incidentread.DSNEnv:       incidentReaderTestDSN,
	}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

func newTestIncidentRuntime(t *testing.T, getenv func(string) string, apiKey string) (*incidentReaderRuntime, *boot, *bytes.Buffer, *incidentProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("http://core.invalid", apiKey)
	b := &boot{api: srv}
	rt := newIncidentReaderRuntime(waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: getenv,
		APIKey: apiKey,
		Log:    log,
	})
	calls := &incidentProbeCalls{report: incidentread.Report{Verdict: incidentread.VerdictCompatible}}
	rt.probe = calls.probe
	opens := &atomic.Int32{}
	origOpen := rt.open
	rt.open = func(cfg incidentread.Config, opts incidentread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return origOpen(cfg, opts)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

func TestIncidentComputeInitRegistersWaveLane(t *testing.T) {
	if waveLaneWirers[api.WaveLaneIncident] == nil {
		t.Fatal("init() must register WaveLaneIncident wirer")
	}
}

func TestIncidentComputeBootOffReadsNoDSNAndOpensNothing(t *testing.T) {
	var seenDSN atomic.Bool
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"relayed":true}`)
	}))
	t.Cleanup(core.Close)

	srv := api.NewServer(core.URL, "shared-key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	getenv := func(k string) string {
		if k == incidentread.DSNEnv {
			seenDSN.Store(true)
			return "not a dsn"
		}
		return ""
	}
	if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: getenv,
		APIKey: "shared-key",
		Log:    slog.New(slog.DiscardHandler),
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes: %v", err)
	}
	if seenDSN.Load() {
		t.Fatal("flag OFF read DSN env")
	}
	if len(b.closers()) != 0 {
		t.Fatalf("flag OFF opened %d pools, want 0", len(b.closers()))
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v0/incidents/P1/context", nil)
	req.Header.Set("Authorization", "Bearer shared-key")
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
		t.Fatalf("flag OFF = %d %q, want core relay", rec.Code, rec.Body.String())
	}
}

func TestIncidentComputeBootMissingPiecesFailClosed503(t *testing.T) {
	for name, tc := range map[string]struct {
		env    func(string) string
		apiKey string
		probe  incidentread.Report
		perr   error
		want   string
	}{
		"missing shared key": {
			env:    incidentEnv(nil),
			apiKey: "",
			want:   "enforcement source (shared key)",
		},
		"unset dsn": {
			env:    incidentEnv(map[string]string{incidentread.DSNEnv: ""}),
			apiKey: "shared-key",
			want:   "reader pool (ESHU_API_INCIDENT_READ_DSN)",
		},
		"probe absent": {
			env:    incidentEnv(nil),
			apiKey: "shared-key",
			probe:  incidentread.Report{Verdict: incidentread.VerdictAbsent, Missing: []string{"table fact_records"}},
			want:   "absent (missing: table fact_records)",
		},
		"probe incompatible": {
			env:    incidentEnv(nil),
			apiKey: "shared-key",
			probe:  incidentread.Report{Verdict: incidentread.VerdictIncompatible, Missing: []string{"schema public"}},
			want:   "incompatible (missing: schema public)",
		},
		"probe connect failure": {
			env:    incidentEnv(nil),
			apiKey: "shared-key",
			perr:   testConnectReasonErr("not_primary"),
			want:   "reason=connect_not_primary",
		},
		"probe unclassified error": {
			env:    incidentEnv(nil),
			apiKey: "shared-key",
			perr:   errors.New("unclassified probe error"),
			want:   "reason=failed",
		},
		"probe timeout": {
			env:    incidentEnv(nil),
			apiKey: "shared-key",
			perr:   context.DeadlineExceeded,
			want:   "reason=timeout",
		},
	} {
		t.Run(name, func(t *testing.T) {
			rt, _, _, calls, opens := newTestIncidentRuntime(t, tc.env, tc.apiKey)
			calls.report, calls.err = tc.probe, tc.perr
			mux, missing, err := rt.wire()
			if err != nil || mux != nil || len(missing) == 0 {
				t.Fatalf("wire = (%v, %v, %v), want nil mux with missing piece", mux, missing, err)
			}
			if !strings.Contains(strings.Join(missing, ","), tc.want) {
				t.Fatalf("missing = %v, want %q", missing, tc.want)
			}
			if tc.apiKey == "" || tc.env(incidentread.DSNEnv) == "" {
				if opens.Load() != 0 {
					t.Fatalf("opens = %d, want 0 when missing enforcement or DSN", opens.Load())
				}
			}
		})
	}
}

func TestIncidentComputeBootRefusesInvalidConfigAndBudgetOverflow(t *testing.T) {
	t.Run("invalid query profile", func(t *testing.T) {
		rt, _, _, _, opens := newTestIncidentRuntime(t, incidentEnv(map[string]string{contentQueryProfileEnv: "staging"}), "k")
		if _, _, err := rt.wire(); err == nil || opens.Load() != 0 {
			t.Fatalf("err=%v opens=%d, want refusal before open", err, opens.Load())
		}
	})
	t.Run("invalid reader config without leaking DSN", func(t *testing.T) {
		rt, _, _, _, opens := newTestIncidentRuntime(t, incidentEnv(map[string]string{incidentread.DSNEnv: "not-a-dsn"}), "k")
		_, _, err := rt.wire()
		if err == nil || opens.Load() != 0 || strings.Contains(err.Error(), "not-a-dsn") {
			t.Fatalf("err=%v opens=%d", err, opens.Load())
		}
	})
	t.Run("budget overflow across prior pools", func(t *testing.T) {
		rt, b, _, _, opens := newTestIncidentRuntime(t, incidentEnv(map[string]string{incidentread.MaxConnsEnv: "95"}), "k")
		b.adminMutation = &adminMutationRuntime{perReplicaConns: 4}
		b.deltaUnionPerReplicaConns = 3
		contentDB, err := incidentread.Open(func() incidentread.Config {
			cfg, _ := incidentread.LoadConfig(incidentEnv(map[string]string{incidentread.MaxConnsEnv: "23"}))
			return cfg
		}(), incidentread.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		b.opened("content_stub", func(context.Context) { _ = contentDB.Close() })
		b.contentReader = &contentReaderRuntime{db: contentDB}
		b.authPools = &authwrite.Pools{}

		// 4 (adminwrite) + 3 (delta) + 23 (content) + 95 (incident) = 125 > 124 share.
		if _, _, err := rt.wire(); err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
			t.Fatalf("want primary-line overflow, got %v", err)
		}
		if opens.Load() != 0 {
			t.Fatalf("overflow opened %d pools, want 0", opens.Load())
		}
		if got := len(b.wavePrimaryPools); got != 0 {
			t.Fatalf("refused overflow left %d wavePrimaryPools, want 0", got)
		}

		// 4 (adminwrite) + 3 (delta) + 23 (content) + 94 (incident) = 124 fits.
		fitRT, _, fitBuf, _, _ := newTestIncidentRuntime(t, incidentEnv(map[string]string{incidentread.MaxConnsEnv: "94"}), "k")
		fitRT.b = b
		if _, missing, err := fitRT.wire(); err != nil || len(missing) != 0 {
			t.Fatalf("124 share fit = (%v, %v), want wired", missing, err)
		}
		if got := len(b.wavePrimaryPools); got != 1 {
			t.Fatalf("fitted reservation left %d wavePrimaryPools, want 1", got)
		}
		if want := fmt.Sprintf(`"primary_line_total":%d}`, poolbudget.PrimaryLine(124).Total()); !strings.Contains(fitBuf.String(), want) {
			t.Fatalf("log = %q, want %s", fitBuf.String(), want)
		}

		// Cumulative Wave 2 overflow: 124 already reserved + 2 more = 126 > 124 share.
		extraRT, _, _, _, extraOpens := newTestIncidentRuntime(t, incidentEnv(map[string]string{incidentread.MaxConnsEnv: "2"}), "k")
		extraRT.b = b
		if _, _, err := extraRT.wire(); err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
			t.Fatalf("want cumulative Wave 2 overflow, got %v", err)
		}
		if extraOpens.Load() != 0 {
			t.Fatalf("cumulative overflow opened %d pools, want 0", extraOpens.Load())
		}
	})
}

func TestIncidentComputeBootSuccessAndMuxUnwind(t *testing.T) {
	t.Run("compatible wires mux and installs metrics", func(t *testing.T) {
		rt, b, buf, _, _ := newTestIncidentRuntime(t, incidentEnv(nil), "shared-key")
		mux, missing, err := rt.wire()
		if err != nil || len(missing) != 0 || mux == nil {
			t.Fatalf("wire = (%v, %v, %v), want wired mux", mux, missing, err)
		}
		if got := len(b.closers()); got != 2 {
			t.Fatalf("closers = %d (want otel_providers + incident_read_pool)", got)
		}
		if !strings.Contains(buf.String(), "incident schema probe passed") {
			t.Fatalf("log = %q, want schema probe passed", buf.String())
		}
		// Auth enforcement smoke: keyless rejected (401); shared key routed locally (503 on dead pool, not 401).
		noAuthRec := httptest.NewRecorder()
		mux.ServeHTTP(noAuthRec, httptest.NewRequest(http.MethodGet, "/api/v0/incidents/P1/context", nil))
		if noAuthRec.Code != http.StatusUnauthorized {
			t.Fatalf("keyless mux status = %d, want 401", noAuthRec.Code)
		}
	})

	t.Run("reuses earlier telemetry and closes on mux build failure", func(t *testing.T) {
		rt, b, _, _, _ := newTestIncidentRuntime(t, incidentEnv(nil), "shared-key")
		tel, err := telemetryBuilder(func(string) string { return "" }, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		b.opened(otelProvidersCloser, tel.shutdown)
		b.contentReader = &contentReaderRuntime{tel: tel}
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			return nil, fmt.Errorf("should reuse earlier telemetry")
		}
		rt.buildMux = func(incidentMuxConfig) (http.Handler, error) {
			return nil, errIncidentSeamBoom
		}
		if _, _, err := rt.wire(); !errors.Is(err, errIncidentSeamBoom) {
			t.Fatalf("err = %v, want %v", err, errIncidentSeamBoom)
		}
		if got := len(b.closers()); got != 2 {
			t.Fatalf("closers = %d (want existing otel + incident_read_pool for unwind)", got)
		}
	})
}

func TestContentReaderPerReplicaConns(t *testing.T) {
	if got := contentReaderPerReplicaConns(nil); got != 0 {
		t.Fatalf("nil boot = %d, want 0", got)
	}
	if got := contentReaderPerReplicaConns(&boot{}); got != 0 {
		t.Fatalf("empty boot = %d, want 0", got)
	}
	if got := contentReaderPerReplicaConns(&boot{contentReader: &contentReaderRuntime{}}); got != 0 {
		t.Fatalf("nil db = %d, want 0", got)
	}
}

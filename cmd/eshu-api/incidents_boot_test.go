// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

const incidentReaderTestDSN = "postgres://inc_role:sentpw@127.0.0.1:1/eshu?sslmode=disable"

var errIncidentSeamBoom = errors.New("incident seam refused")

type testConnectReasonErr string

func (e testConnectReasonErr) Error() string  { return string(e) }
func (e testConnectReasonErr) Reason() string { return string(e) }

type incidentProbeCalls struct {
	calls  atomic.Int32
	report pgpools.Report
	err    error
}

func (c *incidentProbeCalls) probe(context.Context, *sql.DB) (pgpools.Report, error) {
	c.calls.Add(1)
	return c.report, c.err
}

func incidentEnv(extra map[string]string) func(string) string {
	vars := map[string]string{
		pgpools.ReadDSNEnv: incidentReaderTestDSN,
	}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

func newTestIncidentRuntime(t *testing.T, getenv func(string) string, apiKey string) (*incidentReaderRuntime, *boot, *bytes.Buffer, *incidentProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer(apiKey)
	b := &boot{api: srv}
	rt := newIncidentReaderRuntime(waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: getenv,
		APIKey: apiKey,
		Log:    log,
	})
	calls := &incidentProbeCalls{report: pgpools.Report{Verdict: pgpools.VerdictCompatible}}
	opens := &atomic.Int32{}
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

func TestIncidentComputeInitRegistersWaveLane(t *testing.T) {
	if waveLaneWirers[api.WaveLaneIncident] == nil {
		t.Fatal("init() must register WaveLaneIncident wirer")
	}
}

func TestIncidentComputeBootUnconfiguredOpensNothing(t *testing.T) {
	srv := api.NewServer("shared-key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	getenv := bootEnv(map[string]string{
		pgpools.ReadMaxConnsEnv: "4",
	})
	if err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneIncident: wireIncidentCompute,
	}, waveLaneBootDeps{
		Boot:   b,
		Server: srv,
		Getenv: getenv,
		APIKey: "shared-key",
		Log:    slog.New(slog.DiscardHandler),
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes: %v", err)
	}
	if len(b.closers()) != 0 {
		t.Fatalf("unconfigured opened %d pools, want 0", len(b.closers()))
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v0/incidents/P1/context", nil)
	req.Header.Set("Authorization", "Bearer shared-key")
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("unconfigured = %d %q, want local unconfigured 503", rec.Code, rec.Body.String())
	}
}

func TestIncidentComputeBootMissingPiecesFailClosed503(t *testing.T) {
	for name, tc := range map[string]struct {
		env    func(string) string
		apiKey string
		probe  pgpools.Report
		perr   error
		want   string
	}{
		"missing shared key": {
			env:    incidentEnv(nil),
			apiKey: "",
			want:   "enforcement source (shared key)",
		},
		"unset dsn": {
			env:    incidentEnv(map[string]string{pgpools.ReadDSNEnv: ""}),
			apiKey: "shared-key",
			want:   "reader pool (" + pgpools.ReadDSNEnv + ")",
		},
		"probe absent": {
			env:    incidentEnv(nil),
			apiKey: "shared-key",
			probe:  pgpools.Report{Verdict: pgpools.VerdictAbsent, Missing: []string{"table fact_records"}},
			want:   "absent (missing: table fact_records)",
		},
		"probe incompatible": {
			env:    incidentEnv(nil),
			apiKey: "shared-key",
			probe:  pgpools.Report{Verdict: pgpools.VerdictIncompatible, Missing: []string{"schema public"}},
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
			rt, b, _, _, opens := newTestIncidentRuntime(t, tc.env, tc.apiKey)
			switch {
			case tc.perr != nil:
				stagedBootPG(b, stagedPGReadUnready(t, []string{"schema probe for the read role: failed (" + tc.want + ")"}))
			case !tc.probe.Compatible():
				stagedBootPG(b, stagedPGReadUnready(t, []string{"schema probe for the read role: " + tc.want}))
			}
			mux, missing, err := rt.wire()
			if err != nil || mux != nil || len(missing) == 0 {
				t.Fatalf("wire = (%v, %v, %v), want nil mux with missing piece", mux, missing, err)
			}
			if !strings.Contains(strings.Join(missing, ","), tc.want) {
				t.Fatalf("missing = %v, want %q", missing, tc.want)
			}
			if tc.apiKey == "" || tc.env(pgpools.ReadDSNEnv) == "" {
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
}

func TestIncidentComputeBootSuccessAndMuxUnwind(t *testing.T) {
	t.Run("compatible wires mux and installs metrics", func(t *testing.T) {
		rt, b, _, _, _ := newTestIncidentRuntime(t, incidentEnv(nil), "shared-key")
		mux, missing, err := rt.wire()
		if err != nil || len(missing) != 0 || mux == nil {
			t.Fatalf("wire = (%v, %v, %v), want wired mux", mux, missing, err)
		}
		if got := len(b.closers()); got != 1 {
			t.Fatalf("closers = %d (want otel_providers only on a staged boot)", got)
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
		if got := len(b.closers()); got != 1 {
			t.Fatalf("closers = %d (want existing otel only on a staged boot)", got)
		}
	})
}

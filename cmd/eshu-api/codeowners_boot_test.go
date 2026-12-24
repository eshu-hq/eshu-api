// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

const codeownersReaderDSN = "postgres://codeowners_role:pw@127.0.0.1:1/eshu?sslmode=disable"

var errCodeownersSeamBoom = errors.New("codeowners reader seam boom")

type countingCodeownersSource struct {
	calls   int
	reader  *codeownersReader
	missing []string
	err     error
}

func (c *countingCodeownersSource) source() (*codeownersReader, []string, error) {
	c.calls++
	return c.reader, c.missing, c.err
}

func codeownersEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	if _, ok := vars[pgpools.ReadDSNEnv]; !ok {
		vars[pgpools.ReadDSNEnv] = codeownersReaderDSN
	}
	return vars
}

func codeownersReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{pgpools.ReadDSNEnv: codeownersReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return bootEnv(vars)
}

func newTestCodeownersReaderRuntime(t *testing.T, getenv func(string) string) (*codeownersReaderRuntime, *boot, *bytes.Buffer, *atomic.Int32) {
	t.Helper()
	b := &boot{}
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	srv := api.NewServer("key")
	rt := newCodeownersReaderRuntime(b, srv, getenv, log)
	var opens atomic.Int32
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, &logs, &opens
}

func TestApplyCodeownersComputeAbsentStoresReadsOnlyPresenceKeys(t *testing.T) {
	t.Parallel()
	env := &recordingEnv{vars: map[string]string{}}
	graph := newGraphReadRuntime(&boot{}, env.get)
	src := &countingCodeownersSource{reader: &codeownersReader{DB: statusFakePool(t, 2)}}
	srv := api.NewServer("key")
	if err := applyCodeownersCompute(srv, env.get, "key", graph, src.source, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("absent stores: err = %v", err)
	}
	for key := range env.keys() {
		if key != graphread.EnvURI && key != pgpools.ReadDSNEnv {
			t.Errorf("absent stores read %q; only %s and %s may be read", key, graphread.EnvURI, pgpools.ReadDSNEnv)
		}
	}
	if graph.loadBuilt || graph.source != nil || src.calls != 0 {
		t.Errorf("absent stores touched stores: loadBuilt=%v graph=%v srcCalls=%d", graph.loadBuilt, graph.source != nil, src.calls)
	}
}

func TestApplyCodeownersComputeNoEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()
	get := bootEnv(codeownersEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("")
	if err := applyCodeownersCompute(srv, get, "", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want boot with lane unmounted", err)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want ERROR naming enforcement source", logs.String())
	}
	if graph.source != nil {
		t.Error("graph opened without enforcement source")
	}
}

func TestApplyCodeownersComputeRefusesInvalidGraphConfig(t *testing.T) {
	t.Parallel()
	get := bootEnv(codeownersEnv(map[string]string{graphread.EnvDatabase: "system"}))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("key")
	err := applyCodeownersCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "codeowners compute") || strings.Contains(err.Error(), "pw") {
		t.Fatalf("err = %v, want refusal under codeowners compute without password", err)
	}
}

func TestApplyCodeownersComputeGraphAbsentBootsNotReady(t *testing.T) {
	t.Parallel()
	get := bootEnv(map[string]string{pgpools.ReadDSNEnv: codeownersReaderDSN})
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("key")
	if err := applyCodeownersCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(logs.String(), graphread.EnvURI) || !strings.Contains(logs.String(), `"graph_ready":false`) ||
		!strings.Contains(logs.String(), `"library":false`) {
		t.Errorf("logs = %s, want missing graph, graph_ready=false, library=false", logs.String())
	}
}

func TestApplyCodeownersComputeWiresBothStoresReady(t *testing.T) {
	t.Parallel()
	pool := statusFakePool(t, 2)
	b := &boot{}
	get := bootEnv(codeownersEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("key")
	ready := (&countingCodeownersSource{reader: &codeownersReader{DB: pool}}).source
	if err := applyCodeownersCompute(srv, get, "key", graph, ready, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) ||
		!strings.Contains(logs.String(), `"library":true`) {
		t.Errorf("logs = %s, want graph_ready=true db_ready=true library=true", logs.String())
	}
}

func TestApplyCodeownersComputeReaderMissingLeavesLibraryNil(t *testing.T) {
	t.Parallel()
	b := &boot{}
	get := bootEnv(codeownersEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("key")
	missing := (&countingCodeownersSource{missing: []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}}).source
	if err := applyCodeownersCompute(srv, get, "key", graph, missing, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":false`) ||
		!strings.Contains(logs.String(), `"library":false`) || !strings.Contains(logs.String(), pgpools.ReadDSNEnv) {
		t.Errorf("logs = %s, want graph_ready=true db_ready=false library=false", logs.String())
	}
}

func TestApplyCodeownersComputeReaderErrorRefusesBoot(t *testing.T) {
	t.Parallel()
	get := bootEnv(codeownersEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("key")
	broken := (&countingCodeownersSource{err: errCodeownersSeamBoom}).source
	err := applyCodeownersCompute(srv, get, "key", graph, broken, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "codeowners compute") {
		t.Fatalf("err = %v, want refusal under codeowners compute", err)
	}
}

func TestCodeownersGateGetenvReturnsEmpty(t *testing.T) {
	t.Parallel()
	get := codeownersGateGetenv()
	for _, key := range []string{
		"",
		"ESHU_API_KEY",
		"ESHU_QUERY_PROFILE",
		pgpools.ReadDSNEnv,
	} {
		if got := get(key); got != "" {
			t.Errorf("codeownersGateGetenv()(%q) = %q, want empty", key, got)
		}
	}
}

func TestBuildCodeownersMuxRefusesNilDependencies(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := buildCodeownersMuxForFlag(nil, bootEnv(nil), "key", nil, nil, nil, log, "flag"); err == nil ||
		!strings.Contains(err.Error(), "needs both the graph source and the reader pool") {
		t.Fatalf("err = %v, want refusal naming both dependencies", err)
	}
	if _, err := buildCodeownersMuxForFlag(nil, bootEnv(nil), "key", statusFakePool(t, 2), nil, nil, log, "flag"); err == nil {
		t.Fatal("nil graph must refuse mux build")
	}
}

func TestCodeownersReaderReusesWaveTelemetry(t *testing.T) {
	t.Parallel()
	rt, b, _, _ := newTestCodeownersReaderRuntime(t, codeownersReaderEnv(nil))
	tel, err := telemetryBuilder(bootEnv(nil), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("telemetryBuilder: %v", err)
	}
	t.Cleanup(func() { tel.shutdown(context.Background()) })
	b.waveTelemetry = tel
	rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
		t.Fatal("buildTelemetry must not be called when b.waveTelemetry is already populated")
		return nil, nil
	}
	reader, missing, err := rt.source()
	if err != nil || reader == nil || len(missing) != 0 {
		t.Fatalf("source = (%v, %v, %v), want ready reader reusing waveTelemetry", reader, missing, err)
	}
	if rt.tel != tel || reader.Instruments != tel.instruments {
		t.Fatal("codeowners reader did not reuse b.waveTelemetry")
	}
}

// TestCodeownersRequestBudgetUnderServerWriteTimeout pins the documented
// invariant that CodeownersRequestBudget stays strictly under the HTTP
// server write timeout so a silent expiry 503 with Retry-After: 1 can
// always flush before net/http closes the connection.
func TestCodeownersRequestBudgetUnderServerWriteTimeout(t *testing.T) {
	if api.CodeownersRequestBudget >= serverWriteTimeout {
		t.Fatalf("CodeownersRequestBudget = %v >= serverWriteTimeout %v; retryable 503 could not flush",
			api.CodeownersRequestBudget, serverWriteTimeout)
	}
}

func TestCodeownersReaderProbePolicyFailsClosed(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		report pgpools.Report
		err    error
		want   string
	}{
		"incompatible": {pgpools.Report{Verdict: pgpools.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil, "incompatible"},
		"absent":       {pgpools.Report{Verdict: pgpools.VerdictAbsent, Missing: []string{"table fact_records"}}, nil, "absent"},
		"query failed": {pgpools.Report{}, errors.New("probe timeout"), "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, b, _, _ := newTestCodeownersReaderRuntime(t, codeownersReaderEnv(nil))
			stagedBootPG(b, stagedPGReadUnready(t, []string{"schema probe for the read role: " + tc.want}))
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) == 0 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want nil reader + missing containing %q", reader, missing, err, tc.want)
			}
		})
	}
}

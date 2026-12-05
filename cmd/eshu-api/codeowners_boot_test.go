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
	"strings"
	"sync/atomic"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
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
	vars[api.CodeownersComputeEnvVar] = "true"
	delete(vars, api.DeltaUnionComputeEnvVar)
	return vars
}

func codeownersReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{codeownersread.DSNEnv: codeownersReaderDSN}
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
	srv := api.NewServer("http://core.invalid", "key")
	rt := newCodeownersReaderRuntime(b, srv, getenv, log)
	var opens atomic.Int32
	rt.open = func(cfg codeownersread.Config, _ codeownersread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return statusFakePool(t, cfg.MaxConns()), nil
	}
	rt.probe = func(context.Context, *sql.DB) (codeownersread.Report, error) {
		return codeownersread.Report{Verdict: codeownersread.VerdictCompatible}, nil
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, &logs, &opens
}

func TestApplyCodeownersComputeOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()
	vars := codeownersEnv(nil)
	vars[api.CodeownersComputeEnvVar] = ""
	env := &recordingEnv{vars: vars}
	graph := newGraphReadRuntime(&boot{}, env.get)
	src := &countingCodeownersSource{reader: &codeownersReader{DB: statusFakePool(t, 2)}}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyCodeownersCompute(srv, env.get, "key", graph, src.source, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	for key := range env.keys() {
		if key != api.CodeownersComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if graph.loadBuilt || graph.source != nil || src.calls != 0 {
		t.Errorf("OFF touched stores: loadBuilt=%v graph=%v srcCalls=%d", graph.loadBuilt, graph.source != nil, src.calls)
	}
}

func TestApplyCodeownersComputeNoEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()
	get := bootEnv(codeownersEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "")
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
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeownersCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.CodeownersComputeEnvVar) || strings.Contains(err.Error(), "pw") {
		t.Fatalf("err = %v, want refusal under codeowners flag without password", err)
	}
}

func TestApplyCodeownersComputeGraphAbsentBootsNotReady(t *testing.T) {
	t.Parallel()
	get := bootEnv(map[string]string{api.CodeownersComputeEnvVar: "1"})
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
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
	srv := api.NewServer("http://core.invalid", "key")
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
	srv := api.NewServer("http://core.invalid", "key")
	missing := (&countingCodeownersSource{missing: []string{"reader pool (" + codeownersread.DSNEnv + ")"}}).source
	if err := applyCodeownersCompute(srv, get, "key", graph, missing, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":false`) ||
		!strings.Contains(logs.String(), `"library":false`) || !strings.Contains(logs.String(), codeownersread.DSNEnv) {
		t.Errorf("logs = %s, want graph_ready=true db_ready=false library=false", logs.String())
	}
}

func TestApplyCodeownersComputeReaderErrorRefusesBoot(t *testing.T) {
	t.Parallel()
	get := bootEnv(codeownersEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	broken := (&countingCodeownersSource{err: errCodeownersSeamBoom}).source
	err := applyCodeownersCompute(srv, get, "key", graph, broken, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.CodeownersComputeEnvVar) {
		t.Fatalf("err = %v, want refusal under codeowners flag", err)
	}
}

func TestCodeownersGateGetenvReturnsEmpty(t *testing.T) {
	t.Parallel()
	get := codeownersGateGetenv()
	for _, key := range []string{
		"",
		"ESHU_API_KEY",
		"ESHU_QUERY_PROFILE",
		api.CodeownersComputeEnvVar,
		codeownersread.DSNEnv,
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

// TestCodeownersReaderTwentyOneTermBoundary pins the twenty-one-term
// primary-line prefix sum at the 124 share and refuses at 126.
func TestCodeownersReaderTwentyOneTermBoundary(t *testing.T) {
	t.Parallel()
	t.Run("124 passes", func(t *testing.T) {
		t.Parallel()
		rt, b, logs, _ := newTestCodeownersReaderRuntime(t, codeownersReaderEnv(nil))
		contentPredecessors{
			auth: 4, writer: 81, delta: 3, collector: 2, supply: 2,
			suppression: 2, codeFlow: 2, codeContent: 2, status: 2,
			impact: 2, repositories: 2, findings: 2, packageRegistry: 2,
		}.attach(t, b)
		b.contentReader = &contentReaderRuntime{db: statusFakePool(t, 2)}
		b.searchReader = &searchReaderRuntime{db: statusFakePool(t, 2)}
		b.workItemReader = &workItemReaderRuntime{db: statusFakePool(t, 2)}
		b.serviceCatalogReader = &serviceCatalogReaderRuntime{db: statusFakePool(t, 2)}
		b.wavePrimaryPools = []primaryLineTerm{
			{name: "manifest reader", conns: 2},
			{name: "correlations reader", conns: 2},
			{name: "incident reader", conns: 2},
		}
		// 4 + 81 + 3 + 2*18 = 124
		reader, missing, err := rt.source()
		if err != nil || reader == nil || len(missing) != 0 {
			t.Fatalf("source = (%v, %v, %v), want 21-term sum of 124 to pass", reader, missing, err)
		}
		want := fmt.Sprintf(`"primary_line_total":%d}`, poolbudget.PrimaryLine(124).Total())
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	})
	t.Run("wave primary pools tip sum over 124", func(t *testing.T) {
		t.Parallel()
		rt, b, _, opens := newTestCodeownersReaderRuntime(t, codeownersReaderEnv(nil))
		contentPredecessors{
			auth: 4, writer: 83, delta: 3, collector: 2, supply: 2,
			suppression: 2, codeFlow: 2, codeContent: 2, status: 2,
			impact: 2, repositories: 2, findings: 2, packageRegistry: 2,
		}.attach(t, b)
		b.contentReader = &contentReaderRuntime{db: statusFakePool(t, 2)}
		b.searchReader = &searchReaderRuntime{db: statusFakePool(t, 2)}
		b.workItemReader = &workItemReaderRuntime{db: statusFakePool(t, 2)}
		b.serviceCatalogReader = &serviceCatalogReaderRuntime{db: statusFakePool(t, 2)}
		b.wavePrimaryPools = []primaryLineTerm{
			{name: "manifest reader", conns: 2},
			{name: "correlations reader", conns: 2},
			{name: "incident reader", conns: 2},
		}
		// 124 + 2 = 126 > 124
		_, _, err := rt.source()
		want := "+ content reader 2 + search reader 2 + work-item evidence reader 2 + service-catalog reader 2 + manifest reader 2 + correlations reader 2 + incident reader 2 + codeowners reader 2"
		if err == nil || !strings.Contains(err.Error(), want) || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want refusal naming %q before open", err, opens.Load(), want)
		}
	})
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
		report codeownersread.Report
		err    error
		want   string
	}{
		"incompatible": {codeownersread.Report{Verdict: codeownersread.VerdictIncompatible, Missing: []string{"fact_records.payload"}}, nil, "incompatible"},
		"absent":       {codeownersread.Report{Verdict: codeownersread.VerdictAbsent, Missing: []string{"table fact_records"}}, nil, "absent"},
		"query failed": {codeownersread.Report{}, errors.New("probe timeout"), "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, _, _, _ := newTestCodeownersReaderRuntime(t, codeownersReaderEnv(nil))
			rt.probe = func(context.Context, *sql.DB) (codeownersread.Report, error) {
				return tc.report, tc.err
			}
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) == 0 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want nil reader + missing containing %q", reader, missing, err, tc.want)
			}
		})
	}
}

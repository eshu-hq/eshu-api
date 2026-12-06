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
	"time"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/entityread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const entityReaderDSN = "postgres://entity_role:pw@127.0.0.1:1/eshu?sslmode=disable"

var errEntitiesSeamBoom = errors.New("entity reader seam boom")

type countingEntitySource struct {
	calls   int
	reader  *entityReader
	missing []string
	err     error
}

func (c *countingEntitySource) source() (*entityReader, []string, error) {
	c.calls++
	return c.reader, c.missing, c.err
}

func entitiesEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	vars[api.EntitiesComputeEnvVar] = "true"
	delete(vars, api.DeltaUnionComputeEnvVar)
	return vars
}

func entityReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{entityread.DSNEnv: entityReaderDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return bootEnv(vars)
}

func newTestEntityReaderRuntime(t *testing.T, getenv func(string) string) (*entityReaderRuntime, *boot, *bytes.Buffer, *atomic.Int32) {
	t.Helper()
	b := &boot{}
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	srv := api.NewServer("http://core.invalid", "key")
	rt := newEntityReaderRuntime(b, srv, getenv, log)
	var opens atomic.Int32
	rt.open = func(cfg entityread.Config, _ entityread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return statusFakePool(t, cfg.MaxConns()), nil
	}
	rt.probe = func(context.Context, *sql.DB) (entityread.Report, error) {
		return entityread.Report{Verdict: entityread.VerdictCompatible}, nil
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, &logs, &opens
}

func TestEntitiesRequestBudgetUnderServerWriteTimeout(t *testing.T) {
	t.Parallel()
	if api.EntitiesRequestBudget >= serverWriteTimeout {
		t.Fatalf("api.EntitiesRequestBudget = %v >= serverWriteTimeout %v", api.EntitiesRequestBudget, serverWriteTimeout)
	}
}

func TestApplyEntitiesComputeOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()
	vars := entitiesEnv(nil)
	vars[api.EntitiesComputeEnvVar] = ""
	env := &recordingEnv{vars: vars}
	graph := newGraphReadRuntime(&boot{}, env.get)
	src := &countingEntitySource{reader: &entityReader{DB: statusFakePool(t, 2)}}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyEntitiesCompute(srv, env.get, "key", graph, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	for key := range env.keys() {
		if key != api.EntitiesComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if graph.loadBuilt || graph.source != nil || src.calls != 0 {
		t.Errorf("OFF touched stores: loadBuilt=%v graph=%v srcCalls=%d", graph.loadBuilt, graph.source != nil, src.calls)
	}
}

func TestApplyEntitiesComputeNoAPIKeyAndInvalidGraph(t *testing.T) {
	t.Parallel()
	get := bootEnv(entitiesEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "")
	if err := applyEntitiesCompute(srv, get, "", graph, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want boot with lane unmounted", err)
	}
	if !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want missing enforcement source line", logs.String())
	}
	if graph.loadBuilt || graph.source != nil {
		t.Error("no-apiKey boot must not touch graph")
	}

	// Invalid graph config refuses boot before asking PG reader.
	vars := entitiesEnv(map[string]string{graphread.EnvURI: ":::bogus:::"})
	graphBad := newGraphReadRuntime(&boot{}, bootEnv(vars))
	src := &countingEntitySource{}
	srv2 := api.NewServer("http://core.invalid", "key")
	if err := applyEntitiesCompute(srv2, bootEnv(vars), "key", graphBad, src.source, nil); err == nil {
		t.Fatal("invalid graph URI must refuse boot")
	}
	if src.calls != 0 {
		t.Errorf("invalid graph must fail before asking PG reader; srcCalls=%d", src.calls)
	}

	// Graph open error refuses boot before asking PG reader.
	varsOpenErr := entitiesEnv(nil)
	graphOpenErr := newGraphReadRuntime(&boot{}, bootEnv(varsOpenErr))
	graphOpenErr.openSource = func(graphread.Config) (*graphread.Source, error) {
		return nil, errEntitiesSeamBoom
	}
	if err := applyEntitiesCompute(srv2, bootEnv(varsOpenErr), "key", graphOpenErr, src.source, nil); !errors.Is(err, errEntitiesSeamBoom) {
		t.Fatalf("graph open error = %v, want wrapped %v", err, errEntitiesSeamBoom)
	}
}

func TestApplyEntitiesComputePartialReadinessAnswersLocal503(t *testing.T) {
	t.Parallel()
	// Graph absent, DB ready -> library stays nil, both routes answer local 503.
	vars := map[string]string{api.EntitiesComputeEnvVar: "true"}
	graph := newGraphReadRuntime(&boot{}, bootEnv(vars))
	src := &countingEntitySource{reader: &entityReader{DB: statusFakePool(t, 2)}}
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyEntitiesCompute(srv, bootEnv(vars), "key", graph, src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("absent graph must not refuse boot: %v", err)
	}
	if !strings.Contains(logs.String(), `"graph_ready":false`) || !strings.Contains(logs.String(), `"db_ready":true`) || !strings.Contains(logs.String(), `"library":false`) {
		t.Errorf("logs = %s, want graph_ready=false db_ready=true library=false", logs.String())
	}
	h := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v0/entities/ent-1/context"},
		{http.MethodPost, "/api/v0/entities/resolve"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer key")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s: status = %d, want local 503", tc.method, tc.path, rec.Code)
		}
	}

	// Graph ready, reader missing -> db_ready=false, library stays nil.
	varsOn := entitiesEnv(nil)
	fake := &fakeGraphFactory{}
	b2 := &boot{}
	graphReady, _ := findingsFakeGraphRuntime(b2, bootEnv(varsOn), fake)
	logs.Reset()
	srv2 := api.NewServer("http://core.invalid", "key")
	missingSrc := &countingEntitySource{missing: []string{"reader pool"}}
	if err := applyEntitiesCompute(srv2, bootEnv(varsOn), "key", graphReady, missingSrc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("missing reader must not refuse boot: %v", err)
	}
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":false`) || !strings.Contains(logs.String(), `"library":false`) {
		t.Errorf("logs = %s, want graph_ready=true db_ready=false library=false", logs.String())
	}

	// Reader error refuses boot.
	errSrc := &countingEntitySource{err: errEntitiesSeamBoom}
	if err := applyEntitiesCompute(srv2, bootEnv(varsOn), "key", graphReady, errSrc.source, nil); !errors.Is(err, errEntitiesSeamBoom) {
		t.Fatalf("reader error = %v, want wrapped %v", err, errEntitiesSeamBoom)
	}

	// Source helper guards.
	if _, missing, err := entitiesLaneReader(nil); err != nil || len(missing) == 0 {
		t.Fatalf("nil source = (%v, %v), want missing report", missing, err)
	}
	nilDBSrc := &countingEntitySource{reader: &entityReader{}}
	if _, missing, err := entitiesLaneReader(nilDBSrc.source); err != nil || len(missing) == 0 {
		t.Fatalf("nil DB reader = (%v, %v), want missing report", missing, err)
	}
}

func TestBuildEntitiesMuxRequiresBothStoresAndShieldsEnv(t *testing.T) {
	t.Parallel()
	if _, err := buildEntitiesMuxForFlag(bootEnv(nil), "key", nil, nil, nil, nil, api.EntitiesComputeEnvVar); err == nil {
		t.Fatal("nil stores must be refused by buildEntitiesMuxForFlag")
	}
	if got := entitiesGateGetenv()("ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER"); got != "" {
		t.Errorf("entitiesGateGetenv returned %q, want empty allowlist", got)
	}
}

func TestApplyEntitiesComputeWiresForEntitiesLaneAndSpan(t *testing.T) {
	t.Parallel()
	b := &boot{}
	vars := entitiesEnv(nil)
	fake := &fakeGraphFactory{}
	graph, opens := findingsFakeGraphRuntime(b, bootEnv(vars), fake)
	src := &countingEntitySource{reader: &entityReader{DB: statusFakePool(t, 2)}}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyEntitiesCompute(srv, bootEnv(vars), "key", graph, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("applyEntitiesCompute: %v", err)
	}
	if *opens != 1 || src.calls != 1 {
		t.Fatalf("opens=%d srcCalls=%d, want 1/1", *opens, src.calls)
	}
	h := srv.Handler(api.DefaultV0Sunset)

	spanRec := &storespans.RecordingStoreSpans{}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/entities/ent-missing/context", nil)
	req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), spanRec))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	spans := spanRec.Snapshot()
	if len(spans) == 0 || spans[0].System != storespans.StoreSystemNeo4j || spans[0].Name != graphread.EntitiesSpanName {
		t.Fatalf("spans = %+v, want neo4j span named %q", spans, graphread.EntitiesSpanName)
	}

	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	expReq := httptest.NewRequest(http.MethodGet, "/api/v0/entities/ent-1/context", nil).WithContext(expiredCtx)
	expReq.Header.Set("Authorization", "Bearer key")
	expRec := httptest.NewRecorder()
	h.ServeHTTP(expRec, expReq)
	if expRec.Code != http.StatusGatewayTimeout {
		t.Fatalf("expired caller deadline = %d %s, want 504", expRec.Code, expRec.Body.String())
	}
}

func TestEntityReaderRuntimeBuildMemoizeWave5AndClosers(t *testing.T) {
	t.Parallel()
	rt, b, logs, opens := newTestEntityReaderRuntime(t, entityReaderEnv(nil))
	r1, m1, err := rt.source()
	if err != nil || len(m1) != 0 || r1 == nil || r1.DB == nil {
		t.Fatalf("source() = (%v, %v, %v), want ready reader", r1, m1, err)
	}
	r2, _, _ := rt.source()
	if r1 != r2 || opens.Load() != 1 {
		t.Errorf("source() not memoized: same=%v opens=%d", r1 == r2, opens.Load())
	}
	if !strings.Contains(logs.String(), "entity schema probe passed") {
		t.Errorf("logs = %s, want probe passed", logs.String())
	}
	if b.wave5Telemetry == nil {
		t.Fatal("wave5Telemetry not populated when lane owned OTEL providers")
	}
	if len(b.wave5PrimaryPools) != 1 || b.wave5PrimaryPools[0] != (primaryLineTerm{name: entityProbeRole, conns: 2}) {
		t.Fatalf("wave5PrimaryPools = %+v, want [{entity reader 2}]", b.wave5PrimaryPools)
	}
	closers := b.closers()
	if len(closers) < 2 || closers[0].name != entityReadPoolCloser || closers[1].name != otelProvidersCloser {
		t.Fatalf("closers = %+v, want %s before %s in reverse open order", closers, entityReadPoolCloser, otelProvidersCloser)
	}
}

func TestEntityReaderRuntimeAbsentDSNAndProbeVerdicts(t *testing.T) {
	t.Parallel()
	rt, _, _, opens := newTestEntityReaderRuntime(t, bootEnv(nil))
	r, missing, err := rt.source()
	if err != nil || r != nil || len(missing) != 1 || opens.Load() != 0 {
		t.Fatalf("absent DSN = (%v, %v, %v, opens=%d)", r, missing, err, opens.Load())
	}

	rtInc, _, logsInc, _ := newTestEntityReaderRuntime(t, entityReaderEnv(nil))
	rtInc.probe = func(context.Context, *sql.DB) (entityread.Report, error) {
		return entityread.Report{Verdict: entityread.VerdictIncompatible, Missing: []string{"content_files.repo_id"}}, nil
	}
	r, missing, err = rtInc.source()
	if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], "content_files.repo_id") {
		t.Fatalf("incompatible probe = (%v, %v, %v)", r, missing, err)
	}
	if !strings.Contains(logsInc.String(), "entity schema probe did not pass") {
		t.Errorf("logs = %s, want warn log", logsInc.String())
	}

	rtFail, _, logsFail, _ := newTestEntityReaderRuntime(t, entityReaderEnv(nil))
	rtFail.probe = func(context.Context, *sql.DB) (entityread.Report, error) {
		return entityread.Report{}, errEntitiesSeamBoom
	}
	r, missing, err = rtFail.source()
	if err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], "failed (reason=") {
		t.Fatalf("failed probe = (%v, %v, %v)", r, missing, err)
	}
	if !strings.Contains(logsFail.String(), "entity schema probe failed") {
		t.Errorf("logs = %s, want probe failed warn log", logsFail.String())
	}
}

func TestEntityReaderPrimaryLineBoundaryAndTelemetryReuse(t *testing.T) {
	t.Parallel()
	share := poolbudget.PrimaryPerReplicaShare()
	rtPass, bPass, _, _ := newTestEntityReaderRuntime(t, entityReaderEnv(map[string]string{entityread.MaxConnsEnv: "2"}))
	bPass.servicesReader = &servicesReaderRuntime{db: statusFakePool(t, share-2)}
	if r, m, err := rtPass.source(); err != nil || len(m) != 0 || r == nil {
		t.Fatalf("122+2 = 124 must pass: (%v, %v, %v)", r, m, err)
	}

	rtRefuse, bRefuse, _, opens := newTestEntityReaderRuntime(t, entityReaderEnv(map[string]string{entityread.MaxConnsEnv: "3"}))
	bRefuse.servicesReader = &servicesReaderRuntime{db: statusFakePool(t, share-2)}
	if _, _, err := rtRefuse.source(); err == nil || !strings.Contains(err.Error(), "services reader 122 + entity reader 3") {
		t.Fatalf("122+3 = 125 err = %v, want primary-line refusal", err)
	}
	if opens.Load() != 0 {
		t.Errorf("budget refusal must precede open; opens=%d", opens.Load())
	}

	// Telemetry reuse from wave5Telemetry / existingPostServicesTelemetry.
	rtReuse, bReuse, _, _ := newTestEntityReaderRuntime(t, entityReaderEnv(nil))
	existing, err := telemetryBuilder(bootEnv(nil), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("telemetryBuilder: %v", err)
	}
	t.Cleanup(func() { existing.shutdown(context.Background()) })
	bReuse.wave5Telemetry = existing
	rtReuse.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
		return nil, fmt.Errorf("should reuse existingPostServicesTelemetry")
	}
	if r, m, err := rtReuse.source(); err != nil || len(m) != 0 || r == nil {
		t.Fatalf("reuse telemetry = (%v, %v, %v)", r, m, err)
	}

	// Error paths: LoadConfig, telemetry build, open, connector wrapper.
	rtBadCfg, _, _, _ := newTestEntityReaderRuntime(t, entityReaderEnv(map[string]string{entityread.DSNEnv: "://bad"}))
	if _, _, err := rtBadCfg.source(); err == nil {
		t.Fatal("bad DSN must fail build")
	}

	rtTelErr, _, _, _ := newTestEntityReaderRuntime(t, entityReaderEnv(nil))
	rtTelErr.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
		return nil, errEntitiesSeamBoom
	}
	if _, _, err := rtTelErr.source(); !errors.Is(err, errEntitiesSeamBoom) {
		t.Fatalf("telemetry err = %v, want boom", err)
	}

	rtOpenErr, _, _, _ := newTestEntityReaderRuntime(t, entityReaderEnv(nil))
	rtOpenErr.open = func(entityread.Config, entityread.OpenOptions) (*sql.DB, error) {
		return nil, errEntitiesSeamBoom
	}
	if _, _, err := rtOpenErr.source(); !errors.Is(err, errEntitiesSeamBoom) {
		t.Fatalf("open err = %v, want boom", err)
	}

	rtHook, _, _, _ := newTestEntityReaderRuntime(t, entityReaderEnv(nil))
	var sawConnector bool
	rtHook.open = func(cfg entityread.Config, opts entityread.OpenOptions) (*sql.DB, error) {
		if opts.Connector != nil && opts.Connector(nil) != nil {
			sawConnector = true
		}
		return statusFakePool(t, cfg.MaxConns()), nil
	}
	if _, _, err := rtHook.source(); err != nil || !sawConnector {
		t.Fatalf("connector hook: err=%v sawConnector=%v", err, sawConnector)
	}
}

func TestApplyEntitiesComputeRejectsNonProductionProfile(t *testing.T) {
	t.Parallel()
	if rt := newEntityReaderRuntime(nil, nil, bootEnv(nil), nil); rt.log == nil {
		t.Fatal("newEntityReaderRuntime(nil log) left log nil")
	}
	srv := api.NewServer("http://core.invalid", "k")
	getenv := bootEnv(map[string]string{
		api.EntitiesComputeEnvVar: "1",
		g2PureQueryProfileEnv:     "local_lightweight",
	})
	err := applyEntitiesCompute(srv, getenv, "k", &graphReadRuntime{}, nil, slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
		t.Fatalf("applyEntitiesCompute(non-production profile) err = %v, want %s refusal", err, g2PureQueryProfileEnv)
	}
}

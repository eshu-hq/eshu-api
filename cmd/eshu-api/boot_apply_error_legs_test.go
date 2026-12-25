// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"
)

func discardBootLegLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// TestCompareCodeownersLaneTelemetryLegs pins the final telemetry
// fallback shared by the compare and codeowners readers. Builder
// failures are wrapped as provider refusals. A successful build is
// owned by the boot and returned for the reader to install.
func TestCompareCodeownersLaneTelemetryLegs(t *testing.T) {
	t.Parallel()
	boom := errors.New("telemetry boom")
	failBuilder := func(func(string) string, *slog.Logger) (*telemetry, error) {
		return nil, boom
	}

	compareErr := &compareReaderRuntime{
		b: &boot{}, getenv: bootEnv(nil), log: discardBootLegLog(), buildTelemetry: failBuilder,
	}
	if tel, owned, err := compareErr.laneTelemetry(); tel != nil || owned || !errors.Is(err, boom) || !strings.Contains(err.Error(), "otel providers") {
		t.Fatalf("compare laneTelemetry error = (%v, %v, %v), want wrapped boom", tel, owned, err)
	}

	codeownersErr := &codeownersReaderRuntime{
		b: &boot{}, getenv: bootEnv(nil), log: discardBootLegLog(), buildTelemetry: failBuilder,
	}
	if tel, owned, err := codeownersErr.laneTelemetry(); tel != nil || owned || !errors.Is(err, boom) || !strings.Contains(err.Error(), "otel providers") {
		t.Fatalf("codeowners laneTelemetry error = (%v, %v, %v), want wrapped boom", tel, owned, err)
	}

	compareBoot := &boot{}
	var compareBuilt *telemetry
	compareOwned := &compareReaderRuntime{
		b: compareBoot, getenv: bootEnv(nil), log: discardBootLegLog(),
		buildTelemetry: func(getenv func(string) string, log *slog.Logger) (*telemetry, error) {
			tel, err := telemetryBuilder(getenv, log)
			compareBuilt = tel
			return tel, err
		},
	}
	t.Cleanup(func() { closePools(compareBoot.closers(), poolCloseTimeout, nil) })
	if tel, owned, err := compareOwned.laneTelemetry(); err != nil || !owned || tel == nil || tel != compareBuilt {
		t.Fatalf("compare laneTelemetry owned = (%v, %v, %v), want the built telemetry", tel, owned, err)
	}
	if len(compareBoot.closers()) == 0 {
		t.Fatal("compare owned telemetry did not register a boot closer")
	}

	codeownersBoot := &boot{}
	var codeownersBuilt *telemetry
	codeownersOwned := &codeownersReaderRuntime{
		b: codeownersBoot, getenv: bootEnv(nil), log: discardBootLegLog(),
		buildTelemetry: func(getenv func(string) string, log *slog.Logger) (*telemetry, error) {
			tel, err := telemetryBuilder(getenv, log)
			codeownersBuilt = tel
			return tel, err
		},
	}
	t.Cleanup(func() { closePools(codeownersBoot.closers(), poolCloseTimeout, nil) })
	if tel, owned, err := codeownersOwned.laneTelemetry(); err != nil || !owned || tel == nil || tel != codeownersBuilt {
		t.Fatalf("codeowners laneTelemetry owned = (%v, %v, %v), want the built telemetry", tel, owned, err)
	}
	if len(codeownersBoot.closers()) == 0 {
		t.Fatal("codeowners owned telemetry did not register a boot closer")
	}
}

// TestCompareCodeownersReaderBuildLegs pins how reader construction
// propagates telemetry failures while installing owned telemetry on
// the successful cohesive-read path.
func TestCompareCodeownersReaderBuildLegs(t *testing.T) {
	t.Parallel()
	boom := errors.New("telemetry boom")
	failBuilder := func(func(string) string, *slog.Logger) (*telemetry, error) {
		return nil, boom
	}

	compareErrBoot := stagedBootPG(&boot{}, stagedPGRead(stagedDB(t, 2)))
	compareErrRT := newCompareReaderRuntime(compareErrBoot, api.NewServer("key"), bootEnv(nil), discardBootLegLog())
	compareErrRT.buildTelemetry = failBuilder
	if reader, missing, err := compareErrRT.source(); reader != nil || len(missing) != 0 || !errors.Is(err, boom) {
		t.Fatalf("compare source telemetry error = (%v, %v, %v), want boom", reader, missing, err)
	}

	codeownersErrBoot := stagedBootPG(&boot{}, stagedPGRead(stagedDB(t, 2)))
	codeownersErrRT := newCodeownersReaderRuntime(codeownersErrBoot, api.NewServer("key"), bootEnv(nil), discardBootLegLog())
	codeownersErrRT.buildTelemetry = failBuilder
	if reader, missing, err := codeownersErrRT.source(); reader != nil || len(missing) != 0 || !errors.Is(err, boom) {
		t.Fatalf("codeowners source telemetry error = (%v, %v, %v), want boom", reader, missing, err)
	}

	compareDB := stagedDB(t, 2)
	compareBoot := stagedBootPG(&boot{}, stagedPGRead(compareDB))
	t.Cleanup(func() { closePools(compareBoot.closers(), poolCloseTimeout, nil) })
	compareRT := newCompareReaderRuntime(compareBoot, api.NewServer("key"), bootEnv(nil), discardBootLegLog())
	if reader, missing, err := compareRT.source(); err != nil || len(missing) != 0 || reader == nil || reader.DB != compareDB || compareRT.tel == nil {
		t.Fatalf("compare source owned = (%v, %v, %v), want the staged reader and telemetry", reader, missing, err)
	}

	codeownersDB := stagedDB(t, 2)
	codeownersBoot := stagedBootPG(&boot{}, stagedPGRead(codeownersDB))
	t.Cleanup(func() { closePools(codeownersBoot.closers(), poolCloseTimeout, nil) })
	codeownersRT := newCodeownersReaderRuntime(codeownersBoot, api.NewServer("key"), bootEnv(nil), discardBootLegLog())
	if reader, missing, err := codeownersRT.source(); err != nil || len(missing) != 0 || reader == nil || reader.DB != codeownersDB || codeownersRT.tel == nil {
		t.Fatalf("codeowners source owned = (%v, %v, %v), want the staged reader and telemetry", reader, missing, err)
	}
}

// TestWorkloadsRuntimeForBootShapes pins the uncached nil-boot
// runtime and the unified-auth builder selection.
func TestWorkloadsRuntimeForBootShapes(t *testing.T) {
	t.Parallel()

	if rt := workloadsRuntimeFor(waveLaneBootDeps{}); rt == nil || rt.buildMux == nil {
		t.Fatalf("workloadsRuntimeFor(nil boot) = %v, want a runtime with a mux builder", rt)
	}

	b := &boot{unifiedAuth: &unifiedAuthBoot{}}
	deps := waveLaneBootDeps{Boot: b}
	first := workloadsRuntimeFor(deps)
	second := workloadsRuntimeFor(deps)
	if first == nil || first.buildMux == nil || first != second {
		t.Fatalf("workloadsRuntimeFor(unified boot) = (%p, %p), want one cached runtime", first, second)
	}
}

// TestApplyCodeownersCompareErrorLegs drives the nil-log default,
// scoped-chain refusal, graph-open refusal, and graph-only missing
// reader branches through the public lane apply functions.
func TestApplyCodeownersCompareErrorLegs(t *testing.T) {
	t.Parallel()
	boom := errors.New("graph open boom")

	// A nil logger is replaced before the unconfigured-lane return.
	codeownersGet := bootEnv(codeownersEnv(nil))
	if err := applyCodeownersCompute(api.NewServer(""), codeownersGet, "", newGraphReadRuntime(&boot{}, codeownersGet), nil, nil, nil); err != nil {
		t.Fatalf("codeowners nil log apply = %v, want unconfigured boot", err)
	}
	compareGet := bootEnv(compareEnv(nil))
	if err := applyCompareCompute(api.NewServer(""), compareGet, "", newGraphReadRuntime(&boot{}, compareGet), nil, nil, nil); err != nil {
		t.Fatalf("compare nil log apply = %v, want unconfigured boot", err)
	}

	// A broken scoped-token registry refuses before either store opens.
	codeownersBroken := bootEnv(codeownersEnv(map[string]string{scopedTokensFileEnv: "/nonexistent/scoped-tokens.json"}))
	codeownersBrokenGraph := newGraphReadRuntime(&boot{}, codeownersBroken)
	if err := applyCodeownersCompute(api.NewServer("key"), codeownersBroken, "key", codeownersBrokenGraph, nil, nil, discardBootLegLog()); err == nil || !strings.Contains(err.Error(), "scoped-token chain") {
		t.Fatalf("codeowners chain error = %v, want scoped-token refusal", err)
	}
	if codeownersBrokenGraph.source != nil {
		t.Fatal("codeowners graph opened despite a broken scoped-token chain")
	}
	compareBroken := bootEnv(compareEnv(map[string]string{scopedTokensFileEnv: "/nonexistent/scoped-tokens.json"}))
	compareBrokenGraph := newGraphReadRuntime(&boot{}, compareBroken)
	if err := applyCompareCompute(api.NewServer("key"), compareBroken, "key", compareBrokenGraph, nil, nil, discardBootLegLog()); err == nil || !strings.Contains(err.Error(), "scoped-token chain") {
		t.Fatalf("compare chain error = %v, want scoped-token refusal", err)
	}
	if compareBrokenGraph.source != nil {
		t.Fatal("compare graph opened despite a broken scoped-token chain")
	}

	// A graph driver construction failure is wrapped under each lane.
	codeownersOpenGraph := newGraphReadRuntime(&boot{}, codeownersGet)
	codeownersOpenGraph.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, boom }
	if err := applyCodeownersCompute(api.NewServer("key"), codeownersGet, "key", codeownersOpenGraph, nil, nil, discardBootLegLog()); !errors.Is(err, boom) || !strings.Contains(err.Error(), "codeowners compute") {
		t.Fatalf("codeowners graph open error = %v, want wrapped boom", err)
	}
	compareOpenGraph := newGraphReadRuntime(&boot{}, compareGet)
	compareOpenGraph.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, boom }
	if err := applyCompareCompute(api.NewServer("key"), compareGet, "key", compareOpenGraph, nil, nil, discardBootLegLog()); !errors.Is(err, boom) || !strings.Contains(err.Error(), "compare compute") {
		t.Fatalf("compare graph open error = %v, want wrapped boom", err)
	}

	// Graph-only configuration names the absent reader pool.
	var codeownersLogs bytes.Buffer
	codeownersGraph := newGraphReadRuntime(&boot{}, bootEnv(graphEnv(nil)))
	codeownersGraph.loadConfig = func(func(string) string, string) (graphread.Config, bool, error) {
		return graphread.Config{}, false, nil
	}
	if err := applyCodeownersCompute(api.NewServer("key"), bootEnv(graphEnv(nil)), "key", codeownersGraph, nil, nil, slog.New(slog.NewJSONHandler(&codeownersLogs, nil))); err != nil {
		t.Fatalf("codeowners graph-only apply = %v, want not-ready boot", err)
	}
	if !strings.Contains(codeownersLogs.String(), "reader pool ("+pgpools.ReadDSNEnv+")") {
		t.Fatalf("codeowners graph-only logs = %s, want missing reader pool", codeownersLogs.String())
	}
	var compareLogs bytes.Buffer
	compareGraph := newGraphReadRuntime(&boot{}, bootEnv(graphEnv(nil)))
	compareGraph.loadConfig = func(func(string) string, string) (graphread.Config, bool, error) {
		return graphread.Config{}, false, nil
	}
	if err := applyCompareCompute(api.NewServer("key"), bootEnv(graphEnv(nil)), "key", compareGraph, nil, nil, slog.New(slog.NewJSONHandler(&compareLogs, nil))); err != nil {
		t.Fatalf("compare graph-only apply = %v, want not-ready boot", err)
	}
	if !strings.Contains(compareLogs.String(), "reader pool ("+pgpools.ReadDSNEnv+")") {
		t.Fatalf("compare graph-only logs = %s, want missing reader pool", compareLogs.String())
	}
}

// TestWireSemanticComputeErrorLegs pins reader, telemetry, fallback
// instrument, mux, and production mux failures through the seams
// the delegated wirer exposes for exactly these cases.
func TestWireSemanticComputeErrorLegs(t *testing.T) {
	t.Parallel()
	boom := errors.New("semantic boom")
	db := stagedDB(t, 2)
	baseDeps := func(b *boot) waveLaneBootDeps {
		return waveLaneBootDeps{
			Boot: b, Server: api.NewServer("key"), APIKey: "key", Log: discardBootLegLog(),
			Getenv: bootEnv(map[string]string{pgpools.ReadDSNEnv: "postgres://reader:1/x"}),
		}
	}
	readErr := semanticReadFn(func(findingsReaderSource) (*findingsReader, []string, error) {
		return nil, nil, boom
	})
	okRead := semanticReadFn(func(findingsReaderSource) (*findingsReader, []string, error) {
		return &findingsReader{DB: db}, nil, nil
	})
	neverMux := semanticMuxBuildFn(func(func(string) string, string, *sql.DB, *localtelemetry.Instruments, *slog.Logger) (http.Handler, error) {
		t.Fatal("semantic mux built after an earlier refusal")
		return nil, nil
	})

	if handler, missing, err := wireSemanticComputeWith(baseDeps(&boot{}), readErr, neverMux); handler != nil || len(missing) != 0 || !errors.Is(err, boom) {
		t.Fatalf("semantic reader error = (%v, %v, %v), want boom", handler, missing, err)
	}

	telErrDeps := baseDeps(&boot{})
	telErrDeps.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, boom }
	if handler, missing, err := wireSemanticComputeWith(telErrDeps, okRead, neverMux); handler != nil || len(missing) != 0 || !errors.Is(err, boom) {
		t.Fatalf("semantic telemetry error = (%v, %v, %v), want boom", handler, missing, err)
	}

	ownedBoot := &boot{}
	t.Cleanup(func() { closePools(ownedBoot.closers(), poolCloseTimeout, nil) })
	ownedDeps := baseDeps(ownedBoot)
	var builtTel *telemetry
	ownedDeps.buildTelemetry = func(getenv func(string) string, log *slog.Logger) (*telemetry, error) {
		tel, err := telemetryBuilder(getenv, log)
		builtTel = tel
		return tel, err
	}
	var muxInstruments *localtelemetry.Instruments
	muxErr := semanticMuxBuildFn(func(_ func(string) string, _ string, gotDB *sql.DB, instruments *localtelemetry.Instruments, _ *slog.Logger) (http.Handler, error) {
		if gotDB != db {
			t.Fatalf("semantic mux DB = %v, want the reader DB", gotDB)
		}
		muxInstruments = instruments
		return nil, boom
	})
	if handler, missing, err := wireSemanticComputeWith(ownedDeps, okRead, muxErr); handler != nil || len(missing) != 0 || !errors.Is(err, boom) {
		t.Fatalf("semantic mux error = (%v, %v, %v), want boom", handler, missing, err)
	}
	if builtTel == nil || muxInstruments != builtTel.instruments {
		t.Fatalf("semantic instruments fallback = %p, want owned telemetry instruments %p", muxInstruments, builtTel.instruments)
	}
}

// TestApplyComponentExtensionsOwnedTelemetryLeg pins the lane-owned
// telemetry install: with a boot that carries no earlier provider,
// the apply builds its own telemetry, caches it on the boot as the
// Wave 5 provider, registers exactly one shutdown closer, and still
// wires the storeless library mux.
func TestApplyComponentExtensionsOwnedTelemetryLeg(t *testing.T) {
	t.Parallel()

	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	srv := api.NewServer("key")
	if err := applyComponentExtensionsComputeWith(b, srv, bootEnv(nil), "key", discardBootLegLog()); err != nil {
		t.Fatalf("component extensions owned apply = %v, want wired", err)
	}
	if b.wave5Telemetry == nil {
		t.Fatal("component extensions owned apply left wave5Telemetry nil, want the lane-owned provider cached")
	}
	if got := countClosersNamed(b, otelProvidersCloser); got != 1 {
		t.Fatalf("otel provider closers = %d, want exactly 1 for the owned telemetry", got)
	}
}

// TestWireWorkloadsWaveLaneLegs pins the workloads wirer legs the
// shared-reader happy path cannot reach: a memoized services-reader
// refusal propagates as the boot error, a reader built without
// telemetry makes the wirer build and own the Wave telemetry (server
// metrics appender plus the reader-instruments fallback), and a
// telemetry builder refusal stops the wire before any mux build.
func TestWireWorkloadsWaveLaneLegs(t *testing.T) {
	t.Parallel()
	boom := errors.New("workloads leg boom")
	env := bootEnv(workloadsAllOnEnv(nil))

	seedReader := func(t *testing.T, reader *servicesReader, seedErr error) waveLaneBootDeps {
		t.Helper()
		srv, b, svcRT, graph, _ := setupWorkloadsTestDeps(t, "", env, discardBootLegLog())
		svcRT.built = true
		svcRT.reader = reader
		svcRT.err = seedErr
		return waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: env, APIKey: "key", Graph: graph, Log: discardBootLegLog(),
		}
	}

	if handler, missing, err := wireWorkloadsContextWaveLane(seedReader(t, nil, boom)); handler != nil || len(missing) != 0 || !errors.Is(err, boom) {
		t.Fatalf("workloads reader refusal = (%v, %v, %v), want boom", handler, missing, err)
	}

	telErrDeps := seedReader(t, &servicesReader{DB: stagedDB(t, 2)}, nil)
	telErrDeps.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, boom }
	if handler, missing, err := wireWorkloadsContextWaveLane(telErrDeps); handler != nil || len(missing) != 0 || !errors.Is(err, boom) {
		t.Fatalf("workloads telemetry refusal = (%v, %v, %v), want boom", handler, missing, err)
	}

	ownedDeps := seedReader(t, &servicesReader{DB: stagedDB(t, 2)}, nil)
	var builtTel *telemetry
	ownedDeps.buildTelemetry = func(getenv func(string) string, log *slog.Logger) (*telemetry, error) {
		tel, err := telemetryBuilder(getenv, log)
		builtTel = tel
		return tel, err
	}
	mux, missing, err := wireWorkloadsContextWaveLane(ownedDeps)
	if err != nil || len(missing) != 0 || mux == nil {
		t.Fatalf("workloads owned telemetry wire = (%v, %v, %v), want a mux", mux, missing, err)
	}
	if builtTel == nil || ownedDeps.Boot.waveTelemetry != builtTel {
		t.Fatalf("workloads owned telemetry = %p, want the built provider cached on the boot %p", ownedDeps.Boot.waveTelemetry, builtTel)
	}
	if got := countClosersNamed(ownedDeps.Boot, otelProvidersCloser); got != 1 {
		t.Fatalf("workloads otel provider closers = %d, want exactly 1", got)
	}
}

// TestG2PureOwnedTelemetryLegs pins the owned-telemetry install
// shared by the service-report and G2 storeless lanes: on a boot
// with no earlier provider each apply builds its own telemetry,
// caches it as the boot's G2-pure provider, and wires its library.
func TestG2PureOwnedTelemetryLegs(t *testing.T) {
	t.Parallel()

	reportBoot := &boot{}
	t.Cleanup(func() { closePools(reportBoot.closers(), poolCloseTimeout, nil) })
	if err := applyServiceReportComputeWith(reportBoot, api.NewServer("key"), bootEnv(nil), "key", discardBootLegLog()); err != nil {
		t.Fatalf("service report owned apply = %v, want wired", err)
	}
	if reportBoot.g2PureTel == nil {
		t.Fatal("service report owned apply left g2PureTel nil, want the lane-owned provider cached")
	}

	g2Boot := &boot{}
	t.Cleanup(func() { closePools(g2Boot.closers(), poolCloseTimeout, nil) })
	if err := applyG2PureComputeWith(g2Boot, api.NewServer("key"), bootEnv(nil), "key", discardBootLegLog()); err != nil {
		t.Fatalf("g2 pure owned apply = %v, want wired", err)
	}
	if g2Boot.g2PureTel == nil {
		t.Fatal("g2 pure owned apply left g2PureTel nil, want the lane-owned provider cached")
	}
}

// TestCorrelationsKubernetesGraphUntypedNil pins the disabled-graph
// leg: with the graph env present but the runtime reporting the
// opt-in disabled, kubernetesGraph warns and returns an untyped nil
// runner (never a boxed nil core would mistake for a real runner).
func TestCorrelationsKubernetesGraphUntypedNil(t *testing.T) {
	t.Parallel()

	getenv := bootEnv(graphEnv(nil))
	graphRT := newGraphReadRuntime(&boot{}, getenv)
	graphRT.loadConfig = func(func(string) string, string) (graphread.Config, bool, error) {
		return graphread.Config{}, false, nil
	}
	rt := &correlationsLaneRuntime{getenv: getenv, graph: graphRT, log: discardBootLegLog()}
	query, err := rt.kubernetesGraph()
	if err != nil || query != nil {
		t.Fatalf("kubernetesGraph disabled = (%v, %v), want untyped nil runner and no error", query, err)
	}
}

// TestWorkloadsResolveMuxErrorLegs pins the memoized mux refusal
// (a builder error propagates and nothing caches) and the
// unified-auth builder selection refusing a nil-store build.
func TestWorkloadsResolveMuxErrorLegs(t *testing.T) {
	t.Parallel()
	boom := errors.New("workloads mux boom")

	rt := &workloadsLaneRuntime{buildMux: func(func(string) string, string, *sql.DB, localquery.GraphQuery, *localtelemetry.Instruments, *slog.Logger, string) (http.Handler, error) {
		return nil, boom
	}}
	if mux, err := rt.resolveMux(bootEnv(nil), "key", nil, nil, nil, discardBootLegLog(), "lane"); mux != nil || !errors.Is(err, boom) {
		t.Fatalf("resolveMux builder refusal = (%v, %v), want boom", mux, err)
	}
	if rt.mux != nil {
		t.Fatal("resolveMux cached a mux after a builder refusal, want no cache")
	}

	unifiedRT := workloadsRuntimeFor(waveLaneBootDeps{Boot: &boot{unifiedAuth: &unifiedAuthBoot{}}})
	if _, err := unifiedRT.buildMux(bootEnv(nil), "key", nil, nil, nil, discardBootLegLog(), "lane"); err == nil || !strings.Contains(err.Error(), "needs both") {
		t.Fatalf("unified workloads builder nil stores = %v, want the dual-store refusal", err)
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// errStatusSourceBoom is the fixed reader refusal the boot-refusal
// leg feeds the apply.
var errStatusSourceBoom = errors.New("status reader refused")

// countingStatusSource answers reader, missing, and err and counts
// its calls, so the apply legs can pin when the boot asks for the
// reader pool.
type countingStatusSource struct {
	calls   atomic.Int32
	reader  *statusReader
	missing []string
	err     error
}

func (c *countingStatusSource) source() (*statusReader, []string, error) {
	c.calls.Add(1)
	return c.reader, c.missing, c.err
}

// missingStatusSource is a reader source with no pool behind it,
// the no-DSN boot.
func missingStatusSource(t *testing.T) statusReaderSource {
	t.Helper()
	return (&countingStatusSource{missing: []string{"reader pool (ESHU_API_STATUS_READ_DSN)"}}).source
}

// TestApplyStatusComputeOffReadsOnlyFlag pins the dark default:
// with the flag off nothing is wired, no variable but the flag is
// read, the source is never called, and the route fails closed
// locally with 503.
func TestApplyStatusComputeOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()

	src := &countingStatusSource{}
	env := &recordingEnv{vars: map[string]string{api.StatusComputeEnvVar: ""}}
	srv := api.NewServer("key")
	if err := applyStatusCompute(srv, env.get, "key", src.source, discardLog()); err != nil {
		t.Fatalf("OFF: err = %v, want nil", err)
	}
	if src.calls.Load() != 0 {
		t.Errorf("source calls = %d, want 0 while the flag is off", src.calls.Load())
	}
	for _, key := range env.read {
		if key != api.StatusComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeSupply(srv, "key", "/api/v0/status/ingesters")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Errorf("OFF serve = %d %q, want local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestApplyStatusComputeOnServesListLocally pins the wired lane end
// to end at boot: the real library mux answers the static list on
// both spellings with zero core-origin calls.
func TestApplyStatusComputeOnServesListLocally(t *testing.T) {
	t.Parallel()

	_, hits := countingCore(t)
	srv := api.NewServer("key")
	env := bootEnv(map[string]string{api.StatusComputeEnvVar: "true"})
	if err := applyStatusCompute(srv, env, "key", missingStatusSource(t), discardLog()); err != nil {
		t.Fatalf("ON: err = %v, want nil", err)
	}
	for _, target := range []string{"/api/v0/status/ingesters", "/api/v0/ingesters"} {
		rec := bootServeSupply(srv, "key", target)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"repository"`) {
			t.Fatalf("ON serve %s = %d %.160q, want the local static list", target, rec.Code, rec.Body.String())
		}
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
}

// TestApplyStatusComputeOnWithoutEnforcementStaysUnmounted pins
// the dev-mode guard: ON with no shared key and no scoped-token
// file must not attach a library mux; one error line names the
// missing enforcement source and never logs a value.
func TestApplyStatusComputeOnWithoutEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	srv := api.NewServer("")
	env := bootEnv(map[string]string{api.StatusComputeEnvVar: "1"})
	if err := applyStatusCompute(srv, env, "", missingStatusSource(t), log); err != nil {
		t.Fatalf("ON unmounted: err = %v, want nil (the lane answers its 503)", err)
	}
	if !strings.Contains(logBuf.String(), "unconfigured") || !strings.Contains(logBuf.String(), "enforcement") {
		t.Errorf("log = %q, want one line naming the missing enforcement source", logBuf.String())
	}
	for _, key := range []string{"", "anything"} {
		if rec := bootServeSupply(srv, key, "/api/v0/status/ingesters"); rec.Code != http.StatusUnauthorized {
			t.Errorf("key %q: status = %d, want the dest 401", key, rec.Code)
		}
	}
}

// TestBuildStatusLibraryMatchesMinimalDepsByteForByte pins that the
// boot-built mux (scoped-token resolver, governance posture from
// env, filtered summary gates) answers the list byte-identically
// to the minimal-deps standalone mux, with governance and summary
// gates unset and set — and that the dest seam serving the
// boot-built mux answers those same bytes with zero core-origin
// calls.
func TestBuildStatusLibraryMatchesMinimalDepsByteForByte(t *testing.T) {
	t.Parallel()

	inputs := []struct{ name, target, accept string }{
		{"status plain", "/api/v0/status/ingesters", ""},
		{"status envelope", "/api/v0/status/ingesters", api.EnvelopeMIME},
		{"status trailing slash", "/api/v0/status/ingesters/", ""},
		{"alias plain", "/api/v0/ingesters", ""},
		{"alias envelope", "/api/v0/ingesters", api.EnvelopeMIME},
	}
	for _, tc := range []struct {
		name string
		vars map[string]string
	}{
		{"gates unset", nil},
		{"governance set", map[string]string{"ESHU_GOVERNANCE_MODE": "hosted_single_tenant"}},
		{"summary on", map[string]string{statusSummaryReadEnv: "true", statusSummaryStaleEnv: "2m"}},
	} {
		vars := map[string]string{api.StatusComputeEnvVar: "true"}
		for k, v := range tc.vars {
			vars[k] = v
		}
		bootMux, err := buildStatusLibrary(bootEnv(vars), "key", nil, nil, discardLog())
		if err != nil || bootMux == nil {
			t.Fatalf("%s: buildStatusLibrary() = %v, %v, want a mux", tc.name, bootMux, err)
		}
		minimalMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
			APIKey:                    "key",
			AuthEnforcementConfigured: true,
		})
		if err != nil {
			t.Fatalf("%s: minimal NewCoreServeMux: %v", tc.name, err)
		}
		for _, in := range inputs {
			got := bootScannerIdentical(bootMux, "key", in.target, in.accept)
			want := bootScannerIdentical(minimalMux, "key", in.target, in.accept)
			assertBootScannerParity(t, tc.name+" "+in.name, got, want, nil)
		}

		_, hits := countingCore(t)
		srv := api.NewServer("key")
		if err := applyStatusCompute(srv, bootEnv(vars), "key", missingStatusSource(t), discardLog()); err != nil {
			t.Fatalf("%s: applyStatusCompute: %v", tc.name, err)
		}
		handler := srv.Handler(api.V0SunsetFromEnv(bootEnv(nil)))
		seamRefMux, err := buildStatusLibrary(bootEnv(vars), "key", nil, nil, discardLog())
		if err != nil || seamRefMux == nil {
			t.Fatalf("%s: buildStatusLibrary (seam ref) = %v, %v, want a mux", tc.name, seamRefMux, err)
		}
		seamSkip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
		for _, in := range inputs {
			got := bootScannerIdentical(handler, "key", in.target, in.accept)
			want := bootScannerIdentical(seamRefMux, "key", in.target, in.accept)
			assertBootScannerParity(t, tc.name+" seam "+in.name, got, want, seamSkip)
		}
		if hits.Load() != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.name, hits.Load())
		}
	}
}

// TestBuildStatusLibraryGovernanceMatchesEnvOracle pins the
// #286 boot posture: on the governance route the boot-built
// mux answers byte-identically to a standalone mux whose
// Governance is derived from the same env through
// GovernanceStatusConfigFromEnv — never zero Governance,
// which loses TokenConfigured and is not the env-empty
// posture — in both env arms (ESHU_GOVERNANCE_* unset and
// set), and the dest seam serving the boot-built mux answers
// those same bytes locally with zero core-origin calls. Both
// muxes are DB nil here, so the route answers its governance
// 500; the arms' 200-payload difference is pinned live in
// TestStatusGovernanceLive.
func TestBuildStatusLibraryGovernanceMatchesEnvOracle(t *testing.T) {
	t.Parallel()

	inputs := []struct{ name, target, accept string }{
		{"governance plain", "/api/v0/status/governance", ""},
		{"governance envelope", "/api/v0/status/governance", api.EnvelopeMIME},
		{"governance trailing slash", "/api/v0/status/governance/", ""},
	}
	for _, tc := range []struct {
		name string
		vars map[string]string
	}{
		{"governance unset", nil},
		{"governance set", map[string]string{
			"ESHU_GOVERNANCE_MODE":                        "hosted_single_tenant",
			"ESHU_GOVERNANCE_STATE":                       "enforcing",
			"ESHU_GOVERNANCE_TENANT_MODE":                 "single_tenant",
			"ESHU_GOVERNANCE_WORKSPACE_MODE":              "single_workspace",
			"ESHU_GOVERNANCE_AUDIT_EVENT_COUNT":           "7",
			"ESHU_GOVERNANCE_AUDIT_DENIED_DECISION_COUNT": "2",
		}},
	} {
		bootMux, err := buildStatusLibrary(bootEnv(tc.vars), "key", nil, nil, discardLog())
		if err != nil || bootMux == nil {
			t.Fatalf("%s: buildStatusLibrary() = %v, %v, want a mux", tc.name, bootMux, err)
		}
		oracleMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
			APIKey:                    "key",
			AuthEnforcementConfigured: true,
			Governance:                coreserve.GovernanceStatusConfigFromEnv(bootEnv(tc.vars), true),
		})
		if err != nil {
			t.Fatalf("%s: env-oracle NewCoreServeMux: %v", tc.name, err)
		}
		for _, in := range inputs {
			got := bootScannerIdentical(bootMux, "key", in.target, in.accept)
			want := bootScannerIdentical(oracleMux, "key", in.target, in.accept)
			assertBootScannerParity(t, tc.name+" "+in.name, got, want, nil)
		}

		_, hits := countingCore(t)
		seamMux, err := buildStatusLibrary(bootEnv(tc.vars), "key", nil, nil, discardLog())
		if err != nil || seamMux == nil {
			t.Fatalf("%s: buildStatusLibrary (seam) = %v, %v, want a mux", tc.name, seamMux, err)
		}
		seamRefMux, err := buildStatusLibrary(bootEnv(tc.vars), "key", nil, nil, discardLog())
		if err != nil || seamRefMux == nil {
			t.Fatalf("%s: buildStatusLibrary (seam ref) = %v, %v, want a mux", tc.name, seamRefMux, err)
		}
		srv := api.NewServer("key").WithStatusCompute(true).WithStatusStoreReady(true).WithStatusLibrary(seamMux)
		handler := srv.Handler(api.V0SunsetFromEnv(bootEnv(nil)))
		seamSkip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
		for _, in := range inputs {
			got := bootScannerIdentical(handler, "key", in.target, in.accept)
			want := bootScannerIdentical(seamRefMux, "key", in.target, in.accept)
			assertBootScannerParity(t, tc.name+" seam "+in.name, got, want, seamSkip)
		}
		if hits.Load() != 0 {
			t.Errorf("%s: core hits = %d, want 0", tc.name, hits.Load())
		}
	}
}

// TestBuildStatusLibraryRefusesBrokenScopedRegistry pins that a
// configured-but-broken scoped-token registry refuses the boot
// instead of silently downgrading enforcement.
func TestBuildStatusLibraryRefusesBrokenScopedRegistry(t *testing.T) {
	t.Parallel()

	env := bootEnv(map[string]string{scopedTokensFileEnv: "/nonexistent/scoped-tokens.json"})
	mux, err := buildStatusLibrary(env, "key", nil, nil, discardLog())
	if err == nil || mux != nil {
		t.Fatalf("mux = %v, err = %v, want a refusal with no mux", mux, err)
	}
	if !strings.Contains(err.Error(), api.StatusComputeEnvVar) {
		t.Errorf("err = %v, want it to name the status flag", err)
	}
}

// TestApplyStatusComputeInvalidSummaryConfigRefusesBoot pins the
// arbiter ruling: an invalid stored-summary configuration while ON
// refuses the boot (the library mux build fails), and the same
// values with the flag off refuse nothing.
func TestApplyStatusComputeInvalidSummaryConfigRefusesBoot(t *testing.T) {
	t.Parallel()

	for _, stale := range []string{"junk", "1ns"} {
		srv := api.NewServer("key")
		env := bootEnv(map[string]string{
			api.StatusComputeEnvVar: "true",
			statusSummaryReadEnv:    "true",
			statusSummaryStaleEnv:   stale,
		})
		err := applyStatusCompute(srv, env, "key", missingStatusSource(t), discardLog())
		if err == nil || !strings.Contains(err.Error(), api.StatusComputeEnvVar) {
			t.Fatalf("stale %q ON: err = %v, want a boot refusal naming the flag", stale, err)
		}
	}

	srv := api.NewServer("key")
	env := bootEnv(map[string]string{
		statusSummaryReadEnv:  "true",
		statusSummaryStaleEnv: "junk",
	})
	if err := applyStatusCompute(srv, env, "key", missingStatusSource(t), discardLog()); err != nil {
		t.Fatalf("stale junk OFF: err = %v, want nil (nothing reads the summary config)", err)
	}
}

// TestApplyStatusComputeOnNoStoreListLocalAndSnapshot503 pins
// the mixed lane at boot: ON with a missing reader serves the
// static list locally with zero core calls, the store-backed
// detail (wired since PR1, #290), the PR2 projection leaves
// (#283, #285, #294), the PR3 operations leaves (#291,
// #292), and the PR4 governance leaf (#286, W8a lane) answer
// the local 503 before the library
// instead of keeping their PR0 core forwards, and one error
// line names the missing piece without logging a value.
func TestApplyStatusComputeOnNoStoreListLocalAndSnapshot503(t *testing.T) {
	t.Parallel()

	_, hits := countingCore(t)
	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	srv := api.NewServer("key")
	src := &countingStatusSource{missing: []string{"reader pool (ESHU_API_STATUS_READ_DSN)"}}
	env := bootEnv(map[string]string{api.StatusComputeEnvVar: "true"})
	if err := applyStatusCompute(srv, env, "key", src.source, log); err != nil {
		t.Fatalf("ON no store: err = %v, want nil", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("source calls = %d, want 1", src.calls.Load())
	}
	if !strings.Contains(logBuf.String(), "store-backed reads are unconfigured") || !strings.Contains(logBuf.String(), "ESHU_API_STATUS_READ_DSN") {
		t.Errorf("log = %q, want one line naming the missing reader pool", logBuf.String())
	}
	if rec := bootServeSupply(srv, "key", "/api/v0/status/ingesters"); rec.Code != http.StatusOK || hits.Load() != 0 {
		t.Errorf("list ON no store = %d with %d core hits, want the local 200", rec.Code, hits.Load())
	}
	for _, target := range []string{"/api/v0/status/ingesters/repository", "/api/v0/status/collectors", "/api/v0/status/pipeline", "/api/v0/status/collector-readiness", "/api/v0/collector-readiness", "/api/v0/status/freshness-causality", "/api/v0/status/semantic-extraction", "/api/v0/status/operations", "/api/v0/status/operator-control-plane", "/api/v0/status/governance"} {
		if rec := bootServeSupply(srv, "key", target); rec.Code != http.StatusServiceUnavailable || hits.Load() != 0 {
			t.Errorf("%s ON no store = %d %q with %d core hits, want the local 503 and no forward", target, rec.Code, rec.Body.String(), hits.Load())
		}
	}
}

// statusConnectCounter wraps a connector and counts connects, so
// the with-store leg can prove the library reached the reader pool
// (the snapshot reader begins its guarded transaction before any
// query, and the empty fake refuses transactions — a connect is
// the observable pool contact).
type statusConnectCounter struct {
	inner interface {
		Connect(context.Context) (driver.Conn, error)
		Driver() driver.Driver
	}
	connects atomic.Int32
}

func (c *statusConnectCounter) Connect(ctx context.Context) (driver.Conn, error) {
	c.connects.Add(1)
	return c.inner.Connect(ctx)
}

func (c *statusConnectCounter) Driver() driver.Driver { return c.inner.Driver() }

// TestApplyStatusComputeOnWithStoreReachesLibraryOverPool pins the
// wired lane end to end at boot over the real library: with a ready
// reader, the list serves locally (enrichment degrades to the
// static shape when the fake store refuses the snapshot
// transaction) with zero core-origin calls, and the library really
// connected to the reader pool. Data parity over a
// least-privilege role is the live proof.
func TestApplyStatusComputeOnWithStoreReachesLibraryOverPool(t *testing.T) {
	t.Parallel()

	_, hits := countingCore(t)
	counter := &statusConnectCounter{inner: &emptyRowsDB{}}
	db := sql.OpenDB(counter)
	t.Cleanup(func() { _ = db.Close() })
	src := &countingStatusSource{reader: &statusReader{DB: db}}
	srv := api.NewServer("key")
	env := bootEnv(map[string]string{api.StatusComputeEnvVar: "true"})
	if err := applyStatusCompute(srv, env, "key", src.source, discardLog()); err != nil {
		t.Fatalf("ON with store: err = %v, want nil", err)
	}
	rec := bootServeSupply(srv, "key", "/api/v0/status/ingesters")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"repository"`) {
		t.Errorf("list ON with store = %d %.160q, want the local 200", rec.Code, rec.Body.String())
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
	if counter.connects.Load() == 0 {
		t.Error("the library never connected to the reader pool")
	}
}

// TestStatusComputeSharesSupplyChainSourceBuild pins the shared
// scoped-token chain: with the supply-chain read lane and the
// status lane co-enabled (the boot order in boot.go), the chain
// builds once through the boot's source and the status apply
// reuses that identical result — proven by handing the status
// apply an environment whose scoped-token registry is broken,
// which a rebuild would refuse under the status flag. The status
// mux built over the shared chain still serves the list locally.
func TestStatusComputeSharesSupplyChainSourceBuild(t *testing.T) {
	t.Parallel()

	chains := &supplyChainChainSource{}
	_, hits := countingCore(t)
	srv := api.NewServer("key")
	readEnv := bootEnv(map[string]string{api.SupplyChainComputeEnvVar: "true"})
	if err := applySupplyChainComputeChained(srv, readEnv, "key", missingSupplySource(t), chains, discardLog()); err != nil {
		t.Fatalf("read chained apply: err = %v, want nil", err)
	}
	if !chains.built || chains.scoped == nil {
		t.Fatalf("chains = %+v, want one built chain", chains)
	}
	first := chains.scoped
	brokenEnv := bootEnv(map[string]string{
		api.StatusComputeEnvVar: "true",
		scopedTokensFileEnv:     "/nonexistent/scoped-tokens.json",
	})
	if err := applyStatusComputeChained(srv, brokenEnv, "key", missingStatusSource(t), chains, nil, discardLog()); err != nil {
		t.Fatalf("status chained apply rebuilt the chain: err = %v, want reuse of the first build", err)
	}
	if chains.scoped != first {
		t.Fatal("the memoized chain result changed across applies")
	}
	if rec := bootServeSupply(srv, "key", "/api/v0/status/ingesters"); rec.Code != http.StatusOK || hits.Load() != 0 {
		t.Errorf("list over the shared chain = %d with %d core hits, want the local 200", rec.Code, hits.Load())
	}
}

// TestApplyStatusComputeOnSourceErrorRefusesBoot pins that a reader
// refusal (invalid configuration, budget overflow) refuses the boot
// instead of degrading silently.
func TestApplyStatusComputeOnSourceErrorRefusesBoot(t *testing.T) {
	t.Parallel()

	src := &countingStatusSource{err: errStatusSourceBoom}
	srv := api.NewServer("key")
	env := bootEnv(map[string]string{api.StatusComputeEnvVar: "1"})
	err := applyStatusCompute(srv, env, "key", src.source, discardLog())
	if err == nil || !strings.Contains(err.Error(), api.StatusComputeEnvVar) {
		t.Fatalf("err = %v, want a boot refusal naming the flag", err)
	}
}

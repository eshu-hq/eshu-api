// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Status #286 differential parity (eshu-hq/eshu-api#286): dest
// flag-ON store-ready vs the pinned library mux standalone,
// and vs the flag-OFF W8a forward from a core origin that IS
// that mux. Both muxes are DB nil here, so the snapshot leg
// answers the library's governance 500 identically on both
// sides — this suite proves the seam adds no byte; data parity
// over the least-privilege reader role, where the governance
// env posture surfaces in the 200 payload, is the live proof
// in cmd/eshu-api/status_governance_live_test.go.
//
// Env rule (census PR4 section): the oracle mux is built with
// GovernanceStatusConfigFromEnv over each arm's env, never
// zero Governance — zero loses TokenConfigured and is not the
// env-empty posture. Both arms run: ESHU_GOVERNANCE_* unset,
// and set (hosted_single_tenant/enforcing with audit seed
// counts). At DB nil the snapshot leg fails before the
// posture is read, so the arms agree here; the live suite
// pins that they differ with a store.

import (
	"net/http"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

var governanceParityInputs = []struct {
	name   string
	target string
	accept string
}{
	{"plain", "/api/v0/status/governance", ""},
	{"envelope", "/api/v0/status/governance", EnvelopeMIME},
	{"trailing slash", "/api/v0/status/governance/", ""},
	{"v1 alias", "/api/v1/status/governance", ""},
	{"v1 envelope", "/api/v1/status/governance", EnvelopeMIME},
	{"with query", "/api/v0/status/governance?ignored=1", ""},
}

// governanceEnvArms are the two governance postures the
// parity oracle is built under.
var governanceEnvArms = []struct {
	name string
	vars map[string]string
}{
	{"governance unset", nil},
	{"governance set", map[string]string{
		"ESHU_GOVERNANCE_MODE":                             "hosted_single_tenant",
		"ESHU_GOVERNANCE_STATE":                            "enforcing",
		"ESHU_GOVERNANCE_TENANT_MODE":                      "single_tenant",
		"ESHU_GOVERNANCE_WORKSPACE_MODE":                   "single_workspace",
		"ESHU_GOVERNANCE_AUDIT_EVENT_COUNT":                "7",
		"ESHU_GOVERNANCE_AUDIT_DENIED_DECISION_COUNT":      "2",
		"ESHU_GOVERNANCE_AUDIT_UNAVAILABLE_DECISION_COUNT": "1",
	}},
}

// statusGovernanceLibraryMux builds the pinned library mux
// the way the boot does for this route: shared key,
// enforcement configured, no stores, and the governance
// posture derived from vars through
// GovernanceStatusConfigFromEnv — never zero Governance.
func statusGovernanceLibraryMux(t *testing.T, vars map[string]string) http.Handler {
	t.Helper()
	getenv := func(key string) string { return vars[key] }
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, true),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// TestStatusGovernanceParityVsLibraryStandalone is the
// hermetic differential proof against the standalone library
// mux, in both governance env arms.
func TestStatusGovernanceParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	for _, arm := range governanceEnvArms {
		library := statusGovernanceLibraryMux(t, arm.vars)
		srv, handler, core := statusServer(t, library, true, nil)
		standalone := deprecationHeadersMiddleware(
			v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
		for _, in := range governanceParityInputs {
			want := serveScannerIdentical(standalone, in.target, in.accept)
			got := serveScannerIdentical(handler, in.target, in.accept)
			assertScannerParity(t, arm.name+" "+in.name, got, want)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", arm.name, core.hits)
		}
	}
}

// TestStatusGovernanceParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestStatusGovernanceParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	for _, arm := range governanceEnvArms {
		library := statusGovernanceLibraryMux(t, arm.vars)
		srv := NewServer(skeletonTestKey).WithStatusLibrary(library).WithStatusStoreReady(true)
		handler := srv.Handler(DefaultV0Sunset)
		standalone := deprecationHeadersMiddleware(
			v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
		for _, in := range governanceParityInputs {
			srv.WithStatusCompute(false)
			off := serveScannerIdentical(handler, in.target, in.accept)
			if off.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s off: status = %d %q, want 503", in.name, off.Code, off.Body.String())
			}
			assertBackendUnavailable(t, off)
			want := serveScannerIdentical(standalone, in.target, in.accept)
			srv.WithStatusCompute(true)
			got := serveScannerIdentical(handler, in.target, in.accept)
			assertScannerParity(t, arm.name+" "+in.name, got, want)
		}
	}
}

// TestStatusGovernanceOnUsesNoDefaultClient pins zero
// default-client calls on the real-library serve. Not
// parallel: swaps DefaultTransport.
func TestStatusGovernanceOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := statusGovernanceLibraryMux(t, governanceEnvArms[1].vars)
	_, handler, core := statusServer(t, library, true, nil)
	for _, in := range governanceParityInputs {
		serveScanner(handler, in.target, in.accept)
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestStatusGovernanceDBNilMux500sInEveryEnvArm executes the
// census DB-nil verdict against the real pinned library: in
// every governance env arm — unset, set, multi-tenant,
// unrecognized — the DB-nil mux reaches the handler and
// answers its governance 500 (the env-only degrade is dead
// under the mux, and no mode refuses this readback route
// itself). That 500 is what needsStore keeps off the dest
// surface.
func TestStatusGovernanceDBNilMux500sInEveryEnvArm(t *testing.T) {
	t.Parallel()

	arms := append([]struct {
		name string
		vars map[string]string
	}{}, governanceEnvArms...)
	arms = append(arms,
		struct {
			name string
			vars map[string]string
		}{"governance multi-tenant", map[string]string{"ESHU_GOVERNANCE_MODE": "hosted_multi_tenant", "ESHU_GOVERNANCE_STATE": "enforcing"}},
		struct {
			name string
			vars map[string]string
		}{"governance unrecognized", map[string]string{"ESHU_GOVERNANCE_MODE": "bogus"}},
	)
	for _, arm := range arms {
		library := statusGovernanceLibraryMux(t, arm.vars)
		rec := serveScannerIdentical(library, "/api/v0/status/governance", "")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "governance status read failed") {
			t.Errorf("%s: DB-nil governance = %d %q, want the library 500", arm.name, rec.Code, rec.Body.String())
		}
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// impactGateInputs is the subset the four gate combinations run:
// both winners read routes, the supports image route, the
// aggregates, and the explain shapes.
var impactGateInputs = []struct {
	name   string
	target string
	want   int
}{
	{"findings repo", "/api/v0/supply-chain/impact/findings?limit=10&profile=comprehensive&include_suppressed=true&repository_id=repo:acme/widgets", http.StatusOK},
	{"findings cve", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001", http.StatusOK},
	{"findings image", "/api/v0/supply-chain/impact/findings?limit=10&image_ref=ghcr.io/acme/gadgets:1", http.StatusOK},
	{"findings legacy-only probe", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0004", http.StatusOK},
	{"findings winners-only probe", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0005&profile=comprehensive", http.StatusOK},
	{"count repo", "/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets", http.StatusOK},
	{"inventory repository", "/api/v0/supply-chain/impact/inventory?group_by=repository_id", http.StatusOK},
	{"inventory grouped service", "/api/v0/supply-chain/impact/inventory?group_by=service_id", http.StatusOK},
	{"explain found", "/api/v0/supply-chain/impact/explain?finding_id=" + url.QueryEscape("finding:imp-f1"), http.StatusOK},
	{"explain ambiguous", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&package_id=npm:lodash", http.StatusOK},
}

// requireImpactGateMatrix boots dest under gates in plan mode
// and requires byte parity with the same-gates reference on the
// subset. The mode is a leg axis, not a constant: the winners
// supports derivation's planner-elimination claim (the dead
// advisory-vector branch) only holds if it also holds under
// generic plans, so the gate combinations run under
// force_generic_plan as well as auto.
func requireImpactGateMatrix(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, gates map[string]string, mode string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, mode), gates))
	if !strings.Contains(logs.String(), `"store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, in := range impactGateInputs {
		wantStatus := in.want
		if strings.Contains(in.name, "grouped") && gates[supplyChainWinnersGateEnv] != "true" {
			// The grouped store refuses gate-off calls by design.
			wantStatus = http.StatusServiceUnavailable
		}
		want := bootScannerIdentical(reference, "key", in.target, "")
		if want.Code != wantStatus {
			t.Errorf("%s: reference status = %d %q, want %d", in.name, want.Code, want.Body.String(), wantStatus)
			continue
		}
		got := bootScannerIdentical(b.handler, "key", in.target, "")
		assertBootScannerParity(t, in.name, got, want, skip)
	}
}

// requireImpactGateInequalities boots dest once per combination
// and requires the differentiating seed to move exactly on the
// winners axis (canonical_winners is reached through these
// handlers when the gate is on) and never on the rollup axis,
// which no impact handler reads.
func requireImpactGateInequalities(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	probes := map[string]string{
		"legacyOnly":  "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0004",
		"winnersOnly": "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0005&profile=comprehensive",
		"supportsImg": "/api/v0/supply-chain/impact/findings?limit=10&image_ref=ghcr.io/acme/gadgets:1",
		"count":       "/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets",
		"control":     "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&repository_id=repo:acme/widgets",
	}
	answers := map[string]map[string]string{}
	for _, combo := range supplyGateCombos() {
		core := screamingCore(t)
		b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), combo.gates))
		if !strings.Contains(logs.String(), `"store_ready":true`) {
			t.Fatalf("%s: lane not wired store-ready; logs:\n%s", combo.name, logs.String())
		}
		answers[combo.name] = map[string]string{}
		for name, target := range probes {
			rec := bootScannerIdentical(b.handler, "key", target, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d %q, want 200", combo.name, target, rec.Code, rec.Body.String())
			}
			answers[combo.name][name] = rec.Body.String()
		}
		core.Close()
	}
	// Winners axis at each rollup setting.
	for _, pair := range []struct{ name, on, off string }{
		{"rollup on", "rollup_on_winners_on", "rollup_on_winners_off"},
		{"rollup off", "rollup_off_winners_on", "rollup_off_winners_off"},
	} {
		on, off := answers[pair.on], answers[pair.off]
		if !strings.Contains(on["winnersOnly"], "CVE-2024-0005") || strings.Contains(off["winnersOnly"], `"finding_id":"finding:imp-f4"`) {
			t.Errorf("%s: winners-only row visibility wrong across the gate (on has cve: %v)", pair.name, strings.Contains(on["winnersOnly"], "CVE-2024-0005"))
		}
		if !strings.Contains(off["legacyOnly"], "finding:imp-f3") || strings.Contains(on["legacyOnly"], "finding:imp-f3") {
			t.Errorf("%s: legacy-only row visibility wrong across the gate", pair.name)
		}
		if !strings.Contains(on["supportsImg"], "CVE-2024-0003") || strings.Contains(off["supportsImg"], "finding:imp-f5") {
			t.Errorf("%s: supports-only image row visibility wrong across the gate", pair.name)
		}
		if on["count"] == off["count"] {
			t.Errorf("%s: count is byte-identical across the winners flip; the gate proof is vacuous", pair.name)
		}
		if on["control"] != off["control"] {
			t.Errorf("%s: control differs across the winners flip:\non:  %s\noff: %s", pair.name, on["control"], off["control"])
		}
	}
	// Rollup axis at each winners setting: no impact answer moves.
	for _, pair := range []struct{ name, on, off string }{
		{"winners on", "rollup_on_winners_on", "rollup_off_winners_on"},
		{"winners off", "rollup_on_winners_off", "rollup_off_winners_off"},
	} {
		for name := range probes {
			if answers[pair.on][name] != answers[pair.off][name] {
				t.Errorf("%s: probe %s differs across the rollup flip (no impact handler reads the rollup)", pair.name, name)
			}
		}
	}
}

// requireImpactSuppressionOutcomes pins the suppression contract
// on dest over the reader role at each winners setting: the
// accepted-risk finding is hidden by default, shown with
// include_suppressed, and isolated by suppression_state.
func requireImpactSuppressionOutcomes(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	for _, winners := range []string{"false", "true"} {
		gates := map[string]string{supplyChainRollupGateEnv: "false", supplyChainWinnersGateEnv: winners}
		core := screamingCore(t)
		b, _ := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), gates))
		base := "/api/v0/supply-chain/impact/findings?limit=10&profile=comprehensive&repository_id=repo:acme/widgets"
		hidden := bootScannerIdentical(b.handler, "key", base, "")
		if strings.Contains(hidden.Body.String(), "finding:imp-f2") {
			t.Errorf("winners=%s: suppressed finding visible by default: %s", winners, hidden.Body.String())
		}
		shown := bootScannerIdentical(b.handler, "key", base+"&include_suppressed=true", "")
		if !strings.Contains(shown.Body.String(), "finding:imp-f2") {
			t.Errorf("winners=%s: suppressed finding missing with include_suppressed: %s", winners, shown.Body.String())
		}
		only := bootScannerIdentical(b.handler, "key", base+"&include_suppressed=true&suppression_state=accepted_risk", "")
		if !strings.Contains(only.Body.String(), "finding:imp-f2") || strings.Contains(only.Body.String(), "finding:imp-f1") {
			t.Errorf("winners=%s: suppression_state filter did not isolate the suppressed row: %s", winners, only.Body.String())
		}
		countHidden := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets", "")
		countShown := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets&include_suppressed=true", "")
		if countHidden.Body.String() == countShown.Body.String() {
			t.Errorf("winners=%s: count identical with and without include_suppressed; suppression proof is vacuous", winners)
		}
		core.Close()
	}
}

// requireImpactNotReady pins the two read-model-down shapes: a
// dirty supports fence refuses the supports routes with the
// library 503 while the plain winners route keeps serving, and a
// missing winners watermark refuses the aggregate guard with the
// same 503 — both byte-identical to the same-gates reference.
func requireImpactNotReady(t *testing.T, db *retireLiveDB, reader liveRole, ownerDB *sql.DB) {
	t.Helper()
	gates := map[string]string{supplyChainRollupGateEnv: "false", supplyChainWinnersGateEnv: "true"}
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	parity := func(label string, b *boot, reference http.Handler, target string, want int) {
		w := bootScannerIdentical(reference, "key", target, "")
		if w.Code != want {
			t.Errorf("%s: reference = %d %q, want %d", label, w.Code, w.Body.String(), want)
			return
		}
		assertBootScannerParity(t, label, bootScannerIdentical(b.handler, "key", target, ""), w, skip)
	}

	db.exec(t, `INSERT INTO supply_chain_impact_finding_supports_dirty (scope_id) VALUES ('imp-repo') ON CONFLICT (scope_id) DO NOTHING`)
	reference := supplyReferenceMux(t, ownerDB, gates)
	core := screamingCore(t)
	b, _ := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), gates))
	parity("dirty fence image list", b, reference, "/api/v0/supply-chain/impact/findings?limit=10&image_ref=ghcr.io/acme/gadgets:1", http.StatusServiceUnavailable)
	parity("dirty fence explain", b, reference, "/api/v0/supply-chain/impact/explain?finding_id="+url.QueryEscape("finding:imp-f1"), http.StatusServiceUnavailable)
	parity("dirty fence winners list", b, reference, "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0005&profile=comprehensive", http.StatusOK)
	core.Close()
	db.exec(t, `DELETE FROM supply_chain_impact_finding_supports_dirty WHERE scope_id = 'imp-repo'`)

	db.exec(t, `DELETE FROM supply_chain_impact_winners_materialization`)
	defer db.exec(t, `INSERT INTO supply_chain_impact_winners_materialization (singleton, materialized_at) VALUES (1, now()) ON CONFLICT (singleton) DO UPDATE SET materialized_at = now()`)
	core = screamingCore(t)
	defer core.Close()
	b, _ = bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), gates))
	parity("no watermark count", b, reference, "/api/v0/supply-chain/impact/findings/count?cve_id=CVE-2024-0001", http.StatusServiceUnavailable)
	parity("no watermark inventory", b, reference, "/api/v0/supply-chain/impact/inventory?group_by=severity", http.StatusServiceUnavailable)
	parity("no watermark findings", b, reference, "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0005&profile=comprehensive", http.StatusOK)
}

// requireImpactGrantRevoked pins the post-boot shape over an
// impact census column.
func requireImpactGrantRevoked(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	gates := map[string]string{supplyChainRollupGateEnv: "false", supplyChainWinnersGateEnv: "true"}
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), gates))
	if !strings.Contains(logs.String(), `"store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	roleDB, err := sql.Open("pgx", db.roleDSN(reader, "auto"))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	t.Cleanup(func() { _ = roleDB.Close() })
	reference := supplyReferenceMux(t, roleDB, gates)

	db.exec(t, fmt.Sprintf(`REVOKE SELECT (payload) ON TABLE "public"."supply_chain_impact_canonical_winners" FROM "%s"`, reader.name))
	defer db.exec(t, fmt.Sprintf(`GRANT SELECT (payload) ON TABLE "public"."supply_chain_impact_canonical_winners" TO "%s"`, reader.name))

	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	target := "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0005&profile=comprehensive"
	want := bootScannerIdentical(reference, "key", target, "")
	if want.Code != http.StatusInternalServerError {
		t.Fatalf("reference after revoke = %d %q, want the library 500", want.Code, want.Body.String())
	}
	assertBootScannerParity(t, "grant revoked winners payload", bootScannerIdentical(b.handler, "key", target, ""), want, skip)
	if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
		t.Errorf("scanner after revoke = %d, want the unaffected local 200", rec.Code)
	}
}

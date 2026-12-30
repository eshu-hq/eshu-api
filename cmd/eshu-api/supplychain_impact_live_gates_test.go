// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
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
	{"inventory grouped environment", "/api/v0/supply-chain/impact/inventory?group_by=environment", http.StatusOK},
	{"explain found", "/api/v0/supply-chain/impact/explain?finding_id=" + url.QueryEscape("finding:imp-f1"), http.StatusOK},
	{"explain ambiguous", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&package_id=npm:lodash", http.StatusOK},
}

// impactGateReference serves the gate inputs against one combo's
// reference mux once for both plan-mode legs (the reference pool
// has no plan-mode axis).
func impactGateReference(reference http.Handler) []*httptest.ResponseRecorder {
	targets := make([]string, len(impactGateInputs))
	for i, in := range impactGateInputs {
		targets[i] = in.target
	}
	return serveImpactConcurrent(reference, targets, nil)
}

// requireImpactGateMatrix boots dest under gates in plan mode
// and requires byte parity with the same-gates reference answers
// in wants on the subset. The mode is a leg axis, not a constant:
// the winners supports derivation's planner-elimination claim
// (the dead advisory-vector branch) only holds if it also holds
// under generic plans, so the gate combinations run under
// force_generic_plan as well as auto.
func requireImpactGateMatrix(t *testing.T, db *retireLiveDB, reader liveRole, wants []*httptest.ResponseRecorder, gates map[string]string, mode string) {
	t.Helper()
	b, logs := bootRetireLane(t, impactWidePoolEnv(db, reader, mode, gates))
	if !strings.Contains(logs.String(), `"store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	targets := make([]string, len(impactGateInputs))
	for i, in := range impactGateInputs {
		targets[i] = in.target
	}
	gots := serveImpactConcurrent(b.handler, targets, nil)
	for i, in := range impactGateInputs {
		wantStatus := in.want
		if strings.Contains(in.name, "grouped") && gates[supplyChainWinnersGateEnv] == "false" {
			// The grouped store refuses gate-off calls by design; unset
			// ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ defaults to ON under v0.9.4.
			wantStatus = http.StatusServiceUnavailable
		}
		want := wants[i]
		if want.Code != wantStatus {
			t.Errorf("%s: reference status = %d %q, want %d", in.name, want.Code, want.Body.String(), wantStatus)
			continue
		}
		assertBootScannerParity(t, in.name, gots[i], want, skip)
	}
}

// requireImpactGateInequalities boots dest once per combination
// and requires the differentiating seed to move exactly on the
// winners axis (canonical_winners is reached through these
// handlers when the gate is on) and never on the rollup axis,
// which no impact handler reads.
func requireImpactGateInequalities(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	probes := []struct{ name, target string }{
		{"legacyOnly", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0004"},
		{"winnersOnly", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0005&profile=comprehensive"},
		{"supportsImg", "/api/v0/supply-chain/impact/findings?limit=10&image_ref=ghcr.io/acme/gadgets:1"},
		{"count", "/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets"},
		{"control", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&repository_id=repo:acme/widgets"},
	}
	targets := make([]string, len(probes))
	for i, p := range probes {
		targets[i] = p.target
	}
	answers := map[string]map[string]string{}
	for _, combo := range supplyGateCombos() {
		b, logs := bootRetireLane(t, impactWidePoolEnv(db, reader, "auto", combo.gates))
		if !strings.Contains(logs.String(), `"store_ready":true`) {
			t.Fatalf("%s: lane not wired store-ready; logs:\n%s", combo.name, logs.String())
		}
		answers[combo.name] = map[string]string{}
		// Boots stay sequential (t.Setenv), the probes of one boot
		// serve concurrently.
		for i, rec := range serveImpactConcurrent(b.handler, targets, nil) {
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d %q, want 200", combo.name, probes[i].target, rec.Code, rec.Body.String())
			}
			answers[combo.name][probes[i].name] = rec.Body.String()
		}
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
		for _, p := range probes {
			if answers[pair.on][p.name] != answers[pair.off][p.name] {
				t.Errorf("%s: probe %s differs across the rollup flip (no impact handler reads the rollup)", pair.name, p.name)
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
		b, _ := bootRetireLane(t, impactWidePoolEnv(db, reader, "auto", gates))
		base := "/api/v0/supply-chain/impact/findings?limit=10&profile=comprehensive&repository_id=repo:acme/widgets"
		served := serveImpactConcurrent(b.handler, []string{
			base,
			base + "&include_suppressed=true",
			base + "&include_suppressed=true&suppression_state=accepted_risk",
			"/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets",
			"/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets&include_suppressed=true",
		}, nil)
		hidden, shown, only, countHidden, countShown := served[0], served[1], served[2], served[3], served[4]
		if strings.Contains(hidden.Body.String(), "finding:imp-f2") {
			t.Errorf("winners=%s: suppressed finding visible by default: %s", winners, hidden.Body.String())
		}
		if !strings.Contains(shown.Body.String(), "finding:imp-f2") {
			t.Errorf("winners=%s: suppressed finding missing with include_suppressed: %s", winners, shown.Body.String())
		}
		if !strings.Contains(only.Body.String(), "finding:imp-f2") || strings.Contains(only.Body.String(), "finding:imp-f1") {
			t.Errorf("winners=%s: suppression_state filter did not isolate the suppressed row: %s", winners, only.Body.String())
		}
		if countHidden.Body.String() == countShown.Body.String() {
			t.Errorf("winners=%s: count identical with and without include_suppressed; suppression proof is vacuous", winners)
		}
	}
}

// requireImpactNotReady pins the read-model-down shapes: the supports
// dirty fence retired in #12921 (supports are unconditionally ready,
// migration 545 dropped the dirty table), so the fenced routes now
// serve from the winners store, byte-identical to the same-gates
// reference; a missing winners watermark still refuses the
// aggregate guard with the library 503 — both phases byte-identical
// to the same-gates reference.
func requireImpactNotReady(t *testing.T, db *retireLiveDB, reader liveRole, ownerDB *sql.DB) {
	t.Helper()
	gates := map[string]string{supplyChainRollupGateEnv: "false", supplyChainWinnersGateEnv: "true"}
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	// Each phase's mutations stay sequential; the parity serves
	// within a phase are independent, so they run concurrently and
	// assert after, in order.
	type parityCase struct {
		label, target string
		want          int
	}
	parityAll := func(b *boot, reference http.Handler, cases []parityCase) {
		targets := make([]string, len(cases))
		for i, c := range cases {
			targets[i] = c.target
		}
		var wants, gots []*httptest.ResponseRecorder
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); wants = serveImpactConcurrent(reference, targets, nil) }()
		go func() { defer wg.Done(); gots = serveImpactConcurrent(b.handler, targets, nil) }()
		wg.Wait()
		for i, c := range cases {
			if w := wants[i]; w.Code != c.want {
				t.Errorf("%s: reference = %d %q, want %d", c.label, w.Code, w.Body.String(), c.want)
				continue
			}
			assertBootScannerParity(t, c.label, gots[i], wants[i], skip)
		}
	}

	reference := supplyReferenceMux(t, ownerDB, gates)
	b, _ := bootRetireLane(t, supplyLiveEnv(db.roleDSN(reader, "auto"), gates))
	parityAll(b, reference, []parityCase{
		{"retired fence image list", "/api/v0/supply-chain/impact/findings?limit=10&image_ref=ghcr.io/acme/gadgets:1", http.StatusOK},
		{"retired fence explain", "/api/v0/supply-chain/impact/explain?finding_id=" + url.QueryEscape("finding:imp-f1"), http.StatusOK},
		{"retired fence winners list", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0005&profile=comprehensive", http.StatusOK},
	})

	// #13599: a present watermark older than WinnersFreshnessWindow (2m)
	// names a complete atomic snapshot and serves HTTP 200 labeled stale
	// with observed_at instead of returning 503.
	db.exec(t, `UPDATE supply_chain_impact_winners_materialization SET materialized_at = now() - interval '5 minutes'`)
	defer db.exec(t, `INSERT INTO supply_chain_impact_winners_materialization (singleton, shard_id, shard_count, materialized_at) VALUES (1, 0, 1, now()) ON CONFLICT (singleton, shard_id) DO UPDATE SET materialized_at = now()`)
	b, _ = bootRetireLane(t, supplyLiveEnv(db.roleDSN(reader, "auto"), gates))
	staleCases := []parityCase{
		{"stale watermark count", "/api/v0/supply-chain/impact/findings/count?cve_id=CVE-2024-0001", http.StatusOK},
		{"stale watermark inventory", "/api/v0/supply-chain/impact/inventory?group_by=severity", http.StatusOK},
	}
	parityAll(b, reference, staleCases)
	for _, tc := range staleCases {
		rec := bootScannerIdentical(b.handler, "key", tc.target, api.EnvelopeMIME)
		if rec.Code != http.StatusOK {
			t.Errorf("%s envelope = %d %q, want 200", tc.label, rec.Code, rec.Body.String())
			continue
		}
		var env struct {
			Data struct {
				Freshness struct {
					State            string `json:"state"`
					LatestObservedAt string `json:"latest_observed_at"`
				} `json:"freshness"`
			} `json:"data"`
			Truth struct {
				Freshness struct {
					State      string `json:"state"`
					ObservedAt string `json:"observed_at"`
					Cause      string `json:"cause"`
				} `json:"freshness"`
			} `json:"truth"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Errorf("%s envelope decode: %v (body=%s)", tc.label, err, rec.Body.String())
			continue
		}
		if env.Data.Freshness.State != "stale" || env.Data.Freshness.LatestObservedAt == "" {
			t.Errorf("%s data.freshness = %+v, want state=stale and non-empty latest_observed_at", tc.label, env.Data.Freshness)
		}
		if env.Truth.Freshness.State != "stale" || env.Truth.Freshness.ObservedAt == "" || env.Truth.Freshness.Cause != "reducer_backlog" {
			t.Errorf("%s truth.freshness = %+v, want state=stale, non-empty observed_at, cause=reducer_backlog", tc.label, env.Truth.Freshness)
		}
	}

	db.exec(t, `DELETE FROM supply_chain_impact_winners_materialization`)
	b, _ = bootRetireLane(t, supplyLiveEnv(db.roleDSN(reader, "auto"), gates))
	parityAll(b, reference, []parityCase{
		{"no watermark count", "/api/v0/supply-chain/impact/findings/count?cve_id=CVE-2024-0001", http.StatusServiceUnavailable},
		{"no watermark inventory", "/api/v0/supply-chain/impact/inventory?group_by=severity", http.StatusServiceUnavailable},
		{"no watermark findings", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0005&profile=comprehensive", http.StatusOK},
	})
}

// requireImpactGrantRevoked pins the post-boot shape over an
// impact census column.
func requireImpactGrantRevoked(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	gates := map[string]string{supplyChainRollupGateEnv: "false", supplyChainWinnersGateEnv: "true"}
	b, logs := bootRetireLane(t, supplyLiveEnv(db.roleDSN(reader, "auto"), gates))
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

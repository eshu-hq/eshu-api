// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// supplyReferenceMux builds the owner-backed reference library mux
// the way core-as-configured builds it: the full operator gate env
// of this leg reaches the library, so its catalog and evidence
// read models resolve exactly as a core serving the leg would
// resolve them. The dest mux under test reaches the same two gates
// through its filtered getenv; byte parity between the two is the
// arbiter A1 claim.
func supplyReferenceMux(t *testing.T, db *sql.DB, gates map[string]string) http.Handler {
	t.Helper()
	getenv := bootEnv(gates)
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Getenv:                    getenv,
		APIKey:                    "key",
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, true),
		Logger:                    discardLog(),
	})
	if err != nil || mux == nil {
		t.Fatalf("build reference mux = (%v, %v), want a mux", mux, err)
	}
	return mux
}

// supplyGateCombo is one (rollup, winners) operator gate pairing.
type supplyGateCombo struct {
	name  string
	gates map[string]string
}

// supplyGateCombos is all four pairings of the two mirrored gates.
func supplyGateCombos() []supplyGateCombo {
	mk := func(name, rollup, winners string) supplyGateCombo {
		return supplyGateCombo{name: name, gates: map[string]string{
			supplyChainRollupGateEnv:  rollup,
			supplyChainWinnersGateEnv: winners,
		}}
	}
	return []supplyGateCombo{
		mk("rollup_on_winners_on", "true", "true"),
		mk("rollup_on_winners_off", "true", "false"),
		mk("rollup_off_winners_on", "false", "true"),
		mk("rollup_off_winners_off", "false", "false"),
	}
}

// supplyGateInputs is the anchored-evidence-plus-catalog subset the
// four gate combinations run: the catalog legs decide the rollup
// gate, the anchored evidence legs decide the winners gate, and
// the unanchored legs are the controls neither gate moves. The
// support-only anchor and rollup-only catalog legs carry the
// differentiating seed, so same-gates parity itself fails when a
// gate is stuck: their answers differ between the read models,
// not just between dest and the reference.
var supplyGateInputs = []struct {
	name   string
	target string
	want   int
}{
	{"catalog data", "/api/v0/supply-chain/advisories?limit=10", http.StatusOK},
	{"catalog severity", "/api/v0/supply-chain/advisories?limit=10&severity=high", http.StatusOK},
	{"catalog query", "/api/v0/supply-chain/advisories?limit=10&q=CVE-2024-0002", http.StatusOK},
	{"catalog rollup-only query", "/api/v0/supply-chain/advisories?limit=10&q=CVE-2024-0010", http.StatusOK},
	{"catalog kev", "/api/v0/supply-chain/advisories?limit=10&kev_only=true", http.StatusOK},
	{"evidence cve", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001", http.StatusOK},
	{"evidence support-only anchor", "/api/v0/supply-chain/advisories/evidence?limit=10&repository_id=repo:acme/gadgets", http.StatusOK},
	{"evidence repository id", "/api/v0/supply-chain/advisories/evidence?limit=10&repository_id=repo:acme/widgets", http.StatusOK},
	{"evidence repository name", "/api/v0/supply-chain/advisories/evidence?limit=10&repository_id=widgets", http.StatusOK},
	{"evidence service", "/api/v0/supply-chain/advisories/evidence?limit=10&service_id=svc:web", http.StatusOK},
	{"evidence workload", "/api/v0/supply-chain/advisories/evidence?limit=10&workload_id=deploy/web", http.StatusOK},
	{"detail cve", "/api/v0/supply-chain/vulnerabilities/CVE-2024-0001", http.StatusOK},
	{"scanner contract", "/api/v0/supply-chain/vulnerability-scanner/contract", http.StatusOK},
}

// requireSupplyGateMatrix boots dest under gates and requires byte
// parity with the same-gates reference on the subset, with the
// anchored legs carrying both seeded advisories (non-vacuous in
// every combination: legacy facts when winners is off, supports
// rows when it is on).
func requireSupplyGateMatrix(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, gates map[string]string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), gates))
	if !strings.Contains(logs.String(), `"store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, in := range supplyGateInputs {
		want := bootScannerIdentical(reference, "key", in.target, "")
		if want.Code != in.want {
			t.Errorf("%s: reference status = %d %q, want %d", in.name, want.Code, want.Body.String(), in.want)
			continue
		}
		got := bootScannerIdentical(b.handler, "key", in.target, "")
		assertBootScannerParity(t, in.name, got, want, skip)
	}
	rec := bootScannerIdentical(b.handler, "key",
		"/api/v0/supply-chain/advisories/evidence?limit=10&repository_id=repo:acme/widgets", "")
	for _, cve := range []string{"CVE-2024-0001", "CVE-2024-0002"} {
		if !strings.Contains(rec.Body.String(), cve) {
			t.Errorf("anchored evidence lacks %s under gates %v: %s", cve, gates, rec.Body.String())
		}
	}
}

// gateProbeTargets are the requests the cross-gate inequality leg
// asks under every gate combination. The seed differentiates the
// two read models so each gate has exactly one probe it moves:
// CVE-2024-0003 is anchored to repo:acme/gadgets by a support row
// only (no legacy finding fact), so the gadgets evidence carries
// it only with the winners gate on; CVE-2024-0010 exists only as
// an advisory_catalog_rollup row, so the catalog carries it only
// with the rollup gate on (its presence is judged on the
// unfiltered catalog, because the prefix query's scope echo
// carries the q value even when no row matches). The remaining
// probes are controls no gate flip on the orthogonal axis may
// move.
var gateProbeTargets = struct {
	rollupOnlyCatalog string
	gadgetsEvidence   string
	catalogData       string
	unanchored        string
}{
	rollupOnlyCatalog: "/api/v0/supply-chain/advisories?limit=10&q=CVE-2024-0010",
	gadgetsEvidence:   "/api/v0/supply-chain/advisories/evidence?limit=10&repository_id=repo:acme/gadgets",
	catalogData:       "/api/v0/supply-chain/advisories?limit=10",
	unanchored:        "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001",
}

// gateAnswers is one boot's answers to gateProbeTargets.
type gateAnswers struct {
	rollupOnlyCatalog string
	gadgetsEvidence   string
	catalogData       string
	unanchored        string
}

// requireSupplyGateInequalities boots dest once per gate
// combination and requires the answers to differ exactly where
// the flipped gate says they should. Same-gates byte parity
// against the reference (requireSupplyGateMatrix) cannot see a
// gate stuck on or off when both read models answer alike; the
// differentiating seed plus these cross-combination assertions
// can. Parity per combination plus inequality across
// combinations together pin that dest mirrors each gate.
func requireSupplyGateInequalities(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	answers := map[string]gateAnswers{}
	for _, combo := range supplyGateCombos() {
		core := screamingCore(t)
		b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), combo.gates))
		if !strings.Contains(logs.String(), `"store_ready":true`) {
			t.Fatalf("%s: lane not wired store-ready; logs:\n%s", combo.name, logs.String())
		}
		ask := func(target string) string {
			rec := bootScannerIdentical(b.handler, "key", target, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d %q, want 200", combo.name, target, rec.Code, rec.Body.String())
			}
			return rec.Body.String()
		}
		answers[combo.name] = gateAnswers{
			rollupOnlyCatalog: ask(gateProbeTargets.rollupOnlyCatalog),
			gadgetsEvidence:   ask(gateProbeTargets.gadgetsEvidence),
			catalogData:       ask(gateProbeTargets.catalogData),
			unanchored:        ask(gateProbeTargets.unanchored),
		}
		core.Close()
	}
	onOn := answers["rollup_on_winners_on"]
	onOff := answers["rollup_on_winners_off"]
	offOn := answers["rollup_off_winners_on"]
	offOff := answers["rollup_off_winners_off"]

	// Winners axis, at each rollup setting: the support-only
	// anchor is visible only with the winners gate on.
	for _, pair := range []struct {
		name string
		on   gateAnswers
		off  gateAnswers
	}{
		{"rollup on", onOn, onOff},
		{"rollup off", offOn, offOff},
	} {
		if !strings.Contains(pair.on.gadgetsEvidence, "CVE-2024-0003") {
			t.Errorf("%s winners on: gadgets evidence lacks the support-only anchor CVE-2024-0003: %s", pair.name, pair.on.gadgetsEvidence)
		}
		if strings.Contains(pair.off.gadgetsEvidence, "CVE-2024-0003") {
			t.Errorf("%s winners off: gadgets evidence carries CVE-2024-0003, want the legacy read without it: %s", pair.name, pair.off.gadgetsEvidence)
		}
		if pair.on.gadgetsEvidence == pair.off.gadgetsEvidence {
			t.Errorf("%s: gadgets evidence is byte-identical across the winners flip; the gate proof is vacuous", pair.name)
		}
		// Controls the winners flip must not move.
		if pair.on.catalogData != pair.off.catalogData {
			t.Errorf("%s: catalog differs across the winners flip:\non:  %s\noff: %s", pair.name, pair.on.catalogData, pair.off.catalogData)
		}
		if pair.on.rollupOnlyCatalog != pair.off.rollupOnlyCatalog {
			t.Errorf("%s: rollup-only catalog probe differs across the winners flip:\non:  %s\noff: %s", pair.name, pair.on.rollupOnlyCatalog, pair.off.rollupOnlyCatalog)
		}
		if pair.on.unanchored != pair.off.unanchored {
			t.Errorf("%s: unanchored evidence differs across the winners flip:\non:  %s\noff: %s", pair.name, pair.on.unanchored, pair.off.unanchored)
		}
	}

	// Rollup axis, at each winners setting: the rollup-only
	// catalog row is visible only with the rollup gate on.
	for _, pair := range []struct {
		name string
		on   gateAnswers
		off  gateAnswers
	}{
		{"winners on", onOn, offOn},
		{"winners off", onOff, offOff},
	} {
		// Presence is judged on the unfiltered catalog: the q
		// probe's scope echo carries "CVE-2024-0010" even over an
		// empty page, so it can only testify by inequality.
		if !strings.Contains(pair.on.catalogData, "CVE-2024-0010") {
			t.Errorf("%s rollup on: catalog lacks the rollup-only advisory CVE-2024-0010: %s", pair.name, pair.on.catalogData)
		}
		if strings.Contains(pair.off.catalogData, "CVE-2024-0010") {
			t.Errorf("%s rollup off: catalog carries CVE-2024-0010, want the live read without it: %s", pair.name, pair.off.catalogData)
		}
		if pair.on.catalogData == pair.off.catalogData {
			t.Errorf("%s: catalog is byte-identical across the rollup flip; the gate proof is vacuous", pair.name)
		}
		if pair.on.rollupOnlyCatalog == pair.off.rollupOnlyCatalog {
			t.Errorf("%s: rollup-only catalog probe is byte-identical across the rollup flip; the gate proof is vacuous", pair.name)
		}
		// Controls the rollup flip must not move: evidence never
		// reads the rollup tables.
		if pair.on.gadgetsEvidence != pair.off.gadgetsEvidence {
			t.Errorf("%s: gadgets evidence differs across the rollup flip:\non:  %s\noff: %s", pair.name, pair.on.gadgetsEvidence, pair.off.gadgetsEvidence)
		}
		if pair.on.unanchored != pair.off.unanchored {
			t.Errorf("%s: unanchored evidence differs across the rollup flip:\non:  %s\noff: %s", pair.name, pair.on.unanchored, pair.off.unanchored)
		}
	}
}

// requireSupplyWinnersNotReady pins the winners-on/not-ready shape:
// with the dirty fence non-empty, anchored evidence answers the
// library's 503 backend_unavailable envelope, byte-identical on
// dest and the same-gates reference, while unanchored evidence and
// the catalog keep serving.
func requireSupplyWinnersNotReady(t *testing.T, db *retireLiveDB, reader liveRole, ownerDB *sql.DB) {
	t.Helper()
	gates := map[string]string{
		supplyChainRollupGateEnv:  "false",
		supplyChainWinnersGateEnv: "true",
	}
	db.exec(t, `INSERT INTO supply_chain_impact_finding_supports_dirty (scope_id) VALUES ('sl-repo')
ON CONFLICT (scope_id) DO NOTHING`)
	defer db.exec(t, `DELETE FROM supply_chain_impact_finding_supports_dirty WHERE scope_id = 'sl-repo'`)
	reference := supplyReferenceMux(t, ownerDB, gates)
	core := screamingCore(t)
	defer core.Close()
	b, _ := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), gates))
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, in := range []struct {
		name   string
		target string
		want   int
	}{
		{"anchored repository", "/api/v0/supply-chain/advisories/evidence?limit=10&repository_id=repo:acme/widgets", http.StatusServiceUnavailable},
		{"anchored service", "/api/v0/supply-chain/advisories/evidence?limit=10&service_id=svc:web", http.StatusServiceUnavailable},
		{"unanchored cve", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001", http.StatusOK},
		{"catalog", "/api/v0/supply-chain/advisories?limit=10", http.StatusOK},
	} {
		want := bootScannerIdentical(reference, "key", in.target, "")
		if want.Code != in.want {
			t.Errorf("%s: reference status = %d %q, want %d", in.name, want.Code, want.Body.String(), in.want)
			continue
		}
		got := bootScannerIdentical(b.handler, "key", in.target, "")
		assertBootScannerParity(t, "winners not ready "+in.name, got, want, skip)
	}
}

// requireSupplyGrantRevoked pins the post-boot shape the boot-time
// local 503 never claims to cover: a census grant revoked after a
// ready boot answers the library's store-down 500 at request time,
// byte-identical to a reference mux over the same revoked role —
// exactly as core answers it.
func requireSupplyGrantRevoked(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	// Rollup off on both sides: the catalog leg then reads the
	// live fact query, so the revoked fact_records.payload grant
	// is the one both catalog and evidence lose (the rollup read
	// never touches fact_records).
	gates := map[string]string{
		supplyChainRollupGateEnv:  "false",
		supplyChainWinnersGateEnv: "false",
	}
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), gates))
	if !strings.Contains(logs.String(), `"store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
		t.Fatalf("scanner before revoke = %d, want the local 200", rec.Code)
	}
	roleDB, err := sql.Open("pgx", db.roleDSN(reader, "auto"))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	t.Cleanup(func() { _ = roleDB.Close() })
	reference := supplyReferenceMux(t, roleDB, gates)

	db.exec(t, fmt.Sprintf(`REVOKE SELECT (payload) ON TABLE "public"."fact_records" FROM "%s"`, reader.name))
	defer db.exec(t, fmt.Sprintf(`GRANT SELECT (payload) ON TABLE "public"."fact_records" TO "%s"`, reader.name))

	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, target := range []string{
		"/api/v0/supply-chain/advisories?limit=10",
		"/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001",
	} {
		want := bootScannerIdentical(reference, "key", target, "")
		if want.Code != http.StatusInternalServerError {
			t.Errorf("%s: reference after revoke = %d %q, want the library 500", target, want.Code, want.Body.String())
			continue
		}
		got := bootScannerIdentical(b.handler, "key", target, "")
		assertBootScannerParity(t, "grant revoked "+target, got, want, skip)
	}
}

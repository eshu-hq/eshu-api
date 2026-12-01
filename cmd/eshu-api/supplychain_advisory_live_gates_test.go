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
// the unanchored legs are the controls neither gate moves.
var supplyGateInputs = []struct {
	name   string
	target string
	want   int
}{
	{"catalog data", "/api/v0/supply-chain/advisories?limit=10", http.StatusOK},
	{"catalog severity", "/api/v0/supply-chain/advisories?limit=10&severity=high", http.StatusOK},
	{"catalog query", "/api/v0/supply-chain/advisories?limit=10&q=CVE-2024-0002", http.StatusOK},
	{"catalog kev", "/api/v0/supply-chain/advisories?limit=10&kev_only=true", http.StatusOK},
	{"evidence cve", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001", http.StatusOK},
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

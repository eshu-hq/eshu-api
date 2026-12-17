// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// supplyLiveEnv is the flag-ON supply-chain environment over dsn,
// with every sibling lane blanked so only the supply lane wires.
// gates carries the operator's two read-model gate settings for
// this leg (supplyChainRollupGateEnv, supplyChainWinnersGateEnv);
// both start blanked so an ambient value cannot leak into a leg.
func supplyLiveEnv(dsn string, gates map[string]string) map[string]string {
	env := map[string]string{
		api.SupplyChainComputeEnvVar: "true",
		supplyread.DSNEnv:            dsn,
		supplyread.MaxConnsEnv:       "",
		supplyChainRollupGateEnv:     "",
		supplyChainWinnersGateEnv:    "",
		"ESHU_API_AUTH_COMPUTE":      "",
		"ESHU_API_ADMIN_READ_DSN":    "",
		"ESHU_API_AUTH_READ_DSN":     "",
		ackFlag:                      "",
		retireFlag:                   "",
	}
	for k, v := range gates {
		env[k] = v
	}
	return env
}

// seedSupplyLive plants, as the fixture superuser, the advisories
// and impact anchors the L-ADV matrix reads:
//
//   - adv A: CVE-2024-0001 / GHSA-aaaa-bbbb-cccc, high, CVSS 7.5,
//     npm lodash, KEV-listed, with nvd and ghsa source copies (the
//     ghsa copy exercises the newest-copy election).
//   - adv B: CVE-2024-0002, low, CVSS 3.1, pypi requests, no KEV.
//   - adv C: CVE-2024-0003, medium, CVSS 5.4, npm express, no
//     KEV. Adv C is the gate differentiator: it is anchored to
//     repo:acme/gadgets (svc:api, deploy/api) by a winners
//     support row only, with no legacy finding fact, so anchored
//     gadgets evidence carries it only with the winners gate on.
//   - two reducer_supply_chain_impact_finding facts anchoring adv
//     A and adv B to repository repo:acme/widgets, service
//     svc:web, workload deploy/web (two anchored rows, so the
//     evidence keyset second page is non-vacuous), repository
//     scope rows naming widgets and gadgets so the repository
//     selectors resolve through the content catalog leg, and the
//     winners supports rows — the same two widget findings plus
//     the support-only gadgets finding for adv C — with the
//     backfill marker complete and the dirty fence empty, so the
//     winners-on legs serve the anchored evidence from
//     supply_chain_impact_finding_supports.
func seedSupplyLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	scope := func(id, kind, payload string) {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $1, 'test', 'p', $3, $3, 'active', $4::jsonb)`, id, kind, now, payload)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ($1, $2, 'scheduled', $3, $3, 'active')`, id+"-gen", id, now)
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, id, id+"-gen")
	}
	scope("sl-vuln", "vulnerability", `{}`)
	scope("sl-repo", "repository", `{"repo_id":"repo:acme/widgets","name":"widgets"}`)
	scope("sl-repo2", "repository", `{"repo_id":"repo:acme/gadgets","name":"gadgets"}`)
	fact := func(id, scopeID, kind, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, observed_at, ingested_at, payload, domain_family)
VALUES ($1, $2, $3, $4, $1, 'test', $1, $5, $5, $6::jsonb, fact_domain_family($4))`, id, scopeID, scopeID+"-gen", kind, now, payload)
	}
	fact("sl-f1", "sl-vuln", "vulnerability.cve",
		`{"cve_id":"CVE-2024-0001","ghsa_id":"GHSA-aaaa-bbbb-cccc","source":"nvd","severity_label":"high","cvss_score":"7.5","published_at":"2024-01-02T00:00:00Z"}`)
	fact("sl-f2", "sl-vuln", "vulnerability.cve",
		`{"cve_id":"CVE-2024-0001","advisory_id":"GHSA-aaaa-bbbb-cccc","ghsa_id":"GHSA-aaaa-bbbb-cccc","source":"ghsa","severity_label":"high","cvss_score":"7.5","published_at":"2024-01-02T00:00:00Z","modified_at":"2024-02-01T00:00:00Z"}`)
	fact("sl-f3", "sl-vuln", "vulnerability.affected_package",
		`{"cve_id":"CVE-2024-0001","advisory_id":"GHSA-aaaa-bbbb-cccc","source":"ghsa","ecosystem":"npm","package_id":"npm:lodash","purl":"pkg:npm/lodash@4.17.20","modified_at":"2024-02-01T00:00:00Z"}`)
	fact("sl-f4", "sl-vuln", "vulnerability.known_exploited",
		`{"cve_id":"CVE-2024-0001","source":"cisa"}`)
	fact("sl-f5", "sl-vuln", "vulnerability.cve",
		`{"cve_id":"CVE-2024-0002","source":"nvd","severity_label":"low","cvss_score":"3.1","published_at":"2024-03-04T00:00:00Z"}`)
	fact("sl-f6", "sl-vuln", "vulnerability.affected_package",
		`{"cve_id":"CVE-2024-0002","source":"nvd","ecosystem":"pypi","package_id":"pypi:requests","purl":"pkg:pypi/requests@2.31.0"}`)
	// Adv C's source facts. Unlike adv A and B, adv C gets no
	// legacy finding fact below: its only anchor is the support
	// row, so it differentiates the winners gate.
	fact("sl-f9", "sl-vuln", "vulnerability.cve",
		`{"cve_id":"CVE-2024-0003","source":"nvd","severity_label":"medium","cvss_score":"5.4","published_at":"2024-04-05T00:00:00Z"}`)
	fact("sl-f10", "sl-vuln", "vulnerability.affected_package",
		`{"cve_id":"CVE-2024-0003","source":"nvd","ecosystem":"npm","package_id":"npm:express","purl":"pkg:npm/express@4.18.2"}`)
	// Migration 358 stops new impact-finding fact writes (findings
	// live in supply_chain_impact_finding_supports since #10880);
	// the evidence store's legacy read (winners gate off) still
	// anchors from the fact rows a pre-#10880 corpus holds, so the
	// fixture plants both anchors behind the disabled write-stop
	// trigger to keep the legacy anchor legs non-vacuous.
	db.exec(t, `ALTER TABLE fact_records DISABLE TRIGGER fact_records_reject_supply_chain_impact_finding`)
	fact("sl-f7", "sl-repo", "reducer_supply_chain_impact_finding",
		`{"cve_id":"CVE-2024-0001","repository_id":"repo:acme/widgets","package_id":"npm:lodash","service_ids":["svc:web"],"workload_ids":["deploy/web"]}`)
	fact("sl-f8", "sl-repo", "reducer_supply_chain_impact_finding",
		`{"cve_id":"CVE-2024-0002","repository_id":"repo:acme/widgets","package_id":"pypi:requests","service_ids":["svc:web"],"workload_ids":["deploy/web"]}`)
	db.exec(t, `ALTER TABLE fact_records ENABLE TRIGGER fact_records_reject_supply_chain_impact_finding`)
	// The winners read model: one support per legacy finding fact
	// carrying the same payload, plus the support-only gadgets
	// finding for adv C whose payload no legacy fact carries —
	// the row that makes winners-off answers observably differ.
	// The backfill marker is complete at contract version 1 and
	// the old-writer fence is drained below (the fact inserts
	// above mark sl-repo dirty through the fence trigger). The
	// seed runs as the fixture superuser, as a reducer backfill
	// would leave it.
	support := func(id, scopeID, repo, cve, pkg, payload string) {
		db.exec(t, `INSERT INTO supply_chain_impact_finding_supports (fact_id, canonical_key, scope_id, generation_id, finding_id, has_payload_finding_id, priority_score, source_confidence, suppression_state, repository_id, cve_id, package_id, payload)
VALUES ($1, $2, $3, $4, $1, 0, 0, 'high', 'active', $5, $2, $6, $7::jsonb)`, id, cve, scopeID, scopeID+"-gen", repo, pkg, payload)
	}
	support("sl-f7", "sl-repo", "repo:acme/widgets", "CVE-2024-0001", "npm:lodash",
		`{"cve_id":"CVE-2024-0001","repository_id":"repo:acme/widgets","package_id":"npm:lodash","service_ids":["svc:web"],"workload_ids":["deploy/web"]}`)
	support("sl-f8", "sl-repo", "repo:acme/widgets", "CVE-2024-0002", "pypi:requests",
		`{"cve_id":"CVE-2024-0002","repository_id":"repo:acme/widgets","package_id":"pypi:requests","service_ids":["svc:web"],"workload_ids":["deploy/web"]}`)
	support("sl-f11", "sl-repo2", "repo:acme/gadgets", "CVE-2024-0003", "npm:express",
		`{"cve_id":"CVE-2024-0003","repository_id":"repo:acme/gadgets","package_id":"npm:express","service_ids":["svc:api"],"workload_ids":["deploy/api"]}`)
	db.exec(t, `DELETE FROM supply_chain_impact_finding_supports_dirty`)
	db.exec(t, `INSERT INTO supply_chain_impact_finding_supports_backfill (marker_name, contract_version, completed_at) VALUES ('supply_chain_impact_finding_supports_v1', 1, now())`)
}

// supplyLiveInputs is the differential outcome matrix: 200 data,
// 200 empty, keyset pagination edges, filters, 400s, the 404
// unknown advisory, both negotiated shapes, and the anchor scopes.
var supplyLiveInputs = []struct {
	name   string
	target string
	accept string
	want   int
}{
	{"catalog data", "/api/v0/supply-chain/advisories?limit=10", "", http.StatusOK},
	{"catalog envelope", "/api/v0/supply-chain/advisories?limit=10", api.EnvelopeMIME, http.StatusOK},
	{"catalog page one", "/api/v0/supply-chain/advisories?limit=1", "", http.StatusOK},
	{"catalog cursor", "/api/v0/supply-chain/advisories?limit=10&after_cvss=7.5&after_advisory_key=CVE-2024-0001", "", http.StatusOK},
	{"catalog severity hit", "/api/v0/supply-chain/advisories?limit=10&severity=high", "", http.StatusOK},
	{"catalog severity empty", "/api/v0/supply-chain/advisories?limit=10&severity=critical", "", http.StatusOK},
	{"catalog ecosystem", "/api/v0/supply-chain/advisories?limit=10&ecosystem=npm", "", http.StatusOK},
	{"catalog query prefix", "/api/v0/supply-chain/advisories?limit=10&q=CVE-2024-0002", "", http.StatusOK},
	{"catalog kev only", "/api/v0/supply-chain/advisories?limit=10&kev_only=true", "", http.StatusOK},
	{"catalog missing limit", "/api/v0/supply-chain/advisories", "", http.StatusBadRequest},
	{"catalog bad limit", "/api/v0/supply-chain/advisories?limit=abc", "", http.StatusBadRequest},
	{"catalog trailing slash", "/api/v0/supply-chain/advisories/?limit=10", "", http.StatusNotFound},
	{"evidence cve", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001", "", http.StatusOK},
	{"evidence envelope", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001", api.EnvelopeMIME, http.StatusOK},
	{"evidence advisory", "/api/v0/supply-chain/advisories/evidence?limit=10&advisory_id=GHSA-aaaa-bbbb-cccc", "", http.StatusOK},
	{"evidence package", "/api/v0/supply-chain/advisories/evidence?limit=10&package_id=npm:lodash", "", http.StatusOK},
	{"evidence repository id", "/api/v0/supply-chain/advisories/evidence?limit=10&repository_id=repo:acme/widgets", "", http.StatusOK},
	{"evidence repository name", "/api/v0/supply-chain/advisories/evidence?limit=10&repository_id=widgets", "", http.StatusOK},
	{"evidence service", "/api/v0/supply-chain/advisories/evidence?limit=10&service_id=svc:web", "", http.StatusOK},
	{"evidence workload", "/api/v0/supply-chain/advisories/evidence?limit=10&workload_id=deploy/web", "", http.StatusOK},
	{"evidence source", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001&source=ghsa", "", http.StatusOK},
	{"evidence unknown cve", "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-9999-9999", "", http.StatusOK},
	{"evidence page one", "/api/v0/supply-chain/advisories/evidence?limit=1&cve_id=CVE-2024-0001", "", http.StatusOK},
	{"evidence anchorless", "/api/v0/supply-chain/advisories/evidence?limit=10", "", http.StatusBadRequest},
	{"detail cve", "/api/v0/supply-chain/vulnerabilities/CVE-2024-0001", "", http.StatusOK},
	{"detail ghsa", "/api/v0/supply-chain/vulnerabilities/GHSA-aaaa-bbbb-cccc", "", http.StatusOK},
	{"detail second", "/api/v0/supply-chain/vulnerabilities/CVE-2024-0002", "", http.StatusOK},
	{"detail unknown", "/api/v0/supply-chain/vulnerabilities/CVE-9999-9999", "", http.StatusNotFound},
	{"detail envelope", "/api/v0/supply-chain/vulnerabilities/CVE-2024-0001", api.EnvelopeMIME, http.StatusOK},
	{"scanner contract", "/api/v0/supply-chain/vulnerability-scanner/contract", "", http.StatusOK},
}

// requireSupplyMatrix boots the real build() over the reader role
// in mode under gates and requires byte parity with the
// owner-backed library mux built with the same gate env
// (core-as-configured) on the same database for every matrix
// input, with zero core contact (the screaming core fails the
// test if reached).
func requireSupplyMatrix(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, mode string, gates map[string]string) {
	t.Helper()
	b, logs := bootRetireLane(t, supplyLiveEnv(db.roleDSN(reader, mode), gates))
	if !strings.Contains(logs.String(), `"msg":"supply-chain compute lane wired","flag":"ESHU_API_SUPPLY_CHAIN_COMPUTE","store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), `"role":"supply-chain reader","verdict":"compatible"`) {
		t.Fatalf("probe did not pass; logs:\n%s", logs.String())
	}
	if b.supplyChainReader == nil || b.supplyChainReader.db == nil {
		t.Fatal("the reader pool did not open")
	}
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, in := range supplyLiveInputs {
		want := bootScannerIdentical(reference, "key", in.target, in.accept)
		if want.Code != in.want {
			t.Errorf("%s: reference status = %d %q, want %d (seed or matrix drift)", in.name, want.Code, want.Body.String(), in.want)
			continue
		}
		got := bootScannerIdentical(b.handler, "key", in.target, in.accept)
		assertBootScannerParity(t, mode+" "+in.name, got, want, skip)
	}
	// The data legs really carry the seeded advisories, not stubs:
	// the catalog lists both, and every anchor scope resolves adv A.
	rec := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/advisories?limit=10", "")
	for _, want := range []string{"CVE-2024-0001", "CVE-2024-0002", "GHSA-aaaa-bbbb-cccc"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("catalog body lacks %s: %s", want, rec.Body.String())
		}
	}
	for _, target := range []string{
		"/api/v0/supply-chain/advisories/evidence?limit=10&repository_id=repo:acme/widgets",
		"/api/v0/supply-chain/advisories/evidence?limit=10&repository_id=widgets",
		"/api/v0/supply-chain/advisories/evidence?limit=10&service_id=svc:web",
		"/api/v0/supply-chain/advisories/evidence?limit=10&workload_id=deploy/web",
		"/api/v0/supply-chain/vulnerabilities/CVE-2024-0001",
	} {
		if rec := bootScannerIdentical(b.handler, "key", target, ""); !strings.Contains(rec.Body.String(), "CVE-2024-0001") {
			t.Errorf("%s body lacks the anchored advisory: %s", target, rec.Body.String())
		}
	}
	// Evidence keyset second page: page one of the two anchored
	// rows at limit 1 must carry a next cursor, and the page after
	// that cursor must carry the other advisory, byte-identical
	// to the reference.
	pageOne := bootScannerIdentical(b.handler, "key",
		"/api/v0/supply-chain/advisories/evidence?limit=1&repository_id=repo:acme/widgets", "")
	cursor := supplyAfterKey(pageOne.Body.String())
	if cursor == "" {
		t.Fatalf("%s evidence page one carries no after_advisory_key cursor: %s", mode, pageOne.Body.String())
	}
	other := "CVE-2024-0002"
	if strings.Contains(cursor, "0002") {
		other = "CVE-2024-0001"
	}
	pageTwo := "/api/v0/supply-chain/advisories/evidence?limit=1&repository_id=repo:acme/widgets&after_advisory_key=" + url.QueryEscape(cursor)
	got := bootScannerIdentical(b.handler, "key", pageTwo, "")
	want := bootScannerIdentical(reference, "key", pageTwo, "")
	assertBootScannerParity(t, mode+" evidence page two", got, want, skip)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), other) {
		t.Errorf("evidence page two = %d %s, want the second anchored advisory %s", got.Code, got.Body.String(), other)
	}
}

// supplyAfterKey extracts the after_advisory_key cursor value from
// one evidence page body, or "" when the page carries none.
func supplyAfterKey(body string) string {
	const marker = `"after_advisory_key":"`
	_, rest, ok := strings.Cut(body, marker)
	if !ok {
		return ""
	}
	key, _, _ := strings.Cut(rest, `"`)
	return key
}

// TestSupplyChainAdvisoryLive is the #295/#296/#310 live proof
// through the real build(): a scratch database bootstrapped by core
// at the pinned parent and one login role holding only
// supplyread.Grants plus the schema probe rows. Dest (seam over the
// reader role) must answer every matrix input byte-identically to
// the owner-backed library mux built with the same gate env on the
// same database, in all three plan-cache modes, over the live and
// the rollup catalog reads and all four rollup/winners gate
// combinations — with cross-gate inequality assertions over the
// differentiating seed (a support-only anchor and a rollup-only
// catalog row) so a gate stuck on or off fails the proof; the
// winners-not-ready 503 shape, the role's denials, the
// negative-grant, grant-revoked-after-boot and store-down boots,
// the OFF rollback, and the shadow-jsonb-domain probe boot (in
// its own scratch database) follow. It needs
// ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres-supplychain CI job runs it and fails on a skip.
func TestSupplyChainAdvisoryLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the supply-chain advisory proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest := supplyread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "scr", slices.Concat(manifest, probeRows))
	seedSupplyLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	for _, mode := range []string{"auto", "force_custom_plan", "force_generic_plan"} {
		t.Run("matrix/"+mode, func(t *testing.T) {
			requireSupplyMatrix(t, db, reader, reference, mode, nil)
		})
	}
	t.Run("rollup read", func(t *testing.T) {
		// Flip the rollup ready with rows mirroring the seeded
		// advisories plus one rollup-only advisory (CVE-2024-0010,
		// no source facts: the row that makes rollup-off catalog
		// answers observably differ), then the catalog legs must
		// still agree byte for byte: both muxes resolve the
		// rollup read on.
		db.exec(t, `INSERT INTO advisory_catalog_rollup (advisory_key, cvss_score, severity_label, cve_id, ghsa_id, published_at, sources, ecosystems, package_ids, kev)
VALUES ('CVE-2024-0001', 7.5, 'high', 'CVE-2024-0001', 'GHSA-aaaa-bbbb-cccc', '2024-01-02T00:00:00Z', ARRAY['ghsa','nvd'], ARRAY['npm'], ARRAY['npm:lodash'], TRUE),
       ('CVE-2024-0002', 3.1, 'low', 'CVE-2024-0002', NULL, '2024-03-04T00:00:00Z', ARRAY['nvd'], ARRAY['pypi'], ARRAY['pypi:requests'], FALSE),
       ('CVE-2024-0003', 5.4, 'medium', 'CVE-2024-0003', NULL, '2024-04-05T00:00:00Z', ARRAY['nvd'], ARRAY['npm'], ARRAY['npm:express'], FALSE),
       ('CVE-2024-0010', 9.8, 'critical', 'CVE-2024-0010', NULL, '2024-05-06T00:00:00Z', ARRAY['nvd'], ARRAY['npm'], ARRAY['npm:rolluponly'], FALSE)`)
		db.exec(t, `INSERT INTO advisory_catalog_rollup_packages (advisory_key, token_lower)
VALUES ('CVE-2024-0001', 'npm:lodash'), ('CVE-2024-0001', 'pkg:npm/lodash@4.17.20'),
       ('CVE-2024-0002', 'pypi:requests'), ('CVE-2024-0002', 'pkg:pypi/requests@2.31.0'),
       ('CVE-2024-0003', 'npm:express'), ('CVE-2024-0003', 'pkg:npm/express@4.18.2'),
       ('CVE-2024-0010', 'npm:rolluponly'), ('CVE-2024-0010', 'pkg:npm/rolluponly@1.0.0')`)
		db.exec(t, `INSERT INTO advisory_catalog_rollup_state (singleton, contract_version, backfill_complete) VALUES (1, 1, TRUE)`)
		requireSupplyMatrix(t, db, reader, reference, "force_generic_plan", nil)
	})
	for _, combo := range supplyGateCombos() {
		t.Run("gates/"+combo.name, func(t *testing.T) {
			ref := supplyReferenceMux(t, ownerDB, combo.gates)
			requireSupplyGateMatrix(t, db, reader, ref, combo.gates)
		})
	}
	t.Run("gates/cross-gate inequality", func(t *testing.T) {
		requireSupplyGateInequalities(t, db, reader)
	})
	t.Run("winners not ready", func(t *testing.T) {
		requireSupplyWinnersNotReady(t, db, reader, ownerDB)
	})
	t.Run("least privilege", func(t *testing.T) {
		requireSupplyLeastPrivilege(t, db, reader)
	})
	t.Run("negative grant probe", func(t *testing.T) {
		// A role missing one census column probes incompatible at
		// boot: the advisory routes answer the local 503 while the
		// static contract still serves, never a forward.
		short := slices.DeleteFunc(slices.Clone(manifest), func(g coreserve.AdminMutationGrant) bool {
			return g.Table == "fact_records"
		})
		for i, g := range manifest {
			if g.Table == "fact_records" {
				g.Columns = slices.DeleteFunc(slices.Clone(g.Columns), func(c string) bool { return c == "payload" })
				short = append(short, manifest[i : i+1][0])
				short[len(short)-1] = g
			}
		}
		weak := db.createLoginRole(t, "scw", slices.Concat(short, probeRows))
		b, _ := bootRetireLane(t, supplyLiveEnv(db.roleDSN(weak, "auto"), nil))
		if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
			t.Errorf("scanner with a short role = %d, want the local 200", rec.Code)
		}
		for _, target := range []string{
			"/api/v0/supply-chain/advisories?limit=10",
			"/api/v0/supply-chain/vulnerabilities/CVE-2024-0001",
		} {
			if rec := bootScannerIdentical(b.handler, "key", target, ""); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s with a short role = %d %q, want the local 503", target, rec.Code, rec.Body.String())
			}
		}
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireSupplyGrantRevoked(t, db, reader)
	})
	t.Run("store down", func(t *testing.T) {
		dead := supplyLiveEnv("postgres://supply_role:pw@127.0.0.1:1/eshu?sslmode=disable", nil)
		b, _ := bootRetireLane(t, dead)
		if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
			t.Errorf("scanner with a dead store = %d, want the local 200", rec.Code)
		}
		if rec := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/advisories?limit=10", ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("catalog with a dead store = %d %q, want the local 503", rec.Code, rec.Body.String())
		}
	})
	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"relayed":true}`)
		}))
		defer core.Close()
		env := supplyLiveEnv(db.roleDSN(reader, "auto"), nil)
		env[api.SupplyChainComputeEnvVar] = ""
		b, _ := bootRetireLane(t, env)
		if b.supplyChainReader.db != nil || slices.Contains(closerNames(b), supplyChainReadPoolCloser) {
			t.Fatal("flag off opened the reader pool")
		}
		for _, target := range []string{
			"/api/v0/supply-chain/advisories?limit=10",
			"/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001",
			"/api/v0/supply-chain/vulnerabilities/CVE-2024-0001",
		} {
			got := bootScannerIdentical(b.handler, "key", target, "")
			if got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), "unconfigured") || coreHits.Load() != 0 {
				t.Errorf("OFF %s = %d %s with core hits %d, want fail-closed 503 unconfigured / 0", target, got.Code, got.Body.String(), coreHits.Load())
			}
		}
	})
	t.Run("runtime env fact star domain_family", func(t *testing.T) {
		requireSupplyFactStarDomainFamily(t, db, reader)
	})
	t.Run("shadow jsonb domain probe", func(t *testing.T) {
		requireSupplyShadowJSONBDomain(t, base)
	})
}

// requireSupplyLeastPrivilege proves the reader role holds exactly
// the census: every granted column read succeeds and every other
// read or write is denied (42501).
func requireSupplyLeastPrivilege(t *testing.T, db *retireLiveDB, r liveRole) {
	t.Helper()
	granted := []string{
		`SELECT fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, schema_version, scope_id, source_confidence FROM fact_records`,
		`SELECT active_generation_id, payload, scope_id, scope_kind FROM ingestion_scopes`,
		`SELECT generation_id, scope_id, status FROM scope_generations`,
		`SELECT advisory_key, cve_id, cvss_score, ecosystems, ghsa_id, kev, package_ids, published_at, severity_label, sources FROM advisory_catalog_rollup`,
		`SELECT advisory_key, token_lower FROM advisory_catalog_rollup_packages`,
		`SELECT backfill_complete, contract_version, singleton FROM advisory_catalog_rollup_state`,
		`SELECT fact_id, generation_id, payload, repository_id, scope_id FROM supply_chain_impact_finding_supports`,
		`SELECT completed_at, contract_version, marker_name FROM supply_chain_impact_finding_supports_backfill`,
		`SELECT scope_id FROM supply_chain_impact_finding_supports_dirty`,
		// The readiness predicate itself, verbatim shape: the
		// dirty EXISTS must serve on the scope_id column grant.
		`SELECT EXISTS (SELECT 1 FROM supply_chain_impact_finding_supports_backfill WHERE marker_name = 'supply_chain_impact_finding_supports_v1' AND completed_at IS NOT NULL AND contract_version = 1) AND NOT EXISTS (SELECT 1 FROM supply_chain_impact_finding_supports_backfill WHERE contract_version > 1) AND NOT EXISTS (SELECT 1 FROM supply_chain_impact_finding_supports_dirty)`,
	}
	denied := []string{
		// fact_records holds all 18 columns (including domain_family)
		// because Graph != nil enables runtime environment evidence
		// SELECT fact.*; excess-column denial rides content_files instead.
		`SELECT template_dialect FROM content_files`,
		`SELECT repo_id FROM content_files WHERE template_dialect = 'x'`,
		`SELECT * FROM content_files`,
		// ingestion_scopes.source_key, the supports canonical_key,
		// and the canonical-winners table joined the union census
		// with L-IMPACT (the impact handlers read them); the rows
		// below stay past the union.
		`SELECT trigger_kind FROM scope_generations`,
		`SELECT materialized_at FROM advisory_catalog_rollup`,
		`SELECT count(*) FROM advisory_catalog_dirty_scopes`,
		`SELECT cursor_scope_id FROM supply_chain_impact_finding_supports_backfill`,
		`SELECT dirty_version FROM supply_chain_impact_finding_supports_dirty`,
		`SELECT source_count FROM supply_chain_impact_canonical_winners`,
		// workflow_work_items joined the union census with
		// L-SECALERT (the classifier reads it), so the denied
		// probe rides container_image_identity_support_sets:
		// never granted across the whole union, never read by
		// any landed leaf.
		`SELECT count(*) FROM container_image_identity_support_sets`,
	}
	for _, table := range []string{"ingestion_scopes", "advisory_catalog_rollup"} {
		denied = append(denied, `SELECT * FROM `+table)
	}
	for _, table := range []string{"fact_records", "ingestion_scopes", "advisory_catalog_rollup"} {
		denied = append(denied,
			`INSERT INTO `+table+` DEFAULT VALUES`,
			`DELETE FROM `+table,
			`TRUNCATE `+table)
	}
	for _, q := range granted {
		if got := db.sqlStateAs(t, r, q); got != "" {
			t.Fatalf("granted read %.60q = %s, want success", q, got)
		}
	}
	for _, q := range denied {
		if got := db.sqlStateAs(t, r, q); got != sqlStateDenied {
			t.Errorf("%s as the reader = %q, want %s", q, got, sqlStateDenied)
		}
	}
}

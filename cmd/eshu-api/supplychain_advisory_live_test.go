// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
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
func supplyLiveEnv(dsn string) map[string]string {
	return map[string]string{
		api.SupplyChainComputeEnvVar: "true",
		supplyread.DSNEnv:            dsn,
		supplyread.MaxConnsEnv:       "",
		"ESHU_API_AUTH_COMPUTE":      "",
		"ESHU_LOCAL_AUTH":            "",
		"ESHU_API_ADMIN_READ_DSN":    "",
		"ESHU_API_AUTH_READ_DSN":     "",
		ackFlag:                      "",
		retireFlag:                   "",
	}
}

// seedSupplyLive plants, as the fixture superuser, two advisories
// and one impact anchor the L-ADV matrix reads:
//
//   - adv A: CVE-2024-0001 / GHSA-aaaa-bbbb-cccc, high, CVSS 7.5,
//     npm lodash, KEV-listed, with nvd and ghsa source copies (the
//     ghsa copy exercises the newest-copy election).
//   - adv B: CVE-2024-0002, low, CVSS 3.1, pypi requests, no KEV.
//   - one reducer_supply_chain_impact_finding anchoring adv A to
//     repository repo:acme/widgets, service svc:web, workload
//     deploy/web, and a repository scope row naming widgets so the
//     name-shaped repository selector resolves through the content
//     catalog leg.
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
	fact := func(id, scopeID, kind, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, observed_at, ingested_at, payload)
VALUES ($1, $2, $3, $4, $1, 'test', $1, $5, $5, $6::jsonb)`, id, scopeID, scopeID+"-gen", kind, now, payload)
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
	// Migration 358 stops new impact-finding fact writes (findings
	// live in supply_chain_impact_finding_supports since #10880);
	// the evidence store's legacy read — the read model the dest
	// mux resolves — still anchors from the fact rows a pre-#10880
	// corpus holds, so the fixture plants one behind the disabled
	// write-stop trigger to keep the anchor legs non-vacuous.
	db.exec(t, `ALTER TABLE fact_records DISABLE TRIGGER fact_records_reject_supply_chain_impact_finding`)
	fact("sl-f7", "sl-repo", "reducer_supply_chain_impact_finding",
		`{"cve_id":"CVE-2024-0001","repository_id":"repo:acme/widgets","package_id":"npm:lodash","service_ids":["svc:web"],"workload_ids":["deploy/web"]}`)
	db.exec(t, `ALTER TABLE fact_records ENABLE TRIGGER fact_records_reject_supply_chain_impact_finding`)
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
// in mode and requires byte parity with the owner-backed library
// mux on the same database for every matrix input, with zero core
// contact (the screaming core fails the test if reached).
func requireSupplyMatrix(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, mode string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, mode)))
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
}

// TestSupplyChainAdvisoryLive is the #295/#296/#310 live proof
// through the real build(): a scratch database bootstrapped by core
// at the pinned parent and one login role holding only
// supplyread.Grants plus the schema probe rows. Dest (seam over the
// reader role) must answer every matrix input byte-identically to
// the owner-backed library mux on the same database, in both
// plan-cache modes, over the live and the rollup catalog reads; the
// role's denials, the negative-grant and store-down boots, and the
// OFF rollback follow. It needs ESHU_TEST_PG_DSN naming a superuser
// on a throwaway cluster; the live-postgres CI job runs it and
// fails on a skip.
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
	reference, err := buildSupplyChainLibrary(bootEnv(nil), "key", ownerDB, nil, discardLog())
	if err != nil || reference == nil {
		t.Fatalf("build reference mux = (%v, %v), want a mux", reference, err)
	}

	for _, mode := range []string{"auto", "force_generic_plan"} {
		t.Run("matrix/"+mode, func(t *testing.T) {
			requireSupplyMatrix(t, db, reader, reference, mode)
		})
	}
	t.Run("rollup read", func(t *testing.T) {
		// Flip the rollup ready with rows mirroring the seed, then
		// the catalog legs must still agree byte for byte: both
		// muxes resolve the rollup read on.
		db.exec(t, `INSERT INTO advisory_catalog_rollup (advisory_key, cvss_score, severity_label, cve_id, ghsa_id, published_at, sources, ecosystems, package_ids, kev)
VALUES ('CVE-2024-0001', 7.5, 'high', 'CVE-2024-0001', 'GHSA-aaaa-bbbb-cccc', '2024-01-02T00:00:00Z', ARRAY['ghsa','nvd'], ARRAY['npm'], ARRAY['npm:lodash'], TRUE),
       ('CVE-2024-0002', 3.1, 'low', 'CVE-2024-0002', NULL, '2024-03-04T00:00:00Z', ARRAY['nvd'], ARRAY['pypi'], ARRAY['pypi:requests'], FALSE)`)
		db.exec(t, `INSERT INTO advisory_catalog_rollup_packages (advisory_key, token_lower)
VALUES ('CVE-2024-0001', 'npm:lodash'), ('CVE-2024-0001', 'pkg:npm/lodash@4.17.20'),
       ('CVE-2024-0002', 'pypi:requests'), ('CVE-2024-0002', 'pkg:pypi/requests@2.31.0')`)
		db.exec(t, `INSERT INTO advisory_catalog_rollup_state (singleton, contract_version, backfill_complete) VALUES (1, 1, TRUE)`)
		requireSupplyMatrix(t, db, reader, reference, "force_generic_plan")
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
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(weak, "auto")))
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
	t.Run("store down", func(t *testing.T) {
		dead := supplyLiveEnv("postgres://supply_role:pw@127.0.0.1:1/eshu?sslmode=disable")
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, dead)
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
		env := supplyLiveEnv(db.roleDSN(reader, "auto"))
		env[api.SupplyChainComputeEnvVar] = ""
		b, _ := bootRetireLane(t, core.URL, env)
		if b.supplyChainReader.db != nil || slices.Contains(closerNames(b), supplyChainReadPoolCloser) {
			t.Fatal("flag off opened the reader pool")
		}
		for i, target := range []string{
			"/api/v0/supply-chain/advisories?limit=10",
			"/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001",
			"/api/v0/supply-chain/vulnerabilities/CVE-2024-0001",
		} {
			got := bootScannerIdentical(b.handler, "key", target, "")
			if got.Code != http.StatusOK || got.Body.String() != `{"relayed":true}` || coreHits.Load() != int64(i+1) {
				t.Errorf("OFF %s = %d %s with core hits %d, want the core forward", target, got.Code, got.Body.String(), coreHits.Load())
			}
		}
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
	}
	denied := []string{
		`SELECT source_system FROM fact_records`,
		`SELECT source_fact_key FROM fact_records`,
		`SELECT fact_id FROM fact_records WHERE source_system = 'x'`,
		`SELECT source_key FROM ingestion_scopes`,
		`SELECT trigger_kind FROM scope_generations`,
		`SELECT materialized_at FROM advisory_catalog_rollup`,
		`SELECT count(*) FROM advisory_catalog_dirty_scopes`,
		`SELECT count(*) FROM supply_chain_impact_finding_supports`,
		`SELECT count(*) FROM workflow_work_items`,
	}
	for _, table := range []string{"fact_records", "ingestion_scopes", "advisory_catalog_rollup"} {
		denied = append(denied,
			`SELECT * FROM `+table,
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

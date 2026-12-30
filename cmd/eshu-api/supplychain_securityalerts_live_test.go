// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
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

	"github.com/eshu-hq/eshu-api/internal/adminmut"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
)

const secAlertsBase = "/api/v0/supply-chain/security-alerts/reconciliations"

// seedSecurityAlertsLive plants three reconciliation facts with
// distinct provider/state/status buckets in the active
// generation, one stale-generation fact that only the
// current-generation join may exclude, and a repository catalog
// scope. Classifier state is seeded separately
// (seedSecurityAlertsClassifier) so the empty-page legs run in
// both classifier states.
func seedSecurityAlertsLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	scope := func(id, scopeKind, payload string) {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $1, 'test', 'p', $3, $3, 'active', $4::jsonb)`, id, scopeKind, now, payload)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ($1, $2, 'scheduled', $3, $3, 'active')`, id+"-gen", id, now)
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, id, id+"-gen")
	}
	scope("sec-scope", "security_alert", `{}`)
	scope("sec-catalog", "repository", `{"repo_id":"repo:acme/widgets","name":"widgets"}`)
	// A superseded generation on the same scope: facts under it
	// must stay invisible behind the active-generation join.
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ('sec-scope-old', 'sec-scope', 'scheduled', $1, $1, 'superseded')`, now)

	fact := func(id, gen, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, source_confidence, observed_at, ingested_at, payload, domain_family)
VALUES ($1, 'sec-scope', $2, 'reducer_security_alert_reconciliation', $1, 'test', $1, 'high', $3, $3, $4::jsonb, fact_domain_family('reducer_security_alert_reconciliation'))`, id, gen, now, payload)
	}
	fact("sec-rec-a", "sec-scope-gen", `{"provider":"github","provider_alert_id":"1","provider_alert_number":1,"provider_state":"open","repository_id":"repo:acme/widgets","provider_repository_id":"security-alert:github:acme/widgets","package_id":"npm:lodash","cve_ids":["CVE-2026-0001"],"ghsa_ids":["GHSA-aaaa-bbbb-cccc"],"reconciliation_status":"matched","eshu_impact_status":"impacted"}`)
	fact("sec-rec-b", "sec-scope-gen", `{"provider":"github","provider_alert_id":"2","provider_alert_number":2,"provider_state":"fixed","repository_id":"repo:acme/widgets","provider_repository_id":"security-alert:github:acme/widgets","package_id":"npm:express","cve_ids":["CVE-2026-0002"],"ghsa_ids":[],"reconciliation_status":"fixed"}`)
	fact("sec-rec-c", "sec-scope-gen", `{"provider":"gitlab","provider_alert_id":"3","provider_alert_number":3,"provider_state":"dismissed","repository_id":"repo:acme/gadgets","provider_repository_id":"security-alert:gitlab:acme/gadgets","package_id":"pypi:requests","cve_ids":[],"ghsa_ids":["GHSA-dddd-eeee-ffff"],"reconciliation_status":"dismissed"}`)
	fact("sec-rec-stale", "sec-scope-old", `{"provider":"github","provider_alert_id":"9","provider_alert_number":9,"provider_state":"open","repository_id":"repo:acme/widgets","package_id":"npm:lodash","cve_ids":["CVE-2026-0001"],"ghsa_ids":[],"reconciliation_status":"stale"}`)
	// #928 regression seed: an older duplicate of sec-rec-a's alert key in
	// the SAME active generation. The active-generation-first aggregate
	// rewrite must keep latest-observation deduplication exact, so this
	// row collapses into sec-rec-a (count stays 3, winner stays matched)
	// even though it is reached through the lateral per-generation probe.
	// The sec-catalog scope above has scope_kind='repository' and stays
	// fact-free, exercising the scope_kind='security_alert' narrowing exclusion.
	fact("sec-rec-a-older-dup", "sec-scope-gen", `{"provider":"github","provider_alert_id":"1","provider_alert_number":1,"provider_state":"open","repository_id":"repo:acme/widgets","provider_repository_id":"security-alert:github:acme/widgets","package_id":"npm:lodash","cve_ids":["CVE-2026-0001"],"ghsa_ids":["GHSA-aaaa-bbbb-cccc"],"reconciliation_status":"unmatched"}`)
	db.exec(t, `UPDATE fact_records SET observed_at = $2 WHERE fact_id = $1`, "sec-rec-a-older-dup", now.Add(-time.Hour))

	// Materialize the three active rows in security_alert_reconciliations_current
	// so matrix/* exercises the primary read-model path and proves NOT EXISTS
	// suppresses fact_records for materialized generations.
	readModelRow := func(id, provider, alertID, alertNum, state, repoID, provRepoID, pkgID, status string, cves, ghsas []string) {
		db.exec(t, `INSERT INTO security_alert_reconciliations_current (
  scope_id, generation_id, fact_id, provider, provider_alert_id, provider_alert_number,
  provider_repository_id, payload_scope_id, repository_id, package_id, provider_state,
  reconciliation_status, source_freshness, collection_coverage_state, cve_ids, ghsa_ids,
  observed_at, ingested_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, '', $8, $9, $10, $11, '', '', $12, $13, $14, $14)`,
			"sec-scope", "sec-scope-gen", id, provider, alertID, alertNum, provRepoID, repoID, pkgID, state, status, cves, ghsas, now)
	}
	readModelRow("sec-rec-a", "github", "1", "1", "open", "repo:acme/widgets", "security-alert:github:acme/widgets", "npm:lodash", "matched", []string{"CVE-2026-0001"}, []string{"GHSA-aaaa-bbbb-cccc"})
	readModelRow("sec-rec-b", "github", "2", "2", "fixed", "repo:acme/widgets", "security-alert:github:acme/widgets", "npm:express", "fixed", []string{"CVE-2026-0002"}, []string{})
	readModelRow("sec-rec-c", "gitlab", "3", "3", "dismissed", "repo:acme/gadgets", "security-alert:gitlab:acme/gadgets", "pypi:requests", "dismissed", []string{}, []string{"GHSA-dddd-eeee-ffff"})
}

// seedSecurityAlertsClassifier plants an enabled security_alert
// collector instance whose repository target covers acme/widgets
// but whose target scope has no committed generation, so an
// empty anchored page classifies as still collecting
// (no_committed_generation) instead of not configured.
func seedSecurityAlertsClassifier(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, `INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, bootstrap, claims_enabled, configuration, last_observed_at, deactivated_at, created_at, updated_at)
VALUES ('sec-coll', 'security_alert', 'scheduled', TRUE, FALSE, FALSE, '{"targets":[{"scope":"repository","scope_id":"security-alert:github:acme/widgets","repository":"acme/widgets"}]}'::jsonb, $1, NULL, $1, $1)`, now)
}

// secAlertsTargetScope is the classifier target scope the sec-coll
// instance covers. Later seeds commit a generation on it and park
// reducer work on it; it holds no facts, so pages over it stay
// empty while the verdict walks healthy, backlog, dead-letter.
const secAlertsTargetScope = "security-alert:github:acme/widgets"

// seedSecurityAlertsCommittedGeneration commits one generation on
// the classifier target scope: the ingestion_scopes row the
// scope_generations foreign key needs plus one completed
// generation. The active_generation_id stays NULL, so the unread
// and retirement legs read empty and the verdict turns healthy,
// which is the only path that executes the reducer-queue query
// (fact_work_items scope_id, domain, status) under the
// manifest-only role.
func seedSecurityAlertsCommittedGeneration(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'test', $1, 'test', 'p', $2, $2, 'active', '{}')`, secAlertsTargetScope, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ('sec-target-gen', $1, 'scheduled', $2, $2, 'completed')`, secAlertsTargetScope, now)
}

// seedSecurityAlertsReducerBacklog parks one outstanding
// security_alert_reconciliation work item on the classifier
// target scope's committed generation, so the collection-healthy
// empty page downgrades to reducer_backlog through the queue leg.
func seedSecurityAlertsReducerBacklog(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, created_at, updated_at)
VALUES ('sec-queue-1', $1, 'sec-target-gen', 'reducer', 'security_alert_reconciliation', 'pending', $2, $2)`, secAlertsTargetScope, now)
}

var secAlertsLiveInputs = []struct {
	name   string
	target string
	accept string
	want   int
}{
	{"list cve", secAlertsBase + "?limit=10&cve_id=CVE-2026-0001", "", http.StatusOK},
	{"list envelope", secAlertsBase + "?limit=10&cve_id=CVE-2026-0001", api.EnvelopeMIME, http.StatusOK},
	{"list ghsa", secAlertsBase + "?limit=10&ghsa_id=GHSA-dddd-eeee-ffff", "", http.StatusOK},
	{"list provider", secAlertsBase + "?limit=10&provider=gitlab", "", http.StatusOK},
	{"list package", secAlertsBase + "?limit=10&package_id=npm:express", "", http.StatusOK},
	{"list repository id", secAlertsBase + "?limit=10&repository_id=repo:acme/widgets", "", http.StatusOK},
	{"list repository name", secAlertsBase + "?limit=10&repository_id=widgets", "", http.StatusOK},
	{"list state status", secAlertsBase + "?limit=10&repository_id=repo:acme/widgets&provider_state=open&reconciliation_status=matched", "", http.StatusOK},
	{"list page one", secAlertsBase + "?limit=1&repository_id=repo:acme/widgets", "", http.StatusOK},
	{"list empty cve", secAlertsBase + "?limit=10&cve_id=CVE-2026-9999", "", http.StatusOK},
	{"list missing limit", secAlertsBase + "?cve_id=CVE-2026-0001", "", http.StatusBadRequest},
	{"list no scope", secAlertsBase + "?limit=10", "", http.StatusBadRequest},
	{"list trailing slash", secAlertsBase + "/?limit=10&cve_id=CVE-2026-0001", "", http.StatusNotFound},
	{"count all", secAlertsBase + "/count", "", http.StatusOK},
	{"count envelope", secAlertsBase + "/count", api.EnvelopeMIME, http.StatusOK},
	{"count repository", secAlertsBase + "/count?repository_id=repo:acme/widgets", "", http.StatusOK},
	{"count state", secAlertsBase + "/count?provider_state=fixed", "", http.StatusOK},
	{"count status", secAlertsBase + "/count?reconciliation_status=dismissed", "", http.StatusOK},
	{"count empty", secAlertsBase + "/count?cve_id=CVE-2026-9999", "", http.StatusOK},
	{"inventory default", secAlertsBase + "/inventory", "", http.StatusOK},
	{"inventory provider", secAlertsBase + "/inventory?group_by=provider", "", http.StatusOK},
	{"inventory state", secAlertsBase + "/inventory?group_by=provider_state", "", http.StatusOK},
	{"inventory repository", secAlertsBase + "/inventory?group_by=repository_id", "", http.StatusOK},
	{"inventory package", secAlertsBase + "/inventory?group_by=package_id", "", http.StatusOK},
	{"inventory envelope", secAlertsBase + "/inventory?group_by=provider", api.EnvelopeMIME, http.StatusOK},
	{"inventory scoped", secAlertsBase + "/inventory?group_by=reconciliation_status&repository_id=repo:acme/widgets", "", http.StatusOK},
	{"inventory paged", secAlertsBase + "/inventory?group_by=package_id&limit=1&offset=1", "", http.StatusOK},
	{"inventory empty", secAlertsBase + "/inventory?cve_id=CVE-2026-9999", "", http.StatusOK},
	{"inventory bad group", secAlertsBase + "/inventory?group_by=ecosystem", "", http.StatusBadRequest},
	{"inventory bad limit", secAlertsBase + "/inventory?limit=abc", "", http.StatusBadRequest},
	{"scanner contract", "/api/v0/supply-chain/vulnerability-scanner/contract", "", http.StatusOK},
	{"sbom still local", "/api/v0/supply-chain/sbom-attestations/attachments/count", "", http.StatusOK},
}

func requireSecurityAlertsMatrix(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, mode string) {
	t.Helper()
	b, logs := bootRetireLane(t, supplyLiveEnv(db.roleDSN(reader, mode), nil))
	if !strings.Contains(logs.String(), `"msg":"supply-chain compute lane wired","lane":"supply_chain","store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, in := range secAlertsLiveInputs {
		want := bootScannerIdentical(reference, "key", in.target, in.accept)
		if want.Code != in.want {
			t.Errorf("%s: reference status = %d %q, want %d (seed or matrix drift)", in.name, want.Code, want.Body.String(), in.want)
			continue
		}
		got := bootScannerIdentical(b.handler, "key", in.target, in.accept)
		assertBootScannerParity(t, mode+" "+in.name, got, want, skip)
	}
	// Non-vacuous legs: the stale-generation fact stays invisible.
	listCVE := bootScannerIdentical(b.handler, "key", secAlertsBase+"?limit=10&cve_id=CVE-2026-0001", "")
	if !strings.Contains(listCVE.Body.String(), "sec-rec-a") || strings.Contains(listCVE.Body.String(), "sec-rec-stale") || !strings.Contains(listCVE.Body.String(), `"count":1`) {
		t.Errorf("list CVE = %s, want rec-a only (stale generation excluded)", listCVE.Body.String())
	}
	countAll := bootScannerIdentical(b.handler, "key", secAlertsBase+"/count", "")
	if !strings.Contains(countAll.Body.String(), `"total_reconciliations":3`) ||
		!strings.Contains(countAll.Body.String(), `"matched":1`) ||
		strings.Contains(countAll.Body.String(), `"unmatched"`) {
		t.Errorf("count all = %s, want total=3, matched=1, and no unmatched winner", countAll.Body.String())
	}
	invProvider := bootScannerIdentical(b.handler, "key", secAlertsBase+"/inventory?group_by=provider", "")
	invState := bootScannerIdentical(b.handler, "key", secAlertsBase+"/inventory?group_by=provider_state", "")
	invStatus := bootScannerIdentical(b.handler, "key", secAlertsBase+"/inventory?group_by=reconciliation_status", "")
	if invProvider.Body.String() == invState.Body.String() || invState.Body.String() == invStatus.Body.String() {
		t.Errorf("inventory buckets not distinct per dimension:\nprovider=%s\nstate=%s\nstatus=%s", invProvider.Body.String(), invState.Body.String(), invStatus.Body.String())
	}
	// Keyset page two.
	pageOne := bootScannerIdentical(b.handler, "key", secAlertsBase+"?limit=1&repository_id=repo:acme/widgets", "")
	cursor := secAlertsAfterID(pageOne.Body.String())
	if cursor == "" {
		t.Fatalf("page one carries no cursor: %s", pageOne.Body.String())
	}
	pageTwo := secAlertsBase + "?limit=1&repository_id=repo:acme/widgets&after_reconciliation_id=" + url.QueryEscape(cursor)
	got := bootScannerIdentical(b.handler, "key", pageTwo, "")
	want := bootScannerIdentical(reference, "key", pageTwo, "")
	assertBootScannerParity(t, mode+" list page two", got, want, skip)
	if got.Code != http.StatusOK || strings.Contains(got.Body.String(), `"count":0`) {
		t.Errorf("page two = %d %s", got.Code, got.Body.String())
	}
}

func secAlertsAfterID(body string) string {
	const marker = `"after_reconciliation_id":"`
	_, rest, ok := strings.Cut(body, marker)
	if !ok {
		return ""
	}
	key, _, _ := strings.Cut(rest, `"`)
	return key
}

func secAlertsTargetsLive() []string {
	return []string{
		secAlertsBase + "?limit=10&cve_id=CVE-2026-0001",
		secAlertsBase + "/count",
		secAlertsBase + "/inventory?group_by=provider",
	}
}

// TestSupplyChainSecurityAlertsLive is the #307/#308/#309 live
// proof: a role holding only the supplyread manifest (primary
// paths add zero columns; the empty-answer classifier adds the
// rows grants.go records) must answer byte-identically to the
// owner-backed mux, across the classifier states: unconfigured,
// collecting, healthy, reducer-backlogged, and dead-lettered.
func TestSupplyChainSecurityAlertsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the supply-chain security-alerts proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestSupplyChainSecurityAlertsLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := pgpools.ReadGrants()
	probeRows := adminmut.SchemaProbeGrants()
	reader := db.createLoginRole(t, "sea", slices.Concat(manifest, probeRows))
	seedSecurityAlertsLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	for _, mode := range []string{"auto", "force_custom_plan", "force_generic_plan"} {
		t.Run("matrix/"+mode, func(t *testing.T) { requireSecurityAlertsMatrix(t, db, reader, reference, mode) })
	}
	t.Run("read model primary NOT EXISTS and unmaterialized fallback", func(t *testing.T) {
		requireSecurityAlertsReadModelLegs(t, db, reader)
	})
	t.Run("empty page without classifier state", func(t *testing.T) {
		requireSecurityAlertsEmptyLegs(t, db, reader, reference, "collector_not_configured")
	})
	seedSecurityAlertsClassifier(t, db)
	t.Run("empty page with classifier state", func(t *testing.T) {
		requireSecurityAlertsEmptyLegs(t, db, reader, reference, "no_committed_generation")
	})
	seedSecurityAlertsCommittedGeneration(t, db)
	t.Run("empty page with committed generation", func(t *testing.T) {
		requireSecurityAlertsHealthyLegs(t, db, reader, reference)
	})
	seedSecurityAlertsReducerBacklog(t, db)
	t.Run("empty page with reducer backlog", func(t *testing.T) {
		requireSecurityAlertsEmptyLegs(t, db, reader, reference, "reducer_backlog")
	})
	db.exec(t, `UPDATE fact_work_items SET status = 'dead_letter', updated_at = $1 WHERE work_item_id = 'sec-queue-1'`, time.Now().UTC())
	t.Run("empty page with dead-lettered domain", func(t *testing.T) {
		requireSecurityAlertsEmptyLegs(t, db, reader, reference, "dead_lettered_domain")
	})
	t.Run("least privilege", func(t *testing.T) { requireSecurityAlertsLeastPrivilege(t, db, reader) })
	t.Run("column necessity", func(t *testing.T) {
		for _, drop := range []struct{ table, column string }{
			{"scope_generations", "payload"},
			{"scope_generations", "freshness_hint"},
			{"workflow_work_items", "status"},
			{"security_alert_target_read_states", "generation_id"},
			{"security_alert_unread_repositories", "repository"},
			{"security_alert_reconciliations_current", "reconciliation_status"},
			{"fact_work_items", "domain"},
		} {
			short := withoutColumn(manifest, drop.table, adminmut.PrivilegeSelect, drop.column)
			weak := db.createLoginRole(t, "sew", slices.Concat(short, probeRows))
			b, _ := bootRetireLane(t, supplyLiveEnv(db.roleDSN(weak, "auto"), nil))
			if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
				t.Errorf("drop %s.%s: scanner = %d, want 200", drop.table, drop.column, rec.Code)
			}
			for _, target := range secAlertsTargetsLive() {
				if rec := bootScannerIdentical(b.handler, "key", target, ""); rec.Code != http.StatusServiceUnavailable {
					t.Errorf("drop %s.%s: %s = %d %q, want local 503 (probe must refuse store-ready)", drop.table, drop.column, target, rec.Code, rec.Body.String())
				}
			}
		}
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		b, logs := bootRetireLane(t, supplyLiveEnv(db.roleDSN(reader, "auto"), nil))
		if !strings.Contains(logs.String(), `"store_ready":true`) {
			t.Fatalf("lane not store-ready; logs:\n%s", logs.String())
		}
		roleDB, err := sql.Open("pgx", db.roleDSN(reader, "auto"))
		if err != nil {
			t.Fatalf("open role pool: %v", err)
		}
		t.Cleanup(func() { _ = roleDB.Close() })
		ref := supplyReferenceMux(t, roleDB, nil)
		db.exec(t, fmt.Sprintf(`REVOKE SELECT (payload) ON TABLE "public"."fact_records" FROM "%s"`, reader.name))
		defer db.exec(t, fmt.Sprintf(`GRANT SELECT (payload) ON TABLE "public"."fact_records" TO "%s"`, reader.name))
		skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
		for _, target := range secAlertsTargetsLive() {
			want := bootScannerIdentical(ref, "key", target, "")
			if want.Code != http.StatusInternalServerError {
				t.Errorf("%s: reference after revoke = %d %q, want library 500", target, want.Code, want.Body.String())
				continue
			}
			got := bootScannerIdentical(b.handler, "key", target, "")
			assertBootScannerParity(t, "grant revoked "+target, got, want, skip)
		}
	})
	t.Run("store down", func(t *testing.T) {
		b, _ := bootRetireLane(t, supplyLiveEnv("postgres://supply_role:pw@127.0.0.1:1/eshu?sslmode=disable", nil))
		if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
			t.Errorf("scanner dead store = %d, want 200", rec.Code)
		}
		if rec := bootScannerIdentical(b.handler, "key", secAlertsBase+"/count", ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("count dead store = %d, want 503", rec.Code)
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
		env := supplyLiveEnv("", nil)
		b, _ := bootRetireLane(t, env)
		if b.supplyChainReader.db != nil || slices.Contains(closerNames(b), pgPoolsCloser) {
			t.Fatal("unset DSN opened the reader pool")
		}
		for _, target := range secAlertsTargetsLive() {
			got := bootScannerIdentical(b.handler, "key", target, "")
			if got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), "unconfigured") || coreHits.Load() != 0 {
				t.Errorf("OFF %s = %d %s hits %d, want fail-closed 503 unconfigured / 0", target, got.Code, got.Body.String(), coreHits.Load())
			}
		}
	})
}

// requireSecurityAlertsHealthyLegs proves the collection-healthy
// state: empty first pages on all three routes match the reference
// byte for byte and carry the ready_zero_results readiness
// envelope with no reason token. Reaching this leg executes the
// reducer queue query (fact_work_items scope_id, domain, status)
// under the manifest-only role: revoking any of those columns
// fails the queue read closed to collector_state_unavailable
// instead of healthy.
func requireSecurityAlertsHealthyLegs(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler) {
	t.Helper()
	b, _ := bootRetireLane(t, supplyLiveEnv(db.roleDSN(reader, "auto"), nil))
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, target := range []string{
		secAlertsBase + "?limit=10&repository_id=repo:acme/widgets&cve_id=CVE-2026-9999",
		secAlertsBase + "/count?cve_id=CVE-2026-9999",
		secAlertsBase + "/inventory?repository_id=repo:acme/widgets&cve_id=CVE-2026-9999",
	} {
		want := bootScannerIdentical(reference, "key", target, "")
		got := bootScannerIdentical(b.handler, "key", target, "")
		assertBootScannerParity(t, "healthy "+target, got, want, skip)
		if !strings.Contains(got.Body.String(), "ready_zero_results") {
			t.Errorf("healthy %s = %s, want the ready_zero_results envelope", target, got.Body.String())
		}
	}
}

// requireSecurityAlertsEmptyLegs proves one classifier state:
// empty first pages on all three routes match the reference
// byte for byte and carry the expected coverage reason. The
// anchored leg uses the widgets repository so the classifier's
// target-membership path executes; the unanchored count leg
// exercises the every-target path.
func requireSecurityAlertsEmptyLegs(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, wantReason string) {
	t.Helper()
	b, _ := bootRetireLane(t, supplyLiveEnv(db.roleDSN(reader, "auto"), nil))
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, target := range []string{
		secAlertsBase + "?limit=10&repository_id=repo:acme/widgets&cve_id=CVE-2026-9999",
		secAlertsBase + "/count?cve_id=CVE-2026-9999",
		secAlertsBase + "/inventory?repository_id=repo:acme/widgets&cve_id=CVE-2026-9999",
	} {
		want := bootScannerIdentical(reference, "key", target, "")
		got := bootScannerIdentical(b.handler, "key", target, "")
		assertBootScannerParity(t, "empty "+target, got, want, skip)
		if !strings.Contains(got.Body.String(), wantReason) {
			t.Errorf("empty %s = %s, want coverage reason %q", target, got.Body.String(), wantReason)
		}
	}
}

func requireSecurityAlertsLeastPrivilege(t *testing.T, db *retireLiveDB, r liveRole) {
	t.Helper()
	granted := []string{
		`SELECT fact_id, source_confidence, payload, scope_id, generation_id, fact_kind, is_tombstone, observed_at, ingested_at FROM fact_records`,
		`SELECT scope_id, active_generation_id FROM ingestion_scopes`,
		`SELECT scope_id, generation_id, status, payload, ingested_at, freshness_hint FROM scope_generations`,
		`SELECT configuration, collector_kind, enabled, deactivated_at, instance_id FROM collector_instances`,
		`SELECT work_item_id, collector_kind, scope_id, updated_at, status, last_failure_class, last_failure_terminal FROM workflow_work_items`,
		`SELECT generation_id, unread_total, unread_reasons FROM security_alert_target_read_states`,
		`SELECT generation_id, repository, reason FROM security_alert_unread_repositories`,
		`SELECT scope_id, generation_id, fact_id, provider, provider_alert_id, provider_alert_number, provider_repository_id, payload_scope_id, repository_id, package_id, provider_state, reconciliation_status, source_freshness, collection_coverage_state, cve_ids, ghsa_ids, observed_at, ingested_at FROM security_alert_reconciliations_current`,
		`SELECT scope_id, domain, status FROM fact_work_items`,
	}
	denied := []string{
		`DELETE FROM security_alert_reconciliations_current`,
		`SELECT template_dialect FROM content_files`,
		`SELECT parent_scope_id FROM ingestion_scopes`,
		`SELECT sealed_credential FROM identity_bootstrap_credentials`,
		`SELECT count(*) FROM container_image_identity_support_sets`,
		`SELECT last_failure_message FROM workflow_work_items`,
		`SELECT scope_id FROM security_alert_target_read_states`,
		`SELECT * FROM content_files`,
		`INSERT INTO fact_records DEFAULT VALUES`,
		`DELETE FROM fact_records`,
		`TRUNCATE fact_records`,
	}
	for _, q := range granted {
		if got := db.sqlStateAs(t, r, q); got != "" {
			t.Fatalf("granted read %.60q = %s, want success", q, got)
		}
	}
	for _, q := range denied {
		if got := db.sqlStateAs(t, r, q); got != sqlStateDenied {
			t.Errorf("%s as reader = %q, want %s", q, got, sqlStateDenied)
		}
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// impactDigest is the subject digest of the digest-scoped seed
// finding (imp-f6): the only seeded row whose list/explain page
// reaches the cloud owner-ledger probe and then the graph-gated
// kubernetes probe.
const impactDigest = "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"

// impactFinding is one seed finding across the three read models.
type impactFinding struct {
	factID, publicID, scope, repo, cve, pkg string
	status, ecosystem, bucket               string
	score                                   int
	priorityBucket, suppression             string
	imageRef, digest                        string
	fact, support, winner                   bool
	evidence                                bool
}

// canonicalKey mirrors CanonicalFindingKeySQL for the seeded
// payload shapes (advisory, purl, product, match criteria, and
// requested range stay empty; observed version is fixed).
func (f impactFinding) canonicalKey() string {
	return strings.Join([]string{f.cve, "", f.pkg, "", "", "", "1.0.0", "", f.status, f.repo, f.digest}, "|")
}

// payload renders the finding fact/winner payload the decoders read.
func (f impactFinding) payload() string {
	p := map[string]any{
		"finding_id": f.publicID, "cve_id": f.cve, "package_id": f.pkg,
		"repository_id": f.repo, "ecosystem": f.ecosystem,
		"impact_status": f.status, "observed_version": "1.0.0",
		"match_reason":   "npm_semver_affected_range",
		"priority_score": f.score, "priority_bucket": f.priorityBucket,
		"suppression_state": f.suppression,
		"service_ids":       []string{"svc:web"}, "workload_ids": []string{"deploy/web"},
	}
	switch f.bucket {
	case "critical":
		p["cvss_score"] = 9.8
	case "high":
		p["cvss_score"] = 7.5
	case "medium":
		p["cvss_score"] = 5.4
	default:
		p["cvss_score"] = 3.1
	}
	if f.imageRef != "" {
		p["image_ref"] = f.imageRef
	}
	if f.digest != "" {
		p["subject_digest"] = f.digest
	}
	if f.evidence {
		// A finding with evidence fact ids is what makes the
		// explain authorized-evidence statement execute at all.
		p["evidence_fact_ids"] = []string{"imp-evidence-1"}
	}
	b, err := json.Marshal(p)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// impactSeedFindings is the differentiating corpus: rows served by
// every model, a legacy-only row, a winners-only row, a
// supports-only row behind an image reference, a suppressed row, a
// digest row in its own repository, and an ambiguous explain pair.
var impactSeedFindings = []impactFinding{
	{factID: "imp-f1", publicID: "finding:imp-f1", scope: "imp-repo", repo: "repo:acme/widgets", cve: "CVE-2024-0001", pkg: "npm:lodash", status: "affected_exact", ecosystem: "npm", bucket: "high", score: 90, priorityBucket: "critical", suppression: "active", fact: true, support: true, winner: true, evidence: true},
	{factID: "imp-f2", publicID: "finding:imp-f2", scope: "imp-repo", repo: "repo:acme/widgets", cve: "CVE-2024-0002", pkg: "pypi:requests", status: "possibly_affected", ecosystem: "pypi", bucket: "low", score: 40, priorityBucket: "low", suppression: "accepted_risk", fact: true, support: true, winner: true},
	{factID: "imp-f3", publicID: "finding:imp-f3", scope: "imp-repo", repo: "repo:acme/widgets", cve: "CVE-2024-0004", pkg: "npm:legacyonly", status: "affected_exact", ecosystem: "npm", bucket: "medium", score: 50, priorityBucket: "medium", suppression: "active", fact: true},
	{factID: "imp-f4", publicID: "finding:imp-f4", scope: "imp-repo", repo: "repo:acme/widgets", cve: "CVE-2024-0005", pkg: "npm:winneronly", status: "affected_exact", ecosystem: "npm", bucket: "high", score: 95, priorityBucket: "critical", suppression: "active", winner: true},
	{factID: "imp-f5", publicID: "finding:imp-f5", scope: "imp-repo2", repo: "repo:acme/gadgets", cve: "CVE-2024-0003", pkg: "npm:express", status: "affected_exact", ecosystem: "npm", bucket: "medium", score: 60, priorityBucket: "medium", suppression: "active", imageRef: "ghcr.io/acme/gadgets:1", support: true},
	{factID: "imp-f6", publicID: "finding:imp-f6", scope: "imp-repo3", repo: "repo:acme/digest-src", cve: "CVE-2024-0006", pkg: "npm:digestpkg", status: "affected_exact", ecosystem: "npm", bucket: "critical", score: 99, priorityBucket: "critical", suppression: "active", digest: impactDigest, fact: true, support: true, winner: true},
	{factID: "imp-f7", publicID: "finding:imp-f7", scope: "imp-repo2", repo: "repo:acme/gadgets", cve: "CVE-2024-0001", pkg: "npm:lodash", status: "affected_exact", ecosystem: "npm", bucket: "high", score: 85, priorityBucket: "high", suppression: "active", fact: true, support: true, winner: true},
}

// seedImpactLive plants the corpus as the fixture superuser, with
// the supports backfill complete and a fresh winners watermark.
func seedImpactLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	scope := func(id, repo string) {
		payload := fmt.Sprintf(`{"repo_id":%q,"name":%q}`, repo, strings.TrimPrefix(repo, "repo:acme/"))
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'test', $1, 'test', 'p', $2, $2, 'active', $3::jsonb)`, id, now, payload)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ($1, $2, 'scheduled', $3, $3, 'active')`, id+"-gen", id, now)
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, id, id+"-gen")
	}
	scope("imp-repo", "repo:acme/widgets")
	scope("imp-repo2", "repo:acme/gadgets")
	scope("imp-repo3", "repo:acme/digest-src")
	scope("imp-vuln", "repo:acme/widgets")
	// The evidence fact the explain found leg loads, and the
	// affected-package fact the readiness target resolution
	// resolves CVE-2024-0001 to npm:lodash through (without it the
	// consumption-key owner validation never executes).
	db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, source_confidence, observed_at, ingested_at, payload, domain_family)
VALUES ('imp-evidence-1', 'imp-repo', 'imp-repo-gen', 'vulnerability.cve', 'imp-evidence-1', 'test', 'imp-evidence-1', 'high', $1, $1, '{"cve_id":"CVE-2024-0001","source":"nvd"}'::jsonb, fact_domain_family('vulnerability.cve'))`, now)
	db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, source_confidence, observed_at, ingested_at, payload, domain_family)
VALUES ('imp-aff-1', 'imp-vuln', 'imp-vuln-gen', 'vulnerability.affected_package', 'imp-aff-1', 'test', 'imp-aff-1', 'high', $1, $1, '{"cve_id":"CVE-2024-0001","package_id":"npm://registry.npmjs.org/lodash","ecosystem":"npm","package_name":"lodash"}'::jsonb, fact_domain_family('vulnerability.affected_package'))`, now)

	db.exec(t, `ALTER TABLE fact_records DISABLE TRIGGER fact_records_reject_supply_chain_impact_finding`)
	for _, f := range impactSeedFindings {
		if f.fact {
			db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, source_confidence, observed_at, ingested_at, payload, domain_family)
VALUES ($1, $2, $3, 'reducer_supply_chain_impact_finding', $1, 'test', $1, 'high', $4, $4, $5::jsonb, fact_domain_family('reducer_supply_chain_impact_finding'))`,
				f.factID, f.scope, f.scope+"-gen", now, f.payload())
		}
		if f.support {
			db.exec(t, `INSERT INTO supply_chain_impact_finding_supports (fact_id, canonical_key, scope_id, generation_id, finding_id, has_payload_finding_id, priority_score, source_confidence, suppression_state, impact_status, ecosystem, severity_bucket, repository_id, cve_id, package_id, subject_digest, image_ref, priority_bucket, observed_version, match_reason, payload)
VALUES ($1, $2, $3, $4, $5, 1, $6, 'high', $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, '1.0.0', 'npm_semver_affected_range', $17::jsonb)`,
				f.factID, f.canonicalKey(), f.scope, f.scope+"-gen", f.publicID, f.score, f.suppression, f.status, f.ecosystem, f.bucket, f.repo, f.cve, f.pkg, f.digest, f.imageRef, f.priorityBucket, f.payload())
		}
		if f.winner {
			db.exec(t, `INSERT INTO supply_chain_impact_canonical_winners (canonical_key, winner_fact_id, winner_scope_id, finding_id, priority_score, source_count, impact_status, ecosystem, severity_bucket, repository_id, cve_id, package_id, subject_digest, image_ref, priority_bucket, observed_version, match_reason, suppression_state, service_ids, workload_ids, environments, materialized_at, payload, source_confidence)
VALUES ($1, $2, $3, $4, $5, 1, $6, $7, $8, $9, $10, $11, $12, $13, $14, '1.0.0', 'npm_semver_affected_range', $15, '["svc:web"]'::jsonb, '["deploy/web"]'::jsonb, '[]'::jsonb, $16, $17::jsonb, 'high')`,
				f.canonicalKey(), f.factID, f.scope, f.publicID, f.score, f.status, f.ecosystem, f.bucket, f.repo, f.cve, f.pkg, f.digest, f.imageRef, f.priorityBucket, f.suppression, now, f.payload())
		}
	}
	db.exec(t, `ALTER TABLE fact_records ENABLE TRIGGER fact_records_reject_supply_chain_impact_finding`)
	db.exec(t, `DELETE FROM supply_chain_impact_finding_supports_dirty`)
	db.exec(t, `INSERT INTO supply_chain_impact_finding_supports_backfill (marker_name, contract_version, completed_at) VALUES ('supply_chain_impact_finding_supports_v1', 1, now())`)
	db.exec(t, `INSERT INTO supply_chain_impact_winners_materialization (singleton, shard_id, shard_count, materialized_at) VALUES (1, 0, 1, now())`)
	// The readiness snapshot refuses (readiness_unavailable)
	// until the package-manifest consumption-key backfill marker
	// is present and its dirty fence is empty.
	db.exec(t, `INSERT INTO package_manifest_consumption_key_backfill_markers (marker_name, completed_at) VALUES ('package_manifest_consumption_keys_v2', now())`)
}

// impactLiveInputs is the differential outcome matrix. The digest
// leg wants 503 on both sides of the matrix: the page reaches the
// graph-gated kubernetes probe and neither mux carries a graph —
// the disclosed graph-tier divergence, byte-identical here.
var impactLiveInputs = []struct {
	name   string
	target string
	accept string
	want   int
}{
	{"findings repo comprehensive suppressed", "/api/v0/supply-chain/impact/findings?limit=10&profile=comprehensive&include_suppressed=true&repository_id=repo:acme/widgets", "", http.StatusOK},
	{"findings repo precise default", "/api/v0/supply-chain/impact/findings?limit=10&repository_id=repo:acme/widgets", "", http.StatusOK},
	{"findings envelope", "/api/v0/supply-chain/impact/findings?limit=10&repository_id=repo:acme/widgets", api.EnvelopeMIME, http.StatusOK},
	{"findings cve", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001", "", http.StatusOK},
	{"findings package", "/api/v0/supply-chain/impact/findings?limit=10&package_id=npm:lodash", "", http.StatusOK},
	{"findings severity scope", "/api/v0/supply-chain/impact/findings?limit=10&severity=high", "", http.StatusOK},
	{"findings priority bucket", "/api/v0/supply-chain/impact/findings?limit=10&priority_bucket=critical&repository_id=repo:acme/widgets", "", http.StatusOK},
	{"findings min score sort desc", "/api/v0/supply-chain/impact/findings?limit=10&min_priority_score=90&sort=priority_score_desc&repository_id=repo:acme/widgets", "", http.StatusOK},
	{"findings sort asc", "/api/v0/supply-chain/impact/findings?limit=10&repository_id=repo:acme/widgets&sort=priority_score_asc&include_suppressed=true&profile=comprehensive", "", http.StatusOK},
	{"findings suppression default hides", "/api/v0/supply-chain/impact/findings?limit=10&profile=comprehensive&repository_id=repo:acme/widgets", "", http.StatusOK},
	{"findings suppression state", "/api/v0/supply-chain/impact/findings?limit=10&profile=comprehensive&repository_id=repo:acme/widgets&suppression_state=accepted_risk&include_suppressed=true", "", http.StatusOK},
	{"findings suppression active", "/api/v0/supply-chain/impact/findings?limit=10&profile=comprehensive&repository_id=repo:acme/widgets&suppression_state=active", "", http.StatusOK},
	{"findings image supports-only", "/api/v0/supply-chain/impact/findings?limit=10&image_ref=ghcr.io/acme/gadgets:1", "", http.StatusOK},
	{"findings digest graph leg", "/api/v0/supply-chain/impact/findings?limit=10&subject_digest=" + url.QueryEscape(impactDigest), "", http.StatusServiceUnavailable},
	{"findings service runtime filter", "/api/v0/supply-chain/impact/findings?limit=10&service_id=svc:web", "", http.StatusOK},
	{"findings unknown cve", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-9999-9999", "", http.StatusOK},
	{"findings page one", "/api/v0/supply-chain/impact/findings?limit=1&profile=comprehensive&include_suppressed=true&repository_id=repo:acme/widgets", "", http.StatusOK},
	{"findings missing limit", "/api/v0/supply-chain/impact/findings?cve_id=CVE-2024-0001", "", http.StatusBadRequest},
	{"findings no scope", "/api/v0/supply-chain/impact/findings?limit=10", "", http.StatusBadRequest},
	{"findings bad suppression", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001&suppression_state=snoozed", "", http.StatusBadRequest},
	{"findings trailing slash", "/api/v0/supply-chain/impact/findings/?limit=10&cve_id=CVE-2024-0001", "", http.StatusNotFound},
	{"count all", "/api/v0/supply-chain/impact/findings/count", "", http.StatusOK},
	{"count repo", "/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets", "", http.StatusOK},
	{"count suppression", "/api/v0/supply-chain/impact/findings/count?suppression_state=accepted_risk&include_suppressed=true", "", http.StatusOK},
	{"count envelope", "/api/v0/supply-chain/impact/findings/count", api.EnvelopeMIME, http.StatusOK},
	{"count bad bucket", "/api/v0/supply-chain/impact/findings/count?priority_bucket=urgent", "", http.StatusBadRequest},
	{"inventory severity", "/api/v0/supply-chain/impact/inventory?group_by=severity", "", http.StatusOK},
	{"inventory repository", "/api/v0/supply-chain/impact/inventory?group_by=repository_id", "", http.StatusOK},
	{"inventory status default", "/api/v0/supply-chain/impact/inventory", "", http.StatusOK},
	// The grouped store serves only with the winners gate on
	// (grouped_inventory_postgres.go refuses gate-off calls); the
	// matrix modes run gate-off, so these want the 503 both sides
	// serve. The gate-on 200 shapes run in the gate matrix.
	{"inventory grouped service gate off", "/api/v0/supply-chain/impact/inventory?group_by=service_id", "", http.StatusServiceUnavailable},
	{"inventory grouped workload gate off", "/api/v0/supply-chain/impact/inventory?group_by=workload_id", "", http.StatusServiceUnavailable},
	{"inventory grouped environment gate off", "/api/v0/supply-chain/impact/inventory?group_by=environment", "", http.StatusServiceUnavailable},
	{"inventory grouped envelope gate off", "/api/v0/supply-chain/impact/inventory?group_by=service_id", api.EnvelopeMIME, http.StatusServiceUnavailable},
	{"inventory paged", "/api/v0/supply-chain/impact/inventory?group_by=repository_id&limit=1&offset=1", "", http.StatusOK},
	{"inventory grouped cve", "/api/v0/supply-chain/impact/inventory?group_by=cve_id", "", http.StatusOK},
	{"inventory bad group", "/api/v0/supply-chain/impact/inventory?group_by=bogus_dim", "", http.StatusBadRequest},
	{"explain found by id", "/api/v0/supply-chain/impact/explain?finding_id=" + url.QueryEscape("finding:imp-f1"), "", http.StatusOK},
	{"explain found scoped", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&package_id=npm:lodash&repository_id=repo:acme/widgets", "", http.StatusOK},
	{"explain envelope", "/api/v0/supply-chain/impact/explain?finding_id=" + url.QueryEscape("finding:imp-f1"), api.EnvelopeMIME, http.StatusOK},
	{"explain no evidence", "/api/v0/supply-chain/impact/explain?cve_id=CVE-9999-9999&package_id=npm:nope", "", http.StatusOK},
	{"explain ambiguous", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&package_id=npm:lodash", "", http.StatusOK},
	{"explain cve only 400", "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001", "", http.StatusBadRequest},
	{"explain no scope 400", "/api/v0/supply-chain/impact/explain", "", http.StatusBadRequest},
	{"scanner contract", "/api/v0/supply-chain/vulnerability-scanner/contract", "", http.StatusOK},
	{"advisory catalog still local", "/api/v0/supply-chain/advisories?limit=10", "", http.StatusOK},
}

// impactServeConcurrency bounds the in-flight serves one leg
// runs. Legs stay sequential — bootRetireLane resolves its
// environment with t.Setenv, which forbids parallel legs — but a
// booted handler serves independent inputs concurrently, so the
// per-serve plan cost under auto/custom plan cache modes
// overlaps across backends instead of stacking per input.
const impactServeConcurrency = 8

// impactWidePoolEnv is supplyLiveEnv with a wider reader pool
// for the parity legs, which serve their inputs concurrently:
// at the production-default width (2) the pool would serialize
// the planning those serves exist to overlap. Pool width
// changes no answer byte (the plan-cache mode under test rides
// the DSN, applied per connection), and the legs that prove
// default-pool shapes — read-models-not-ready, grant revoked,
// negative probe, store down, off rollback — keep the narrow
// supplyLiveEnv.
func impactWidePoolEnv(db *retireLiveDB, reader liveRole, mode string, gates map[string]string) map[string]string {
	env := supplyLiveEnv(db.roleDSN(reader, mode), gates)
	env[supplyread.MaxConnsEnv] = "8"
	return env
}

// serveImpactConcurrent serves each target against handler with
// bounded concurrency and returns one recorder per target, in
// order. Assertions stay with the caller, after every serve has
// finished, so parity outcomes are unchanged.
func serveImpactConcurrent(handler http.Handler, targets []string, accepts []string) []*httptest.ResponseRecorder {
	out := make([]*httptest.ResponseRecorder, len(targets))
	sem := make(chan struct{}, impactServeConcurrency)
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			accept := ""
			if accepts != nil {
				accept = accepts[i]
			}
			out[i] = bootScannerIdentical(handler, "key", target, accept)
		}()
	}
	wg.Wait()
	return out
}

// impactMatrixReference serves the matrix inputs against the
// owner-backed reference once. The seed does not change between
// plan-mode legs and the reference pool's mode never varies, so
// every leg's reference answers are these bytes; re-serving them
// per leg only repeated the plan cost the parity compares
// against. Each leg still checks every status and byte.
func impactMatrixReference(reference http.Handler) []*httptest.ResponseRecorder {
	targets := make([]string, len(impactLiveInputs))
	accepts := make([]string, len(impactLiveInputs))
	for i, in := range impactLiveInputs {
		targets[i], accepts[i] = in.target, in.accept
	}
	return serveImpactConcurrent(reference, targets, accepts)
}

// requireImpactMatrix boots the real build() over the reader role
// in mode under gates and requires byte parity with the
// owner-backed reference mux on every matrix input. wants holds
// the reference answers (impactMatrixReference); reference itself
// stays for the keyset second page, whose target derives from
// this leg's own first page.
func requireImpactMatrix(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, wants []*httptest.ResponseRecorder, mode string, gates map[string]string) {
	t.Helper()
	b, logs := bootRetireLane(t, impactWidePoolEnv(db, reader, mode, gates))
	if !strings.Contains(logs.String(), `"store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	targets := make([]string, len(impactLiveInputs))
	accepts := make([]string, len(impactLiveInputs))
	for i, in := range impactLiveInputs {
		targets[i], accepts[i] = in.target, in.accept
	}
	gots := serveImpactConcurrent(b.handler, targets, accepts)
	for i, in := range impactLiveInputs {
		want := wants[i]
		if want.Code != in.want {
			t.Errorf("%s: reference status = %d %q, want %d (seed or matrix drift)", in.name, want.Code, want.Body.String(), in.want)
			continue
		}
		assertBootScannerParity(t, mode+" "+in.name, gots[i], want, skip)
	}
	// Non-vacuous data anchors, the explain outcome shapes, and the
	// keyset second page.
	anchors := serveImpactConcurrent(b.handler, []string{
		"/api/v0/supply-chain/impact/findings?limit=10&repository_id=repo:acme/widgets",
		"/api/v0/supply-chain/impact/explain?cve_id=CVE-9999-9999&package_id=npm:nope",
		"/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&package_id=npm:lodash",
		"/api/v0/supply-chain/impact/findings?limit=1&profile=comprehensive&include_suppressed=true&repository_id=repo:acme/widgets",
	}, nil)
	if rec := anchors[0]; !strings.Contains(rec.Body.String(), "CVE-2024-0001") {
		t.Errorf("findings body lacks the seeded CVE: %s", rec.Body.String())
	}
	if rec := anchors[1]; !strings.Contains(rec.Body.String(), `"no_finding"`) {
		t.Errorf("explain no-evidence body lacks the no_finding outcome: %s", rec.Body.String())
	}
	if rec := anchors[2]; !strings.Contains(rec.Body.String(), `"ambiguous_scope"`) {
		t.Errorf("explain ambiguous body lacks the ambiguous_scope outcome: %s", rec.Body.String())
	}
	pageOne := anchors[3]
	cursor := impactAfterFindingID(pageOne.Body.String())
	if cursor == "" {
		t.Fatalf("findings page one carries no after_finding_id cursor: %s", pageOne.Body.String())
	}
	pageTwo := "/api/v0/supply-chain/impact/findings?limit=1&profile=comprehensive&include_suppressed=true&repository_id=repo:acme/widgets&after_finding_id=" + url.QueryEscape(cursor)
	got := bootScannerIdentical(b.handler, "key", pageTwo, "")
	want := bootScannerIdentical(reference, "key", pageTwo, "")
	assertBootScannerParity(t, mode+" findings page two", got, want, skip)
	if got.Code != http.StatusOK || strings.Contains(got.Body.String(), cursor) && strings.Count(got.Body.String(), `"finding_id"`) == 0 {
		t.Errorf("findings page two = %d %s", got.Code, got.Body.String())
	}
}

// impactAfterFindingID extracts the after_finding_id cursor.
func impactAfterFindingID(body string) string {
	const marker = `"after_finding_id":"`
	_, rest, ok := strings.Cut(body, marker)
	if !ok {
		return ""
	}
	key, _, _ := strings.Cut(rest, `"`)
	return key
}

// TestSupplyChainImpactLive is the #300-#303 live proof through
// the real build(). It needs ESHU_TEST_PG_DSN naming a superuser
// on a throwaway cluster; the live-postgres-supplychain-impact CI
// job runs it alone and fails on a skip.
func TestSupplyChainImpactLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the supply-chain impact proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest := supplyread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "sci", slices.Concat(manifest, probeRows))
	seedImpactLive(t, db)
	// Pin the winners watermark an hour ahead, as the necessity
	// sweep does: the reference answers below are served once for
	// every leg, so the freshness window must not lapse between
	// that serve and a later leg's dest serves on a slow runner.
	db.exec(t, `UPDATE supply_chain_impact_winners_materialization SET materialized_at = now() + interval '1 hour'`)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	// The base impactLiveInputs matrix tests the legacy gate-off path
	// (grouped inventory answers 503); under go/coreserve v0.9.4 unset
	// ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ defaults to ON, so pass an
	// explicit "false" here.
	legacyGates := map[string]string{supplyChainWinnersGateEnv: "false"}
	reference := supplyReferenceMux(t, ownerDB, legacyGates)
	matrixWants := impactMatrixReference(reference)
	// The gate reference answers depend on the gates alone (the
	// owner pool's plan mode never varies), so serve each combo
	// once for its two plan-mode legs.
	gateWants := map[string][]*httptest.ResponseRecorder{}
	for _, combo := range supplyGateCombos() {
		gateWants[combo.name] = impactGateReference(supplyReferenceMux(t, ownerDB, combo.gates))
	}
	defaultGateWants := impactGateReference(supplyReferenceMux(t, ownerDB, nil))

	for _, mode := range []string{"auto", "force_custom_plan", "force_generic_plan"} {
		t.Run("matrix/"+mode, func(t *testing.T) {
			requireImpactMatrix(t, db, reader, reference, matrixWants, mode, legacyGates)
		})
	}
	for _, mode := range []string{"auto", "force_generic_plan"} {
		for _, combo := range supplyGateCombos() {
			t.Run("gates/"+mode+"/"+combo.name, func(t *testing.T) {
				requireImpactGateMatrix(t, db, reader, gateWants[combo.name], combo.gates, mode)
			})
		}
	}
	t.Run("gates/auto/default_unset_winners_on", func(t *testing.T) {
		requireImpactGateMatrix(t, db, reader, defaultGateWants, nil, "auto")
	})
	t.Run("gates/cross-gate inequality", func(t *testing.T) {
		requireImpactGateInequalities(t, db, reader)
	})
	t.Run("suppression outcomes", func(t *testing.T) {
		requireImpactSuppressionOutcomes(t, db, reader)
	})
	t.Run("read models not ready", func(t *testing.T) {
		requireImpactNotReady(t, db, reader, ownerDB)
	})
	t.Run("least privilege", func(t *testing.T) {
		requireImpactLeastPrivilege(t, db, reader)
	})
	t.Run("negative grant probe", func(t *testing.T) {
		short := withoutColumn(manifest, "supply_chain_impact_canonical_winners", coreserve.AdminMutationPrivilegeSelect, "payload")
		weak := db.createLoginRole(t, "siw", slices.Concat(short, probeRows))
		b, _ := bootRetireLane(t, supplyLiveEnv(db.roleDSN(weak, "auto"), nil))
		if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
			t.Errorf("scanner with a short role = %d, want the local 200", rec.Code)
		}
		for _, target := range impactTargetsLive() {
			if rec := bootScannerIdentical(b.handler, "key", target, ""); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s with a short role = %d %q, want the local 503", target, rec.Code, rec.Body.String())
			}
		}
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireImpactGrantRevoked(t, db, reader)
	})
	t.Run("store down", func(t *testing.T) {
		dead := supplyLiveEnv("postgres://supply_role:pw@127.0.0.1:1/eshu?sslmode=disable", nil)
		b, _ := bootRetireLane(t, dead)
		if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
			t.Errorf("scanner with a dead store = %d, want the local 200", rec.Code)
		}
		if rec := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/impact/findings/count", ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("count with a dead store = %d %q, want the local 503", rec.Code, rec.Body.String())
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
		for _, target := range impactTargetsLive() {
			got := bootScannerIdentical(b.handler, "key", target, "")
			if got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), "unconfigured") || coreHits.Load() != 0 {
				t.Errorf("OFF %s = %d %s with core hits %d, want fail-closed 503 unconfigured / 0", target, got.Code, got.Body.String(), coreHits.Load())
			}
		}
	})
	// The column necessity sweep runs as its own top-level live
	// test (TestSupplyChainImpactColumnNecessityLive): at 235
	// swept columns it outlives this fixture's deadline.
}

// impactTargetsLive is the four L-IMPACT routes with data args.
func impactTargetsLive() []string {
	return []string{
		"/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001",
		"/api/v0/supply-chain/impact/findings/count?cve_id=CVE-2024-0001",
		"/api/v0/supply-chain/impact/inventory?group_by=severity",
		"/api/v0/supply-chain/impact/explain?finding_id=" + url.QueryEscape("finding:imp-f1"),
	}
}

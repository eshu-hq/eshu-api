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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

const (
	sbomDigestA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	sbomDigestB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	sbomDigestC = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	// sbomDigestD has a container-image support but no attachment:
	// visible only through the missing-evidence leg.
	sbomDigestD = "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	sbomBase    = "/api/v0/supply-chain/sbom-attestations/attachments"
)

// seedSBOMLive plants three attachment facts with distinct
// status/kind/digest buckets, one support-only digest for the
// missing-evidence leg, a repository catalog scope, and an enabled
// sbom_attestation collector for readiness.
func seedSBOMLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	scope := func(id, payload string) {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, 'repository', 'test', $1, 'test', 'p', $2, $2, 'active', $3::jsonb)`, id, now, payload)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ($1, $2, 'scheduled', $3, $3, 'active')`, id+"-gen", id, now)
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, id, id+"-gen")
	}
	scope("sbom-scope", `{}`)
	scope("sbom-catalog", `{"repo_id":"repo:acme/app-src","name":"app-src"}`)
	scope("sbom-supports", `{}`)

	fact := func(id, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, source_confidence, observed_at, ingested_at, payload)
VALUES ($1, 'sbom-scope', 'sbom-scope-gen', 'reducer_sbom_attestation_attachment', $1, 'test', $1, 'high', $2, $2, $3::jsonb)`, id, now, payload)
	}
	fact("sbom-att-a", fmt.Sprintf(`{"subject_digest":%q,"document_id":"doc-1","document_digest":"sha256:doc1","attachment_status":"attached_verified","artifact_kind":"sbom","repository_ids":["repo:acme/app-src"],"workload_ids":["deploy/web"],"service_ids":["svc:web"],"canonical_writes":1}`, sbomDigestA))
	fact("sbom-att-b", fmt.Sprintf(`{"subject_digest":%q,"document_id":"doc-2","document_digest":"sha256:doc2","attachment_status":"attached_parse_only","artifact_kind":"attestation","repository_ids":["repo:acme/app-src"],"workload_ids":["deploy/web"],"service_ids":["svc:web"],"canonical_writes":0}`, sbomDigestB))
	fact("sbom-att-c", fmt.Sprintf(`{"subject_digest":%q,"document_id":"doc-3","document_digest":"sha256:doc3","attachment_status":"attached_verified","artifact_kind":"sbom","repository_ids":["repo:acme/other"],"workload_ids":["deploy/api"],"service_ids":["svc:api"],"canonical_writes":1}`, sbomDigestC))

	setID := "31"
	db.exec(t, `INSERT INTO container_image_identity_support_sets (set_id, scope_id, content_hash, support_count)
VALUES (decode(repeat($1, 32), 'hex'), 'sbom-supports', decode(repeat($1, 32), 'hex'), 1)`, setID)
	db.exec(t, `INSERT INTO container_image_identity_supports (set_id, digest, support_id, image_ref, repository_id, outcome, identity_strength, source_revision, canonical_writes, source_repository_ids, workload_ids, service_ids, source_layers, evidence_fact_ids)
VALUES (decode(repeat($1, 32), 'hex'), $2, decode(repeat('41', 32), 'hex'), $3, 'ghcr.io/acme/app', 'exact_digest', 'explicit_digest', 'rev-1', 1, ARRAY['repo:acme/app-src'], ARRAY['deploy/web'], ARRAY['svc:web'], ARRAY['observed_resource'], ARRAY['oci-manifest'])`,
		setID, sbomDigestD, "ghcr.io/acme/app@"+sbomDigestD)
	db.exec(t, `UPDATE container_image_identity_scope_state
SET active_set_id = decode(repeat($1, 32), 'hex'), last_set_id = decode(repeat($1, 32), 'hex'), last_set_hash = decode(repeat($1, 32), 'hex'),
    source_system = 'test', collector_kind = 'test', source_confidence = 'high', source_fact_key = 'intent:sbom-live', observed_at = $2, ingested_at = $2
WHERE scope_id = 'sbom-supports' AND active_generation_id = 'sbom-supports-gen'`, setID, now)

	db.exec(t, `INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, bootstrap, claims_enabled, configuration, last_observed_at, deactivated_at, created_at, updated_at)
VALUES ('sbom-coll', 'sbom_attestation', 'scheduled', TRUE, FALSE, FALSE, '{"secret":"never-read"}'::jsonb, $1, NULL, $1, $1)`, now)
}

var sbomLiveInputs = []struct {
	name   string
	target string
	accept string
	want   int
}{
	{"list subject a", sbomBase + "?limit=10&subject_digest=" + sbomDigestA, "", http.StatusOK},
	{"list envelope", sbomBase + "?limit=10&subject_digest=" + sbomDigestA, api.EnvelopeMIME, http.StatusOK},
	{"list digest alias", sbomBase + "?limit=10&digest=" + sbomDigestB, "", http.StatusOK},
	{"list document", sbomBase + "?limit=10&document_id=doc-2", "", http.StatusOK},
	{"list document digest", sbomBase + "?limit=10&document_digest=sha256:doc3", "", http.StatusOK},
	{"list repository id", sbomBase + "?limit=10&repository_id=repo:acme/app-src", "", http.StatusOK},
	{"list repository name", sbomBase + "?limit=10&repository_id=app-src", "", http.StatusOK},
	{"list workload", sbomBase + "?limit=10&workload_id=deploy/web", "", http.StatusOK},
	{"list service", sbomBase + "?limit=10&service_id=svc:api", "", http.StatusOK},
	{"list unknown workload", sbomBase + "?limit=10&workload_id=deploy/nope", "", http.StatusOK},
	{"list status kind", sbomBase + "?limit=10&repository_id=repo:acme/app-src&attachment_status=attached_verified&artifact_kind=sbom", "", http.StatusOK},
	{"list page one", sbomBase + "?limit=1&repository_id=repo:acme/app-src", "", http.StatusOK},
	{"list missing limit", sbomBase + "?subject_digest=" + sbomDigestA, "", http.StatusBadRequest},
	{"list no scope", sbomBase + "?limit=10", "", http.StatusBadRequest},
	{"list trailing slash", sbomBase + "/?limit=10&subject_digest=" + sbomDigestA, "", http.StatusNotFound},
	{"count all", sbomBase + "/count", "", http.StatusOK},
	{"count envelope", sbomBase + "/count", api.EnvelopeMIME, http.StatusOK},
	{"count repository", sbomBase + "/count?repository_id=repo:acme/app-src", "", http.StatusOK},
	{"count status", sbomBase + "/count?attachment_status=attached_verified", "", http.StatusOK},
	{"count bad status", sbomBase + "/count?attachment_status=nope", "", http.StatusBadRequest},
	{"count bad kind", sbomBase + "/count?artifact_kind=nope", "", http.StatusBadRequest},
	{"inventory default", sbomBase + "/inventory", "", http.StatusOK},
	{"inventory kind", sbomBase + "/inventory?group_by=artifact_kind", "", http.StatusOK},
	{"inventory digest", sbomBase + "/inventory?group_by=subject_digest", "", http.StatusOK},
	{"inventory envelope", sbomBase + "/inventory?group_by=artifact_kind", api.EnvelopeMIME, http.StatusOK},
	{"inventory scoped", sbomBase + "/inventory?group_by=attachment_status&repository_id=repo:acme/app-src", "", http.StatusOK},
	{"inventory paged", sbomBase + "/inventory?group_by=subject_digest&limit=1&offset=1", "", http.StatusOK},
	{"inventory bad group", sbomBase + "/inventory?group_by=document_id", "", http.StatusBadRequest},
	{"inventory bad limit", sbomBase + "/inventory?limit=abc", "", http.StatusBadRequest},
	{"scanner contract", "/api/v0/supply-chain/vulnerability-scanner/contract", "", http.StatusOK},
	{"container still local", "/api/v0/supply-chain/container-images/identities/count", "", http.StatusOK},
}

func requireSBOMMatrix(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, mode string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, mode), nil))
	if !strings.Contains(logs.String(), `"msg":"supply-chain compute lane wired","flag":"ESHU_API_SUPPLY_CHAIN_COMPUTE","store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, in := range sbomLiveInputs {
		want := bootScannerIdentical(reference, "key", in.target, in.accept)
		if want.Code != in.want {
			t.Errorf("%s: reference status = %d %q, want %d (seed or matrix drift)", in.name, want.Code, want.Body.String(), in.want)
			continue
		}
		got := bootScannerIdentical(b.handler, "key", in.target, in.accept)
		assertBootScannerParity(t, mode+" "+in.name, got, want, skip)
	}
	// Non-vacuous legs.
	listA := bootScannerIdentical(b.handler, "key", sbomBase+"?limit=10&subject_digest="+sbomDigestA, "")
	if !strings.Contains(listA.Body.String(), "sbom-att-a") || !strings.Contains(listA.Body.String(), `"count":1`) {
		t.Errorf("list A = %s, want att-a only", listA.Body.String())
	}
	// Missing-evidence: digest D has an image but no attachment.
	byRepo := bootScannerIdentical(b.handler, "key", sbomBase+"?limit=10&repository_id=repo:acme/app-src", "")
	if !strings.Contains(byRepo.Body.String(), "image_to_sbom_evidence_missing") {
		t.Errorf("list by repo missing-evidence = %s, want image_to_sbom_evidence_missing (digest D leg)", byRepo.Body.String())
	}
	// The count runs the same view-backed probe, so the anchored
	// count carries the same gap class.
	countByRepo := bootScannerIdentical(b.handler, "key", sbomBase+"/count?repository_id=repo:acme/app-src", "")
	if !strings.Contains(countByRepo.Body.String(), "image_to_sbom_evidence_missing") {
		t.Errorf("count by repo missing-evidence = %s, want image_to_sbom_evidence_missing (digest D leg)", countByRepo.Body.String())
	}
	unknown := bootScannerIdentical(b.handler, "key", sbomBase+"?limit=10&workload_id=deploy/nope", "")
	if !strings.Contains(unknown.Body.String(), "workload_to_image_evidence_missing") {
		t.Errorf("unknown workload = %s, want workload_to_image_evidence_missing", unknown.Body.String())
	}
	countAll := bootScannerIdentical(b.handler, "key", sbomBase+"/count", "")
	if !strings.Contains(countAll.Body.String(), `"total_attachments":3`) {
		t.Errorf("count all = %s, want 3", countAll.Body.String())
	}
	invStatus := bootScannerIdentical(b.handler, "key", sbomBase+"/inventory?group_by=attachment_status", "")
	invKind := bootScannerIdentical(b.handler, "key", sbomBase+"/inventory?group_by=artifact_kind", "")
	invDigest := bootScannerIdentical(b.handler, "key", sbomBase+"/inventory?group_by=subject_digest", "")
	if invStatus.Body.String() == invKind.Body.String() || invKind.Body.String() == invDigest.Body.String() {
		t.Errorf("inventory buckets not distinct per dimension:\nstatus=%s\nkind=%s\ndigest=%s", invStatus.Body.String(), invKind.Body.String(), invDigest.Body.String())
	}
	empty := bootScannerIdentical(b.handler, "key", sbomBase+"?limit=10&subject_digest=sha256:ffff", "")
	if !strings.Contains(empty.Body.String(), "collector_readiness") || strings.Contains(empty.Body.String(), "readiness_unavailable") {
		t.Errorf("empty page readiness = %s", empty.Body.String())
	}
	// Keyset page two.
	pageOne := bootScannerIdentical(b.handler, "key", sbomBase+"?limit=1&repository_id=repo:acme/app-src", "")
	cursor := sbomAfterID(pageOne.Body.String())
	if cursor == "" {
		t.Fatalf("page one carries no cursor: %s", pageOne.Body.String())
	}
	pageTwo := sbomBase + "?limit=1&repository_id=repo:acme/app-src&after_attachment_id=" + url.QueryEscape(cursor)
	got := bootScannerIdentical(b.handler, "key", pageTwo, "")
	want := bootScannerIdentical(reference, "key", pageTwo, "")
	assertBootScannerParity(t, mode+" list page two", got, want, skip)
	if got.Code != http.StatusOK || strings.Contains(got.Body.String(), `"count":0`) {
		t.Errorf("page two = %d %s", got.Code, got.Body.String())
	}
}

func sbomAfterID(body string) string {
	const marker = `"after_attachment_id":"`
	_, rest, ok := strings.Cut(body, marker)
	if !ok {
		return ""
	}
	key, _, _ := strings.Cut(rest, `"`)
	return key
}

func sbomTargetsLive() []string {
	return []string{
		sbomBase + "?limit=10&subject_digest=" + sbomDigestA,
		sbomBase + "/count",
		sbomBase + "/count?repository_id=repo:acme/app-src",
		sbomBase + "/inventory?group_by=artifact_kind",
	}
}

// TestSupplyChainSBOMLive is the #304/#305/#306 live proof: a role
// holding only the as-is supplyread manifest (zero new columns for
// this leaf) must answer byte-identically to the owner-backed mux;
// dropping any of three representative already-granted columns the
// SBOM SQL reads must degrade the SBOM legs.
func TestSupplyChainSBOMLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the supply-chain SBOM proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() { t.Logf("TestSupplyChainSBOMLive wall: %s", time.Since(start).Round(time.Millisecond)) })
	db := newRetireLiveDB(t, base)
	manifest := supplyread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "sbm", slices.Concat(manifest, probeRows))
	seedSBOMLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	for _, mode := range []string{"auto", "force_generic_plan"} {
		t.Run("matrix/"+mode, func(t *testing.T) { requireSBOMMatrix(t, db, reader, reference, mode) })
	}
	t.Run("least privilege", func(t *testing.T) { requireSBOMLeastPrivilege(t, db, reader) })
	t.Run("column necessity", func(t *testing.T) {
		for _, drop := range []struct{ table, column string }{
			{"fact_records", "payload"},
			{"fact_records", "source_confidence"},
			{"container_image_identity_current_supports", "digest"},
		} {
			short := withoutColumn(manifest, drop.table, coreserve.AdminMutationPrivilegeSelect, drop.column)
			weak := db.createLoginRole(t, "sbw", slices.Concat(short, probeRows))
			core := screamingCore(t)
			b, _ := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(weak, "auto"), nil))
			if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
				t.Errorf("drop %s.%s: scanner = %d, want 200", drop.table, drop.column, rec.Code)
			}
			for _, target := range sbomTargetsLive() {
				if rec := bootScannerIdentical(b.handler, "key", target, ""); rec.Code != http.StatusServiceUnavailable {
					t.Errorf("drop %s.%s: %s = %d %q, want local 503 (probe must refuse store-ready)", drop.table, drop.column, target, rec.Code, rec.Body.String())
				}
			}
			core.Close()
		}
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		core := screamingCore(t)
		defer core.Close()
		b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), nil))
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
		for _, target := range sbomTargetsLive() {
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
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, supplyLiveEnv("postgres://supply_role:pw@127.0.0.1:1/eshu?sslmode=disable", nil))
		if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
			t.Errorf("scanner dead store = %d, want 200", rec.Code)
		}
		if rec := bootScannerIdentical(b.handler, "key", sbomBase+"/count", ""); rec.Code != http.StatusServiceUnavailable {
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
		env := supplyLiveEnv(db.roleDSN(reader, "auto"), nil)
		env[api.SupplyChainComputeEnvVar] = ""
		b, _ := bootRetireLane(t, core.URL, env)
		if b.supplyChainReader.db != nil || slices.Contains(closerNames(b), supplyChainReadPoolCloser) {
			t.Fatal("flag off opened the reader pool")
		}
		for i, target := range sbomTargetsLive() {
			got := bootScannerIdentical(b.handler, "key", target, "")
			if got.Code != http.StatusOK || got.Body.String() != `{"relayed":true}` || coreHits.Load() != int64(i+1) {
				t.Errorf("OFF %s = %d %s hits %d", target, got.Code, got.Body.String(), coreHits.Load())
			}
		}
	})
}

func requireSBOMLeastPrivilege(t *testing.T, db *retireLiveDB, r liveRole) {
	t.Helper()
	granted := []string{
		`SELECT fact_id, source_confidence, payload, scope_id, generation_id, fact_kind, is_tombstone FROM fact_records`,
		`SELECT scope_id, active_generation_id FROM ingestion_scopes`,
		`SELECT scope_id, generation_id, status FROM scope_generations`,
		`SELECT digest, canonical_writes, outcome, source_repository_ids, workload_ids, service_ids FROM container_image_identity_current_supports`,
		`SELECT collector_kind, enabled, deactivated_at FROM collector_instances`,
	}
	denied := []string{
		`SELECT stable_fact_key FROM fact_records`,
		`SELECT collector_kind FROM ingestion_scopes`,
		`SELECT trigger_kind FROM scope_generations`,
		`SELECT mode FROM collector_instances`,
		`SELECT * FROM fact_records`,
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

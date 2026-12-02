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

// Seeded digests. A rides the supports arm of the current view with
// two supports in different OCI repositories; C rides the same arm
// as the pagination sibling; B rides only the legacy-fact arm, so
// each arm's grants are proven by a row no other path can serve.
const (
	containerDigestA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	containerDigestB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	containerDigestC = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
)

// seedContainerLive plants the L-CIMG matrix as the fixture
// superuser, following core's own V3 query seed shape
// (container_image_identity_v3_postgres_live_test.go at the pin):
//
//   - digest A: two supports in one active set — app
//     (exact_digest, explicit_digest) and sidecar (tag_resolved) —
//     so the list folds them into one canonical identity, the
//     count totals one distinct digest, and the repository
//     inventory counts the digest once per repository: the
//     canonical and per-repository aggregate paths differentiate.
//   - digest C: one exact_digest app support, the keyset sibling.
//   - digest B: a legacy reducer_container_image_identity fact in
//     a scope whose state has no active set, visible only through
//     the view's fact_records arm.
//   - an enabled oci_registry collector instance, so an empty list
//     page's readiness probe answers ready (a missing
//     collector_instances grant would answer unavailable instead).
//   - a repository catalog scope naming repo:acme/app-src, so the
//     source_repository_id selector resolves by id and by name.
func seedContainerLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	scope := func(id, kind, payload string) {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'test', $1, 'test', 'p', $3, $3, 'active', $4::jsonb)`, id, kind, now, payload)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ($1, $2, 'scheduled', $3, $3, 'active')`, id+"-gen", id, now)
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $2 WHERE scope_id = $1`, id, id+"-gen")
	}
	scope("ci-supports", "repository", `{}`)
	scope("ci-legacy", "repository", `{}`)
	scope("ci-catalog", "repository", `{"repo_id":"repo:acme/app-src","name":"app-src"}`)

	setID := "11"
	db.exec(t, `INSERT INTO container_image_identity_support_sets (set_id, scope_id, content_hash, support_count)
VALUES (decode(repeat($1, 32), 'hex'), 'ci-supports', decode(repeat($1, 32), 'hex'), 3)`, setID)
	support := func(supportByte, digest, imageRef, repo, outcome, strength string, sourceRepos []string) {
		db.exec(t, `INSERT INTO container_image_identity_supports (set_id, digest, support_id, image_ref, repository_id, outcome, identity_strength, source_revision, canonical_writes, source_repository_ids, workload_ids, service_ids, source_layers, evidence_fact_ids)
VALUES (decode(repeat($1, 32), 'hex'), $2, decode(repeat($3, 32), 'hex'), $4, $5, $6, $7, 'rev-1', 1, $8::text[], ARRAY['deploy/web'], ARRAY['svc:web'], ARRAY['observed_resource'], ARRAY['oci-manifest'])`,
			setID, digest, supportByte, imageRef, repo, outcome, strength, "{"+strings.Join(sourceRepos, ",")+"}")
	}
	support("21", containerDigestA, "ghcr.io/acme/app@"+containerDigestA, "ghcr.io/acme/app", "exact_digest", "explicit_digest", []string{"repo:acme/app-src"})
	support("22", containerDigestA, "ghcr.io/acme/sidecar@"+containerDigestA, "ghcr.io/acme/sidecar", "tag_resolved", "tag_observation_with_digest", []string{"repo:acme/app-src"})
	support("23", containerDigestC, "ghcr.io/acme/app@"+containerDigestC, "ghcr.io/acme/app", "exact_digest", "immutable_digest", []string{"repo:acme/app-src"})
	db.exec(t, `UPDATE container_image_identity_scope_state
SET active_set_id = decode(repeat($1, 32), 'hex'), last_set_id = decode(repeat($1, 32), 'hex'), last_set_hash = decode(repeat($1, 32), 'hex'),
    source_system = 'test', collector_kind = 'test', source_confidence = 'high', source_fact_key = 'intent:ci-live', observed_at = $2, ingested_at = $2
WHERE scope_id = 'ci-supports' AND active_generation_id = 'ci-supports-gen'`, setID, now)

	db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, observed_at, ingested_at, payload)
VALUES ('ci-fact-b', 'ci-legacy', 'ci-legacy-gen', 'reducer_container_image_identity', 'ci-fact-b', 'test', 'ci-fact-b', $1, $1, $2::jsonb)`,
		now, fmt.Sprintf(`{"digest":%q,"image_ref":"ghcr.io/acme/legacy@%s","repository_id":"ghcr.io/acme/legacy","outcome":"tag_resolved","identity_strength":"tag_observation_with_digest","source_repository_ids":["repo:acme/legacy-src"],"workload_ids":["deploy/legacy"],"service_ids":["svc:legacy"],"canonical_writes":1}`, containerDigestB, containerDigestB))

	db.exec(t, `INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, bootstrap, claims_enabled, configuration, last_observed_at, deactivated_at, created_at, updated_at)
VALUES ('ci-oci', 'oci_registry', 'scheduled', TRUE, FALSE, FALSE, '{"secret":"never-read"}'::jsonb, $1, NULL, $1, $1)`, now)
}

// containerLiveInputs is the differential outcome matrix.
var containerLiveInputs = []struct {
	name   string
	target string
	accept string
	want   int
}{
	{"list digest a", "/api/v0/supply-chain/container-images/identities?limit=10&digest=" + containerDigestA, "", http.StatusOK},
	{"list envelope", "/api/v0/supply-chain/container-images/identities?limit=10&digest=" + containerDigestA, api.EnvelopeMIME, http.StatusOK},
	{"list legacy digest b", "/api/v0/supply-chain/container-images/identities?limit=10&digest=" + containerDigestB, "", http.StatusOK},
	{"list unknown digest", "/api/v0/supply-chain/container-images/identities?limit=10&digest=sha256:ffff", "", http.StatusOK},
	{"list image ref", "/api/v0/supply-chain/container-images/identities?limit=10&image_ref=ghcr.io/acme/app@" + containerDigestA, "", http.StatusOK},
	{"list repository app", "/api/v0/supply-chain/container-images/identities?limit=10&repository_id=ghcr.io/acme/app", "", http.StatusOK},
	{"list repository sidecar", "/api/v0/supply-chain/container-images/identities?limit=10&repository_id=ghcr.io/acme/sidecar", "", http.StatusOK},
	{"list outcome exact", "/api/v0/supply-chain/container-images/identities?limit=10&outcome=exact_digest", "", http.StatusOK},
	{"list outcome tag", "/api/v0/supply-chain/container-images/identities?limit=10&outcome=tag_resolved", "", http.StatusOK},
	{"list source id", "/api/v0/supply-chain/container-images/identities?limit=10&source_repository_id=repo:acme/app-src", "", http.StatusOK},
	{"list source name", "/api/v0/supply-chain/container-images/identities?limit=10&source_repository_id=app-src", "", http.StatusOK},
	{"list page one", "/api/v0/supply-chain/container-images/identities?limit=1&outcome=exact_digest", "", http.StatusOK},
	{"list missing limit", "/api/v0/supply-chain/container-images/identities?digest=" + containerDigestA, "", http.StatusBadRequest},
	{"list bad outcome", "/api/v0/supply-chain/container-images/identities?limit=10&outcome=nope", "", http.StatusBadRequest},
	{"list no scope", "/api/v0/supply-chain/container-images/identities?limit=10", "", http.StatusBadRequest},
	{"list trailing slash", "/api/v0/supply-chain/container-images/identities/?limit=10&digest=" + containerDigestA, "", http.StatusNotFound},
	{"count all", "/api/v0/supply-chain/container-images/identities/count", "", http.StatusOK},
	{"count envelope", "/api/v0/supply-chain/container-images/identities/count", api.EnvelopeMIME, http.StatusOK},
	{"count digest a", "/api/v0/supply-chain/container-images/identities/count?digest=" + containerDigestA, "", http.StatusOK},
	{"count legacy digest b", "/api/v0/supply-chain/container-images/identities/count?digest=" + containerDigestB, "", http.StatusOK},
	{"count repository app", "/api/v0/supply-chain/container-images/identities/count?repository_id=ghcr.io/acme/app", "", http.StatusOK},
	{"count outcome tag", "/api/v0/supply-chain/container-images/identities/count?outcome=tag_resolved", "", http.StatusOK},
	{"count source id", "/api/v0/supply-chain/container-images/identities/count?source_repository_id=repo:acme/app-src", "", http.StatusOK},
	{"count source name", "/api/v0/supply-chain/container-images/identities/count?source_repository_id=app-src", "", http.StatusOK},
	{"count bad outcome", "/api/v0/supply-chain/container-images/identities/count?outcome=nope", "", http.StatusBadRequest},
	{"inventory outcome", "/api/v0/supply-chain/container-images/identities/inventory?group_by=outcome", "", http.StatusOK},
	{"inventory strength", "/api/v0/supply-chain/container-images/identities/inventory?group_by=identity_strength", "", http.StatusOK},
	{"inventory repository", "/api/v0/supply-chain/container-images/identities/inventory?group_by=repository_id", "", http.StatusOK},
	{"inventory envelope", "/api/v0/supply-chain/container-images/identities/inventory?group_by=repository_id", api.EnvelopeMIME, http.StatusOK},
	{"inventory digest a repository", "/api/v0/supply-chain/container-images/identities/inventory?group_by=repository_id&digest=" + containerDigestA, "", http.StatusOK},
	{"inventory filtered", "/api/v0/supply-chain/container-images/identities/inventory?group_by=outcome&repository_id=ghcr.io/acme/app", "", http.StatusOK},
	{"inventory paged", "/api/v0/supply-chain/container-images/identities/inventory?group_by=repository_id&limit=1&offset=1", "", http.StatusOK},
	{"inventory bad group", "/api/v0/supply-chain/container-images/identities/inventory?group_by=digest", "", http.StatusBadRequest},
	{"inventory bad limit", "/api/v0/supply-chain/container-images/identities/inventory?limit=abc", "", http.StatusBadRequest},
	{"inventory bad offset", "/api/v0/supply-chain/container-images/identities/inventory?offset=-1", "", http.StatusBadRequest},
	{"scanner contract", "/api/v0/supply-chain/vulnerability-scanner/contract", "", http.StatusOK},
	{"advisory catalog still local", "/api/v0/supply-chain/advisories?limit=10", "", http.StatusOK},
}

// requireContainerMatrix boots the real build() over the reader
// role in mode and requires byte parity with the owner-backed
// reference mux on every matrix input, with zero core contact.
func requireContainerMatrix(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, mode string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, mode), nil))
	if !strings.Contains(logs.String(), `"msg":"supply-chain compute lane wired","flag":"ESHU_API_SUPPLY_CHAIN_COMPUTE","store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), `"role":"supply-chain reader","verdict":"compatible"`) {
		t.Fatalf("probe did not pass; logs:\n%s", logs.String())
	}
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, in := range containerLiveInputs {
		want := bootScannerIdentical(reference, "key", in.target, in.accept)
		if want.Code != in.want {
			t.Errorf("%s: reference status = %d %q, want %d (seed or matrix drift)", in.name, want.Code, want.Body.String(), in.want)
			continue
		}
		got := bootScannerIdentical(b.handler, "key", in.target, in.accept)
		assertBootScannerParity(t, mode+" "+in.name, got, want, skip)
	}
	// Non-vacuous data legs: both view arms and the fold semantics.
	listA := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/container-images/identities?limit=10&digest="+containerDigestA, "")
	if !strings.Contains(listA.Body.String(), containerDigestA) || !strings.Contains(listA.Body.String(), `"count":1`) {
		t.Errorf("supports-arm list = %s, want one folded identity for digest A", listA.Body.String())
	}
	listB := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/container-images/identities?limit=10&digest="+containerDigestB, "")
	if !strings.Contains(listB.Body.String(), "ghcr.io/acme/legacy") {
		t.Errorf("legacy-arm list lacks digest B's repository: %s", listB.Body.String())
	}
	countA := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/container-images/identities/count?digest="+containerDigestA, "")
	if !strings.Contains(countA.Body.String(), `"total_identities":1`) {
		t.Errorf("count for digest A = %s, want one distinct digest", countA.Body.String())
	}
	repoInv := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/container-images/identities/inventory?group_by=repository_id&digest="+containerDigestA, "")
	for _, repo := range []string{"ghcr.io/acme/app", "ghcr.io/acme/sidecar"} {
		if !strings.Contains(repoInv.Body.String(), repo) {
			t.Errorf("repository inventory lacks %s: %s", repo, repoInv.Body.String())
		}
	}
	empty := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/container-images/identities?limit=10&digest=sha256:ffff", "")
	if !strings.Contains(empty.Body.String(), "collector_readiness") || strings.Contains(empty.Body.String(), "readiness_unavailable") {
		t.Errorf("empty page readiness = %s, want the configured probe's envelope", empty.Body.String())
	}
	// Keyset page two over the two exact_digest identities.
	pageOne := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/container-images/identities?limit=1&outcome=exact_digest", "")
	cursor := containerAfterID(pageOne.Body.String())
	if cursor == "" {
		t.Fatalf("%s list page one carries no after_identity_id cursor: %s", mode, pageOne.Body.String())
	}
	pageTwo := "/api/v0/supply-chain/container-images/identities?limit=1&outcome=exact_digest&after_identity_id=" + url.QueryEscape(cursor)
	got := bootScannerIdentical(b.handler, "key", pageTwo, "")
	want := bootScannerIdentical(reference, "key", pageTwo, "")
	assertBootScannerParity(t, mode+" list page two", got, want, skip)
	if got.Code != http.StatusOK || strings.Contains(got.Body.String(), `"count":0`) {
		t.Errorf("list page two = %d %s, want the second exact_digest identity", got.Code, got.Body.String())
	}
}

// containerAfterID extracts the after_identity_id cursor value.
func containerAfterID(body string) string {
	const marker = `"after_identity_id":"`
	_, rest, ok := strings.Cut(body, marker)
	if !ok {
		return ""
	}
	key, _, _ := strings.Cut(rest, `"`)
	return key
}

// TestSupplyChainContainerImagesLive is the #297/#298/#299 live
// proof through the real build(): one login role holding only
// supplyread.Grants plus the schema probe rows must answer every
// matrix input byte-identically to the owner-backed library mux
// in all three plan-cache modes, over both arms of the
// security-invoker current view; least-privilege, column-
// necessity, negative-grant, grant-revoked, store-down, and
// OFF-rollback legs follow, plus the seeded view-violation boots
// in their own scratch database. It needs ESHU_TEST_PG_DSN on a
// throwaway cluster; the live-postgres-supplychain CI job runs it
// and fails on a skip.
func TestSupplyChainContainerImagesLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the supply-chain container-image proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest := supplyread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "cic", slices.Concat(manifest, probeRows))
	seedContainerLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	for _, mode := range []string{"auto", "force_custom_plan", "force_generic_plan"} {
		t.Run("matrix/"+mode, func(t *testing.T) {
			requireContainerMatrix(t, db, reader, reference, mode)
		})
	}
	t.Run("least privilege", func(t *testing.T) {
		requireContainerLeastPrivilege(t, db, reader)
	})
	t.Run("column necessity sweep", func(t *testing.T) {
		requireContainerColumnNecessity(t, db, reader)
	})
	t.Run("negative grant probe", func(t *testing.T) {
		short := withoutColumn(manifest, "container_image_identity_supports", coreserve.AdminMutationPrivilegeSelect, "digest")
		weak := db.createLoginRole(t, "ciw", slices.Concat(short, probeRows))
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(weak, "auto"), nil))
		if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
			t.Errorf("scanner with a short role = %d, want the local 200", rec.Code)
		}
		for _, target := range []string{
			"/api/v0/supply-chain/container-images/identities?limit=10&digest=" + containerDigestA,
			"/api/v0/supply-chain/container-images/identities/count",
			"/api/v0/supply-chain/container-images/identities/inventory",
			"/api/v0/supply-chain/advisories?limit=10",
		} {
			if rec := bootScannerIdentical(b.handler, "key", target, ""); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s with a short role = %d %q, want the local 503", target, rec.Code, rec.Body.String())
			}
		}
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireContainerGrantRevoked(t, db, reader)
	})
	t.Run("store down", func(t *testing.T) {
		dead := supplyLiveEnv("postgres://supply_role:pw@127.0.0.1:1/eshu?sslmode=disable", nil)
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, dead)
		if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
			t.Errorf("scanner with a dead store = %d, want the local 200", rec.Code)
		}
		if rec := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/container-images/identities/count", ""); rec.Code != http.StatusServiceUnavailable {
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
		b, _ := bootRetireLane(t, core.URL, env)
		if b.supplyChainReader.db != nil || slices.Contains(closerNames(b), supplyChainReadPoolCloser) {
			t.Fatal("flag off opened the reader pool")
		}
		for i, target := range containerTargetsLive() {
			got := bootScannerIdentical(b.handler, "key", target, "")
			if got.Code != http.StatusOK || got.Body.String() != `{"relayed":true}` || coreHits.Load() != int64(i+1) {
				t.Errorf("OFF %s = %d %s with core hits %d, want the core forward", target, got.Code, got.Body.String(), coreHits.Load())
			}
		}
	})
	t.Run("seeded view violations", func(t *testing.T) {
		requireContainerSeededViewViolations(t, base)
	})
}

// containerTargetsLive is the three L-CIMG routes with data args.
func containerTargetsLive() []string {
	return []string{
		"/api/v0/supply-chain/container-images/identities?limit=10&digest=" + containerDigestA,
		"/api/v0/supply-chain/container-images/identities/count",
		"/api/v0/supply-chain/container-images/identities/inventory?group_by=outcome",
	}
}

// requireContainerGrantRevoked pins the post-boot shape: revoking
// one container census column after a ready boot answers the
// library's store-down 500 on the container routes, byte-identical
// to a reference over the same revoked role, while the advisory
// routes the same role serves keep answering.
func requireContainerGrantRevoked(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, supplyLiveEnv(db.roleDSN(reader, "auto"), nil))
	if !strings.Contains(logs.String(), `"store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	roleDB, err := sql.Open("pgx", db.roleDSN(reader, "auto"))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	t.Cleanup(func() { _ = roleDB.Close() })
	reference := supplyReferenceMux(t, roleDB, nil)

	db.exec(t, fmt.Sprintf(`REVOKE SELECT (digest) ON TABLE "public"."container_image_identity_supports" FROM "%s"`, reader.name))
	defer db.exec(t, fmt.Sprintf(`GRANT SELECT (digest) ON TABLE "public"."container_image_identity_supports" TO "%s"`, reader.name))

	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, target := range containerTargetsLive() {
		want := bootScannerIdentical(reference, "key", target, "")
		if want.Code != http.StatusInternalServerError {
			t.Errorf("%s: reference after revoke = %d %q, want the library 500", target, want.Code, want.Body.String())
			continue
		}
		got := bootScannerIdentical(b.handler, "key", target, "")
		assertBootScannerParity(t, "grant revoked "+target, got, want, skip)
	}
	if rec := bootScannerIdentical(b.handler, "key", "/api/v0/supply-chain/advisories?limit=10", ""); rec.Code != http.StatusOK {
		t.Errorf("advisory after container revoke = %d %q, want the unaffected local 200", rec.Code, rec.Body.String())
	}
}

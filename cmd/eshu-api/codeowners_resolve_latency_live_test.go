// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/internal/codeownersread"
)

const (
	ownershipBatchExactCount     = 25
	ownershipBatchDerivedCount   = 20
	ownershipBatchSlugCount      = 20
	ownershipBatchNoOwnersCount  = 20
	ownershipBatchUnmatchedCount = 15
	ownershipBatchTotalSelectors = ownershipBatchExactCount + ownershipBatchDerivedCount +
		ownershipBatchSlugCount + ownershipBatchNoOwnersCount + ownershipBatchUnmatchedCount
	ownershipBatchWarmIterations = 10
	ownershipBatchP95Ceiling     = 5 * time.Second
)

type ownershipBatchFixture struct {
	selectors     []string
	wantResolved  int
	wantAmbiguous int
	wantUnmatched int
}

// runCodeownersResolveLatencyProbe seeds a realistic 100-selector mixed batch
// spanning exact-owned CloudResources, DERIVED_OWNED_BY CloudResources, bare
// Repository slugs/names with catch-all '*' multi-owner CODEOWNERS,
// repositories without CODEOWNERS, and unmatched selectors, then executes warm
// POST /api/v0/ownership/resolve iterations through the real 2-conn
// eshu_api_codeowners_read pool + live Neo4j driver and asserts accuracy,
// zero core-origin hits, pool sizing, and p95 latency well below the 30s
// CodeownersRequestBudget.
func runCodeownersResolveLatencyProbe(
	ctx context.Context,
	t *testing.T,
	b *boot,
	db *retireLiveDB,
	raw neo4j.DriverWithContext,
	coreHits *atomic.Int64,
	suffix string,
) {
	t.Helper()
	fix := seedOwnershipBatchFixture(ctx, t, db, raw, suffix)
	if len(fix.selectors) != ownershipBatchTotalSelectors {
		t.Fatalf("seeded %d selectors, want %d", len(fix.selectors), ownershipBatchTotalSelectors)
	}

	reqBody, err := json.Marshal(map[string]any{"resources": fix.selectors})
	if err != nil {
		t.Fatalf("marshal 100-selector batch: %v", err)
	}

	callOnce := func() time.Duration {
		t0 := time.Now()
		req := httptest.NewRequest(http.MethodPost, "/api/v0/ownership/resolve", bytes.NewReader(reqBody))
		req.Header.Set("Authorization", "Bearer key")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, req)
		elapsed := time.Since(t0)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/v0/ownership/resolve (100 selectors) = %d %s, want 200", rec.Code, rec.Body.String())
		}
		var resp struct {
			Count           int `json:"count"`
			ResolvedCount   int `json:"resolved_count"`
			AmbiguousCount  int `json:"ambiguous_count"`
			UnresolvedCount int `json:"unresolved_count"`
			Results         []struct {
				Selector       string `json:"selector"`
				Status         string `json:"status"`
				Reason         string `json:"reason"`
				MatchBasis     string `json:"match_basis"`
				HasCodeowners  bool   `json:"has_codeowners"`
				EffectiveOwner *struct {
					OwnerRef string `json:"owner_ref"`
					Source   string `json:"source"`
				} `json:"effective_owner"`
			} `json:"results"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode 100-selector response: %v", err)
		}
		if resp.Count != ownershipBatchTotalSelectors ||
			resp.ResolvedCount != fix.wantResolved ||
			resp.AmbiguousCount != fix.wantAmbiguous ||
			resp.UnresolvedCount != fix.wantUnmatched ||
			len(resp.Results) != ownershipBatchTotalSelectors {
			t.Fatalf("batch summary = (%d/%d/%d/%d, len=%d), want (%d/%d/%d/%d)",
				resp.Count, resp.ResolvedCount, resp.AmbiguousCount, resp.UnresolvedCount, len(resp.Results),
				ownershipBatchTotalSelectors, fix.wantResolved, fix.wantAmbiguous, fix.wantUnmatched)
		}
		// Spot-check one representative result from each of the 5 classes.
		exactIdx := 0
		derivedIdx := ownershipBatchExactCount
		slugIdx := derivedIdx + ownershipBatchDerivedCount
		noOwnIdx := slugIdx + ownershipBatchSlugCount
		missIdx := noOwnIdx + ownershipBatchNoOwnersCount
		if resp.Results[exactIdx].Status != "resolved" || resp.Results[exactIdx].EffectiveOwner == nil ||
			resp.Results[exactIdx].EffectiveOwner.Source != "service_catalog" {
			t.Fatalf("exact CloudResource result = %+v, want resolved via service_catalog", resp.Results[exactIdx])
		}
		if resp.Results[derivedIdx].Status != "resolved" || resp.Results[derivedIdx].EffectiveOwner == nil ||
			resp.Results[derivedIdx].EffectiveOwner.Source != "codeowners" {
			t.Fatalf("derived CloudResource result = %+v, want resolved via codeowners", resp.Results[derivedIdx])
		}
		if resp.Results[slugIdx].Status != "resolved" || !resp.Results[slugIdx].HasCodeowners ||
			resp.Results[slugIdx].EffectiveOwner == nil || resp.Results[slugIdx].EffectiveOwner.Source != "codeowners" {
			t.Fatalf("slug catch-all result = %+v, want resolved with codeowners", resp.Results[slugIdx])
		}
		if resp.Results[noOwnIdx].Status != "resolved" || resp.Results[noOwnIdx].HasCodeowners ||
			resp.Results[noOwnIdx].EffectiveOwner != nil {
			t.Fatalf("no-codeowners result = %+v, want resolved without codeowners", resp.Results[noOwnIdx])
		}
		if resp.Results[missIdx].Status != "unresolved" || resp.Results[missIdx].Reason != "not_found" {
			t.Fatalf("unmatched result = %+v, want unresolved/not_found", resp.Results[missIdx])
		}
		return elapsed
	}

	hitsBefore := coreHits.Load()
	cold := callOnce()

	samples := make([]time.Duration, 0, ownershipBatchWarmIterations)
	for range ownershipBatchWarmIterations {
		samples = append(samples, callOnce())
	}
	slices.Sort(samples)
	minLat := samples[0]
	p50Lat := samples[len(samples)/2]
	p95Idx := (95*len(samples) + 99) / 100
	if p95Idx >= len(samples) {
		p95Idx = len(samples) - 1
	}
	p95Lat := samples[p95Idx]
	maxLat := samples[len(samples)-1]

	if got := coreHits.Load(); got != hitsBefore {
		t.Errorf("core hits during 100-selector batch probe = %d, want 0", got-hitsBefore)
	}
	if p95Lat >= ownershipBatchP95Ceiling {
		t.Errorf("100-selector p95 = %s, want < %s (budget 30s)", p95Lat, ownershipBatchP95Ceiling)
	}

	if b.codeownersReader == nil || b.codeownersReader.db == nil {
		t.Fatal("codeownersReader.db is nil; expected live codeowners read pool")
	}
	stats := b.codeownersReader.db.Stats()
	maxOpen := stats.MaxOpenConnections
	waitCount := stats.WaitCount
	waitDur := stats.WaitDuration
	if maxOpen != codeownersread.DefaultMaxConns {
		t.Errorf("codeownersread MaxOpenConnections = %d, want %d", maxOpen, codeownersread.DefaultMaxConns)
	}
	if waitCount != 0 || waitDur != 0 {
		t.Errorf("codeownersread pool waits = %d (%s), want 0 (0s)", waitCount, waitDur)
	}
	t.Logf("100-selector mixed-batch latency (cold=%s, warm=%d): min=%s p50=%s p95=%s max=%s pg_max_open=%d pg_wait_count=%d pg_wait_dur=%s",
		cold.Round(time.Microsecond), ownershipBatchWarmIterations,
		minLat.Round(time.Microsecond), p50Lat.Round(time.Microsecond),
		p95Lat.Round(time.Microsecond), maxLat.Round(time.Microsecond),
		maxOpen, waitCount, waitDur.Round(time.Microsecond))
}

func seedOwnershipBatchFixture(
	ctx context.Context,
	t *testing.T,
	db *retireLiveDB,
	raw neo4j.DriverWithContext,
	suffix string,
) ownershipBatchFixture {
	t.Helper()
	now := time.Now().UTC()
	scope := "co-batch-scope-" + suffix
	gen := "co-batch-gen-" + suffix
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
		partition_key, observed_at, ingested_at, status, active_generation_id)
		VALUES ($1, 'service_catalog', 'eshu', $1, 'service_catalog', $1, $2, $2, 'active', NULL)`, scope, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
		VALUES ($1, $2, 'test', $3, $3, 'active')`, gen, scope, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, gen, scope)

	selectors := make([]string, 0, ownershipBatchTotalSelectors)
	exactRows := make([]map[string]any, 0, ownershipBatchExactCount)
	derivedRows := make([]map[string]any, 0, ownershipBatchDerivedCount)
	slugRows := make([]map[string]any, 0, ownershipBatchSlugCount)
	noOwnRows := make([]map[string]any, 0, ownershipBatchNoOwnersCount)

	insertRepoScope := func(repoID, name, slug string) {
		payload := fmt.Sprintf(`{"repo_id":%q,"name":%q,"repo_slug":%q}`, repoID, name, slug)
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, payload)
			VALUES ($1, 'repository', 'git', $2, 'git', $1, $3, $3, 'active', $4::jsonb)`,
			"scope-"+repoID, repoID, now, payload)
	}

	// 1) 25 exact-owned CloudResources (owning_repo_id -> service_catalog owner).
	for i := range ownershipBatchExactCount {
		repoID := fmt.Sprintf("co-batch-exact-repo-%02d-%s", i, suffix)
		slug := fmt.Sprintf("org/batch-exact-%02d-%s", i, suffix)
		arn := fmt.Sprintf("arn:aws:ecs:us-east-1:123456789012:service/exact-%02d-%s", i, suffix)
		uid := fmt.Sprintf("cr:exact:%02d:%s", i, suffix)
		insertRepoScope(repoID, fmt.Sprintf("batch-exact-%02d-%s", i, suffix), slug)
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system,
			source_fact_key, observed_at, ingested_at, is_tombstone, payload, domain_family)
			VALUES ($1, $2, $3, 'reducer_service_catalog_correlation', $1, 'service_catalog', $1, $4, $4, FALSE, $5::jsonb, fact_domain_family('reducer_service_catalog_correlation'))`,
			fmt.Sprintf("co-batch-corr-%02d-%s", i, suffix), scope, gen, now,
			fmt.Sprintf(`{"repository_id":%q,"owner_ref":"team-exact-%02d","outcome":"exact"}`, repoID, i))
		exactRows = append(exactRows, map[string]any{
			"repo_id": repoID, "name": fmt.Sprintf("batch-exact-%02d-%s", i, suffix), "slug": slug,
			"uid": uid, "arn": arn, "res_id": fmt.Sprintf("exact-res-%02d-%s", i, suffix),
		})
		selectors = append(selectors, arn)
	}

	// 2) 20 DERIVED_OWNED_BY CloudResources -> repos with catch-all '*' CODEOWNERS.
	for i := range ownershipBatchDerivedCount {
		repoID := fmt.Sprintf("co-batch-derived-repo-%02d-%s", i, suffix)
		slug := fmt.Sprintf("org/batch-derived-%02d-%s", i, suffix)
		resID := fmt.Sprintf("ecr-derived-%02d-%s", i, suffix)
		uid := fmt.Sprintf("cr:derived:%02d:%s", i, suffix)
		arn := fmt.Sprintf("arn:aws:ecr:us-east-1:123456789012:repository/derived-%02d-%s", i, suffix)
		insertRepoScope(repoID, fmt.Sprintf("batch-derived-%02d-%s", i, suffix), slug)
		derivedRows = append(derivedRows, map[string]any{
			"repo_id": repoID, "name": fmt.Sprintf("batch-derived-%02d-%s", i, suffix), "slug": slug,
			"uid": uid, "arn": arn, "res_id": resID,
		})
		selectors = append(selectors, resID)
	}

	// 3) 20 bare Repository slugs/names with catch-all '*' multi-owner CODEOWNERS.
	for i := range ownershipBatchSlugCount {
		repoID := fmt.Sprintf("co-batch-slug-repo-%02d-%s", i, suffix)
		name := fmt.Sprintf("batch-slug-%02d-%s", i, suffix)
		slug := fmt.Sprintf("org/batch-slug-%02d-%s", i, suffix)
		insertRepoScope(repoID, name, slug)
		slugRows = append(slugRows, map[string]any{"repo_id": repoID, "name": name, "slug": slug})
		if i%2 == 0 {
			selectors = append(selectors, slug)
		} else {
			selectors = append(selectors, name)
		}
	}

	// 4) 20 Repositories without CODEOWNERS.
	for i := range ownershipBatchNoOwnersCount {
		repoID := fmt.Sprintf("co-batch-noown-repo-%02d-%s", i, suffix)
		name := fmt.Sprintf("batch-noown-%02d-%s", i, suffix)
		slug := fmt.Sprintf("org/batch-noown-%02d-%s", i, suffix)
		insertRepoScope(repoID, name, slug)
		noOwnRows = append(noOwnRows, map[string]any{"repo_id": repoID, "name": name, "slug": slug})
		selectors = append(selectors, repoID)
	}

	// 5) 15 unmatched selectors.
	for i := range ownershipBatchUnmatchedCount {
		selectors = append(selectors, fmt.Sprintf("arn:aws:s3:::unmatched-batch-%02d-%s", i, suffix))
	}

	tPrimary := "@org/batch-primary-" + suffix
	tSecondary := "@org/batch-secondary-" + suffix
	tPathOnly := "@org/batch-path-" + suffix
	teamParams := map[string]any{
		"tPrimary": tPrimary, "tSecondary": tSecondary, "tPathOnly": tPathOnly,
	}
	statusGraphExec(ctx, t, raw, `
MERGE (:CodeownerTeam {ref: $tPrimary})
MERGE (:CodeownerTeam {ref: $tSecondary})
MERGE (:CodeownerTeam {ref: $tPathOnly})`, teamParams)
	statusGraphExec(ctx, t, raw, `
MATCH (tp:CodeownerTeam {ref: $tPrimary})
UNWIND $exact AS row
CREATE (r:Repository {id: row.repo_id, name: row.name, repo_slug: row.slug, batch_tag: $tag})
CREATE (c:CloudResource {uid: row.uid, arn: row.arn, resource_id: row.res_id, name: row.res_id, owning_repo_id: row.repo_id, resource_type: 'aws_ecs_service', provider: 'aws', batch_tag: $tag})
CREATE (r)-[:DECLARES_CODEOWNER {pattern: '*', source_path: '.github/CODEOWNERS', order_index: 0}]->(tp)`,
		map[string]any{"tag": suffix, "tPrimary": tPrimary, "exact": exactRows})
	statusGraphExec(ctx, t, raw, `
MATCH (tp:CodeownerTeam {ref: $tPrimary}), (ts:CodeownerTeam {ref: $tSecondary}), (tpo:CodeownerTeam {ref: $tPathOnly})
UNWIND $derived AS row
CREATE (r:Repository {id: row.repo_id, name: row.name, repo_slug: row.slug, batch_tag: $tag})
CREATE (c:CloudResource {uid: row.uid, arn: row.arn, resource_id: row.res_id, name: row.res_id, resource_type: 'aws_ecr_repository', provider: 'aws', batch_tag: $tag})
CREATE (c)-[:DERIVED_OWNED_BY {source_confidence: 'derived', match_basis: 'ecr_repository_name', evidence_kinds: ['ecr_image_push']}]->(r)
CREATE (r)-[:DECLARES_CODEOWNER {pattern: '*', source_path: 'CODEOWNERS', order_index: 0}]->(tp)
CREATE (r)-[:DECLARES_CODEOWNER {pattern: '*', source_path: 'CODEOWNERS', order_index: 0}]->(ts)
CREATE (r)-[:DECLARES_CODEOWNER {pattern: '/deploy/', source_path: 'CODEOWNERS', order_index: 3}]->(tpo)`,
		map[string]any{"tag": suffix, "tPrimary": tPrimary, "tSecondary": tSecondary, "tPathOnly": tPathOnly, "derived": derivedRows})
	statusGraphExec(ctx, t, raw, `
MATCH (tp:CodeownerTeam {ref: $tPrimary}), (ts:CodeownerTeam {ref: $tSecondary}), (tpo:CodeownerTeam {ref: $tPathOnly})
UNWIND $slugs AS row
CREATE (r:Repository {id: row.repo_id, name: row.name, repo_slug: row.slug, batch_tag: $tag})
CREATE (r)-[:DECLARES_CODEOWNER {pattern: '*', source_path: '.github/CODEOWNERS', order_index: 0}]->(tp)
CREATE (r)-[:DECLARES_CODEOWNER {pattern: '*', source_path: '.github/CODEOWNERS', order_index: 0}]->(ts)
CREATE (r)-[:DECLARES_CODEOWNER {pattern: '/cmd/', source_path: '.github/CODEOWNERS', order_index: 2}]->(tpo)`,
		map[string]any{"tag": suffix, "tPrimary": tPrimary, "tSecondary": tSecondary, "tPathOnly": tPathOnly, "slugs": slugRows})
	statusGraphExec(ctx, t, raw, `
UNWIND $noOwn AS row
CREATE (:Repository {id: row.repo_id, name: row.name, repo_slug: row.slug, batch_tag: $tag})`,
		map[string]any{"tag": suffix, "noOwn": noOwnRows})

	t.Cleanup(func() {
		statusGraphExec(context.Background(), t, raw,
			`MATCH (n) WHERE n.batch_tag = $tag DETACH DELETE n`, map[string]any{"tag": suffix})
		statusGraphExec(context.Background(), t, raw,
			`MATCH (c:CodeownerTeam) WHERE c.ref IN [$tPrimary, $tSecondary, $tPathOnly] DETACH DELETE c`, teamParams)
	})

	return ownershipBatchFixture{
		selectors:     selectors,
		wantResolved:  ownershipBatchExactCount + ownershipBatchDerivedCount + ownershipBatchSlugCount + ownershipBatchNoOwnersCount,
		wantAmbiguous: 0,
		wantUnmatched: ownershipBatchUnmatchedCount,
	}
}

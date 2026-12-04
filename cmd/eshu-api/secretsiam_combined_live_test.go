// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

// TestSecretsIAMSummaryCombinedLive is the posture-summary leaf's
// dual-store live proof (eshu-hq/eshu-api#271): the real boot with
// ESHU_API_SECRETS_IAM_COMPUTE on serves GET
// /api/v0/secrets-iam/posture-summary from a disposable PostgreSQL (a
// role holding only findingsread.Grants, seeded facts) and a disposable
// Neo4j (seeded GRANTS_ACCESS_TO edges), with zero core-origin calls.
// The five grant statements run unmodified on the real server through
// the shared graph runner, so the answer's non-zero counts prove the
// Cypher text and the driver's value types (int64 counts, string
// buckets) survive end to end; an edge in another scope proves the
// scope filter. The flag-OFF control boot forwards to the same core.
// It needs both live envs and skips cleanly when either is absent; the
// dual-store live-impact CI job selects it by name and fails on a skip,
// and live-postgres excludes it (no graph there).
func TestSecretsIAMSummaryCombinedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the combined posture-summary proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the combined posture-summary proof needs a live graph")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestSecretsIAMSummaryCombinedLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	h := newFindingsCombinedLive(t, base, neoURI)
	suffix := liveHex(t, 4)
	scope, other := "secrets-combined-s-"+suffix, "secrets-combined-t-"+suffix
	seedFindingsLiveScopes(t, h.db, scope, other)
	seedSecretsIAMGrantGraph(t, h, scope, other, suffix)
	summary := "/api/v0/secrets-iam/posture-summary?scope_id=" + scope

	t.Run("flag on serves both stores locally with zero core hits", func(t *testing.T) {
		b, logs := h.boot(t, api.FindingsFlags{SecretsIAM: true})
		if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) {
			t.Fatalf("findings boot is not graph+db ready; logs:\n%s", logs.String())
		}
		for _, accept := range []string{"", api.EnvelopeMIME} {
			rec := h.getAccept(b, summary, accept)
			body := rec.Body.String()
			t.Logf("posture-summary accept=%q -> %d %.400s", accept, rec.Code, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("summary = %d %q, want 200", rec.Code, body)
			}
			for _, want := range []string{
				// PG legs: stale, tombstoned, and other-scope facts excluded.
				`"identity_trust_chains_by_state":[{"bucket":"exact","count":1},{"bucket":"partial","count":1}]`,
				`"posture_gaps_by_gap_type":[{"bucket":"missing_binding","count":1},{"bucket":"stale_role","count":1}]`,
				// Graph legs: the other-scope edge excluded; NULL and
				// empty resolution modes bucket as unknown.
				`"total_grants":3`,
				`"grants_by_outcome":[{"bucket":"allowed","count":2},{"bucket":"denied","count":1}]`,
				`"grants_by_resolution_mode":[{"bucket":"exact","count":1},{"bucket":"unknown","count":2}]`,
				`"public_grants":1`, `"cross_account_grants":2`, `"service_principal_grants":1`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("summary lacks %s: %s", want, body)
				}
			}
			if accept == api.EnvelopeMIME && !strings.Contains(body, `"hybrid"`) {
				t.Errorf("envelope truth basis is not hybrid: %s", body)
			}
		}
		list := h.get(b, "/api/v0/secrets-iam/posture-gaps?scope_id="+scope+"&limit=10")
		if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "fl-gap-a") {
			t.Errorf("list route = %d %.300s, want the local 200", list.Code, list.Body.String())
		}
		if got := h.coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d after flag-ON legs, want 0", got)
		}
	})

	t.Run("flag off forwards to core", func(t *testing.T) {
		before := h.coreHits.Load()
		b, _ := h.boot(t, api.FindingsFlags{})
		rec := h.get(b, summary)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("flag OFF summary = %d %.300s, want the core stub's relayed 200", rec.Code, rec.Body.String())
		}
		if got := h.coreHits.Load(); got != before+1 {
			t.Errorf("core hits = %d (was %d), want exactly one forward", got, before)
		}
	})
}

// seedSecretsIAMGrantGraph plants three grant edges in scope (two
// buckets, two flags each, one NULL and one empty resolution mode) and
// one edge in other that the scope filter must drop.
func seedSecretsIAMGrantGraph(t *testing.T, h *findingsCombinedLive, scope, other, suffix string) {
	t.Helper()
	params := map[string]any{
		"scope": scope, "other": other,
		"b1": "sc-bucket-1-" + suffix, "b2": "sc-bucket-2-" + suffix,
		"p1": "sc-principal-1-" + suffix, "p2": "sc-principal-2-" + suffix, "p3": "sc-principal-3-" + suffix,
	}
	h.seedGraph(t, `
CREATE (b1:CloudResource {id: $b1}), (b2:CloudResource {id: $b2})
CREATE (p1:ExternalPrincipal {id: $p1}), (p2:ExternalPrincipal {id: $p2}), (p3:ExternalPrincipal {id: $p3})
CREATE (b1)-[:GRANTS_ACCESS_TO {scope_id: $scope, grant_outcome: 'allowed', resolution_mode: 'exact', is_public: true, is_cross_account: false, is_service_principal: false}]->(p1)
CREATE (b1)-[:GRANTS_ACCESS_TO {scope_id: $scope, grant_outcome: 'allowed', resolution_mode: '', is_public: false, is_cross_account: true, is_service_principal: false}]->(p2)
CREATE (b2)-[:GRANTS_ACCESS_TO {scope_id: $scope, grant_outcome: 'denied', is_public: false, is_cross_account: true, is_service_principal: true}]->(p3)
CREATE (b2)-[:GRANTS_ACCESS_TO {scope_id: $other, grant_outcome: 'allowed', resolution_mode: 'exact', is_public: true, is_cross_account: true, is_service_principal: true}]->(p1)`,
		`MATCH (n) WHERE n.id IN [$b1, $b2, $p1, $p2, $p3] DETACH DELETE n`, params)
}

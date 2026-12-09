// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/impactread"
)

// TestImpactCombinedLive is the impact lane's combined live
// proof (epic eshu-hq/eshu-api#69 census L8, local version): the
// real boot with the impact flag ON serves the flipped routes
// from a disposable PostgreSQL (a role holding only
// impactread.Grants over core-bootstrapped schema with seeded
// content rows) and a disposable Neo4j (seeded repositories,
// workloads, endpoint, and cloud resource), while a counting
// core origin observes zero hits; the flag-OFF control boot
// forwards to that same origin. It needs both live envs and
// skips cleanly when either is absent. The dual-store
// live-impact CI job selects it by name and fails on a skip;
// live-postgres excludes it (no graph there).
func TestImpactCombinedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the combined impact proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the combined impact proof needs a live graph")
	}
	neoUser, neoPass := statusNeoCredentials()
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestImpactCombinedLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	grants := slices.Concat(impactread.Grants(), coreserve.AdminMutationSchemaProbeGrants())
	role := db.createLoginRole(t, "ic", grants)
	seed := newImpactLiveSeed()
	seedImpactContentLive(t, db, seed)
	seedImpactGraphLive(t, neoURI, neoUser, neoPass, seed)
	_, coreHits := countingCore(t)

	cases := []struct {
		route string
		path  string
		body  string
		want  []string // seeded markers the answer must carry
	}{
		{
			"blast-radius", "/api/v0/impact/blast-radius",
			fmt.Sprintf(`{"target":%q,"target_type":"repository"}`, seed.nameA),
			[]string{seed.nameB},
		},
		{
			"entity-map", "/api/v0/impact/entity-map",
			fmt.Sprintf(`{"from":%q,"from_type":"repository"}`, seed.nameA),
			[]string{seed.svc},
		},
		{
			"explain-dependency-path", "/api/v0/impact/explain-dependency-path",
			fmt.Sprintf(`{"source":%q,"target":%q}`, seed.repoC, seed.repoA),
			[]string{seed.repoB},
		},
		{
			"change-surface", "/api/v0/impact/change-surface",
			fmt.Sprintf(`{"target":%q,"kind":"repository"}`, seed.nameA),
			[]string{seed.nameB},
		},
		{
			"trace-resource-to-code", "/api/v0/impact/trace-resource-to-code",
			fmt.Sprintf(`{"start":%q}`, seed.resID),
			[]string{seed.repoA},
		},
		{
			"contracts", "/api/v0/impact/contracts",
			fmt.Sprintf(`{"provider_repo_id":%q}`, seed.repoA),
			[]string{seed.endpointPath},
		},
		{
			"resource-investigation", "/api/v0/impact/resource-investigation",
			fmt.Sprintf(`{"resource_id":%q}`, seed.resID),
			[]string{seed.resName},
		},
		{
			"change-surface/investigate", "/api/v0/impact/change-surface/investigate",
			fmt.Sprintf(`{"repo_id":%q,"topic":%q}`, seed.repoA, seed.topic),
			[]string{seed.entityName},
		},
		{
			"pre-change", "/api/v0/impact/pre-change",
			fmt.Sprintf(`{"repo_id":%q,"changed_paths":["src/alpha.go"]}`, seed.repoA),
			[]string{seed.entityName},
		},
		{
			"developer-change-plan", "/api/v0/impact/developer-change-plan",
			fmt.Sprintf(`{"repo_id":%q,"changed_paths":["src/alpha.go"],"developer_intent":"refactor"}`, seed.repoA),
			// The plan shaping echoes no seeded name/id (the seeded
			// entity's name renders empty), so this leg pins the
			// evidence-derived action plus the seeded count: both
			// exist only when the pre-change content leg read the
			// seeded PG row. Seed-only name proof for the shared
			// payload rides the pre-change leg above.
			[]string{"inspect_changed_symbols", `"changed_file_count":1`},
		},
		{
			"trace-exposure-path", "/api/v0/impact/trace-exposure-path",
			fmt.Sprintf(`{"source_entity_id":%q}`, seed.entityID),
			[]string{seed.tableName},
		},
		{
			"deployment-config-influence", "/api/v0/impact/deployment-config-influence",
			fmt.Sprintf(`{"service_name":%q}`, seed.svc),
			[]string{seed.workloadID, seed.repoA},
		},
		{
			"trace-deployment-chain", "/api/v0/impact/trace-deployment-chain",
			fmt.Sprintf(`{"service_name":%q}`, seed.svc),
			[]string{seed.workloadID, seed.endpointPath},
		},
	}

	t.Run("flag on serves locally with zero core hits", func(t *testing.T) {
		b, logs := bootRetireLane(t, impactLiveEnv(db.roleDSN(role, "auto"), neoURI, neoUser, neoPass, true))
		if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) {
			t.Fatalf("impact boot is not graph+db ready; logs:\n%s", logs.String())
		}
		for _, tc := range cases {
			rec := impactPost(b.handler, tc.path, tc.body)
			body := rec.Body.String()
			t.Logf("%s -> %d %.300s", tc.route, rec.Code, body)
			if rec.Code != http.StatusOK {
				t.Errorf("%s = %d, want 200: %.500s", tc.route, rec.Code, body)
				continue
			}
			for _, want := range tc.want {
				if !strings.Contains(body, want) {
					t.Errorf("%s answer lacks seeded marker %q: %.800s", tc.route, want, body)
				}
			}
			if strings.Contains(body, `"relayed":true`) {
				t.Errorf("%s answer came from the core stub, want the local lane", tc.route)
			}
		}
		if got := coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d after flag-ON legs, want 0", got)
		}
	})

	t.Run("flag off fails closed locally", func(t *testing.T) {
		before := coreHits.Load()
		b, _ := bootRetireLane(t, impactLiveEnv(db.roleDSN(role, "auto"), neoURI, neoUser, neoPass, false))
		for _, tc := range cases[:2] {
			rec := impactPost(b.handler, tc.path, tc.body)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unconfigured") {
				t.Errorf("flag OFF %s = %d %.300s, want fail-closed 503 unconfigured", tc.route, rec.Code, rec.Body.String())
			}
		}
		if got := coreHits.Load(); got != before {
			t.Errorf("core hits = %d after flag-OFF legs (was %d), want 0", got, before)
		}
	})

	t.Run("v0914_kubernetes_routes", func(t *testing.T) {
		runV0914KubernetesRoutesCombinedLive(t, base, neoURI, neoUser, neoPass)
	})
	t.Run("v0914_live_kubernetes_enrichment", func(t *testing.T) {
		runV0914LiveKubernetesEnrichmentCombinedLive(t, base, neoURI, neoUser, neoPass)
	})
}

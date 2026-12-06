// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/compareread"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// TestServicesCombinedLive is the dual-store live proof for the four
// Wave 1 services routes (#277 api-surface/endpoints, #278 context,
// #279 downstream-consumers, #281 story): the real binary boot
// (srv.build) with ESHU_API_SERVICES_COMPUTE=true serves from a
// disposable PostgreSQL 18 database (a least-privilege role holding
// ONLY servicesread.Grants())
// and a disposable Community Neo4j, proves differential parity against
// a standalone reference coreserve mux, proves per-column necessity and
// ungranted-column refusal on PG 18 (including the SECURITY INVOKER view
// container_image_identity_current_supports), proves zero core-origin
// HTTP calls on flag ON, and proves flag-OFF forward control. Selected
// by the dual-store live-impact CI job via ^Test.*CombinedLive$ and
// excluded by live-postgres.
func TestServicesCombinedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the combined services proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the combined services proof needs a live graph")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestServicesCombinedLive wall: %s", time.Since(start).Round(time.Millisecond))
	})

	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "svc", servicesread.Grants())
	user, pass := statusNeoCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	raw, err := neo4j.NewDriverWithContext(neoURI, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw graph driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.Background()) })
	core, coreHits := countingCore(t)

	suffix := liveHex(t, 4)
	seed := servicesLiveSeed{
		suffix:       suffix,
		repoID:       "svc-live-repo-" + suffix,
		consumerRepo: "svc-live-consumer-" + suffix,
		serviceName:  "checkout-" + suffix,
		workloadID:   "workload:svc-live-repo-" + suffix + ":checkout-" + suffix,
	}
	seedServicesLivePG(t, db, seed)
	seedServicesLiveGraph(ctx, t, raw, seed)

	makeEnv := func(on bool) map[string]string {
		flagVal := ""
		if on {
			flagVal = "true"
		}
		env := map[string]string{
			api.ServicesComputeEnvVar:      flagVal,
			servicesread.DSNEnv:            db.roleDSN(role, "auto"),
			servicesread.MaxConnsEnv:       "",
			api.CompareComputeEnvVar:       "",
			compareread.DSNEnv:             "",
			api.CodeownersComputeEnvVar:    "",
			codeownersread.DSNEnv:          "",
			api.DocumentationComputeEnvVar: "",
			api.SecretsIAMComputeEnvVar:    "",
			api.IaCComputeEnvVar:           "",
			api.IaCDeadComputeEnvVar:       "",
			findingsread.DSNEnv:            "",
			api.ImpactComputeEnvVar:        "",
			impactread.DSNEnv:              "",
			api.StatusComputeEnvVar:        "",
			statusread.DSNEnv:              "",
			api.SupplyChainComputeEnvVar:   "",
			supplyread.DSNEnv:              "",
			api.DeltaUnionComputeEnvVar:    "",
			"ESHU_API_AUTH_COMPUTE":        "",
			"ESHU_LOCAL_AUTH":              "",
			"ESHU_API_ADMIN_READ_DSN":      "",
			"ESHU_API_AUTH_READ_DSN":       "",
			ackFlag:                        "",
			retireFlag:                     "",
			scopedTokensFileEnv:            "",
		}
		for k, v := range statusGraphGates(neoURI, user, pass) {
			env[k] = v
		}
		return env
	}

	// Build standalone reference coreserve mux over the same live PG role + live Neo4j.
	refCfg, err := servicesread.LoadConfig(func(k string) string {
		if k == servicesread.DSNEnv {
			return db.roleDSN(role, "auto")
		}
		return ""
	})
	if err != nil {
		t.Fatalf("ref servicesread.LoadConfig: %v", err)
	}
	refDB, err := servicesread.Open(refCfg, servicesread.OpenOptions{})
	if err != nil {
		t.Fatalf("ref servicesread.Open: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	refGraphCfg, refGraphEnabled, err := graphread.LoadConfig(func(k string) string { return statusGraphGates(neoURI, user, pass)[k] }, "neo4j")
	if err != nil || !refGraphEnabled {
		t.Fatalf("ref graphread.LoadConfig: enabled=%v err=%v", refGraphEnabled, err)
	}
	refGraph, err := graphread.OpenSource(refGraphCfg)
	if err != nil {
		t.Fatalf("ref graphread.OpenSource: %v", err)
	}
	t.Cleanup(func() { _ = refGraph.Close(context.Background()) })
	refMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        refDB,
		Graph:                     refGraph.QueryRunner().WithCoreCallerDeadline(),
		Getenv:                    func(string) string { return "" },
		APIKey:                    "key",
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
	})
	if err != nil {
		t.Fatalf("reference NewCoreServeMux: %v", err)
	}

	getReq := func(h http.Handler, target, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer key")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	t.Run("flag on differential parity across all 4 routes with zero core hits", func(t *testing.T) {
		b, logs := bootRetireLane(t, core.URL, makeEnv(true))
		if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) ||
			!strings.Contains(logs.String(), `"library":true`) {
			t.Fatalf("services boot is not ready; logs:\n%s", logs.String())
		}

		cases := []struct {
			name       string
			target     string
			accept     string
			wantStatus int
			wantSubstr string
		}{
			{"endpoints 200 plain", "/api/v0/services/" + seed.serviceName + "/api-surface/endpoints", "", http.StatusOK, "/v1/orders"},
			{"endpoints 200 envelope", "/api/v0/services/" + seed.serviceName + "/api-surface/endpoints", api.EnvelopeMIME, http.StatusOK, "/v1/orders"},
			{"endpoints v1 alias", "/api/v1/services/" + seed.serviceName + "/api-surface/endpoints", api.EnvelopeMIME, http.StatusOK, "/v1/orders"},
			{"endpoints 400 bad limit", "/api/v0/services/" + seed.serviceName + "/api-surface/endpoints?limit=0", api.EnvelopeMIME, http.StatusBadRequest, "limit"},
			{"endpoints 404 unknown", "/api/v0/services/no-such-" + suffix + "/api-surface/endpoints", "", http.StatusNotFound, ""},
			{"context 200 plain", "/api/v0/services/" + seed.serviceName + "/context", "", http.StatusOK, seed.serviceName},
			{"context 200 envelope", "/api/v0/services/" + seed.serviceName + "/context", api.EnvelopeMIME, http.StatusOK, seed.serviceName},
			{"context v1 alias", "/api/v1/services/" + seed.serviceName + "/context", "", http.StatusOK, seed.serviceName},
			{"context 404 unknown", "/api/v0/services/no-such-" + suffix + "/context", "", http.StatusNotFound, ""},
			{"downstream-consumers 200 plain", "/api/v0/services/" + seed.serviceName + "/downstream-consumers", "", http.StatusOK, seed.consumerRepo},
			{"downstream-consumers 200 envelope", "/api/v0/services/" + seed.serviceName + "/downstream-consumers", api.EnvelopeMIME, http.StatusOK, seed.consumerRepo},
			{"downstream-consumers v1 alias", "/api/v1/services/" + seed.serviceName + "/downstream-consumers", api.EnvelopeMIME, http.StatusOK, seed.consumerRepo},
			{"downstream-consumers 400 bad cursor", "/api/v0/services/" + seed.serviceName + "/downstream-consumers?after_repository=x", api.EnvelopeMIME, http.StatusBadRequest, "after_repo_id"},
			{"story 200 plain", "/api/v0/services/" + seed.serviceName + "/story", "", http.StatusOK, seed.serviceName},
			{"story 200 envelope", "/api/v0/services/" + seed.serviceName + "/story", api.EnvelopeMIME, http.StatusOK, seed.serviceName},
			{"story v1 alias", "/api/v1/services/" + seed.serviceName + "/story", api.EnvelopeMIME, http.StatusOK, seed.serviceName},
			{"story 404 unknown", "/api/v0/services/no-such-" + suffix + "/story", "", http.StatusNotFound, ""},
		}

		for _, tc := range cases {
			got := getReq(b.handler, tc.target, tc.accept)
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			want := getReq(refMux, directTarget, tc.accept)
			if got.Code != tc.wantStatus {
				t.Fatalf("%s: status = %d, want %d; body=%s", tc.name, got.Code, tc.wantStatus, got.Body.String())
			}
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Errorf("%s: differential mismatch:\ngot  (%d): %s\nwant (%d): %s", tc.name, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			if tc.wantSubstr != "" && !strings.Contains(got.Body.String(), tc.wantSubstr) {
				t.Errorf("%s: body missing %q: %s", tc.name, tc.wantSubstr, got.Body.String())
			}
		}

		if got := coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d after flag-ON legs, want 0", got)
		}
	})

	t.Run("least privilege necessity and ungranted column refusal on PG18", func(t *testing.T) {
		verifyServicesLivePrivilegeChecks(ctx, t, db, role, refDB)
	})

	t.Run("flag off forwards to core", func(t *testing.T) {
		before := coreHits.Load()
		b, _ := bootRetireLane(t, core.URL, makeEnv(false))
		for _, target := range []string{
			"/api/v0/services/" + seed.serviceName + "/api-surface/endpoints",
			"/api/v0/services/" + seed.serviceName + "/context",
			"/api/v0/services/" + seed.serviceName + "/downstream-consumers",
			"/api/v0/services/" + seed.serviceName + "/story",
		} {
			rec := getReq(b.handler, target, "")
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("flag OFF %s = %d %s, want core stub relay 200", target, rec.Code, rec.Body.String())
			}
		}
		if got := coreHits.Load(); got != before+4 {
			t.Errorf("core hits = %d (was %d), want +4 forwards", got, before)
		}
	})
}

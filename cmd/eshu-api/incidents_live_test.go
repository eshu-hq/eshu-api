// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/incidentread"
)

const incidentLiveKey = "incident-live-shared-key"

var incidentLiveClockRE = regexp.MustCompile(`"(observed_at|as_of)":"([^"]*)"`)

func normalizeIncidentLiveBody(body string) string {
	now := time.Now()
	return incidentLiveClockRE.ReplaceAllStringFunc(body, func(field string) string {
		parts := incidentLiveClockRE.FindStringSubmatch(field)
		stamp, err := time.Parse(time.RFC3339, parts[2])
		if err != nil || stamp.Sub(now).Abs() > 2*time.Minute {
			return field
		}
		return `"` + parts[1] + `":"NORMALIZED"`
	})
}

func seedIncidentLiveDB(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	chgTS := now.Add(-15 * time.Minute)
	evtTS := now.Add(-5 * time.Minute)
	const (
		svcURL = "https://example.pagerduty.com/services/PSVC1"
		digest = "sha256:liveimg123"
		commit = "deadbeef0123456789abcdef0123456789abcdef"
	)

	scopes := []struct{ scopeID, genID, kind, sys string }{
		{"pagerduty:account:prod", "gen-pd-prod", "pagerduty_account", "pagerduty"},
		{"pagerduty:account:alt", "gen-pd-alt", "pagerduty_account", "pagerduty"},
		{"catalog:backstage", "gen-cat", "service_catalog", "backstage"},
		{"ci:github:eshu", "gen-ci", "ci_cd", "github"},
		{"ci:github:eshu-supports", "gen-ci-sup", "ci_cd", "github"},
		{"kubernetes:cluster:prod", "gen-k8s", "kubernetes_cluster", "kubernetes"},
		{"terraform:state:prod", "gen-tf", "terraform_state", "terraform"},
		{"jira:cloud:prod", "gen-jira", "work_item", "jira_cloud"},
	}
	for _, s := range scopes {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, active_generation_id, payload)
			VALUES ($1, $2, $3, $1, $3, $1, $4, $4, 'active', $5, '{}'::jsonb)`,
			s.scopeID, s.kind, s.sys, now, s.genID)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
			VALUES ($1, $2, 'webhook', $3, $3, 'active')`,
			s.genID, s.scopeID, now)
	}

	insertFact := func(id, scopeID, genID, kind, sys, uri, recID string, ts time.Time, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, schema_version, collector_kind, fencing_token, source_confidence, source_system, source_fact_key, source_uri, source_record_id, observed_at, ingested_at, is_tombstone, payload, domain_family)
			VALUES ($1, $2, $3, $4, $1, '1.0.0', $5, 1, 'reported', $5, $1, $6, $7, $8, $8, FALSE, $9::jsonb, fact_domain_family($4))`,
			id, scopeID, genID, kind, sys, uri, recID, ts, payload)
	}

	insertFact("inc-live-1", "pagerduty:account:prod", "gen-pd-prod", "incident.record", "pagerduty",
		"https://example.pagerduty.com/incidents/PLIVE123", "PLIVE123", now,
		fmt.Sprintf(`{"provider":"pagerduty","status":"triggered","title":"checkout-api live spike","service":{"id":"PSVC1","summary":"checkout-api","url":%q}}`, svcURL))
	insertFact("inc-evt-1", "pagerduty:account:prod", "gen-pd-prod", "incident.lifecycle_event", "pagerduty",
		"https://example.pagerduty.com/incidents/PLIVE123", "EVT1", evtTS,
		fmt.Sprintf(`{"provider":"pagerduty","provider_event_id":"EVT1","provider_incident_id":"PLIVE123","created_at":%q}`, evtTS.Format(time.RFC3339)))

	// Ambiguous incident PLIVE409 across two scopes.
	insertFact("inc-amb-1", "pagerduty:account:prod", "gen-pd-prod", "incident.record", "pagerduty",
		"https://example.pagerduty.com/incidents/PLIVE409", "PLIVE409", now,
		`{"provider":"pagerduty","status":"triggered","title":"ambiguous A"}`)
	insertFact("inc-amb-2", "pagerduty:account:alt", "gen-pd-alt", "incident.record", "pagerduty",
		"https://example.pagerduty.com/incidents/PLIVE409", "PLIVE409", now,
		`{"provider":"pagerduty","status":"triggered","title":"ambiguous B"}`)

	insertFact("chg-own-1", "pagerduty:account:prod", "gen-pd-prod", "change.record", "pagerduty",
		"https://github.com/eshu/checkout/commit/live", "CHG-OWN-1", chgTS,
		fmt.Sprintf(`{"provider":"pagerduty","provider_change_id":"CHG-OWN-1","summary":"deploy","services":[{"id":"PSVC1"}],"timestamp":%q,"source_url":"https://github.com/eshu/checkout/commit/live"}`, chgTS.Format(time.RFC3339)))

	insertFact("op-link-1", "catalog:backstage", "gen-cat", "service_catalog.operational_link", "backstage",
		"backstage://catalog", "op-link-1", now,
		fmt.Sprintf(`{"provider":"backstage","entity_ref":"component:default/checkout-api","link_type":"pagerduty","title":"PagerDuty","url":%q}`, svcURL))

	insertFact("cat-corr-1", "catalog:backstage", "gen-cat", "reducer_service_catalog_correlation", "backstage",
		"backstage://catalog", "cat-corr-1", now,
		`{"provider":"backstage","entity_ref":"component:default/checkout-api","display_name":"Checkout API","repository_id":"repo-checkout","service_id":"service:checkout-api","outcome":"exact","reason":"catalog repository id matches"}`)

	// Container image identity via SECURITY INVOKER view container_image_identity_current_supports:
	// populate both an active support set (ci:github:eshu-supports) and the
	// view-backed current identity fact row (ci:github:eshu, outcome='exact').
	const setHex = "11"
	db.exec(t, `INSERT INTO container_image_identity_support_sets (set_id, scope_id, content_hash, support_count)
		VALUES (decode(repeat($1, 32), 'hex'), 'ci:github:eshu-supports', decode(repeat($1, 32), 'hex'), 1)`, setHex)
	db.exec(t, `INSERT INTO container_image_identity_supports (set_id, digest, support_id, image_ref, repository_id, outcome, identity_strength, source_revision, canonical_writes, source_repository_ids, workload_ids, service_ids, source_layers, evidence_fact_ids)
		VALUES (decode(repeat($1, 32), 'hex'), $2, decode(repeat('21', 32), 'hex'), $3, 'repo-other', 'exact_digest', 'explicit_digest', $4, 1, ARRAY['repo-other'], ARRAY['deploy/other'], ARRAY['service:other'], ARRAY['ci_build'], ARRAY['cicd-run-1'])`,
		setHex, "sha256:supportsetimg", "registry.example/other@sha256:supportsetimg", commit)
	db.exec(t, `UPDATE container_image_identity_scope_state
		SET active_set_id = decode(repeat($1, 32), 'hex'), last_set_id = decode(repeat($1, 32), 'hex'), last_set_hash = decode(repeat($1, 32), 'hex'),
		    source_system = 'github', collector_kind = 'github', source_confidence = 'derived', source_fact_key = 'img:live:sup', observed_at = $2, ingested_at = $2, fencing_token = 1
		WHERE scope_id = 'ci:github:eshu-supports' AND active_generation_id = 'gen-ci-sup'`, setHex, now)
	insertFact("img-live-1", "ci:github:eshu", "gen-ci", "reducer_container_image_identity", "github",
		"oci://registry.example/checkout", "img-live-1", now,
		fmt.Sprintf(`{"digest":%q,"image_ref":%q,"repository_id":"repo-checkout","source_repository_ids":["repo-checkout"],"outcome":"exact","identity_strength":"digest"}`,
			digest, "registry.example/checkout@"+digest))

	insertFact("cicd-run-1", "ci:github:eshu", "gen-ci", "reducer_ci_cd_run_correlation", "github",
		"https://github.com/eshu/checkout/actions/runs/42", "cicd-run-1", now,
		fmt.Sprintf(`{"provider":"github","run_id":"42","repository_id":"repo-checkout","commit_sha":%q,"artifact_digest":%q,"outcome":"exact"}`, commit, digest))

	insertFact("k8s-corr-1", "kubernetes:cluster:prod", "gen-k8s", "reducer_kubernetes_correlation", "kubernetes",
		"kubernetes://prod", "k8s-corr-1", now,
		fmt.Sprintf(`{"cluster_id":"prod","namespace":"payments","workload_name":"checkout-api-workload","workload_object_id":"k8s://prod/apps/v1/deployments/payments/checkout-api","image_ref":%q,"source_digest":%q,"outcome":"exact"}`,
			"registry.example/checkout@"+digest, digest))

	db.exec(t, `INSERT INTO content_entities (entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line, source_cache, metadata, indexed_at)
		VALUES ('decl-pd-1', 'repo-pagerduty-config', 'infra/pagerduty.tf', 'PagerDutyDeclaration', 'checkout_api', 1, 12, 'resource "pagerduty_service" "checkout_api" {}',
		        '{"source_class":"declared","service_name":"checkout-api","service_name_resolution":"literal","outcome":"exact","declaration_kind":"pagerduty_service"}'::jsonb, $1)`, now)

	insertFact("app-routing-1", "terraform:state:prod", "gen-tf", "incident_routing.applied_pagerduty_resource", "terraform",
		"terraform://prod", "app-routing-1", now,
		`{"source_class":"applied","source_kind":"terraform_state","outcome":"exact","resource_class":"service","terraform_state_address":"module.checkout.pagerduty_service.main","resource_type":"pagerduty_service","resource_name":"main","module_address":"module.checkout","provider_address":"registry.terraform.io/pagerduty/pagerduty","scope_id":"terraform:state:prod","state_generation_id":"gen-tf","state_lineage":"lin-1","backend_kind":"s3","locator_hash":"loc-1","declared_match_state":"matched","redaction_state":"none","provider_object_id":"PSVC1"}`)

	insertFact("obs-routing-1", "pagerduty:account:prod", "gen-pd-prod", "incident_routing.observed_pagerduty_service", "pagerduty",
		svcURL+"/observed", "obs-routing-1", now,
		fmt.Sprintf(`{"provider":"pagerduty","source_class":"observed","source_kind":"pagerduty_api","outcome":"exact","resource_class":"service","provider_object_id":"PSVC1","scope_id":"pagerduty:account:prod","declared_match_state":"matched","redaction_state":"none","service_id":"PSVC1","status":"active","source_url":%q}`, svcURL+"/observed"))

	db.exec(t, `INSERT INTO webhook_refresh_triggers (trigger_id, delivery_key, refresh_key, provider, event_kind, decision, delivery_id, repository_external_id, repository_full_name, default_branch, ref, target_sha, pull_request_number, pull_request_url, pull_request_title, status, received_at, updated_at)
		VALUES ('trg-live-1', 'del-1', 'ref-1', 'github', 'pull_request_merged', 'accepted', 'del-1', 'ext-1', 'eshu/checkout', 'main', 'refs/heads/main', $1, '42', 'https://github.com/eshu/checkout/pull/42', 'Fix OPS-123', 'queued', $2, $2)`,
		commit, now)

	insertFact("wi-live-1", "jira:cloud:prod", "gen-jira", "work_item.record", "jira_cloud",
		"jira://OPS-123", "OPS-123", now,
		`{"provider":"jira_cloud","provider_work_item_id":"10001","work_item_key":"OPS-123","summary":"Checkout live fix"}`)
}

// TestIncidentContextLive proves GET /api/v0/incidents/{incident_id}/context
// end-to-end against real PostgreSQL 18.7 through the full eshu-api boot path
// as a least-privilege incidentread.Grants role.
func TestIncidentContextLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: incident live proof needs PostgreSQL")
	}
	db := newRetireLiveDB(t, base)
	seedIncidentLiveDB(t, db)
	role := db.createLoginRole(t, "inc", incidentread.Grants())
	roleDSN := db.roleDSN(role, "auto")

	refDB := openContentReferencePool(t, db.dsn("", "", map[string]string{"sslmode": "disable"}))
	refMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        refDB,
		APIKey:                    incidentLiveKey,
		AuthEnforcementConfigured: true,
		Getenv:                    func(string) string { return "" },
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("reference NewCoreServeMux: %v", err)
	}
	refOrigin := coreAPIChain(refMux, api.DefaultV0Sunset)
	var coreHits atomic.Int32
	coreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		refOrigin.ServeHTTP(w, r)
	}))
	t.Cleanup(coreSrv.Close)

	bootHandler := func(t *testing.T, on string) (*boot, *bytes.Buffer) {
		t.Helper()
		if on == "1" {
			t.Setenv(pgpools.ReadDSNEnv, roleDSN)
		} else {
			t.Setenv(pgpools.ReadDSNEnv, "")
		}
		log, logs := jsonBootLog()
		s := newServer(incidentLiveKey, log)
		b, err := s.build()
		if err != nil {
			t.Fatalf("server.build(on=%s): %v\nlogs:\n%s", on, err, logs.String())
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, log) })
		return b, logs
	}

	onBoot, onLogs := bootHandler(t, "1")
	onHandler := onBoot.handler
	if !strings.Contains(onLogs.String(), `"lane":"incident"`) || !strings.Contains(onLogs.String(), "incident schema probe passed") {
		t.Fatalf("expected incident lane wired in boot logs:\n%s", onLogs.String())
	}

	serveReq := func(h http.Handler, target, auth, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("X-Correlation-ID", "inc-live-corr")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	t.Run("flag ON parity 200 400 404 409 401 and zero core calls", func(t *testing.T) {
		cases := []struct {
			name   string
			target string
			accept string
			want   int
		}{
			{"200 v0", "/api/v0/incidents/PLIVE123/context", "", http.StatusOK},
			{"200 envelope", "/api/v0/incidents/PLIVE123/context", api.EnvelopeMIME, http.StatusOK},
			{"200 v1 alias", "/api/v1/incidents/PLIVE123/context", "", http.StatusOK},
			{"400 invalid since", "/api/v0/incidents/PLIVE123/context?since=bad", "", http.StatusBadRequest},
			{"404 missing", "/api/v0/incidents/PLIVE404/context", "", http.StatusNotFound},
			{"409 ambiguous", "/api/v0/incidents/PLIVE409/context", "", http.StatusConflict},
		}
		refChain := deprecationHeadersMiddlewareForTest(refMux)
		for _, tc := range cases {
			before := coreHits.Load()
			got := serveReq(onHandler, tc.target, "Bearer "+incidentLiveKey, tc.accept)
			if coreHits.Load() != before {
				t.Fatalf("%s: flag ON contacted core (%d -> %d)", tc.name, before, coreHits.Load())
			}
			if got.Code != tc.want {
				t.Fatalf("%s: status=%d want %d body=%s", tc.name, got.Code, tc.want, got.Body.String())
			}
			want := serveReq(refChain, tc.target, "Bearer "+incidentLiveKey, tc.accept)
			if normalizeIncidentLiveBody(got.Body.String()) != normalizeIncidentLiveBody(want.Body.String()) {
				t.Errorf("%s: parity mismatch\ngot:  %s\nwant: %s", tc.name, got.Body.String(), want.Body.String())
			}
		}

		// Verify live seeded edges across every stage including container view + PR + work item + timeline.
		okBody := serveReq(onHandler, "/api/v0/incidents/PLIVE123/context", "Bearer "+incidentLiveKey, "").Body.String()
		for _, fragment := range []string{
			"PLIVE123", "EVT1", "CHG-OWN-1", "decl-pd-1", "app-routing-1",
			"obs-routing-1", "op-link-1", "cat-corr-1", "sha256:liveimg123",
			"checkout-api-workload", "cicd-run-1", "trg-live-1", "wi-live-1",
			`"missing_evidence":[]`, `"ambiguous_evidence":[]`,
		} {
			if !strings.Contains(okBody, fragment) {
				t.Errorf("live 200 missing %q in:\n%s", fragment, okBody)
			}
		}

		before := coreHits.Load()
		unauth := serveReq(onHandler, "/api/v0/incidents/PLIVE123/context", "", "")
		if unauth.Code != http.StatusUnauthorized || coreHits.Load() != before {
			t.Fatalf("keyless = (%d, core=%d->%d), want 401/0", unauth.Code, before, coreHits.Load())
		}
	})

	t.Run("flag OFF rollback fails closed locally and opens no reader pool", func(t *testing.T) {
		offBoot, offLogs := bootHandler(t, "0")
		if slices.Contains(closerNames(offBoot), pgPoolsCloser) {
			t.Fatalf("absent DSN opened incident reader pool; closers=%v", closerNames(offBoot))
		}
		if strings.Contains(offLogs.String(), "incident reader pool configured") ||
			strings.Contains(offLogs.String(), "incident schema probe") ||
			strings.Contains(offLogs.String(), `"msg":"wave compute lane wired","lane":"incident"`) {
			t.Fatalf("absent DSN wired incident lane:\n%s", offLogs.String())
		}
		if !strings.Contains(offLogs.String(), `"msg":"wave compute lane is unconfigured","lane":"incident"`) {
			t.Fatalf("absent DSN missing unconfigured incident lane log:\n%s", offLogs.String())
		}
		before := coreHits.Load()
		rec := serveReq(offBoot.handler, "/api/v0/incidents/PLIVE123/context", "Bearer "+incidentLiveKey, "")
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unconfigured") || coreHits.Load() != before {
			t.Fatalf("flag OFF = (%d %s, core=%d->%d), want fail-closed 503 unconfigured / 0", rec.Code, rec.Body.String(), before, coreHits.Load())
		}
	})

	t.Run("live column necessity on container_image_identity_current_supports and fact_records", func(t *testing.T) {
		cfg, err := incidentread.LoadConfig(func(k string) string {
			if k == pgpools.ReadDSNEnv {
				return roleDSN
			}
			return ""
		})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := incidentread.Open(cfg, incidentread.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
			DB: pool, APIKey: incidentLiveKey, AuthEnforcementConfigured: true,
			Governance: coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
			Profile:    coreserve.QueryProfile("production"),
		})
		if err != nil {
			t.Fatal(err)
		}

		// Test revoking each of the 16 granted columns of fact_records against live HTTP 200 execution.
		var requiredFactCols, unusedAtRuntimeCols []string
		for _, g := range incidentread.Grants() {
			if g.Table != "fact_records" {
				continue
			}
			for _, col := range g.Columns {
				db.exec(t, fmt.Sprintf(`REVOKE SELECT (%s) ON TABLE public.fact_records FROM %s`, pgx.Identifier{col}.Sanitize(), role.name))
				rec := serveReq(mux, "/api/v0/incidents/PLIVE123/context", "Bearer "+incidentLiveKey, "")
				db.exec(t, fmt.Sprintf(`GRANT SELECT (%s) ON TABLE public.fact_records TO %s`, pgx.Identifier{col}.Sanitize(), role.name))
				if rec.Code != http.StatusOK {
					requiredFactCols = append(requiredFactCols, col)
				} else {
					unusedAtRuntimeCols = append(unusedAtRuntimeCols, col)
				}
			}
		}
		slices.Sort(requiredFactCols)
		slices.Sort(unusedAtRuntimeCols)
		t.Logf("LIVE_FACT_COLS required=%v unused=%v", requiredFactCols, unusedAtRuntimeCols)
		if len(unusedAtRuntimeCols) > 0 {
			t.Errorf("over-granted fact_records columns found at live PG execution: %v (required=%v)", unusedAtRuntimeCols, requiredFactCols)
		}

		// Revoking an underlay column on container_image_identity_supports also fails
		// live execution through the SECURITY INVOKER view.
		db.exec(t, fmt.Sprintf(`REVOKE SELECT ("digest") ON TABLE public.container_image_identity_supports FROM %s`, role.name))
		revokedRec := serveReq(mux, "/api/v0/incidents/PLIVE123/context", "Bearer "+incidentLiveKey, "")
		db.exec(t, fmt.Sprintf(`GRANT SELECT ("digest") ON TABLE public.container_image_identity_supports TO %s`, role.name))
		if revokedRec.Code == http.StatusOK {
			t.Fatalf("revoking view underlay column container_image_identity_supports.digest unexpectedly returned 200")
		}
	})
}

func deprecationHeadersMiddlewareForTest(reference http.Handler) http.Handler {
	return coreAPIChain(reference, api.DefaultV0Sunset)
}

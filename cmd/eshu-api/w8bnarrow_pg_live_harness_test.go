// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
)

const w8bPGTestAPIKey = "w8b-pg-live-shared-key"

func seedW8bNarrowPGCorpus(t *testing.T, db *retireLiveDB) {
	t.Helper()
	db.exec(t, "REVOKE ALL ON SCHEMA public FROM PUBLIC")
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// 1. Work-item evidence scope + active generation + 3 work-item facts (#313).
	db.exec(t, `INSERT INTO ingestion_scopes(scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, active_generation_id, payload)
		VALUES ($1, 'project', 'jira', 'TEST', 'jira', 'p0', $2, $2, 'active', $3, '{"project_key":"TEST"}'::jsonb)`,
		"jira:proj:TEST", now, "gen_wi_1")
	db.exec(t, `INSERT INTO scope_generations(generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, activated_at)
		VALUES ($1, $2, 'manual', $3, $3, 'active', $3)`,
		"gen_wi_1", "jira:proj:TEST", now)

	wiFacts := []struct {
		id, key, providerID, title string
		offset                     time.Duration
	}{
		{"wi_fact_1", "TEST-101", "10001", "First work item", 1 * time.Second},
		{"wi_fact_2", "TEST-102", "10002", "Second work item", 2 * time.Second},
		{"wi_fact_3", "TEST-103", "10003", "Third work item", 3 * time.Second},
	}
	for _, f := range wiFacts {
		payload := `{"provider":"jira_cloud","project_key":"TEST","work_item_key":"` + f.key + `","provider_work_item_id":"` + f.providerID + `","linked_repository_id":"repo-canon-1","title":"` + f.title + `"}`
		db.exec(t, `INSERT INTO fact_records(fact_id, scope_id, generation_id, fact_kind, schema_version, collector_kind, source_confidence, source_system, source_fact_key, stable_fact_key, observed_at, ingested_at, is_tombstone, payload, domain_family)
			VALUES ($1, $2, $3, 'work_item.record', '1.0.0', 'jira', 'declared', 'jira', $1, $1, $4, $4, false, $5::jsonb, fact_domain_family('work_item.record'))`,
			f.id, "jira:proj:TEST", "gen_wi_1", now.Add(f.offset), payload)
	}
	// Seed a current-state work item row so /api/v0/work-items and
	// /api/v0/work-items/{work_item_key} exercise live Postgres row scanning.
	db.exec(t, `INSERT INTO work_items_current (
		scope_id, provider, provider_work_item_id, work_item_key, generation_id,
		fact_id, project_key, project_name, issue_type, status, priority,
		resolution, summary, source_url, parent_key, epic_key,
		sprint_name, sprint_state, labels, components, fix_versions,
		subtask_keys, issue_links, linked_repository_ids, external_links,
		created_at, updated_at, resolved_at, observed_at
	) VALUES (
		'jira:proj:TEST', 'jira_cloud', '10001', 'TEST-101', 'gen_wi_1',
		'wi_fact_1', 'TEST', 'Test Project', 'Story', 'In Progress', 'High',
		'', 'First work item', 'https://jira.example/browse/TEST-101', '', 'TEST-1',
		'Sprint 1', 'active', ARRAY['payments'], ARRAY['api'], ARRAY['1.0.0'],
		ARRAY[]::text[], '[]'::jsonb, ARRAY['repo-canon-1'], '[]'::jsonb,
		$1, $1, NULL, $1
	)`, now.Add(time.Second))

	// 2. Service-catalog repository scopes (canonical + non-canonical slug + ambiguous slug) (#276).
	// Core's local-descriptor evidence query derives the scope id as
	// scope.GitRepositoryScopePrefix ("git-repository-scope:") + repositoryID.
	db.exec(t, `INSERT INTO ingestion_scopes(scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, active_generation_id, payload)
		VALUES ($1, 'repository', 'git', 'org/demo-service', 'git', 'p0', $2, $2, 'active', $3, '{"repo_id":"repo-canon-1","repo_slug":"org/demo-service","name":"demo-service"}'::jsonb)`,
		"git-repository-scope:repo-canon-1", now, "gen_repo_1")
	db.exec(t, `INSERT INTO scope_generations(generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, activated_at)
		VALUES ($1, $2, 'manual', $3, $3, 'active', $3)`,
		"gen_repo_1", "git-repository-scope:repo-canon-1", now)

	// Two extra repository scopes sharing an ambiguous repo_slug for 409 parity.
	db.exec(t, `INSERT INTO ingestion_scopes(scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, active_generation_id, payload)
		VALUES ($1, 'repository', 'git', 'org/shared-slug-a', 'git', 'p0', $2, $2, 'active', $3, '{"repo_id":"repo-ambig-a","repo_slug":"org/shared-slug","name":"shared-a"}'::jsonb)`,
		"git-repository-scope:repo-ambig-a", now, "gen_ambig_a")
	db.exec(t, `INSERT INTO ingestion_scopes(scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, active_generation_id, payload)
		VALUES ($1, 'repository', 'git', 'org/shared-slug-b', 'git', 'p0', $2, $2, 'active', $3, '{"repo_id":"repo-ambig-b","repo_slug":"org/shared-slug","name":"shared-b"}'::jsonb)`,
		"git-repository-scope:repo-ambig-b", now, "gen_ambig_b")

	// Service catalog correlation fact + local descriptor source fact with non-empty source_uri.
	db.exec(t, `INSERT INTO fact_records(fact_id, scope_id, generation_id, fact_kind, schema_version, collector_kind, source_confidence, source_system, source_fact_key, stable_fact_key, source_uri, observed_at, ingested_at, is_tombstone, payload, domain_family)
		VALUES ($1, $2, $3, 'reducer_service_catalog_correlation', '1.0.0', 'reducer', 'declared', 'eshu', $1, $1, NULL, $4, $4, false, $5::jsonb, fact_domain_family('reducer_service_catalog_correlation'))`,
		"sc_corr_1", "git-repository-scope:repo-canon-1", "gen_repo_1", now.Add(time.Second),
		`{"repository_id":"repo-canon-1","entity_ref":"component:default/demo-svc","service_id":"svc-demo","workload_id":"wl-demo","owner_ref":"group:default/platform","correlation_kind":"catalog_entity_to_repository"}`)
	db.exec(t, `INSERT INTO fact_records(fact_id, scope_id, generation_id, fact_kind, schema_version, collector_kind, source_confidence, source_system, source_fact_key, stable_fact_key, source_uri, observed_at, ingested_at, is_tombstone, payload, domain_family)
		VALUES ($1, $2, $3, 'service_catalog.entity', '1.0.0', 'git', 'declared', 'git', $1, $1, 'catalog-info.yaml', $4, $4, false, $5::jsonb, fact_domain_family('service_catalog.entity'))`,
		"sc_desc_1", "git-repository-scope:repo-canon-1", "gen_repo_1", now.Add(2*time.Second),
		`{"entity_ref":"component:default/demo-svc","name":"demo-svc","kind":"Component","repository_id":"repo-canon-1"}`)
}

type w8bLiveResponse struct {
	status      int
	contentType string
	retryAfter  string
	body        string
}

func buildReferenceCoreMux(t *testing.T, adminDSN string) http.Handler {
	t.Helper()
	pool := openContentReferencePool(t, adminDSN)
	mux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        pool,
		Graph:                     nil,
		Profile:                   contentQueryProfile,
		APIKey:                    w8bPGTestAPIKey,
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		GovernanceAudit:           nil,
		Getenv:                    func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("reference NewCoreServeMux: %v", err)
	}
	return coreAPIChain(mux, api.DefaultV0Sunset)
}

func issueW8bLiveReq(h http.Handler, method, target, authHeader, cookie, accept string) w8bLiveResponse {
	req := httptest.NewRequest(method, target, nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	// Bypass the #12490 short-TTL readcache so live DB parity and
	// grant-revocation probes hit PostgreSQL on every request.
	req.Header.Set("Cache-Control", "no-store")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	bodyBytes, _ := io.ReadAll(rec.Result().Body)
	return w8bLiveResponse{
		status:      rec.Code,
		contentType: rec.Header().Get("Content-Type"),
		retryAfter:  rec.Header().Get("Retry-After"),
		body:        string(bodyBytes),
	}
}

func assertDifferentialMatch(t *testing.T, label string, got, want w8bLiveResponse) {
	t.Helper()
	if got.status != want.status {
		t.Fatalf("%s: status = %d (body=%s), want %d (body=%s)", label, got.status, got.body, want.status, want.body)
	}
	if got.contentType != want.contentType {
		t.Fatalf("%s: Content-Type = %q, want %q", label, got.contentType, want.contentType)
	}
	if got.status == http.StatusNotFound && !strings.HasPrefix(strings.TrimSpace(got.body), "{") {
		if strings.TrimSpace(got.body) != strings.TrimSpace(want.body) {
			t.Fatalf("%s: text body = %q, want %q", label, got.body, want.body)
		}
		return
	}
	var gotVal, wantVal any
	if err := json.Unmarshal([]byte(got.body), &gotVal); err != nil {
		t.Fatalf("%s: unmarshal got JSON: %v\nbody=%s", label, err, got.body)
	}
	if err := json.Unmarshal([]byte(want.body), &wantVal); err != nil {
		t.Fatalf("%s: unmarshal want JSON: %v\nbody=%s", label, err, want.body)
	}
	stripTransientMeta(gotVal)
	stripTransientMeta(wantVal)
	if !reflect.DeepEqual(gotVal, wantVal) {
		gotB, _ := json.MarshalIndent(gotVal, "", "  ")
		wantB, _ := json.MarshalIndent(wantVal, "", "  ")
		t.Fatalf("%s: JSON diff:\ngot:\n%s\nwant:\n%s", label, gotB, wantB)
	}
}

func stripTransientMeta(v any) {
	m, ok := v.(map[string]any)
	if !ok {
		return
	}
	if meta, ok := m["meta"].(map[string]any); ok {
		delete(meta, "request_id")
		delete(meta, "timestamp")
		delete(meta, "generated_at")
	}
	if tr, ok := m["truth"].(map[string]any); ok {
		delete(tr, "evaluated_at")
	}
	for _, child := range m {
		stripTransientMeta(child)
	}
}

func roleDSNWithParams(t *testing.T, baseDSN string, r liveRole, extra map[string]string) string {
	t.Helper()
	u, err := url.Parse(baseDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(r.name, r.password)
	q := u.Query()
	for k, v := range extra {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func openCoreSpyServer(t *testing.T, refHandler http.Handler) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if refHandler != nil {
			refHandler.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"from":"core"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func newBootedW8bHarness(t *testing.T, coreURL string, env map[string]string) (*boot, *api.Server, http.Handler, *telemetry) {
	t.Helper()
	getenv := func(k string) string { return env[k] }
	b := &boot{}
	srv := api.NewServer(w8bPGTestAPIKey)
	chains := &supplyChainChainSource{}
	log := slog.New(slog.DiscardHandler)
	// The reader runtimes resolve the cohesive read pool from the
	// boot (#889); stage it the production way before building them.
	stagePGPools(t, b, srv, getenv, log)

	b.workItemReader = newWorkItemReaderRuntime(b, srv, getenv, log)
	if err := applyWorkItemEvidenceCompute(srv, getenv, w8bPGTestAPIKey, b.workItemReader.source, chains, buildWorkItemMuxForFlag, log); err != nil {
		t.Fatalf("applyWorkItemEvidenceCompute: %v", err)
	}
	b.serviceCatalogReader = newServiceCatalogReaderRuntime(b, srv, getenv, log)
	if err := applyServiceCatalogCompute(srv, getenv, w8bPGTestAPIKey, b.serviceCatalogReader.source, chains, buildServiceCatalogMuxForFlag, log); err != nil {
		t.Fatalf("applyServiceCatalogCompute: %v", err)
	}
	t.Cleanup(func() {
		for _, cl := range b.closers() {
			cl.close(context.Background())
		}
	})
	var tel *telemetry
	if b.workItemReader != nil && b.workItemReader.tel != nil {
		tel = b.workItemReader.tel
	} else if b.serviceCatalogReader != nil && b.serviceCatalogReader.tel != nil {
		tel = b.serviceCatalogReader.tel
	}
	return b, srv, srv.Handler(api.DefaultV0Sunset), tel
}

func assertSuperuserOpenAndPingFails(t *testing.T, ctx context.Context, db *sql.DB, label string) {
	t.Helper()
	err := db.PingContext(ctx)
	if err == nil {
		t.Fatalf("%s: PingContext succeeded for forbidden role/mode, want refusal", label)
	}
}

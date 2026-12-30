// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// Seed and serving helpers for TestDocumentationReaderLive, shaped on
// the census seed (docs/decisions/documentation-census.md
// "Handler-valid differential requests"): scope s1 with payload.repo
// r1 and source_key name1, superseded g1 and active g2; scope s2 with
// no active generation; a readable finding in each of g1 and g2 and a
// denied one in g2; a readable packet (find_1/pkt_1/v2) and a denied
// one (find_2/pkt_2); a source and a section fact in g2. Every
// observed_at is a fixed January instant, so a session TimeZone of
// America/New_York renders -05:00.

// documentationLiveObservedAt is every seeded fact's observed_at.
var documentationLiveObservedAt = time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)

// seedDocumentationLive plants the census seed.
func seedDocumentationLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	at := documentationLiveObservedAt
	scope := func(id, sourceKey, payload string) {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id, payload)
			VALUES ($1, 'documentation', 'docs', $2, 'documentation', $1, $3, $3, 'active', NULL, $4::jsonb)`, id, sourceKey, at, payload)
	}
	generation := func(id, scopeID, status string) {
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
			VALUES ($1, $2, 'test', $3, $3, $4)`, id, scopeID, at, status)
	}
	scope("s1", "name1", `{"repo":"r1"}`)
	scope("s2", "name2", `{"repo":"r2"}`)
	generation("g1", "s1", "superseded")
	generation("g2", "s1", "active")
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = 'g2' WHERE scope_id = 's1'`)

	fact := func(id, scopeID, gen, kind, sourceURI, sourceRecord, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system,
			source_fact_key, source_uri, source_record_id, observed_at, ingested_at, is_tombstone, payload, domain_family)
			VALUES ($1, $2, $3, $4, $1, 'docs', $1, NULLIF($5, ''), NULLIF($6, ''), $7, $7, FALSE, $8::jsonb, fact_domain_family($4))`,
			id, scopeID, gen, kind, sourceURI, sourceRecord, at, payload)
	}
	const readable = `"permissions":{"viewer_can_read_source":true,"source_acl_evaluated":true},"states":{"permission_decision":"allowed","freshness_state":"fresh"}`
	const denied = `"permissions":{"viewer_can_read_source":false,"source_acl_evaluated":true,"denied_reason":"source ACL denies the viewer"},"states":{"permission_decision":"denied","freshness_state":"fresh"}`
	fact("dl-find-g1", "s1", "g1", "documentation_finding", "", "",
		`{"finding_id":"find_g1","finding_type":"stale_reference","source_id":"src1","document_id":"doc1","status":"open","truth_level":"derived","freshness_state":"fresh",`+readable+`}`)
	fact("dl-find-1", "s1", "g2", "documentation_finding", "", "",
		`{"finding_id":"find_1","finding_type":"stale_reference","source_id":"src1","document_id":"doc1","status":"open","truth_level":"derived","freshness_state":"fresh","target_id":"t1","target_kind":"service",`+readable+`}`)
	fact("dl-find-2", "s1", "g2", "documentation_finding", "", "",
		`{"finding_id":"find_2","finding_type":"stale_reference","source_id":"src2","document_id":"doc2","status":"open","truth_level":"derived","freshness_state":"fresh",`+denied+`}`)
	fact("dl-pkt-1", "s1", "g2", "documentation_evidence_packet", "", "",
		`{"packet_id":"pkt_1","packet_version":"v2","finding_id":"find_1",`+readable+`}`)
	fact("dl-pkt-2", "s1", "g2", "documentation_evidence_packet", "", "",
		`{"packet_id":"pkt_2","packet_version":"v1","finding_id":"find_2",`+denied+`}`)
	fact("dl-src-1", "s1", "g2", "documentation_source", "https://docs.example/src1", "rec-src1",
		`{"source_id":"src1","title":"hello runbook","target_id":"t1","target_kind":"service"}`)
	fact("dl-sec-1", "s1", "g2", "documentation_section", "https://docs.example/src1#a", "rec-sec1",
		`{"source_id":"src1","document_id":"doc1","section_id":"sec1","heading":"hello"}`)
}

// documentationLiveRoleDSN is the reader role's DSN with the session
// TimeZone pinned by the libpq "timezone" startup parameter.
func documentationLiveRoleDSN(db *retireLiveDB, role liveRole, tz string) string {
	return db.dsn(role.name, role.password, map[string]string{"plan_cache_mode": "auto", "sslmode": "disable", "timezone": tz})
}

// documentationLiveServer boots the findings lanes as the real binary
// does, with the documentation flag on and the reader DSN, and returns
// the server's full handler and the boot. It fails unless the probe
// passed.
func documentationLiveServer(t *testing.T, dsn string) (http.Handler, *boot) {
	t.Helper()
	log, logs := bootLog()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	env := bootEnv(map[string]string{
		pgpools.ReadDSNEnv:      dsn,
		pgpools.ReadMaxConnsEnv: "4",
	})
	stagePGPools(t, b, srv, env, log)
	if err := applyFindingsLanes(b, srv, env, "key", newGraphReadRuntime(b, env), &supplyChainChainSource{}, log); err != nil {
		t.Fatalf("applyFindingsLanes: %v", err)
	}
	if !strings.Contains(logs.String(), `"db_ready":true`) || !strings.Contains(logs.String(), "pg pool schema probe passed") {
		t.Fatalf("boot logs = %s, want a passed probe and db_ready=true", logs.String())
	}
	return srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))), b
}

// documentationLiveCoreMux is findingsLiveCoreMux with no graph.
func documentationLiveCoreMux(t *testing.T, db *retireLiveDB, tz string) http.Handler {
	t.Helper()
	return findingsLiveCoreMux(t, db, tz, nil)
}

// findingsLiveCoreMux is the core side of the differential: the pinned
// library mux over the scratch database as the fixture superuser, with
// the same session TimeZone and deployment values.
func findingsLiveCoreMux(t *testing.T, db *retireLiveDB, tz string, graph localquery.GraphQuery) http.Handler {
	t.Helper()
	pool, err := sql.Open("pgx", db.dsn("", "", map[string]string{"sslmode": "disable", "timezone": tz}))
	if err != nil {
		t.Fatalf("open core pool: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	mux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        pool,
		Graph:                     graph,
		APIKey:                    "key",
		AuthEnforcementConfigured: true,
		Profile:                   localquery.QueryProfile("production"),
		GraphBackend:              localquery.GraphBackend("neo4j"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// documentationLiveAnswer is one served answer: what the differentials
// compare byte for byte.
type documentationLiveAnswer struct {
	code                    int
	body                    string
	contentType, retryAfter string
}

// documentationLiveServe issues one shared-key GET with a fixed
// correlation ID and the given Accept, recording store spans into rec
// when it is not nil.
func documentationLiveServe(handler http.Handler, target, accept string, rec *storespans.RecordingStoreSpans) documentationLiveAnswer {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("X-Correlation-ID", "documentation-live")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if rec != nil {
		req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), rec))
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return documentationLiveAnswer{w.Code, w.Body.String(), w.Header().Get("Content-Type"), w.Header().Get("Retry-After")}
}

// documentationLiveTargets is the census differential request set
// (docs/decisions/documentation-census.md), under /api/v0.
func documentationLiveTargets() []string {
	const base = "/api/v0/documentation/"
	var out []string
	for _, p := range []string{
		"evidence-packets/pkt_1/freshness", "evidence-packets/pkt_1/freshness?packet_version=v1",
		"evidence-packets/%20/freshness", "evidence-packets/pkt_2/freshness", "evidence-packets/nope/freshness",
		"facts?scope_id=s1", "facts?scope_id=s1&fact_kind=documentation_source", "facts?target_id=t1",
		"facts?source_id=src1&q=hello", "facts?scope_id=s2", "facts?scope_id=nope",
		"facts?scope_id=s1&generation_id=g1", "facts?repo=name1", "facts", "facts?scope_id=s1&fact_kind=bogus",
		"facts?source_system=docs", "facts?source_system=nope",
		"facts?scope_id=s1&limit=0", "facts?scope_id=s1&cursor=-1", "facts?scope_id=s1&updated_since=x",
		"findings", "findings?scope_id=s1", "findings?scope_id=s1&generation_id=g1", "findings?repo=r1",
		"findings?scope_id=s2", "findings?target_id=zzz&scope_id=s1", "findings?target_id=t1&target_kind=repository",
		"findings?limit=201", "findings?cursor=-1", "findings?updated_since=x",
		"findings/count", "findings/count?scope_id=s1&status=open", "findings/count?scope_id=nope",
		"findings/inventory", "findings/inventory?group_by=source_id&limit=1", "findings/inventory?scope_id=nope",
		"findings/inventory?group_by=bogus", "findings/inventory?limit=501", "findings/inventory?offset=10001",
		"findings/find_1/evidence-packet", "findings/%20/evidence-packet", "findings/find_2/evidence-packet",
		"findings/nope/evidence-packet",
		"search?q=hello", "search?q=hello&scope_id=s1", "search?q=nope&scope_id=s1",
		"search?source_system=docs", "search?source_system=nope",
		"search?q=hello&source_system=docs", "search?q=hello&source_system=nope",
	} {
		out = append(out, base+p)
	}
	return out
}

// documentationLiveIdentity asserts the reader pool's session runs as
// the reader role on the primary.
func documentationLiveIdentity(t *testing.T, b *boot, role liveRole) {
	t.Helper()
	reader, missing, err := b.findingsReader.source()
	if err != nil || len(missing) != 0 || reader == nil {
		t.Fatalf("source = (%v, %v, %v), want the probed reader", reader, missing, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var user string
	if err := reader.DB.QueryRowContext(ctx, `SELECT current_user`).Scan(&user); err != nil {
		t.Fatalf("identity query: %v", err)
	}
	if user != role.name {
		t.Fatalf("session user %q, want the reader role %q", user, role.name)
	}
}

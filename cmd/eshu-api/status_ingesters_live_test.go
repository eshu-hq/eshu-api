// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// statusLiveEnv is the flag-ON status environment over dsn, with
// every sibling lane blanked so only the status lane wires. gates
// carries the operator's two summary gate settings for this leg;
// both start blanked so an ambient value cannot leak into a leg.
func statusLiveEnv(dsn string, gates map[string]string) map[string]string {
	env := map[string]string{
		api.StatusComputeEnvVar:      "true",
		statusread.DSNEnv:            dsn,
		statusread.MaxConnsEnv:       "",
		statusSummaryReadEnv:         "",
		statusSummaryStaleEnv:        "",
		api.SupplyChainComputeEnvVar: "",
		supplyread.DSNEnv:            "",
		"ESHU_API_AUTH_COMPUTE":      "",
		"ESHU_API_ADMIN_READ_DSN":    "",
		"ESHU_API_AUTH_READ_DSN":     "",
		ackFlag:                      "",
		retireFlag:                   "",
	}
	for k, v := range gates {
		env[k] = v
	}
	return env
}

// seedStatusIngestersLive plants the smallest snapshot state that
// makes the list enrichment non-vacuous: one active scope and
// generation, one enabled collector instance (the coordinator's
// collector_instances count), and one outstanding reducer work
// item on the active generation (queue_outstanding). Health then
// derives from live rows instead of the empty-database defaults.
func seedStatusIngestersLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
VALUES ('st-scope', 'repository', 'git', 'st-scope', 'git', 'p', $1, $1, 'active', '{}')`, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ('st-scope-gen', 'st-scope', 'scheduled', $1, $1, 'active')`, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = 'st-scope-gen' WHERE scope_id = 'st-scope'`)
	db.exec(t, `INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, bootstrap, claims_enabled, configuration, last_observed_at, deactivated_at, created_at, updated_at)
VALUES ('st-coll', 'git', 'scheduled', TRUE, FALSE, FALSE, '{"scan_interval":"15m"}'::jsonb, $1, NULL, $1, $1)`, now)
	db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, payload, created_at, updated_at)
VALUES ('st-work-1', 'st-scope', 'st-scope-gen', 'reducer', 'repository_index', 'pending', '{}', $1, $1)`, now)
	db.exec(t, `ANALYZE fact_work_items`)
}

var statusIngestersLiveInputs = []struct {
	name   string
	target string
	accept string
	want   int
}{
	{"list status", "/api/v0/status/ingesters", "", http.StatusOK},
	{"list status envelope", "/api/v0/status/ingesters", api.EnvelopeMIME, http.StatusOK},
	{"list alias", "/api/v0/ingesters", "", http.StatusOK},
	{"list alias envelope", "/api/v0/ingesters", api.EnvelopeMIME, http.StatusOK},
	{"list trailing slash", "/api/v0/status/ingesters/", "", http.StatusNotFound},
	{"detail oracle", "/api/v0/status/ingesters/repository", "", http.StatusOK},
	{"detail oracle alias", "/api/v0/ingesters/repository", "", http.StatusOK},
	{"detail unknown", "/api/v0/status/ingesters/nope", "", http.StatusNotFound},
}

// TestStatusIngestersLive is the #289 live proof: a role holding
// only the statusread manifest must answer byte-identically to the
// owner-backed mux. The list legs run through the real boot
// (screamingCore proves zero core contact); the detail legs are
// the grant oracle — the detail handler runs the identical
// snapshot selection strictly, so it answers 200 exactly when
// every statement the list's enrichment runs is granted, and it is
// compared owner-mux vs role-mux here; since PR1 dest wires the
// detail route itself, and its boot-level proof is
// TestStatusIngesterDetailLive.
func TestStatusIngestersLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status ingesters proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusIngestersLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := statusread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "sti", slices.Concat(manifest, probeRows))
	seedStatusIngestersLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	for _, mode := range []string{"auto", "force_custom_plan", "force_generic_plan"} {
		t.Run("matrix/"+mode, func(t *testing.T) { requireStatusIngestersMatrix(t, db, reader, reference, mode, nil) })
	}
	t.Run("summary reader on", func(t *testing.T) {
		gates := map[string]string{statusSummaryReadEnv: "true", statusSummaryStaleEnv: "90s"}
		ref := supplyReferenceMux(t, ownerDB, gates)
		requireStatusIngestersMatrix(t, db, reader, ref, "auto", gates)
	})
	// The claimable-signal statement runs only when a pacing latch
	// is engaged (the threshold env keys are outside the mux
	// getenv allowlist on this lane). Engage one and re-run the
	// matrix so that conditional statement executes under the
	// manifest-only role too.
	db.exec(t, `INSERT INTO workflow_claim_pacing (signal, domain, engaged, engaged_at, updated_at)
VALUES ('reducer_source', 'git', TRUE, $1, $1)`, time.Now().UTC())
	t.Run("matrix/latch engaged", func(t *testing.T) { requireStatusIngestersMatrix(t, db, reader, reference, "auto", nil) })
	t.Run("least privilege", func(t *testing.T) { requireStatusIngestersLeastPrivilege(t, db, reader) })
	t.Run("column necessity", func(t *testing.T) {
		for _, drop := range []struct{ table, column string }{
			{"ingestion_scopes", "status"},
			{"scope_generations", "freshness_hint"},
			{"fact_work_items", "payload"},
			{"collector_instances", "configuration"},
			{"workflow_work_items", "status"},
			{"status_summary_snapshots", "rows"},
			{"semantic_extraction_jobs", "budget_metadata"},
			{"aws_scan_status", "status"},
		} {
			short := withoutColumn(manifest, drop.table, coreserve.AdminMutationPrivilegeSelect, drop.column)
			weak := db.createLoginRole(t, "stw", slices.Concat(short, probeRows))
			b, logs := bootRetireLane(t, statusLiveEnv(db.roleDSN(weak, "auto"), nil))
			if strings.Contains(logs.String(), `"msg":"status compute lane wired","flag":"ESHU_API_STATUS_COMPUTE","store_ready":true`) {
				t.Errorf("drop %s.%s: lane wired store-ready; logs:\n%s", drop.table, drop.column, logs.String())
			}
			rec := bootScannerIdentical(b.handler, "key", "/api/v0/status/ingesters", "")
			if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "queue_outstanding") {
				t.Errorf("drop %s.%s: list = %d %q, want the static 200 (probe must refuse store-ready)", drop.table, drop.column, rec.Code, rec.Body.String())
			}
		}
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		b, logs := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
		if !strings.Contains(logs.String(), `"store_ready":true`) {
			t.Fatalf("lane not store-ready; logs:\n%s", logs.String())
		}
		roleDB, err := sql.Open("pgx", db.roleDSN(reader, "auto"))
		if err != nil {
			t.Fatalf("open role pool: %v", err)
		}
		t.Cleanup(func() { _ = roleDB.Close() })
		ref := supplyReferenceMux(t, roleDB, nil)
		db.exec(t, fmt.Sprintf(`REVOKE SELECT (payload) ON TABLE "public"."fact_work_items" FROM "%s"`, reader.name))
		defer db.exec(t, fmt.Sprintf(`GRANT SELECT (payload) ON TABLE "public"."fact_work_items" TO "%s"`, reader.name))
		skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
		// The list degrades to the static shape on both sides,
		// byte-identically — the handler discards the read error.
		want := bootScannerIdentical(ref, "key", "/api/v0/status/ingesters", "")
		got := bootScannerIdentical(b.handler, "key", "/api/v0/status/ingesters", "")
		assertStatusParity(t, "grant revoked list", got, want, skip)
		if got.Code != http.StatusOK || strings.Contains(got.Body.String(), "queue_outstanding") {
			t.Errorf("revoked list = %d %q, want the degraded static 200", got.Code, got.Body.String())
		}
		// The strict detail oracle surfaces the same revoke as the
		// library 500 on the role-backed mux.
		if rec := bootScannerIdentical(ref, "key", "/api/v0/status/ingesters/repository", ""); rec.Code != http.StatusInternalServerError {
			t.Errorf("revoked detail = %d %q, want the library 500", rec.Code, rec.Body.String())
		}
	})
	t.Run("store down", func(t *testing.T) {
		b, _ := bootRetireLane(t, statusLiveEnv("postgres://status_role:pw@127.0.0.1:1/eshu?sslmode=disable", nil))
		rec := bootScannerIdentical(b.handler, "key", "/api/v0/status/ingesters", "")
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "queue_outstanding") {
			t.Errorf("list dead store = %d %q, want the static 200", rec.Code, rec.Body.String())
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
		env := statusLiveEnv(db.roleDSN(reader, "auto"), nil)
		env[api.StatusComputeEnvVar] = ""
		b, _ := bootRetireLane(t, env)
		if b.statusReader.db != nil || slices.Contains(closerNames(b), statusReadPoolCloser) {
			t.Fatal("flag off opened the reader pool")
		}
		for _, target := range []string{"/api/v0/status/ingesters", "/api/v0/ingesters"} {
			got := bootScannerIdentical(b.handler, "key", target, "")
			if got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), "unconfigured") || coreHits.Load() != 0 {
				t.Errorf("OFF %s = %d %s hits %d, want fail-closed 503 unconfigured / 0", target, got.Code, got.Body.String(), coreHits.Load())
			}
		}
	})
}

func requireStatusIngestersMatrix(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, mode string, gates map[string]string) {
	t.Helper()
	b, logs := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, mode), gates))
	if !strings.Contains(logs.String(), `"msg":"status compute lane wired","flag":"ESHU_API_STATUS_COMPUTE","store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	roleDB, err := sql.Open("pgx", db.roleDSN(reader, mode))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	t.Cleanup(func() { _ = roleDB.Close() })
	roleRef := supplyReferenceMux(t, roleDB, gates)
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, in := range statusIngestersLiveInputs {
		want := bootScannerIdentical(reference, "key", in.target, in.accept)
		if want.Code != in.want {
			t.Errorf("%s: reference status = %d %q, want %d (seed or matrix drift)", in.name, want.Code, want.Body.String(), in.want)
			continue
		}
		if strings.HasPrefix(in.name, "detail") {
			// Oracle legs: the role-backed mux must match the
			// owner-backed mux byte for byte (the dest-wired
			// proof is TestStatusIngesterDetailLive).
			got := bootScannerIdentical(roleRef, "key", in.target, in.accept)
			assertStatusParity(t, mode+" "+in.name, got, want, skip)
			continue
		}
		got := bootScannerIdentical(b.handler, "key", in.target, in.accept)
		assertStatusParity(t, mode+" "+in.name, got, want, skip)
	}
	// Non-vacuous enrichment: the seeded outstanding work item and
	// collector instance must surface on the dest list.
	list := bootScannerIdentical(b.handler, "key", "/api/v0/status/ingesters", "")
	if !strings.Contains(list.Body.String(), `"queue_outstanding":1`) || !strings.Contains(list.Body.String(), `"collector_instances":1`) {
		t.Errorf("enriched list = %s, want queue_outstanding 1 and collector_instances 1", list.Body.String())
	}
}

func requireStatusIngestersLeastPrivilege(t *testing.T, db *retireLiveDB, r liveRole) {
	t.Helper()
	granted := []string{
		`SELECT * FROM fact_work_items`,
		`SELECT scope_id, active_generation_id, source_system, status FROM ingestion_scopes`,
		// PR1 (#284/#293) flipped these three PR0 denials to grants:
		// the collector fact-evidence CTE reads collector_kind, and
		// the Terraform-state statements read scope_kind, payload,
		// and the fact_records columns (see the census).
		`SELECT collector_kind, scope_kind, payload FROM ingestion_scopes`,
		// PR3 (#291) flipped this PR0 denial to a grant: the
		// live-activity leg projects and matches source_key.
		`SELECT source_key FROM ingestion_scopes`,
		`SELECT fact_id, fact_kind, payload FROM fact_records`,
		// v0.9.20 (#12477) flipped scope_generations.payload to a grant:
		// activeCollectorScopesCTE reads payload->>'stream_dropped'.
		`SELECT payload FROM scope_generations`,
		`SELECT collector_kind, observation_count FROM collector_evidence_summary`,
		`SELECT instance_id, configuration FROM collector_instances`,
		`SELECT acknowledged_at, failure_at, failure_class FROM collector_terminal_failure_acknowledgements`,
		`SELECT model_key, rows FROM status_summary_snapshots`,
		`SELECT budget_metadata FROM semantic_extraction_jobs`,
		`SELECT marker_name FROM cross_scope_completion_upgrade_markers`,
	}
	denied := []string{
		`SELECT partition_key FROM ingestion_scopes`,
		`SELECT source_commit_sha FROM scope_generations`,
		`SELECT actor_id_hash FROM collector_terminal_failure_acknowledgements`,
		`SELECT source_system FROM fact_records`,
		`SELECT materialized_at FROM collector_evidence_summary`,
		`SELECT * FROM workflow_work_items`,
		`SELECT last_failure_message FROM workflow_work_items`,
		`INSERT INTO fact_work_items DEFAULT VALUES`,
		`DELETE FROM fact_work_items`,
		`TRUNCATE fact_work_items`,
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

// assertStatusParity is assertBootScannerParity with the status
// payloads' volatile fields scrubbed before the body comparison:
// the snapshot embeds the serving instant (as_of, generated_at on
// the readiness payload, the truth freshness observed_at,
// age_seconds) and
// durations measured from it (the oldest_* age fields, and the one
// health reason that renders a time.Duration — "recent producer
// activity observed %s ago" in the pinned parent's status health
// derivation; the index retirements block's
// oldest_pending_age_seconds, measured from the same instant,
// joined the scrub in PR5), which differ between any two sequential calls on
// any backend, plus the durations rendered inside the pipeline
// flow_summaries backlog/progress strings. The reasons arrays are
// NOT dropped: only the
// rendered duration inside each reason string is normalized, so
// reason templates and their embedded counts still compare and a
// reason divergence cannot hide behind this scrub. Everything else
// — status, headers, and every non-volatile byte after canonical
// re-marshal — must match exactly.
func assertStatusParity(t *testing.T, name string, got, want *httptest.ResponseRecorder, skip map[string]bool) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", name, got.Code, want.Code)
	}
	if scrubbedStatusBody(t, got.Body.String()) != scrubbedStatusBody(t, want.Body.String()) {
		t.Errorf("%s: body differs after volatile scrub\ngot  %q\nwant %q", name, got.Body.String(), want.Body.String())
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for key := range h {
			if seen[key] || skip[key] {
				continue
			}
			seen[key] = true
			if key == "Etag" {
				continue
			}
			if gotV, wantV := got.Header().Values(key), want.Header().Values(key); !slices.Equal(gotV, wantV) {
				t.Errorf("%s: header %s = %q, want %q", name, key, gotV, wantV)
			}
		}
	}
	if !skip["Etag"] {
		// eshu#12545 hashes each cacheable 200 JSON status response's raw bytes
		// (including serving timestamps) into W/"<sha256[:16]>". Gate on the
		// response media type (matching readcache's JSON-only rule) rather than
		// on Cache-Control/Etag presence so absent, malformed, or frozen ETags
		// cannot slip through on either side, while non-JSON responses such as
		// hosted-readiness ?format=text still compare literally.
		gotETag := got.Header().Values("Etag")
		wantETag := want.Header().Values("Etag")
		expectETag := got.Code == http.StatusOK && want.Code == http.StatusOK &&
			(isStatusJSONMediaType(got.Header().Get("Content-Type")) ||
				isStatusJSONMediaType(want.Header().Get("Content-Type")))
		if expectETag {
			gotSum := sha256.Sum256(got.Body.Bytes())
			wantSum := sha256.Sum256(want.Body.Bytes())
			expGot := []string{fmt.Sprintf("W/\"%x\"", gotSum[:16])}
			expWant := []string{fmt.Sprintf("W/\"%x\"", wantSum[:16])}
			if !slices.Equal(gotETag, expGot) {
				t.Errorf("%s: got header Etag = %q, want %q", name, gotETag, expGot)
			}
			if !slices.Equal(wantETag, expWant) {
				t.Errorf("%s: want header Etag = %q, want %q", name, wantETag, expWant)
			}
		} else if !slices.Equal(gotETag, wantETag) {
			t.Errorf("%s: header Etag = %q, want %q", name, gotETag, wantETag)
		}
	}
}

func isStatusJSONMediaType(contentType string) bool {
	if strings.TrimSpace(contentType) == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	mediaType = strings.ToLower(mediaType)
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

// scrubbedStatusBody decodes body, removes the volatile status
// fields, and re-marshals canonically. A non-JSON body (the
// library error shape is JSON too) returns unchanged.
func scrubbedStatusBody(t *testing.T, body string) string {
	t.Helper()
	var decoded any
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		return body
	}
	scrubStatusValue(decoded)
	out, err := json.Marshal(decoded)
	if err != nil {
		t.Fatalf("re-marshal scrubbed body: %v", err)
	}
	return string(out)
}

// statusReasonDuration matches one rendered Go duration (a run of
// number+unit groups such as "45s" or "1m2.5s") inside a health
// reason string. Counts ("3 work items") carry no attached unit and
// never match, so they stay compared.
var statusReasonDuration = regexp.MustCompile(`(?:[0-9]+(?:\.[0-9]+)?(?:ns|µs|us|ms|s|m|h))+`)

func scrubStatusValue(v any) {
	switch node := v.(type) {
	case map[string]any:
		for _, key := range []string{"as_of", "generated_at", "observed_at", "age_seconds", "oldest_age", "oldest_outstanding_age", "oldest_outstanding_age_ms", "oldest_pending_age", "oldest_pending_age_seconds", "oldest_claimable_age", "oldest_dead_letter_age", "oldest_dead_letter_age_ms"} {
			delete(node, key)
		}
		if reasons, ok := node["reasons"].([]any); ok {
			for i, reason := range reasons {
				if text, ok := reason.(string); ok {
					reasons[i] = statusReasonDuration.ReplaceAllString(text, "<dur>")
				}
			}
		}
		if flows, ok := node["flow_summaries"].([]any); ok {
			// The pipeline flow summaries render the same measured
			// oldest age as a duration inside their backlog strings
			// ("queue outstanding=1 ... oldest=181.541ms ..."), so
			// normalize the duration there exactly as in reasons;
			// templates and counts stay compared.
			for _, flow := range flows {
				entry, ok := flow.(map[string]any)
				if !ok {
					continue
				}
				for _, key := range []string{"backlog", "progress"} {
					if text, ok := entry[key].(string); ok {
						entry[key] = statusReasonDuration.ReplaceAllString(text, "<dur>")
					}
				}
			}
		}
		for _, child := range node {
			scrubStatusValue(child)
		}
	case []any:
		for _, child := range node {
			scrubStatusValue(child)
		}
	}
}

// TestScrubStatusBodyKeepsReasonTemplates pins the narrowed scrub:
// two bodies whose health reasons differ only in the rendered
// duration scrub equal, while a different reason template or count
// still differs after the scrub — a reason divergence cannot hide
// behind the volatile-fields scrub.
func TestScrubStatusBodyKeepsReasonTemplates(t *testing.T) {
	t.Parallel()

	base := `{"health":{"state":"healthy","reasons":["recent producer activity observed 45s ago","3 work items are dead-lettered"]},"as_of":"2026-01-01T00:00:00Z"}`
	sameTemplate := `{"health":{"state":"healthy","reasons":["recent producer activity observed 1m2.5s ago","3 work items are dead-lettered"]},"as_of":"2026-01-01T00:01:00Z"}`
	if scrubbedStatusBody(t, base) != scrubbedStatusBody(t, sameTemplate) {
		t.Errorf("duration-only reason difference must scrub equal:\ngot  %s\nwant %s", scrubbedStatusBody(t, base), scrubbedStatusBody(t, sameTemplate))
	}
	flowBase := `{"flow_summaries":[{"lane":"projector","backlog":"queue outstanding=1 oldest=181.541ms overdue_claims=0"}]}`
	flowSame := `{"flow_summaries":[{"lane":"projector","backlog":"queue outstanding=1 oldest=1.2s overdue_claims=0"}]}`
	if scrubbedStatusBody(t, flowBase) != scrubbedStatusBody(t, flowSame) {
		t.Errorf("duration-only flow difference must scrub equal:\ngot  %s\nwant %s", scrubbedStatusBody(t, flowBase), scrubbedStatusBody(t, flowSame))
	}
	flowDiff := `{"flow_summaries":[{"lane":"projector","backlog":"queue outstanding=2 oldest=181.541ms overdue_claims=0"}]}`
	if scrubbedStatusBody(t, flowBase) == scrubbedStatusBody(t, flowDiff) {
		t.Errorf("flow count divergence scrubbed away; bodies must stay different")
	}
	for name, other := range map[string]string{
		"template": `{"health":{"state":"healthy","reasons":["recent producer activity observed 45s ago","queue has dead-letter work"]}}`,
		"count":    `{"health":{"state":"healthy","reasons":["recent producer activity observed 45s ago","4 work items are dead-lettered"]}}`,
		"missing":  `{"health":{"state":"healthy","reasons":["recent producer activity observed 45s ago"]}}`,
	} {
		if scrubbedStatusBody(t, base) == scrubbedStatusBody(t, other) {
			t.Errorf("%s: reason divergence scrubbed away; bodies must stay different", name)
		}
	}
}

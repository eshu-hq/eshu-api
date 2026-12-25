// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Content live harness (epic eshu-hq/eshu-api#69 content section;
// ruling on #69, comment 7397169629). Shared by every content leaf:
// one scratch database bootstrapped by core at the pinned parent and
// seeded with a small content corpus, a login role built from exactly
// pgpools.ReadGrants, a reference library mux wired the way core-api
// wires it (superuser pool, governance audit appender, production
// profile), and the dest library and server built through the real
// boot path (newContentReaderRuntime + applyContentCompute +
// buildContentMux) over the manifest-only role. The dest server's core
// origin is the reference mux behind an HTTP listener that counts every
// hit, so a leaf can prove a flipped route never reaches core.

import (
	"bytes"
	"database/sql"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

// contentLiveKey is the shared key both sides enforce.
const contentLiveKey = "content-live-key"

// The reference pool is sized like core-api's: core's
// defaultPostgresMaxOpenConns and defaultPostgresMaxIdleConns,
// go/internal/runtime/data_stores.go:22-23 at tag go/coreserve/v0.8.0.
// database/sql's own default keeps 2 idle connections, so concurrent
// callers would reconnect constantly and the relay side would measure
// connection setup instead of core-api.
const (
	contentRefMaxOpenConns = 30
	contentRefMaxIdleConns = 10
)

// openContentReferencePool opens the reference side's pool over dsn,
// closed at cleanup.
func openContentReferencePool(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open reference pool: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	pool.SetMaxOpenConns(contentRefMaxOpenConns)
	pool.SetMaxIdleConns(contentRefMaxIdleConns)
	return pool
}

// contentReadinessFunctions are the manifest's function signatures, as
// GRANT/REVOKE targets.
var contentReadinessFunctions = []string{
	"public.eshu_require_content_substring_indexes_ready()",
	"public.eshu_content_substring_indexes_valid()",
	"public.eshu_require_content_lower_trgm_index_ready()",
}

// contentLive is one seeded scratch database with both sides built.
type contentLive struct {
	db        *retireLiveDB
	role      liveRole
	reference http.Handler // the core-api-shaped library mux over the superuser pool
	refDB     *sql.DB      // the reference mux's pool, sized like core-api's
	library   http.Handler // the dest library mux the real boot path built over the role
	server    http.Handler // the dest server (wave gates, seam, forwards)
	coreHits  *atomic.Int32
	logs      *bytes.Buffer
}

// newContentLive builds the harness: env is the dest boot environment
// (the content flags; the DSN is supplied here), and both sides share
// the embedder value in env, as live enablement requires.
func newContentLive(t *testing.T, base string, env map[string]string) *contentLive {
	t.Helper()
	db := newRetireLiveDB(t, base)
	// EXECUTE defaults to PUBLIC: revoke it so every role's EXECUTE
	// comes from its manifest, as the census requires.
	for _, fn := range contentReadinessFunctions {
		db.exec(t, "REVOKE EXECUTE ON FUNCTION "+fn+" FROM PUBLIC")
	}
	seedContentCorpus(t, db)
	role := db.createLoginRole(t, "cl", pgpools.ReadGrants())
	h := &contentLive{db: db, role: role}

	refDB := openContentReferencePool(t, db.dsn("", "", map[string]string{"sslmode": "disable"}))
	h.refDB = refDB
	refEnv := bootEnv(map[string]string{contentEmbedderEnv: env[contentEmbedderEnv]})
	discard := slog.New(slog.DiscardHandler)
	audit := localquery.CoreGovernanceAuditStore(refDB, nil, discard)
	reference, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        refDB,
		Getenv:                    refEnv,
		APIKey:                    contentLiveKey,
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(refEnv, true),
		GovernanceAudit:           localquery.CoreGovernanceAuditAppender(audit),
		Logger:                    discard,
		Profile:                   contentQueryProfile,
	})
	if err != nil {
		t.Fatalf("reference mux: %v", err)
	}
	h.reference = reference
	main := h.dest(t, contentDestOptions{env: env})
	h.server, h.library, h.coreHits, h.logs = main.handler, main.library, main.coreHits, main.logs
	return h
}

// seedContentCorpus plants one repository scope, five files, and four
// entities: enough for a hit, a miss, a selector, a Dockerfile install,
// a PHP config read, and the rerank pair; then every operation's own
// corpus seed (content_corpus_test.go).
func seedContentCorpus(t *testing.T, db *retireLiveDB) {
	t.Helper()
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key,
    observed_at, ingested_at, status, payload)
VALUES ('repository:alpha', 'repository', 'git', 'alpha', 'git', 'alpha', now(), now(), 'active',
    '{"repo_id":"repo-alpha","name":"alpha","repo_slug":"eshu/alpha"}'::jsonb)`)
	for _, f := range []struct{ path, content, language, artifact string }{
		{"src/main.go", "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello content\")\n}\n", "go", ""},
		{"Dockerfile", "FROM alpine:3.20\nRUN apk add --no-cache curl git\n", "dockerfile", "dockerfile"},
		{"config/php.ini", "memory_limit = 256M\nupload_max_filesize = 8M\n", "ini", ""},
		{"billing/totals.go", "package billing\n\n// payment refund totals\nfunc processOrderTotals() int { return sum(prices) }\n", "go", ""},
		{"payments/refund.go", "package payments\n\n// process payment refund: validate payment, process refund, emit payment refund event\nfunc processPaymentRefund() {}\n", "go", ""},
	} {
		lines := strings.Count(f.content, "\n")
		var artifact any
		if f.artifact != "" {
			artifact = f.artifact
		}
		db.exec(t, `INSERT INTO content_files (repo_id, relative_path, commit_sha, content, content_hash, line_count, language,
    indexed_at, artifact_type)
VALUES ('repo-alpha', $1, 'c0ffee', $2, md5($2), $3, $4, now(), $5)`, f.path, f.content, lines, f.language, artifact)
	}
	db.exec(t, `INSERT INTO content_entities (entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line,
    language, source_cache, metadata, indexed_at)
VALUES ('content-entity-main', 'repo-alpha', 'src/main.go', 'function', 'main', 5, 7, 'go',
        E'func main() {\n\tfmt.Println("hello content")\n}', '{"signature":"func main()"}'::jsonb, now()),
       ('content-entity-pkg', 'repo-alpha', 'src/main.go', 'package', 'main', 1, 1, 'go', 'package main', '{}'::jsonb, now()),
       ('content-entity-weak', 'repo-alpha', 'billing/totals.go', 'function', 'processOrderTotals', 4, 4, 'go',
        'func processOrderTotals() int { return sum(prices) } // payment refund', '{}'::jsonb, now()),
       ('content-entity-strong', 'repo-alpha', 'payments/refund.go', 'function', 'processPaymentRefund', 3, 4, 'go',
        'process payment refund: validate payment, process refund, emit payment refund event', '{}'::jsonb, now())`)
	seedContentCorpora(t, db)
	db.exec(t, `ANALYZE content_files, content_entities, ingestion_scopes`)
}

// contentLivePost is one authenticated JSON POST.
func contentLivePost(path, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+contentLiveKey)
	return req
}

// serve runs req against h and returns the recorded answer.
func serveContentLive(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// The volatile values the differential normalizes: the ruling's
// elapsed_ms and overrun_ms in bodies and every Server-Timing duration,
// plus the per-request random correlation_id core's auth chain stamps
// on its 401 body (a 32-hex value on both sides; the ruling's list
// omits it, and only its shape is compared).
var (
	contentTimingField  = regexp.MustCompile(`"(elapsed_ms|overrun_ms)":\s*-?[0-9.]+`)
	contentTimingDur    = regexp.MustCompile(`dur=[0-9.]+`)
	contentCorrelation  = regexp.MustCompile(`"correlation_id":"[0-9a-f]{32}"`)
	contentCorrelationZ = `"correlation_id":"` + strings.Repeat("0", 32) + `"`
)

// normalizeContentBody zeroes the volatile timing fields and the
// random correlation id.
func normalizeContentBody(body string) string {
	body = contentTimingField.ReplaceAllString(body, `"$1":0`)
	return contentCorrelation.ReplaceAllString(body, contentCorrelationZ)
}

// normalizeContentHeaders drops Date and X-Correlation-Id (which api.Server
// echoes or mints on every response while the standalone reference mux does
// not) and zeroes Server-Timing durations.
func normalizeContentHeaders(h http.Header) http.Header {
	out := h.Clone()
	out.Del("Date")
	out.Del("X-Correlation-Id")
	for i, v := range out.Values("Server-Timing") {
		out["Server-Timing"][i] = contentTimingDur.ReplaceAllString(v, "dur=0")
	}
	return out
}

// contentAnswer is one normalized response.
type contentAnswer struct {
	status  int
	headers http.Header
	body    string
}

func contentAnswerOf(rec *httptest.ResponseRecorder) contentAnswer {
	body, _ := io.ReadAll(rec.Result().Body)
	return contentAnswer{status: rec.Code, headers: normalizeContentHeaders(rec.Header()), body: normalizeContentBody(string(body))}
}

// diffContentAnswers names the first difference between got and want,
// or "" when they match on status, headers, and body.
func diffContentAnswers(got, want contentAnswer) string {
	if got.status != want.status {
		return "status " + http.StatusText(got.status) + " vs " + http.StatusText(want.status)
	}
	keys := slices.Sorted(maps.Keys(got.headers))
	if wantKeys := slices.Sorted(maps.Keys(want.headers)); !slices.Equal(keys, wantKeys) {
		return "header names " + strings.Join(keys, ",") + " vs " + strings.Join(wantKeys, ",")
	}
	for _, k := range keys {
		if !slices.Equal(got.headers[k], want.headers[k]) {
			return "header " + k + ": " + strings.Join(got.headers[k], ";") + " vs " + strings.Join(want.headers[k], ";")
		}
	}
	if got.body != want.body {
		return "body " + got.body + " vs " + want.body
	}
	return ""
}

// libraryDifferential sends one request to the dest library (manifest
// role) and to the reference (superuser), and fails on any difference.
// It returns the reference answer for further assertions.
func (h *contentLive) libraryDifferential(t *testing.T, path, body string) contentAnswer {
	t.Helper()
	if h.library == nil {
		t.Fatalf("the real boot path built no library: %s", h.logs.String())
	}
	want := contentAnswerOf(serveContentLive(h.reference, contentLivePost(path, body)))
	got := contentAnswerOf(serveContentLive(h.library, contentLivePost(path, body)))
	if d := diffContentAnswers(got, want); d != "" {
		t.Errorf("POST %s %s: dest library differs from the reference: %s", path, body, d)
	}
	return want
}

// readerPool opens a pool as the manifest role, closed at cleanup.
func (h *contentLive) readerPool(t *testing.T) *sql.DB {
	t.Helper()
	return h.rolePool(t, h.role)
}

// rolePool opens a pool as role, closed at cleanup. It bypasses the
// boot probe on purpose: request-time proofs build a library over it.
func (h *contentLive) rolePool(t *testing.T, role liveRole) *sql.DB {
	t.Helper()
	pool, err := sql.Open("pgx", h.db.roleDSN(role, "auto"))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

// libraryOver builds a content library mux the production way over pool
// with the given embedder value.
func libraryOver(t *testing.T, pool *sql.DB, embedder string) http.Handler {
	t.Helper()
	mux, err := buildContentMux(bootEnv(map[string]string{contentEmbedderEnv: embedder}), contentLiveKey, pool, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("buildContentMux(%q): %v", embedder, err)
	}
	return mux
}

// TestContentNormalizeHeadersDropsCorrelationID pins that
// normalizeContentHeaders drops api.Server's X-Correlation-Id header (along
// with Date and Server-Timing durations) so ON responses from api.Server match
// standalone coreserve reference answers without hiding real header diffs.
func TestContentNormalizeHeadersDropsCorrelationID(t *testing.T) {
	t.Parallel()

	onRec := httptest.NewRecorder()
	onRec.Header().Set("Content-Type", "application/json; charset=utf-8")
	onRec.Header().Set("Deprecation", "true")
	onRec.Header().Set("Sunset", "Wed, 31 Dec 2026 00:00:00 GMT")
	onRec.Header().Set("X-Correlation-Id", contentDestCorrelationID)
	onRec.Header().Set("Date", "Mon, 07 Dec 2026 00:00:00 GMT")
	onRec.Header().Set("Server-Timing", "content;dur=12.3")
	onRec.WriteHeader(http.StatusOK)
	_, _ = onRec.WriteString(`{"ok":true}`)

	refRec := httptest.NewRecorder()
	refRec.Header().Set("Content-Type", "application/json; charset=utf-8")
	refRec.Header().Set("Deprecation", "true")
	refRec.Header().Set("Sunset", "Wed, 31 Dec 2026 00:00:00 GMT")
	refRec.Header().Set("Server-Timing", "content;dur=4.5")
	refRec.WriteHeader(http.StatusOK)
	_, _ = refRec.WriteString(`{"ok":true}`)

	got, want := contentAnswerOf(onRec), contentAnswerOf(refRec)
	if d := diffContentAnswers(got, want); d != "" {
		t.Fatalf("ON vs reference differed only by X-Correlation-Id/Date/Server-Timing dur, got diff: %s", d)
	}

	// Negative control: a real header difference must still fail diffContentAnswers.
	onRec.Header().Set("X-Content-Type-Options", "nosniff")
	if d := diffContentAnswers(contentAnswerOf(onRec), want); d == "" {
		t.Fatal("diffContentAnswers missed X-Content-Type-Options mismatch")
	}
}

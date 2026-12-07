// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/api"
)

// g2Case is one credential class the differential drives.
type g2Case struct {
	name  string
	query string
	apply func(*http.Request)
}

func cookie(name, value string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: name, Value: value}) }
}

func bearer(value string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+value) }
}

// g2Cases is the success leg plus every denial shape the issue names.
func g2Cases() []g2Case {
	return []g2Case{
		{name: "no_credential", apply: func(*http.Request) {}},
		{name: "no_credential_envelope", apply: func(r *http.Request) { r.Header.Set("Accept", api.EnvelopeMIME) }},
		{name: "cookie_valid", apply: cookie("__Host-eshu_session", g2CookieValid)},
		{name: "cookie_valid_insecure_name", apply: cookie("eshu_session", g2CookieValid)},
		{name: "cookie_valid_paged", query: "?limit=1&offset=1", apply: cookie("__Host-eshu_session", g2CookieValid)},
		{name: "cookie_narrow_grant", apply: cookie("__Host-eshu_session", g2CookieNarrow)},
		{name: "cookie_junk", apply: cookie("__Host-eshu_session", "g2-not-a-session")},
		{name: "cookie_expired", apply: cookie("__Host-eshu_session", g2CookieExpired)},
		{name: "cookie_revoked", apply: cookie("__Host-eshu_session", g2CookieRevoked)},
		{name: "cookie_tombstoned_tenant", apply: cookie("__Host-eshu_session", g2CookieTomb)},
		{name: "non_bearer_scheme", apply: func(r *http.Request) { r.Header.Set("Authorization", "Basic Zm9vOmJhcg==") }},
		{name: "empty_bearer", apply: func(r *http.Request) { r.Header.Set("Authorization", "Bearer ") }},
		{name: "shared_key", apply: bearer(g2FixtureKey)},
		{name: "shared_key_with_tenant", query: "?tenant_id=t-active&workspace_id=w-1", apply: bearer(g2FixtureKey)},
		{name: "scoped_token_valid", apply: bearer(g2TokenValid)},
		{name: "scoped_token_expired", apply: bearer(g2TokenExpired)},
		{name: "bearer_junk", apply: bearer("esk_g2_unknown")},
	}
}

// g2Paths are the three G2 reads and their trailing-slash twins.
var g2Paths = []string{
	"/api/v0/auth/browser-session", "/api/v0/auth/browser-session/",
	"/api/v0/auth/sessions", "/api/v0/auth/sessions/",
	"/api/v0/auth/profile", "/api/v0/auth/profile/",
}

// g2Answer is the comparable part of one response.
type g2Answer struct {
	status  int
	headers map[string][]string
	body    string
	audit   []string
}

// g2Headers are the library headers a client can observe.
var g2Headers = []string{"Content-Type", "Cache-Control", "Www-Authenticate", "Set-Cookie", "Retry-After"}

// g2Do runs one request and reads the governance audit rows it appended.
func g2Do(t *testing.T, h http.Handler, owner *sql.DB, path string, c g2Case) g2Answer {
	t.Helper()
	before := auditCount(t, owner)
	req := httptest.NewRequest(http.MethodGet, path+c.query, nil)
	req.Header.Set("X-Correlation-ID", "corr-g2-fixture")
	c.apply(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	a := g2Answer{status: rec.Code, headers: map[string][]string{}, body: normalizeG2Body(t, path, rec.Body.String())}
	for _, k := range g2Headers {
		if v := rec.Header().Values(k); len(v) > 0 {
			a.headers[k] = v
		}
	}
	a.audit = auditSince(t, owner, before)
	return a
}

// normalizeG2Body blanks the two per-request timestamps the session
// resolver refreshes on every call (last_seen_at, idle_expires_at) in a
// sessions list, after checking they parse; every other byte stays.
func normalizeG2Body(t *testing.T, path, body string) string {
	t.Helper()
	if !strings.HasPrefix(path, "/api/v0/auth/sessions") || !strings.Contains(body, `"sessions"`) {
		return body
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("sessions body is not JSON: %v: %s", err, body)
	}
	items, _ := doc["sessions"].([]any)
	for _, item := range items {
		row, _ := item.(map[string]any)
		for _, key := range []string{"last_seen_at", "idle_expires_at"} {
			raw, _ := row[key].(string)
			if _, err := time.Parse(time.RFC3339Nano, raw); err != nil {
				t.Fatalf("sessions %s = %q is not a timestamp", key, raw)
			}
			row[key] = "<refreshed>"
		}
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("re-encode sessions body: %v", err)
	}
	return string(out)
}

func auditCount(t *testing.T, owner *sql.DB) int {
	t.Helper()
	var n int
	if err := owner.QueryRowContext(context.Background(), "SELECT count(*) FROM governance_audit_events").Scan(&n); err != nil {
		t.Fatalf("count audit rows: %v", err)
	}
	return n
}

// auditSince returns the identity-free fields of the rows appended after
// the first before rows, in append order.
func auditSince(t *testing.T, owner *sql.DB, before int) []string {
	t.Helper()
	rows, err := owner.QueryContext(context.Background(), `SELECT event_type, actor_class, scope_class, decision, reason_code,
COALESCE(tenant_id, ''), COALESCE(workspace_id, ''), COALESCE(correlation_id, '')
FROM governance_audit_events ORDER BY persisted_at, event_id OFFSET $1`, before)
	if err != nil {
		t.Fatalf("read audit rows: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		f := make([]string, 8)
		if err := rows.Scan(&f[0], &f[1], &f[2], &f[3], &f[4], &f[5], &f[6], &f[7]); err != nil {
			t.Fatalf("scan audit row: %v", err)
		}
		out = append(out, strings.Join(f, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("audit rows: %v", err)
	}
	return out
}

// failingCore counts every request; any request fails the test.
func failingCore(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// countTwinRows counts the audit rows (auditSince's pipe-joined fields)
// whose reason code is scoped_route_not_enabled.
func countTwinRows(rows []string) int {
	n := 0
	for _, row := range rows {
		if strings.Contains(row, "|scoped_route_not_enabled|") {
			n++
		}
	}
	return n
}

func diffG2(got, want g2Answer) string {
	if got.status != want.status {
		return fmt.Sprintf("status %d, reference %d (body %q vs %q)", got.status, want.status, got.body, want.body)
	}
	if got.body != want.body {
		return fmt.Sprintf("body %q, reference %q", got.body, want.body)
	}
	if g, w := fmt.Sprint(got.headers), fmt.Sprint(want.headers); g != w {
		return fmt.Sprintf("headers %s, reference %s", g, w)
	}
	if g, w := strings.Join(got.audit, "\n"), strings.Join(want.audit, "\n"); g != w {
		return fmt.Sprintf("audit rows\n%s\nreference\n%s", g, w)
	}
	return ""
}

// TestFixture_AuthG2Differential drives every credential class on every
// G2 spelling through the dest boot and the reference mux on the same
// database and requires identical status, observable headers, body, and
// governance audit rows. The success legs must actually succeed, so a
// harness that 401s everything cannot pass. The dest core origin
// counts calls: neither the flag-on dest nor the flag-off control
// reaches it, and the flag-off control fails closed locally with 503
// backend_unavailable (unconfigured).
func TestFixture_AuthG2Differential(t *testing.T) {
	f := newG2Fixture(t)
	core, calls := failingCore(t)
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	dest, lib := g2Dest(t, core.URL, env)
	ref := g2Reference(t, f.owner, env)
	successes := map[string]bool{}
	destAppends := 0
	// The trailing-slash twins deny a narrow grant with the route-policy
	// 403 and append one scoped_route_not_enabled row each; counted per
	// side so a seed the resolvers reject cannot drop them silently.
	var destTwinRows, refTwinRows int
	for _, path := range g2Paths {
		for _, c := range g2Cases() {
			want := g2Do(t, ref, f.owner, path, c)
			got := g2Do(t, dest, f.owner, path, c)
			if d := diffG2(got, want); d != "" {
				t.Errorf("GET %s [%s]: %s", path, c.name, d)
			}
			if got.status == http.StatusOK {
				successes[strings.TrimSuffix(path, "/")+" "+c.name] = true
			}
			destAppends += len(got.audit)
			destTwinRows += countTwinRows(got.audit)
			refTwinRows += countTwinRows(want.audit)
		}
	}
	if destTwinRows == 0 || refTwinRows == 0 {
		t.Fatalf("scoped_route_not_enabled audit rows: dest %d, reference %d, want at least one on both; the twin-path denials are not exercised",
			destTwinRows, refTwinRows)
	}
	// The real 401s appended rows through the counted appender, so the
	// counter must file them ok, and none as errors.
	if destAppends == 0 {
		t.Fatal("the dest appended no audit rows; the 401 legs are not exercising the appender")
	}
	if n := auditCounter(t, lib, "ok"); n < float64(destAppends) {
		t.Errorf("audit counter result=ok = %v, want >= %d appended rows", n, destAppends)
	}
	if n := auditCounter(t, lib, "error"); n != 0 {
		t.Errorf("audit counter result=error = %v on a live store, want 0", n)
	}
	for _, must := range []string{
		"/api/v0/auth/browser-session cookie_valid", "/api/v0/auth/sessions cookie_valid",
		"/api/v0/auth/profile cookie_valid", "/api/v0/auth/profile scoped_token_valid",
		"/api/v0/auth/sessions cookie_valid_paged",
	} {
		if !successes[must] {
			t.Errorf("success leg %q never answered 200; the fixture is not exercising the library", must)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
	off := api.NewServer(g2FixtureKey)
	offAns := g2Do(t, off.Handler(""), f.owner, "/api/v0/auth/profile", g2Case{name: "control", apply: bearer(g2FixtureKey)})
	assertAuthFlagOffFailClosed(t, offAns.status, offAns.body, calls)
}

// g2StoreDownExpects503 reports whether credential class c presents a
// non-empty Bearer credential that hits the identity store and must answer
// retryable 503 + Retry-After when the identity store is down (#522/#11802).
// Cookie, credential-less, non-Bearer, and empty-Bearer callers answer 401.
func g2StoreDownExpects503(name string) bool {
	switch name {
	case "shared_key", "shared_key_with_tenant", "scoped_token_valid", "scoped_token_expired", "bearer_junk":
		return true
	default:
		return false
	}
}

// TestFixture_AuthG2StoreDown points both dest pools and the bounded
// reference pool at the same dead port (127.0.0.1:1, connection refused),
// pinning eshu-hq/eshu-api#522 / eshu#11802: every Bearer class (shared
// key, scoped token, unknown Bearer) answers retryable 503 with
// Retry-After on both reference and dest, while cookie and credential-less
// callers answer 401 with no Retry-After. The dest never falls back to
// core, and the audit counter files the dropped appends as errors.
func TestFixture_AuthG2StoreDown(t *testing.T) {
	f := newG2Fixture(t)
	core, calls := failingCore(t)
	// Read the live host once, before rewriting anything: every DSN the
	// fixture derived shares it.
	live := hostPort(t, f.sessionDSN)
	deadHost := func(dsn string) string {
		if hostPort(t, dsn) != live {
			t.Fatalf("fixture DSNs do not share one host")
		}
		dead := strings.Replace(dsn, "@"+live+"/", "@127.0.0.1:1/", 1)
		if dead == dsn {
			t.Fatalf("fixture DSN carries no user@host to rewrite")
		}
		return dead
	}
	env := g2FixtureEnv(t, deadHost(f.sessionDSN), deadHost(f.auditDSN))
	dest, lib := g2Dest(t, core.URL, env)
	refCfg, err := pgx.ParseConfig(deadHost(f.ownerDSN))
	if err != nil {
		t.Fatalf("parse dead reference DSN: %v", err)
	}
	refDB := sql.OpenDB(coreserve.NewBoundedConnector(stdlib.GetConnector(*refCfg), slog.New(slog.DiscardHandler)))
	t.Cleanup(func() { _ = refDB.Close() })
	ref := g2Reference(t, refDB, env)
	for _, path := range []string{"/api/v0/auth/browser-session", "/api/v0/auth/sessions", "/api/v0/auth/profile"} {
		for _, c := range g2Cases() {
			want := g2Do(t, ref, f.owner, path, c)
			got := g2Do(t, dest, f.owner, path, c)
			if d := diffG2(got, want); d != "" {
				t.Errorf("store down GET %s [%s]: %s", path, c.name, d)
			}
			if g2StoreDownExpects503(c.name) {
				if got.status != http.StatusServiceUnavailable {
					t.Errorf("store down GET %s [%s] = %d %q, want 503", path, c.name, got.status, got.body)
				}
				if len(got.headers["Retry-After"]) == 0 || got.headers["Retry-After"][0] == "" {
					t.Errorf("store down GET %s [%s] 503 missing Retry-After header", path, c.name)
				}
			} else {
				if got.status != http.StatusUnauthorized {
					t.Errorf("store down GET %s [%s] = %d %q, want 401", path, c.name, got.status, got.body)
				}
				if len(got.headers["Retry-After"]) != 0 {
					t.Errorf("store down GET %s [%s] 401 carried unexpected Retry-After %v", path, c.name, got.headers["Retry-After"])
				}
			}
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times with the store down, want 0", n)
	}
	if n := auditCounter(t, lib, "error"); n <= 0 {
		t.Fatalf("audit counter result=error = %v, want > 0 for the dropped appends", n)
	}
}

// auditCounter reads eshu_api_auth_audit_events_total{result} from the
// library's OTEL registry, failing when the series is missing.
func auditCounter(t *testing.T, lib *libraryAuth, result string) float64 {
	t.Helper()
	var b strings.Builder
	lib.telemetry.writeMetrics(&b)
	for _, line := range strings.Split(b.String(), "\n") {
		if !strings.HasPrefix(line, authAuditEventsMetric+"{") || !strings.Contains(line, `result="`+result+`"`) {
			continue
		}
		fields := strings.Fields(line)
		v, err := strconv.ParseFloat(fields[len(fields)-1], 64)
		if err != nil {
			t.Fatalf("audit counter line %q: %v", line, err)
		}
		return v
	}
	t.Fatalf("no %s{result=%q} series in:\n%s", authAuditEventsMetric, result, b.String())
	return 0
}

func hostPort(t *testing.T, dsn string) string {
	t.Helper()
	at := strings.LastIndex(dsn, "@")
	rest := dsn[at+1:]
	return rest[:strings.Index(rest, "/")]
}

// TestFixture_AuthG2NegativeGrants pins least privilege on the two roles:
// each statement outside the census grant set is refused with 42501.
func TestFixture_AuthG2NegativeGrants(t *testing.T) {
	f := newG2Fixture(t)
	refused := func(dsn string, stmts ...string) {
		db, err := sql.Open("pgx", dsn)
		if err != nil {
			t.Fatalf("open role: %v", err)
		}
		defer func() { _ = db.Close() }()
		for _, stmt := range stmts {
			_, err := db.ExecContext(context.Background(), stmt)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
				t.Errorf("%q = %v, want permission denied (42501)", stmt, err)
			}
		}
	}
	refused(f.sessionDSN,
		"INSERT INTO governance_audit_events (event_id) VALUES ('x')",
		"SELECT external_group_hashes FROM browser_sessions",
		"UPDATE browser_sessions SET all_scopes = true",
		"UPDATE browser_sessions SET csrf_token_hash = 'x'",
		"DELETE FROM browser_sessions",
		"INSERT INTO browser_sessions (session_hash) VALUES ('x')",
		"SELECT * FROM identity_local_credentials",
		"SELECT secret_credential_handle FROM identity_mfa_factors",
		"UPDATE identity_token_metadata SET status = 'revoked'",
		"SELECT display_handle_hash FROM tenants",
	)
	refused(f.auditDSN,
		"SELECT session_hash FROM browser_sessions",
		"SELECT reason_code FROM governance_audit_events",
		"UPDATE governance_audit_events SET decision = 'allow'",
		"DELETE FROM governance_audit_events",
		"SELECT token_hash FROM identity_token_metadata",
	)
}

// TestFixture_AuthG2Contention runs two dest replicas (separate pools on
// the same database) with 32 parallel same-cookie requests each, under
// -race in CI: every answer is the reference 200 body and the session
// row stays resolvable.
func TestFixture_AuthG2Contention(t *testing.T) {
	f := newG2Fixture(t)
	core, calls := failingCore(t)
	env := g2FixtureEnv(t, f.sessionDSN, f.auditDSN)
	replicas := []http.Handler{}
	for range 2 {
		h, _ := g2Dest(t, core.URL, env)
		replicas = append(replicas, h)
	}
	c := g2Case{name: "cookie_valid", apply: cookie("__Host-eshu_session", g2CookieValid)}
	want := g2Do(t, g2Reference(t, f.owner, env), f.owner, "/api/v0/auth/browser-session", c)
	if want.status != http.StatusOK {
		t.Fatalf("reference = %d %q, want 200", want.status, want.body)
	}
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for _, h := range replicas {
		for i := range 32 {
			wg.Add(1)
			go func(h http.Handler, i int) {
				defer wg.Done()
				path := "/api/v0/auth/browser-session"
				if i%2 == 1 {
					path = "/api/v0/auth/sessions"
				}
				req := httptest.NewRequest(http.MethodGet, path, nil)
				c.apply(req)
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					errs <- fmt.Sprintf("%s = %d %q", path, rec.Code, rec.Body.String())
					return
				}
				if i%2 == 0 && rec.Body.String() != want.body {
					errs <- fmt.Sprintf("%s body %q, want %q", path, rec.Body.String(), want.body)
				}
			}(h, i)
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	if again := g2Do(t, replicas[0], f.owner, "/api/v0/auth/browser-session", c); again.status != http.StatusOK {
		t.Fatalf("after contention = %d %q, want the session still resolvable", again.status, again.body)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

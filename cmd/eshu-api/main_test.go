// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestHandlerServesHealth pins the binary surface: /health answers the
// contract versions without disclosing a core origin, and /readyz
// answers 200 locally without any core TCP dial.
func TestHandlerServesHealth(t *testing.T) {
	t.Parallel()

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() error = %v, want no error without a reader DSN", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /health = %d, want 200", rec.Code)
	}
	body, err := io.ReadAll(rec.Result().Body)
	if err != nil {
		t.Fatalf("read /health body: %v", err)
	}
	var decoded map[string]string
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode /health body %q: %v", body, err)
	}
	if decoded["core_read_contracts"] != "v0" || decoded["suppression_admission_contracts"] != "v0" {
		t.Errorf("/health contracts = %v, want the pinned v0 versions", decoded)
	}
	if _, hasCore := decoded["core"]; hasCore {
		t.Errorf("/health unexpectedly contains retired core key: %v", decoded)
	}

	readyReq := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	readyRec := httptest.NewRecorder()
	handler.ServeHTTP(readyRec, readyReq)
	if readyRec.Code != http.StatusOK {
		t.Fatalf("GET /readyz = %d, want 200 with no failing localReadyCheck", readyRec.Code)
	}
}

// TestBuildServerSetsTimeouts pins the production server bounds: every
// connection timeout is set, so no slow client can hold a worker
// indefinitely, and the write bound clears the 30 s relay budget.
func TestBuildServerSetsTimeouts(t *testing.T) {
	t.Parallel()

	srv := buildServer(":0", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))

	if srv.ReadHeaderTimeout != serverReadHeaderTimeout || serverReadHeaderTimeout <= 0 {
		t.Errorf("ReadHeaderTimeout = %v, want the positive pinned bound", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout != serverReadTimeout || serverReadTimeout <= 0 {
		t.Errorf("ReadTimeout = %v, want the positive pinned bound", srv.ReadTimeout)
	}
	if srv.WriteTimeout != serverWriteTimeout || serverWriteTimeout <= 30*time.Second {
		t.Errorf("WriteTimeout = %v, want a bound clearing the 30 s relay budget", srv.WriteTimeout)
	}
	if srv.IdleTimeout != serverIdleTimeout || serverIdleTimeout <= 0 {
		t.Errorf("IdleTimeout = %v, want the positive pinned bound", srv.IdleTimeout)
	}
}

// TestHandlerGatesAPIWithoutKey pins the fail-closed posture: with no
// ESHU_API_KEY in the environment shape (empty key here), /api/* denies
// even though the probes stay public.
func TestHandlerGatesAPIWithoutKey(t *testing.T) {
	t.Parallel()

	srv := newServer("", slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() error = %v, want no error without a reader DSN", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/v0/repositories with no key = %d, want 401", rec.Code)
	}
}

// TestRunRejectsRemovedCoreBaseURLFlag pins P8: --core-base-url is removed
// and fails closed at flag parsing.
func TestRunRejectsRemovedCoreBaseURLFlag(t *testing.T) {
	t.Parallel()

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	err := run([]string{"--core-base-url", "https://core:8443"}, quiet)
	if err == nil || !strings.Contains(err.Error(), "core-base-url") {
		t.Fatalf("run() error = %v, want an unknown-flag failure for --core-base-url", err)
	}
}

// TestRunRejectsBadFlags pins flag parsing: an unknown flag fails the
// run instead of booting with a half-parsed configuration.
func TestRunRejectsBadFlags(t *testing.T) {
	t.Parallel()

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	err := run([]string{"--no-such-flag"}, quiet)
	if err == nil {
		t.Fatalf("run() error = nil, want a flag parse error")
	}
}

// TestHandlerReaderDSNUnsetKeepsUnconfiguredLane pins that the binary
// starts without the reader DSN: the work-items lane stays
// unconfigured (shared-key calls answer the local 503) and the boot
// succeeds.
func TestHandlerReaderDSNUnsetKeepsUnconfiguredLane(t *testing.T) {
	t.Setenv("ESHU_API_READ_DSN", "")

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() error = %v, want no error without a reader DSN", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/work-items/query", strings.NewReader(`{"limit":10}`))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST work-items/query without a reader DSN = %d, want the local 503", rec.Code)
	}
}

// TestHandlerReaderDSNBadFailsBoot pins the cohesive fail-closed
// wiring (#889): a mounted but unreachable reader DSN no longer
// refuses the boot (pools are lazy and the one boot probe marks
// the role unready), but the lane still never serves half-wired —
// it answers the local 503.
func TestHandlerReaderDSNBadFailsBoot(t *testing.T) {
	t.Setenv("ESHU_API_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
	t.Setenv("ESHU_API_READ_MAX_CONNS", "")

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() error = %v, want a degraded boot on an unreachable reader DSN", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/work-items/query", strings.NewReader(`{"limit":10}`))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST work-items/query with unreachable reader = %d, want the local 503", rec.Code)
	}
}

// TestHandlerReaderDSNBadConfigFailsBoot pins the config leg: a
// mounted DSN with an unparsable pool ceiling refuses the boot at
// config load, before any dial.
func TestHandlerReaderDSNBadConfigFailsBoot(t *testing.T) {
	t.Setenv("ESHU_API_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
	t.Setenv("ESHU_API_READ_MAX_CONNS", "many")

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, err := testHandler(t, srv)
	if err == nil || !strings.Contains(err.Error(), "ESHU_API_READ_MAX_CONNS") {
		t.Fatalf("build() error = %v, want a ceiling config refusal", err)
	}
}

// TestRunReaderDSNBadFailsBoot pins that the boot refusal surfaces
// through run: a set-but-bad reader DSN fails the process with the
// required flag present, instead of serving.
func TestRunReaderDSNBadFailsBoot(t *testing.T) {
	// Since #889 an unreachable reader DSN boots degraded (lazy
	// pools; the boot probe marks the role unready), so the
	// fail-boot leg is what pgpools.LoadConfig refuses before any
	// dial: a ceiling below the cohesive floor.
	t.Setenv("ESHU_API_READ_DSN", "postgres://reader@127.0.0.1:1/eshu?sslmode=disable")
	t.Setenv("ESHU_API_READ_MAX_CONNS", "1")

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	err := run(nil, quiet)
	if err == nil {
		t.Fatal("run() error = nil, want a boot refusal on a below-floor reader ceiling")
	}
}

// TestHandlerReaderDSNLiveServesLocally is the env-gated binary
// proof: with a scratch-database DSN mounted, the boot wires the
// reader store and a shared-key work-items query serves the live
// rows locally. It runs only when the fixture environment sets
// ESHU_TEST_PG_DSN; otherwise it skips, per the sessionstore
// fixture convention. The scratch database (never the shared
// fixture database) carries the table, and the test drops it.
func TestHandlerReaderDSNLiveServesLocally(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: binary reader proof needs a live database")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	defer admin.Close()

	scratch := fmt.Sprintf("adminread_binary_proof_%d_%d", os.Getpid(), time.Now().UTC().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratch); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	defer func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+scratch+" WITH (FORCE)")
	}()
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("fixture DSN is not a URL DSN: %v", err)
	}
	u.Path = "/" + scratch
	scratchPool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	defer scratchPool.Close()
	if _, err := scratchPool.Exec(ctx, `CREATE TABLE fact_work_items (
    work_item_id TEXT PRIMARY KEY, scope_id TEXT NOT NULL,
    generation_id TEXT NOT NULL, stage TEXT NOT NULL, domain TEXT NOT NULL,
    status TEXT NOT NULL, attempt_count INTEGER NOT NULL DEFAULT 0,
    replay_attempt_baseline BIGINT NOT NULL DEFAULT 0, lease_owner TEXT NULL,
    failure_class TEXT NULL, failure_message TEXT NULL,
    created_at TIMESTAMPTZ NOT NULL, updated_at TIMESTAMPTZ NOT NULL,
    visible_at TIMESTAMPTZ NULL, failure_details TEXT NULL)`); err != nil {
		t.Fatalf("create fact_work_items: %v", err)
	}
	if _, err := scratchPool.Exec(ctx, `INSERT INTO fact_work_items
    (work_item_id, scope_id, generation_id, stage, domain, status, created_at, updated_at)
    VALUES ('bw1', 's1', 'g1', 'build', 'd', 'pending',
     '2026-03-04T05:06:07Z', '2026-03-04T06:06:07Z')`); err != nil {
		t.Fatalf("seed fact_work_items: %v", err)
	}

	t.Setenv("ESHU_API_READ_DSN", u.String())
	t.Setenv("ESHU_API_READ_MAX_CONNS", "")

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() error = %v, want the wired reader lane", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/work-items/query", strings.NewReader(`{"limit":10}`))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST work-items/query with a live reader = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"bw1"`) {
		t.Errorf("body = %s, want the live row", rec.Body.String())
	}
}

// TestHandlerAuthUnconfiguredFailsClosedLocally pins standalone zero-relay
// when no auth store DSN is mounted: the providers route answers the local
// fail-closed 503.
func TestHandlerAuthComputeFlagOffFailsClosedLocally(t *testing.T) {
	t.Setenv("ESHU_API_READ_DSN", "")
	t.Setenv("ESHU_API_READ_DSN", "")

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() error = %v, want no error without a store DSN", err)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured providers = %d, want fail-closed 503", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "backend_unavailable") {
		t.Fatalf("body = %q, want backend_unavailable", rec.Body.String())
	}
}

// TestHandlerAuthComputeFlagOnWithoutStoreFailsClosed pins the
// fail-closed wiring at the binary: with DEK set and no store DSN,
// the providers route answers the local 503.
func TestHandlerAuthComputeFlagOnWithoutStoreFailsClosed(t *testing.T) {
	t.Setenv("ESHU_API_READ_DSN", "")
	t.Setenv("ESHU_API_READ_DSN", "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() error = %v, want no error: the unconfigured lane builds fine", err)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers?tenant_id=t1", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("without store = %d, want fail-closed 503", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "backend_unavailable") {
		t.Fatalf("body = %q, want backend_unavailable", rec.Body.String())
	}
}

// TestHandlerAuthComputeBadDSNFailsBoot pins the cohesive-pool wiring
// (#889): an unparseable reader DSN refuses the boot in LoadConfig,
// while a parseable but unreachable DSN builds — the boot probe marks
// the read role unready and its lanes answer the local 503 instead of
// refusing the whole boot.
func TestHandlerAuthComputeBadDSNFailsBoot(t *testing.T) {
	t.Setenv("ESHU_API_READ_MAX_CONNS", "")
	t.Setenv("ESHU_API_READ_DSN", "postgres://%zz")

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := testHandler(t, srv); err == nil {
		t.Fatal("build() error = nil, want a boot refusal on an unparseable reader DSN")
	}

	t.Setenv("ESHU_API_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
	srv = newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := testHandler(t, srv); err != nil {
		t.Fatalf("build() error = %v, want a boot with the read role unready on an unreachable reader DSN", err)
	}
}

// TestInitDefaultLoggerSetsJSONDefault pins #718: initializing the process
// logger installs a JSON handler as slog.Default so libraries calling
// slog.Default emit structured JSON records instead of plain text.
func TestInitDefaultLoggerSetsJSONDefault(t *testing.T) {
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })

	var buf bytes.Buffer
	got := initDefaultLogger(&buf)
	if got == nil {
		t.Fatal("initDefaultLogger() returned nil")
	}
	slog.Default().Info("default json check", "component", "test")
	var decoded map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &decoded); err != nil {
		t.Fatalf("slog.Default output is not valid JSON (%q): %v", buf.String(), err)
	}
	if decoded["msg"] != "default json check" || decoded["component"] != "test" || decoded["level"] != "INFO" {
		t.Fatalf("decoded JSON log = %#v, want msg/component/level fields", decoded)
	}
}

// TestRunWithMinimalKeyOnlyBootsAndServesLocal503 pins the standalone
// quickstart posture (#888): with only ESHU_API_KEY and no store DSNs,
// /health answers 200 and a store-backed /api/v0/* route answers local 503.
func TestRunWithMinimalKeyOnlyBootsAndServesLocal503(t *testing.T) {
	t.Setenv("ESHU_API_KEY", "quickstart-key")
	t.Setenv("ESHU_API_READ_DSN", "")
	t.Setenv("ESHU_API_READ_DSN", "")

	srv := newServer("quickstart-key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() error = %v, want clean boot with no DSNs", err)
	}

	healthRec := httptest.NewRecorder()
	handler.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if healthRec.Code != http.StatusOK {
		t.Fatalf("GET /health = %d, want 200", healthRec.Code)
	}

	apiReq := httptest.NewRequest(http.MethodGet, "/api/v0/ci-cd/run-correlations", nil)
	apiReq.Header.Set("Authorization", "Bearer quickstart-key")
	apiRec := httptest.NewRecorder()
	handler.ServeHTTP(apiRec, apiReq)
	if apiRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /api/v0/ci-cd/run-correlations = %d, want lane-local 503", apiRec.Code)
	}
	if !strings.Contains(apiRec.Body.String(), "backend_unavailable") {
		t.Errorf("body = %q, want backend_unavailable", apiRec.Body.String())
	}
}

// TestRunWithWarnsOnRemovedComputeFlagsOnValue pins #888: a retired compute
// flag set to 1/true logs a single structured WARN naming removed_flags and
// continues booting to the listener.
func TestRunWithWarnsOnRemovedComputeFlagsOnValue(t *testing.T) {
	t.Setenv("ESHU_API_CICD_COMPUTE", "1")
	t.Setenv("ESHU_API_READ_DSN", "")

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	var listened bool
	err := runWith([]string{"--addr", "127.0.0.1:0"}, logger, func(string, string) (net.Listener, error) {
		listened = true
		return nil, fmt.Errorf("stop before serve")
	})
	if err == nil || !strings.Contains(err.Error(), "stop before serve") {
		t.Fatalf("runWith() error = %v, want stub listen error", err)
	}
	if !listened {
		t.Fatal("runWith() did not reach listener on removed-flag on-value")
	}
	out := buf.String()
	if !strings.Contains(out, `"level":"WARN"`) || !strings.Contains(out, `"removed_flags":"ESHU_API_CICD_COMPUTE"`) {
		t.Errorf("logs missing WARN with removed_flags ESHU_API_CICD_COMPUTE:\n%s", out)
	}
}

// TestRunWithRefusesRemovedComputeFlagsOffValue pins #888: any retired compute
// flag set to a non-empty off value (e.g. 0/false) refuses boot before
// listening and names every offending variable without echoing secret values.
func TestRunWithRefusesRemovedComputeFlagsOffValue(t *testing.T) {
	t.Setenv("ESHU_API_CICD_COMPUTE", "0")
	t.Setenv("ESHU_API_ASK_COMPUTE", "false")
	t.Setenv("ESHU_API_READ_DSN", "")

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	var listened bool
	err := runWith([]string{"--addr", "127.0.0.1:0"}, logger, func(string, string) (net.Listener, error) {
		listened = true
		return nil, fmt.Errorf("should not reach listen")
	})
	if listened {
		t.Fatal("runWith() called listen despite removed compute flag set to off value")
	}
	if err == nil {
		t.Fatal("runWith() error = nil, want boot refusal for off-value removed compute flags")
	}
	msg := err.Error()
	for _, want := range []string{
		"removed compute flags still set to off values",
		"ESHU_API_ASK_COMPUTE",
		"ESHU_API_CICD_COMPUTE",
		"#888",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error = %q, want substring %q", msg, want)
		}
	}
}

// TestRunWithRefusesRemovedPerLaneDSNs pins #889: any retired
// per-lane Postgres DSN or ceiling still set refuses boot before
// listening, naming the variable and its cohesive replacement and
// never echoing the secret value.
func TestRunWithRefusesRemovedPerLaneDSNs(t *testing.T) {
	t.Setenv("ESHU_API_STATUS_READ_DSN", "postgres://status_role:topsecret@db.internal:5432/eshu")
	t.Setenv("ESHU_API_AUTH_SESSION_MAX_CONNS", "4")

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	var listened bool
	err := runWith([]string{"--addr", "127.0.0.1:0"}, logger, func(string, string) (net.Listener, error) {
		listened = true
		return nil, fmt.Errorf("should not reach listen")
	})
	if listened {
		t.Fatal("runWith() called listen despite removed per-lane DSNs")
	}
	if err == nil {
		t.Fatal("runWith() = nil error, want the removed-DSN refusal")
	}
	msg := err.Error()
	for _, want := range []string{
		"ESHU_API_STATUS_READ_DSN", "ESHU_API_READ_DSN",
		"ESHU_API_AUTH_SESSION_MAX_CONNS", "ESHU_API_AUTH_WRITE_MAX_CONNS",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("refusal %q lacks %q", msg, want)
		}
	}
	if strings.Contains(msg, "topsecret") || strings.Contains(buf.String(), "topsecret") {
		t.Fatalf("refusal echoes the DSN secret: %q / %q", msg, buf.String())
	}
}

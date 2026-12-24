// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// Connect-failure counter (eshu-hq/eshu-api#523): with the G2 reads
// mounted, every failed auth library pool connect moves
// eshu_api_db_pool_connect_failures_total{pool,reason} on GET /metrics.

// authRefusingPG answers every startup with a FATAL 28P01, on a unix
// socket so the test spends no TCP port. It returns the DSN host.
func authRefusingPG(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "pga")
	if err != nil {
		t.Fatalf("socket dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, ".s.PGSQL.5432"))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				be := pgproto3.NewBackend(c, c)
				for {
					m, err := be.ReceiveStartupMessage()
					if err != nil {
						return
					}
					if _, ok := m.(*pgproto3.StartupMessage); ok {
						break
					}
					if _, err := c.Write([]byte("N")); err != nil { // refuse SSL/GSS
						return
					}
				}
				be.Send(&pgproto3.ErrorResponse{Severity: "FATAL", Code: "28P01", Message: "password authentication failed"})
				_ = be.Flush()
			}()
		}
	}()
	return dir
}

// g2PoolLabel is the metrics pool label of each auth library pool.
var g2PoolLabel = map[authwrite.Pool]string{
	authwrite.Session: authG2SessionPoolLabel,
	authwrite.Audit:   authG2AuditPoolLabel,
}

// TestAuthG2ConnectFailuresOnMetrics pins the wiring end to end: for each
// pool, a dial to 127.0.0.1:1 counts refused and a server answering
// 28P01 counts auth, each exactly once on its own pool's series, and
// every other pool x reason series stays 0. The baseline lists all
// 2 x 9 series before any failure.
func TestAuthG2ConnectFailuresOnMetrics(t *testing.T) {
	reasons := authwrite.ConnectReasons()
	// The G2 pools only: the boot counts connect failures for the pools the
	// G2 mux registers (the admin_read pool is the G3 mux's, #557).
	for _, target := range []authwrite.Pool{authwrite.Session, authwrite.Audit} {
		for scenario, want := range map[string]string{"refused": "refused", "auth": "auth"} {
			t.Run(string(target)+"/"+scenario, func(t *testing.T) {
				dsn := map[authwrite.Pool]string{authwrite.Session: g2SessionTestDSN, authwrite.Audit: g2AuditTestDSN}
				if scenario == "auth" {
					dsn[target] = "postgres://g2conn" + string(target) + ":pw@/g2db?sslmode=disable&host=" + authRefusingPG(t)
				}
				cfg, err := authwrite.LoadConfig(bootEnv(map[string]string{
					authwrite.SessionDSNEnv: dsn[authwrite.Session],
					authwrite.AuditDSNEnv:   dsn[authwrite.Audit],
				}))
				if err != nil {
					t.Fatalf("LoadConfig: %v", err)
				}
				pools, err := authwrite.Open(cfg)
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				t.Cleanup(func() { _ = pools.Close() })
				srv, _, _, err := g2Apply(t, g2BootEnv(t, nil), pools)
				if err != nil {
					t.Fatalf("applyAuthComputeWith() = %v", err)
				}
				assertConnectFailures(t, getMetrics(t, srv.Handler("")), reasons, "", "")

				db, _ := pools.DB(target)
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if c, err := db.Conn(ctx); err == nil {
					_ = c.Close()
					t.Fatalf("%s connect succeeded, want a %s failure", target, scenario)
				}
				body := getMetrics(t, srv.Handler(""))
				assertConnectFailures(t, body, reasons, g2PoolLabel[target], want)
				assertNoSecrets(t, "metrics", body)
			})
		}
	}
}

// assertConnectFailures requires exactly one row per pool x reason, each
// 0 except pool/reason, which must be 1 (none when pool is empty).
func assertConnectFailures(t *testing.T, body string, reasons []string, pool, reason string) {
	t.Helper()
	if got, want := strings.Count(body, otelsdk.ConnectFailuresMetric+"{"), len(g2PoolLabel)*len(reasons); got != want {
		t.Fatalf("%s rows = %d, want %d:\n%s", otelsdk.ConnectFailuresMetric, got, want, body)
	}
	for _, label := range g2PoolLabel {
		for _, r := range reasons {
			want := 0.0
			if label == pool && r == reason {
				want = 1
			}
			if got := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+label+`"`, `reason="`+r+`"`); got != want {
				t.Errorf("%s{pool=%s,reason=%s} = %v, want %v", otelsdk.ConnectFailuresMetric, label, r, got, want)
			}
		}
	}
}

// metricValue returns the one sample of name whose labels hold every
// entry of want, or fails.
func metricValue(t *testing.T, body, name string, want ...string) float64 {
	t.Helper()
	for _, line := range strings.Split(body, "\n") {
		labels, value, ok := strings.Cut(line, "} ")
		if !ok || !strings.HasPrefix(labels, name+"{") {
			continue
		}
		matched := true
		for _, w := range want {
			matched = matched && strings.Contains(labels, w)
		}
		if !matched {
			continue
		}
		switch value {
		case "0":
			return 0
		case "1":
			return 1
		}
		t.Fatalf("sample %q: unexpected value", line)
	}
	t.Fatalf("no %s sample with %v", name, want)
	return 0
}

// TestAuthG2ConnectFailuresFlagOffGoldenUnchanged pins that without G2
// DSNs the boot opens no auth pool and emits no connect-failure series,
// while with both G2 DSNs set it registers the connect-failure observer.
func TestAuthG2ConnectFailuresFlagOffGoldenUnchanged(t *testing.T) {
	want, err := os.ReadFile(metricsGolden)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	for _, configured := range []bool{false, true} {
		opened := stubAuthPoolOpen(t)
		restoreOtelGlobal(t)
		bootFlag(t, configured)
		t.Setenv(oidcBearerAudienceEnv, "")
		if configured {
			t.Setenv(authwrite.SessionDSNEnv, g2SessionTestDSN)
			t.Setenv(authwrite.AuditDSNEnv, g2AuditTestDSN)
		} else {
			t.Setenv(authwrite.SessionDSNEnv, "")
			t.Setenv(authwrite.AuditDSNEnv, "")
		}
		b, err := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil))).build()
		if err != nil {
			t.Fatalf("build(configured=%v) = %v", configured, err)
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, slog.New(slog.DiscardHandler)) })
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		body := rec.Body.String()
		if !strings.HasPrefix(body, string(want)) {
			t.Fatalf("configured=%v GET /metrics does not start with golden:\n%s", configured, body)
		}
		if !configured {
			if strings.Contains(body, otelsdk.ConnectFailuresMetric+"{") || b.authPools != nil || len(*opened) != 0 {
				t.Fatalf("unconfigured GET /metrics should have no connect-failure observer (pools opened %d):\n%s", len(*opened), body)
			}
			continue
		}
		if !strings.Contains(body, otelsdk.ConnectFailuresMetric+"{") {
			t.Fatalf("configured GET /metrics lacks %s", otelsdk.ConnectFailuresMetric)
		}
	}
}

// TestAuthG2StoreDownReturns503WithRetryAfter is the non-live hermetic
// proof of eshu-hq/eshu-api#522 / eshu#11802 under coreserve v0.9.5:
// pointing the G2 dest pools and both bounded and unbounded reference
// pools at refused port 127.0.0.1:1 yields byte-identical responses
// across every G2 path and credential class — retryable 503 with
// Retry-After for shared key, scoped token, and unknown Bearer, and 401
// with no Retry-After for cookie and credential-less callers.
func TestAuthG2StoreDownReturns503WithRetryAfter(t *testing.T) {
	restoreOtelGlobal(t)
	_, calls := failingCore(t)
	env := g2FixtureEnv(t, g2SessionTestDSN, g2AuditTestDSN)
	dest, _ := g2Dest(t, env)

	rawRefDB, err := sql.Open("pgx", g2SessionTestDSN)
	if err != nil {
		t.Fatalf("sql.Open dead ref: %v", err)
	}
	t.Cleanup(func() { _ = rawRefDB.Close() })

	refCfg, err := pgx.ParseConfig(g2SessionTestDSN)
	if err != nil {
		t.Fatalf("pgx.ParseConfig dead ref: %v", err)
	}
	boundedRefDB := sql.OpenDB(coreserve.NewBoundedConnector(stdlib.GetConnector(*refCfg), slog.New(slog.DiscardHandler)))
	t.Cleanup(func() { _ = boundedRefDB.Close() })

	refs := map[string]http.Handler{
		"bounded_ref":   g2Reference(t, boundedRefDB, env),
		"unbounded_ref": g2Reference(t, rawRefDB, env),
	}

	serve := func(h http.Handler, path string, c g2Case) g2Answer {
		req := httptest.NewRequest(http.MethodGet, path+c.query, nil)
		req.Header.Set("X-Correlation-ID", "corr-g2-storedown")
		c.apply(req)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		a := g2Answer{status: rec.Code, headers: map[string][]string{}, body: rec.Body.String()}
		for _, k := range g2Headers {
			if v := rec.Header().Values(k); len(v) > 0 {
				a.headers[k] = v
			}
		}
		return a
	}

	for _, path := range []string{"/api/v0/auth/browser-session", "/api/v0/auth/sessions", "/api/v0/auth/profile"} {
		for _, c := range g2Cases() {
			got := serve(dest, path, c)
			for refName, ref := range refs {
				want := serve(ref, path, c)
				if d := diffG2(got, want); d != "" {
					t.Errorf("%s GET %s [%s]: %s", refName, path, c.name, d)
				}
			}
			if g2StoreDownExpects503(c.name) {
				if got.status != http.StatusServiceUnavailable {
					t.Errorf("GET %s [%s] = %d %q, want 503", path, c.name, got.status, got.body)
				}
				if len(got.headers["Retry-After"]) == 0 || got.headers["Retry-After"][0] == "" {
					t.Errorf("GET %s [%s] 503 missing Retry-After", path, c.name)
				}
			} else {
				if got.status != http.StatusUnauthorized {
					t.Errorf("GET %s [%s] = %d %q, want 401", path, c.name, got.status, got.body)
				}
				if len(got.headers["Retry-After"]) != 0 {
					t.Errorf("GET %s [%s] 401 carried unexpected Retry-After %v", path, c.name, got.headers["Retry-After"])
				}
			}
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times with store down, want 0", n)
	}
}

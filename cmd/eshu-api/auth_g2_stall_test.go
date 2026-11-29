// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// Auth-G2 request budget (eshu-hq/eshu-api#524) against the real library:
// both G2 pools point at a PostgreSQL wire server that accepts and stalls,
// either in the startup handshake or after it, on the first library
// query. Every G2 route and credential class that reaches the store must
// answer the lane's retryable 503 (never the library's false 401) within
// the production budget plus slack, and every pool must drain to no
// connection in use within the bound drainBound documents.

// stallSlack is the headroom over api.AuthG2RequestBudget a stalled
// request may take: the expiry answer is written synchronously at the
// library's first commit, after its store call returns on the deadline.
const stallSlack = 1500 * time.Millisecond

// stallSessionConns sizes the session pool to the parallel request burst,
// so every dial runs under a request context. A request that queues for a
// connection instead makes database/sql hand the dial to its single
// background opener, which dials with no request context: against a
// stalled handshake each such dial holds an open slot for the full 5s
// connect timeout, one after another, after the requests already answered.
const stallSessionConns = stallBurst

// stallBurst is the parallel request count: three routes by three
// credential classes.
const stallBurst = 9

// stallConnectTimeout mirrors the pool connect timeout
// (internal/adminwrite/pool.go connectTimeout), the only bound on a dial
// the background opener runs.
const stallConnectTimeout = 5 * time.Second

// stallDrainSlack is the headroom over the queued-dial bound for in_use to
// read 0 once the last dial ended.
const stallDrainSlack = time.Second

// stallPG is a PostgreSQL wire server on a unix socket that never answers
// a library query. With midQuery false it never answers the startup
// either; with midQuery true it completes the startup and the two
// primary-pin probes (simple queries) and then stalls on the first
// extended-protocol message.
type stallPG struct {
	dir      string
	midQuery bool

	mu    sync.Mutex
	conns []net.Conn
}

func newStallPG(t *testing.T, midQuery bool) *stallPG {
	t.Helper()
	dir, err := os.MkdirTemp("", "pgstall")
	if err != nil {
		t.Fatalf("socket dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, ".s.PGSQL.5432"))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &stallPG{dir: dir, midQuery: midQuery}
	t.Cleanup(func() {
		_ = ln.Close()
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, c := range s.conns {
			_ = c.Close()
		}
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			s.mu.Unlock()
			go s.serve(c)
		}
	}()
	return s
}

func (s *stallPG) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	if !s.midQuery {
		_, _ = io.Copy(io.Discard, c) // stall the handshake until the client gives up
		return
	}
	be := pgproto3.NewBackend(c, c)
	for {
		m, err := be.ReceiveStartupMessage()
		if err != nil {
			return
		}
		if _, ok := m.(*pgproto3.SSLRequest); ok {
			if _, err := c.Write([]byte("N")); err != nil {
				return
			}
			continue
		}
		if _, ok := m.(*pgproto3.StartupMessage); !ok {
			return // a cancel request or anything else: hang up
		}
		break
	}
	be.Send(&pgproto3.AuthenticationOk{})
	be.Send(&pgproto3.BackendKeyData{ProcessID: 1, SecretKey: []byte{0, 0, 0, 1}})
	be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	if err := be.Flush(); err != nil {
		return
	}
	for {
		m, err := be.Receive()
		if err != nil {
			return
		}
		q, ok := m.(*pgproto3.Query)
		if !ok {
			_, _ = io.Copy(io.Discard, c) // stall mid-query until the client gives up
			return
		}
		val := "1"
		switch {
		case strings.Contains(q.String, "pg_is_in_recovery"):
			val = "f"
		case strings.Contains(q.String, "transaction_read_only"):
			val = "off"
		}
		be.Send(&pgproto3.RowDescription{Fields: []pgproto3.FieldDescription{
			{Name: []byte("c"), DataTypeOID: 25, DataTypeSize: -1, TypeModifier: -1},
		}})
		be.Send(&pgproto3.DataRow{Values: [][]byte{[]byte(val)}})
		be.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")})
		be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		if err := be.Flush(); err != nil {
			return
		}
	}
}

// stallDest boots one flag-ON dest the production way with both G2 pools
// on pg and returns its handler and the pools.
func stallDest(t *testing.T, pg *stallPG, sessionConns int) (http.Handler, *authwrite.Pools) {
	t.Helper()
	restoreOtelGlobal(t)
	dsn := func(user string) string {
		return "postgres://" + user + "@/eshu?sslmode=disable&host=" + pg.dir
	}
	env := map[string]string{
		api.AuthComputeEnvVar:      "1",
		"ESHU_AUTH_SECRET_ENC_KEY": testDEK(t),
		authwrite.SessionDSNEnv:    dsn("g2stall_session"),
		authwrite.AuditDSNEnv:      dsn("g2stall_audit"),
	}
	if sessionConns > 0 {
		env[authwrite.SessionMaxConnsEnv] = strconv.Itoa(sessionConns)
	}
	cfg, err := authwrite.LoadConfig(bootEnv(env))
	if err != nil {
		t.Fatalf("authwrite.LoadConfig: %v", err)
	}
	pools, err := authwrite.Open(cfg)
	if err != nil {
		t.Fatalf("authwrite.Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	core, calls := failingCore(t)
	t.Cleanup(func() {
		if n := calls.Load(); n != 0 {
			t.Errorf("dest contacted core %d times with the store stalled, want 0", n)
		}
	})
	srv := api.NewServer(core.URL, g2FixtureKey)
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g2 == nil {
		t.Fatal("dest boot did not mount the G2 library")
	}
	return srv.Handler(""), pools
}

// TestAuthG2StalledStoreReturnsWithinBudget drives every G2 route with a
// session cookie, the shared key, and a scoped token against a store that
// stalls in the handshake and mid-query. Each request answers the lane
// 503 with Retry-After inside the budget plus slack, never the library's
// 401, and both pools drain to no connection in use. The session pool runs
// once sized to the burst, where it must drain at once, and once at the
// production default, where queued dials may hold it up to drainBound.
func TestAuthG2StalledStoreReturnsWithinBudget(t *testing.T) {
	routes := []string{"/api/v0/auth/browser-session", "/api/v0/auth/sessions", "/api/v0/auth/profile"}
	creds := []g2Case{
		{name: "cookie", apply: cookie("__Host-eshu_session", g2CookieValid)},
		{name: "shared_key", apply: bearer(g2FixtureKey)},
		{name: "scoped_token", apply: bearer(g2TokenValid)},
	}
	if n := len(routes) * len(creds); n != stallBurst {
		t.Fatalf("burst is %d requests, stallBurst says %d", n, stallBurst)
	}
	for _, mode := range []struct {
		name         string
		midQuery     bool
		sessionConns int // 0 keeps the production default
	}{
		{"handshake", false, stallSessionConns},
		{"mid_query", true, stallSessionConns},
		{"handshake_default_pool", false, 0},
		{"mid_query_default_pool", true, 0},
	} {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			dest, pools := stallDest(t, newStallPG(t, mode.midQuery), mode.sessionConns)
			// Plain goroutines, not parallel subtests: the whole burst must be
			// in flight at once whatever -parallel allows.
			var wg sync.WaitGroup
			for _, path := range routes {
				for _, c := range creds {
					wg.Add(1)
					go func() {
						defer wg.Done()
						stallRequest(t, dest, path, c)
					}()
				}
			}
			wg.Wait()
			for _, pool := range []authwrite.Pool{authwrite.Session, authwrite.Audit} {
				waitNoneInUse(t, pools, pool, drainBound(pools.Stats(pool).MaxOpenConnections))
			}
		})
	}
}

// stallLibraryUnavailable is the library's own retryable 503 text for a
// credential its identity store could not evaluate
// (querycontract.ErrIdentityStoreUnavailable).
const stallLibraryUnavailable = "identity store temporarily unavailable; retry shortly"

// stallRequest runs one request against the stalled dest and checks the
// lane 503 arrives inside the budget plus slack. It reports with Errorf
// only, so goroutines may call it.
func stallRequest(t *testing.T, dest http.Handler, path string, c g2Case) {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	c.apply(req)
	rec := httptest.NewRecorder()
	start := time.Now()
	dest.ServeHTTP(rec, req)
	elapsed := time.Since(start)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET %s [%s] = %d %q after %s, want the lane 503", path, c.name, rec.Code, rec.Body.String(), elapsed)
		return
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Errorf("GET %s [%s] 503 has no Retry-After", path, c.name)
	}
	// The lane's expiry answer carries backend_unavailable. A request whose
	// store connection a sibling's expiry closed microseconds earlier gets
	// the library's own retryable 503 instead (scopedtoken classifies a
	// closed connection as ErrIdentityStoreUnavailable): the credential was
	// never judged, it carries Retry-After, and it is not a 401, so it meets
	// the same contract. Under -race on a loaded runner about 3 of 10 runs
	// saw it on the scoped-token class.
	if body := rec.Body.String(); !strings.Contains(body, `"backend_unavailable"`) && !strings.Contains(body, stallLibraryUnavailable) {
		t.Errorf("GET %s [%s] body %q, want backend_unavailable or the library's identity store unavailable 503", path, c.name, body)
	}
	if limit := api.AuthG2RequestBudget + stallSlack; elapsed > limit {
		t.Errorf("GET %s [%s] took %s, want under %s", path, c.name, elapsed, limit)
	}
}

// drainBound is how long after the burst answered a pool of ceiling
// connections may still report a connection in use. A pool sized to the
// burst ran every dial under a request deadline, so it drains at once. A
// smaller pool queued requests, and database/sql handed up to ceiling of
// their dials to its single background opener, which runs them one at a
// time outside any request deadline, each bounded only by the connect
// timeout.
func drainBound(ceiling int) time.Duration {
	if ceiling >= stallBurst {
		return stallDrainSlack
	}
	return time.Duration(ceiling)*stallConnectTimeout + stallDrainSlack
}

// waitNoneInUse waits up to limit for pool to report no connection in
// use. database/sql counts a dial in progress as in use (see drainBound).
func waitNoneInUse(t *testing.T, pools *authwrite.Pools, pool authwrite.Pool, limit time.Duration) {
	t.Helper()
	start := time.Now()
	for {
		inUse := pools.Stats(pool).InUse
		if inUse == 0 {
			t.Logf("%s pool drained %s after the burst answered (bound %s)", pool, time.Since(start).Round(time.Millisecond), limit)
			return
		}
		if time.Since(start) > limit {
			t.Fatalf("%s pool in_use = %d %s after the stalled requests, want 0", pool, inUse, limit)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

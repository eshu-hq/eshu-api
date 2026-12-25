// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// TestSessionConfig_PinsReadModeAndDatabase pins control (b): every
// session is AccessModeRead on the configured database.
func TestSessionConfig_PinsReadModeAndDatabase(t *testing.T) {
	t.Parallel()

	sc := sessionConfig("eshu")
	if sc.AccessMode != neo4j.AccessModeRead {
		t.Fatalf("AccessMode = %v, want AccessModeRead", sc.AccessMode)
	}
	if sc.DatabaseName != "eshu" {
		t.Fatalf("DatabaseName = %q, want the pinned database", sc.DatabaseName)
	}
}

// TestMapDriverError pins the Bolt-to-apilib-sentinel mapping on real
// driver error types, and that no driver text reaches the result.
func TestMapDriverError(t *testing.T) {
	t.Parallel()

	leak := errors.New("auth " + testSecret + " host db.internal")
	cases := []struct {
		name   string
		err    error
		is     error
		isNot  error
		reason string
	}{
		{"nil", nil, nil, nil, ""},
		{"deadline", context.DeadlineExceeded, apilibadmin.ErrGraphReadDeadline, nil, "deadline"},
		{"wrapped deadline", errors.Join(leak, context.DeadlineExceeded), apilibadmin.ErrGraphReadDeadline, nil, "deadline"},
		{"tx timed out", &neo4j.Neo4jError{Code: "Neo.ClientError.Transaction.TransactionTimedOut", Msg: testSecret}, apilibadmin.ErrGraphReadDeadline, nil, "deadline"},
		{"tx terminated", &neo4j.Neo4jError{Code: "Neo.ClientError.Transaction.Terminated", Msg: testSecret}, apilibadmin.ErrGraphReadDeadline, nil, "deadline"},
		{"connectivity", &neo4j.ConnectivityError{Inner: leak}, apilibadmin.ErrGraphUnavailable, apilibadmin.ErrGraphReadDeadline, "connectivity"},
		{"transient", &neo4j.Neo4jError{Code: "Neo.TransientError.General.DatabaseUnavailable", Msg: testSecret}, apilibadmin.ErrGraphUnavailable, nil, "transient"},
		{"not a leader", &neo4j.Neo4jError{Code: "Neo.ClientError.Cluster.NotALeader", Msg: testSecret}, apilibadmin.ErrGraphUnavailable, nil, "transient"},
		{"read only database", &neo4j.Neo4jError{Code: "Neo.ClientError.General.ForbiddenOnReadOnlyDatabase", Msg: testSecret}, apilibadmin.ErrGraphUnavailable, nil, "transient"},
		{"unauthorized", &neo4j.Neo4jError{Code: "Neo.ClientError.Security.Unauthorized", Msg: testSecret}, ErrGraphReadFailed, apilibadmin.ErrGraphUnavailable, "server"},
		{"access mode", &neo4j.Neo4jError{Code: "Neo.ClientError.Statement.AccessMode", Msg: testSecret}, ErrGraphReadFailed, apilibadmin.ErrGraphUnavailable, "server"},
		{"usage", &neo4j.UsageError{Message: testSecret}, ErrGraphReadFailed, nil, "driver"},
		{"unknown", leak, ErrGraphReadFailed, nil, "driver"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := mapDriverError(tc.err)
			if tc.err == nil {
				if got != nil {
					t.Fatalf("mapDriverError(nil) = %v", got)
				}
				return
			}
			if !errors.Is(got, tc.is) {
				t.Fatalf("mapDriverError = %v, want errors.Is %v", got, tc.is)
			}
			if tc.isNot != nil && errors.Is(got, tc.isNot) {
				t.Fatalf("mapDriverError = %v, must not be %v", got, tc.isNot)
			}
			if strings.Contains(got.Error(), testSecret) || strings.Contains(got.Error(), "db.internal") {
				t.Fatalf("mapped error leaks driver text: %v", got)
			}
			var re *ReadError
			if !errors.As(got, &re) || re.Reason != tc.reason {
				t.Fatalf("mapped error = %#v, want ReadError reason %q", got, tc.reason)
			}
		})
	}
}

// TestMapDriverError_ContextCanceledPassesThrough pins that a cancel keeps
// its identity for the apilib 499 path.
func TestMapDriverError_ContextCanceledPassesThrough(t *testing.T) {
	t.Parallel()

	if got := mapDriverError(context.Canceled); !errors.Is(got, context.Canceled) {
		t.Fatalf("mapDriverError(Canceled) = %v, want context.Canceled", got)
	}
}

// TestOpen_RefusesInvalidConfig pins that Open validates first.
func TestOpen_RefusesInvalidConfig(t *testing.T) {
	t.Parallel()

	cfg := testConfig(t)
	cfg.Database = "system"
	if _, err := Open(cfg); err == nil {
		t.Fatal("Open(database system) = nil error")
	}
}

// TestOpen_ConnectionRefusedMapsToUnavailable drives the real driver glue
// against a closed local port: no server is needed, the pool dials, gets
// refused, and the failure must surface as the retryable sentinel.
func TestOpen_ConnectionRefusedMapsToUnavailable(t *testing.T) {
	t.Parallel()

	ln := listenLocal(t)
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	cfg := testConfig(t)
	cfg.URI = "bolt://" + addr
	runner, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		if err := runner.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ctx, rec := withRecorder(ctx)
	_, err = runner.Run(ctx, AllowedStatement, okParams)
	if !errors.Is(err, apilibadmin.ErrGraphUnavailable) {
		t.Fatalf("Run against a closed port = %v, want ErrGraphUnavailable", err)
	}
	if strings.Contains(err.Error(), testSecret) {
		t.Fatalf("error leaks the password: %v", err)
	}
	if n := len(rec.Snapshot()); n != 1 {
		t.Fatalf("spans = %d, want 1", n)
	}
}

// TestOpen_BlackholedServerIsTheDeadlineVerdict drives the real driver
// against a listener that accepts and never writes. The driver reports the
// released dial as a ConnectivityError that does not unwrap to the context
// error; the runner must still answer the 504 deadline verdict, not the
// retryable 503.
func TestOpen_BlackholedServerIsTheDeadlineVerdict(t *testing.T) {
	t.Parallel()

	ln := listenLocal(t)
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
		}
	}()

	cfg := testConfig(t)
	cfg.URI = "bolt://" + ln.Addr().String()
	runner, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = runner.Close(context.Background()) }()

	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	_, err = runner.Run(ctx, AllowedStatement, okParams)
	if !errors.Is(err, apilibadmin.ErrGraphReadDeadline) {
		t.Fatalf("Run against a blackhole = %v, want ErrGraphReadDeadline", err)
	}
	if errors.Is(err, apilibadmin.ErrGraphUnavailable) {
		t.Fatalf("Run against a blackhole = %v, must not be ErrGraphUnavailable", err)
	}
}

// listenLocal binds a loopback listener on an ephemeral port, falling
// back to [::1]:0 when 127.0.0.1:0 fails, the same fallback
// httptest.Server uses (Refs eshu-hq/eshu-api#501). A port-0 bind fails
// with EADDRINUSE when concurrent test packages hold the IPv4 ephemeral
// range in TIME_WAIT (net.ipv4.ip_autobind_reuse=0 counts those ports
// as taken); IPv4 TIME_WAIT entries do not conflict with an IPv6 [::1]
// bind, so the fallback still finds a port.
func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err == nil {
		return ln
	}
	ln, err6 := net.Listen("tcp6", "[::1]:0")
	if err6 != nil {
		t.Fatalf("listen: %v; [::1] fallback: %v", err, err6)
	}
	return ln
}

// fakeNeoDriver embeds the driver interface and overrides only what the
// production glue calls, so driverFactory runs without a server.
type fakeNeoDriver struct {
	neo4j.DriverWithContext
	gotConfig neo4j.SessionConfig
	session   neo4j.SessionWithContext
	closeErr  error
}

func (d *fakeNeoDriver) NewSession(_ context.Context, c neo4j.SessionConfig) neo4j.SessionWithContext {
	d.gotConfig = c
	return d.session
}

func (d *fakeNeoDriver) Close(context.Context) error { return d.closeErr }

// fakeNeoSession overrides Run and Close.
type fakeNeoSession struct {
	neo4j.SessionWithContext
	result    neo4j.ResultWithContext
	runErr    error
	closeErr  error
	gotTxCfg  neo4j.TransactionConfig
	gotCypher string
	gotParams map[string]any
}

func (s *fakeNeoSession) Run(_ context.Context, cypher string, params map[string]any, configurers ...func(*neo4j.TransactionConfig)) (neo4j.ResultWithContext, error) {
	s.gotCypher, s.gotParams = cypher, params
	for _, c := range configurers {
		c(&s.gotTxCfg)
	}
	return s.result, s.runErr
}

func (s *fakeNeoSession) Close(context.Context) error { return s.closeErr }

// fakeNeoResult overrides Collect.
type fakeNeoResult struct {
	neo4j.ResultWithContext
	records    []*neo4j.Record
	collectErr error
}

func (r *fakeNeoResult) Collect(context.Context) ([]*neo4j.Record, error) {
	return r.records, r.collectErr
}

// TestDriverFactory_NewReadSessionPinsReadModeAndDatabase pins that the
// production glue hands the driver a read-mode config on the pinned db.
func TestDriverFactory_NewReadSessionPinsReadModeAndDatabase(t *testing.T) {
	t.Parallel()

	drv := &fakeNeoDriver{session: &fakeNeoSession{}}
	factory := &driverFactory{driver: drv, database: "eshu"}
	if sess := factory.NewReadSession(context.Background()); sess == nil {
		t.Fatal("NewReadSession = nil")
	}
	if drv.gotConfig.AccessMode != neo4j.AccessModeRead || drv.gotConfig.DatabaseName != "eshu" {
		t.Fatalf("NewSession config = %+v, want read mode on database eshu", drv.gotConfig)
	}
}

// TestDriverSession_RunAppliesTxTimeoutAndConvertsRows pins the success
// path of the real glue: the budget reaches the driver and records become
// column-keyed rows.
func TestDriverSession_RunAppliesTxTimeoutAndConvertsRows(t *testing.T) {
	t.Parallel()

	result := &fakeNeoResult{records: []*neo4j.Record{
		{Keys: []string{"rel", "entities"}, Values: []any{"a.go", int64(2)}},
		{Keys: []string{"rel", "entities"}, Values: []any{"b.go", int64(0)}},
	}}
	ns := &fakeNeoSession{result: result}
	sess := &driverSession{session: ns}

	rows, err := sess.Run(context.Background(), AllowedStatement, okParams, 7*time.Second)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if ns.gotTxCfg.Timeout != 7*time.Second {
		t.Fatalf("TransactionConfig.Timeout = %v, want 7s", ns.gotTxCfg.Timeout)
	}
	if ns.gotCypher != AllowedStatement || ns.gotParams[AllowedParamKey] != "repo-1" {
		t.Fatalf("driver got (%q, %v)", ns.gotCypher, ns.gotParams)
	}
	if len(rows) != 2 || rows[0]["rel"] != "a.go" || rows[0]["entities"] != int64(2) ||
		rows[1]["rel"] != "b.go" || rows[1]["entities"] != int64(0) {
		t.Fatalf("rows = %v", rows)
	}
}

// TestDriverSession_RunMapsErrorsTextFree pins that a Run error and a
// Collect error are both mapped, and neither leaks driver text.
func TestDriverSession_RunMapsErrorsTextFree(t *testing.T) {
	t.Parallel()

	// Each case owns its error: Neo4jError parses its code lazily, so a
	// shared instance across parallel subtests would race inside the driver.
	newSecret := func() *neo4j.Neo4jError {
		return &neo4j.Neo4jError{Code: "Neo.TransientError.General.DatabaseUnavailable", Msg: testSecret}
	}
	cases := map[string]*fakeNeoSession{
		"run error":     {runErr: newSecret()},
		"collect error": {result: &fakeNeoResult{collectErr: newSecret()}},
	}
	for name, ns := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := (&driverSession{session: ns}).Run(context.Background(), AllowedStatement, okParams, time.Second)
			if !errors.Is(err, apilibadmin.ErrGraphUnavailable) {
				t.Fatalf("Run = %v, want ErrGraphUnavailable", err)
			}
			if strings.Contains(err.Error(), testSecret) {
				t.Fatalf("error leaks driver text: %v", err)
			}
			var re *ReadError
			if !errors.As(err, &re) || re.Code != "Neo.TransientError.General.DatabaseUnavailable" {
				t.Fatalf("error = %#v, want ReadError carrying the status code", err)
			}
		})
	}
}

// TestDriverGlue_CloseDelegates pins that Close on the session and the
// factory reaches the driver and surfaces its error.
func TestDriverGlue_CloseDelegates(t *testing.T) {
	t.Parallel()

	boom := errors.New("close boom")
	if err := (&driverSession{session: &fakeNeoSession{closeErr: boom}}).Close(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("session Close = %v, want the driver error", err)
	}
	if err := (&driverFactory{driver: &fakeNeoDriver{closeErr: boom}}).Close(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("factory Close = %v, want the driver error", err)
	}
}

func TestOpenCodeGraphFactory(t *testing.T) {
	t.Parallel()

	for name, fn := range map[string]func() (SessionFactory, error){
		"empty uri": func() (SessionFactory, error) { return OpenCodeGraphFactory("", "u", "p", "neo4j", 10) },
		"empty user": func() (SessionFactory, error) {
			return OpenCodeGraphFactory("bolt://127.0.0.1:7687", "", "p", "neo4j", 10)
		},
		"empty pass": func() (SessionFactory, error) {
			return OpenCodeGraphFactory("bolt://127.0.0.1:7687", "u", "", "neo4j", 10)
		},
		"empty db": func() (SessionFactory, error) { return OpenCodeGraphFactory("bolt://127.0.0.1:7687", "u", "p", "", 10) },
		"zero pool": func() (SessionFactory, error) {
			return OpenCodeGraphFactory("bolt://127.0.0.1:7687", "u", "p", "neo4j", 0)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := fn(); err == nil {
				t.Fatalf("OpenCodeGraphFactory(%s) = nil error, want validation error", name)
			}
		})
	}

	factory, err := OpenCodeGraphFactory("bolt://127.0.0.1:1", "neo4j", "test", "neo4j", 100)
	if err != nil {
		t.Fatalf("OpenCodeGraphFactory valid = %v", err)
	}
	if err := factory.Close(context.Background()); err != nil {
		t.Fatalf("factory.Close = %v", err)
	}

	stmtErr := mapDriverError(&neo4j.Neo4jError{Code: "Neo.ClientError.Statement.SyntaxError", Msg: "Invalid input"})
	var re *ReadError
	if !errors.As(stmtErr, &re) || re.StatementMessage() != "Invalid input" {
		t.Fatalf("StatementMessage = %q, want Invalid input", re.StatementMessage())
	}
}

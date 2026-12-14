// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry PG test scaffolding (epic #69, issues #248-#254),
// written for reuse by every PG-legged leaf: packages (#251), versions
// (#254), dependencies (#249), and correlations (#248). The pinned
// coreserve library reads Postgres through one *sql.DB; this file
// gives a leaf a hermetic one, so the differential parity legs run
// the same library over the same scripted world with no live store.
//
//   - packageRegistryPGWorld is one canned Postgres world. Its
//     built-in arm answers the collector-readiness probe the gated
//     list handlers run on an EMPTY page
//     (`SELECT EXISTS (... FROM collector_instances WHERE
//     collector_kind = $1 AND enabled = TRUE AND deactivated_at IS
//     NULL)`, collector_list_readiness_postgres.go): configured or
//     not, per collector kind. Leaves whose handlers read other
//     tables (the correlation store's fact_records, ingestion_scopes
//     and scope_generations reads) add their arms through the extra
//     hook, which is offered every statement first.
//   - its built-in hint arm answers the vulnerability-hint read the
//     packages list runs on every NON-EMPTY page (#12729,
//     vulnerability_hints_store.go listPackageVulnerabilityHintsQuery):
//     the facts seeded in hints, per package_id, capped at the
//     statement's per-package LIMIT $4.
//   - queryErr makes every statement fail with a chosen error: the
//     deterministic PG-readiness-failure leg. A handler that reads
//     the probe on an empty page then ships the library's own
//     readiness_unavailable body, byte-identical on both legs.
//   - packageRegistryDeadDB (package_registry_leaf_helpers_test.go)
//     remains the connect-refused handle for the graph-only routes;
//     the world here is the one for routes that must actually read.
//
// An unmatched statement fails closed with an error naming its head,
// never an empty success, so a missing dispatch is a handler failure
// on both parity legs instead of a silent pass. Statements are
// recorded, so a leaf can assert the probe ran exactly when the
// handler is documented to run it (and never on a non-empty page).

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// packageRegistryPGDriverName is the database/sql driver name the
// scripted PG world registers under.
const packageRegistryPGDriverName = "packageregistrypgfake"

// packageRegistryCollectorKind is the collector_kind the package
// registry list handlers probe (scope.CollectorPackageRegistry).
const packageRegistryCollectorKind = "package_registry"

// packageRegistryCollectorProbeFragment identifies the readiness
// probe statement.
const packageRegistryCollectorProbeFragment = "FROM collector_instances"

func init() {
	sql.Register(packageRegistryPGDriverName, packageRegistryPGDriver{})
}

// packageRegistryPGWorld is one canned Postgres world. The zero value
// serves no collector as configured and answers no other statement.
type packageRegistryPGWorld struct {
	mu sync.Mutex
	// configured maps a collector kind to whether an enabled,
	// non-deactivated instance of it exists.
	configured map[string]bool
	// queryErr, when non-nil, fails every statement with it.
	queryErr error
	// extra, when set, is offered every statement first; handled=true
	// short-circuits the built-in dispatch. err is returned as the
	// statement's failure.
	extra func(query string, args []driver.NamedValue) (cols []string, rows [][]driver.Value, handled bool, err error)
	// stmts records every statement text served, in order.
	stmts []string
	// probes records the collector kind argument of every readiness
	// probe, in order.
	probes []string
	// hints maps a package_id to the active vulnerability-hint facts
	// the built-in hint arm serves for it, in store order
	// (package_registry_pg_hints_test.go).
	hints map[string][]packageRegistryPGHint
	// hintReads records the package_id argument of every hint read,
	// in order.
	hintReads [][]string
}

// newPackageRegistryPGWorld builds a world where each kind in
// configuredKinds has an enabled collector instance.
func newPackageRegistryPGWorld(configuredKinds ...string) *packageRegistryPGWorld {
	w := &packageRegistryPGWorld{configured: map[string]bool{}}
	for _, kind := range configuredKinds {
		w.configured[kind] = true
	}
	return w
}

// statements returns a copy of the statements served so far.
func (w *packageRegistryPGWorld) statements() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.stmts...)
}

// collectorProbes returns the collector kinds probed so far.
func (w *packageRegistryPGWorld) collectorProbes() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.probes...)
}

var packageRegistryPGRegistry = struct {
	sync.Mutex
	next   uint64
	byName map[string]*packageRegistryPGWorld
}{byName: map[string]*packageRegistryPGWorld{}}

// packageRegistryPGDB opens a *sql.DB over world. The world name is
// unique per call, so parallel tests never share state.
func packageRegistryPGDB(t *testing.T, world *packageRegistryPGWorld) *sql.DB {
	t.Helper()
	n := atomic.AddUint64(&packageRegistryPGRegistry.next, 1)
	name := fmt.Sprintf("package-registry-pg-world-%d", n)
	packageRegistryPGRegistry.Lock()
	packageRegistryPGRegistry.byName[name] = world
	packageRegistryPGRegistry.Unlock()
	t.Cleanup(func() {
		packageRegistryPGRegistry.Lock()
		delete(packageRegistryPGRegistry.byName, name)
		packageRegistryPGRegistry.Unlock()
	})
	db, err := sql.Open(packageRegistryPGDriverName, name)
	if err != nil {
		t.Fatalf("open package registry PG world: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// packageRegistryPGDriver is the database/sql driver over a named world.
type packageRegistryPGDriver struct{}

func (packageRegistryPGDriver) Open(name string) (driver.Conn, error) {
	packageRegistryPGRegistry.Lock()
	world := packageRegistryPGRegistry.byName[name]
	packageRegistryPGRegistry.Unlock()
	if world == nil {
		return nil, fmt.Errorf("package registry pg fake: unknown world %q", name)
	}
	return &packageRegistryPGConn{world: world}, nil
}

// packageRegistryPGConn serves every statement from its world.
type packageRegistryPGConn struct{ world *packageRegistryPGWorld }

func (c *packageRegistryPGConn) Prepare(query string) (driver.Stmt, error) {
	return &packageRegistryPGStmt{conn: c, query: query}, nil
}

func (c *packageRegistryPGConn) Close() error { return nil }

func (c *packageRegistryPGConn) Begin() (driver.Tx, error) { return packageRegistryPGTx{}, nil }

func (c *packageRegistryPGConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return packageRegistryPGTx{}, nil
}

// CheckNamedValue accepts every argument as sent: a leaf's extra hook
// reads the raw values (strings, bools, integers, []string).
func (c *packageRegistryPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c *packageRegistryPGConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w := c.world
	w.mu.Lock()
	w.stmts = append(w.stmts, query)
	queryErr, extra := w.queryErr, w.extra
	w.mu.Unlock()
	if queryErr != nil {
		return nil, queryErr
	}
	if extra != nil {
		cols, rows, handled, err := extra(query, args)
		if handled {
			if err != nil {
				return nil, err
			}
			return &packageRegistryPGRows{cols: cols, vals: rows}, nil
		}
	}
	if strings.Contains(query, packageRegistryCollectorProbeFragment) {
		kind := ""
		if len(args) > 0 {
			kind, _ = args[0].Value.(string)
		}
		w.mu.Lock()
		w.probes = append(w.probes, kind)
		configured := w.configured[kind]
		w.mu.Unlock()
		return &packageRegistryPGRows{cols: []string{"configured"}, vals: [][]driver.Value{{configured}}}, nil
	}
	if strings.Contains(query, packageRegistryHintQueryFragment) {
		return w.serveHints(args)
	}
	head := query
	if len(head) > 120 {
		head = head[:120]
	}
	return nil, fmt.Errorf("package registry pg fake: no canned response for query %.120q", head)
}

// packageRegistryPGStmt covers the Prepare path.
type packageRegistryPGStmt struct {
	conn  *packageRegistryPGConn
	query string
}

func (s *packageRegistryPGStmt) Close() error  { return nil }
func (s *packageRegistryPGStmt) NumInput() int { return -1 }

// Exec records the statement text before failing, so an accidental
// write shows up in a leaf's statements()-is-empty assertion.
func (s *packageRegistryPGStmt) Exec([]driver.Value) (driver.Result, error) {
	w := s.conn.world
	w.mu.Lock()
	w.stmts = append(w.stmts, s.query)
	w.mu.Unlock()
	return nil, fmt.Errorf("package registry pg fake: writes are not supported")
}

// Query is the context-free fallback; database/sql prefers
// QueryContext below, so it only runs for a driver caller without one.
func (s *packageRegistryPGStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.QueryContext(context.Background(), packageRegistryNamedValues(args))
}

// QueryContext threads the caller's context into the conn read, so a
// cancelled context fails the prepared path the same as the direct one.
func (s *packageRegistryPGStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	return s.conn.QueryContext(ctx, s.query, args)
}

func packageRegistryNamedValues(args []driver.Value) []driver.NamedValue {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return named
}

// packageRegistryPGTx lets read-only snapshot transactions open.
type packageRegistryPGTx struct{}

func (packageRegistryPGTx) Commit() error   { return nil }
func (packageRegistryPGTx) Rollback() error { return nil }

// packageRegistryPGRows is a canned driver.Rows.
type packageRegistryPGRows struct {
	cols []string
	vals [][]driver.Value
	pos  int
}

func (r *packageRegistryPGRows) Columns() []string { return r.cols }
func (r *packageRegistryPGRows) Close() error      { return nil }

func (r *packageRegistryPGRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.vals) {
		return io.EOF
	}
	copy(dest, r.vals[r.pos])
	r.pos++
	return nil
}

// TestPackageRegistryPGHelperRecordsExecAndHonorsContext pins that the
// fake records a write attempt before refusing it and that the
// prepared read path sees a cancelled caller context.
func TestPackageRegistryPGHelperRecordsExecAndHonorsContext(t *testing.T) {
	t.Parallel()
	world := newPackageRegistryPGWorld()
	db := packageRegistryPGDB(t, world)
	const write = "INSERT INTO x VALUES (1)"
	if _, err := db.ExecContext(context.Background(), write); err == nil {
		t.Fatal("Exec err = nil, want the writes-not-supported failure")
	}
	if stmts := world.statements(); len(stmts) != 1 || stmts[0] != write {
		t.Errorf("statements = %q, want the recorded Exec %q", stmts, write)
	}
	stmt, err := db.PrepareContext(context.Background(), "SELECT 1")
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	defer func() { _ = stmt.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := stmt.QueryContext(ctx); err == nil {
		t.Error("prepared QueryContext on a cancelled context err = nil, want context.Canceled")
	}
}

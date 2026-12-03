// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Repositories L1 PG test fakes (epic #69, repositories wave):
// a hermetic Postgres stand-in and a dispatching graph stand-in
// backing the pinned coreserve library mux, so the L1 parity,
// zero-core, and bench suites run with no live stores. The fakes
// stand in for store WIRE responses only (canned rows per
// query); every verdict, projection, and error shape under test
// is the pin's own handler logic. An unmatched query fails
// closed with an error naming its fragment, never an empty
// success, so a missing dispatch shows up as a handler 500 on
// both parity legs instead of a silent pass. Set
// REPOSITORIES_L1_TRACE=1 to log each fake PG query, its arg
// count, and its row count to stderr while debugging.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// repositoriesFakeDriverName is the database/sql driver name the
// seeded PG fake registers under.
const repositoriesFakeDriverName = "repositoriespgfakel1"

func init() {
	sql.Register(repositoriesFakeDriverName, repositoriesFakeDriver{})
}

// repositoriesFakeStringList is the driver value a []string query
// argument arrives as: the checker's authority, since
// database/sql cannot carry a slice itself.
type repositoriesFakeStringList []string

// repositoriesPGSeed is one canned PG world: every freshness
// composite leg, selection/retirement annotation leg, and
// catalog selector leg answers from these maps, keyed the way
// the pin's readers key them (repo id, scope id, slug). Times in
// observation and generation rows are fixed at seed build so the
// ON and OFF parity legs read identical values.
type repositoriesPGSeed struct {
	built time.Time
	// catalog resolves a non-canonical selector to catalog entry
	// columns (id, name, path, local_path, remote_url,
	// repo_slug, has_remote, scope_id).
	catalog map[string][][8]any
	// tombstone is the retirement tombstone per repo id
	// (state, retirement_id).
	tombstone map[string][2]string
	// resolve maps a repo id to its (scope_id, generation_id).
	resolve map[string][2]string
	// generation maps a scope id to its generation row (id,
	// status, trigger_kind, is_delta, activated_at or nil,
	// source_commit_sha, observed_at, scope_kind, repo_display).
	generation map[string][9]any
	// stageCounts maps a scope id to outstanding (stage, status,
	// count) rows.
	stageCounts map[string][][]any
	// sharedPending maps a repo id to pending (domain, count)
	// rows.
	sharedPending map[string][][]any
	// webhook maps a repo display to (target_sha, ref,
	// received_at) rows.
	webhook map[string][][]any
	// observations maps a scope id to live observation rows
	// (selector_id, state, last_listed_at or nil, state_since,
	// state_cycle_count, evaluated_at, liveness_window_seconds,
	// classification or nil, successor or nil, classified_at or
	// nil).
	observations map[string][][]any
	// latestGen maps a scope id to its newest observed_at (a
	// time.Time, or nil for none).
	latestGen map[string]any
	// slugToScope resolves a lowered repo slug to its scope id.
	slugToScope map[string]string
	// retirements maps a repo id to its page label
	// (retirement_id, scope_id, state, phase, retired_at or
	// nil).
	retirements map[string][5]any
	// refs lists canned source-backed git refs per repo id
	// (name, kind, head_sha, is_default, observed_at,
	// indexed_at), backing the L2 branches read.
	refs map[string][][6]any
	// files lists canned content_files rows per repo id for
	// the L2 commit-fallback leg (repo_id, relative_path,
	// commit_sha, content, content_hash, line_count, language,
	// artifact_type).
	files map[string][][]any
	// fileCount, fileIndexedAt, fileLanguages, and entityRows
	// feed the L2 fallback coverage leg per repo id.
	fileCount     map[string]int64
	fileIndexedAt map[string]any
	fileLanguages map[string][][]any
	entityRows    map[string][][]any
	// langCatalog decorates the L3 by-language page the way
	// the pin's catalog CTE does: repo id to (name, path,
	// local_path, remote_url, repo_slug, has_remote). Repos
	// absent here coalesce to their id, like the SQL LEFT JOIN.
	langCatalog map[string][6]any
	// contextEntities lists canned content_entities rows per
	// repo id for the L5 context serve (entity_id,
	// relative_path, entity_type, entity_name, start_line,
	// end_line, language, source_cache, metadata JSON),
	// backing the entry-points and infrastructure type reads.
	contextEntities map[string][][]any
	// manifestFacts lists canned manifest dependency fact
	// envelope rows per repo id for the L5 context
	// delta-overlay snapshot (fact_id, generation_id,
	// fact_kind, stable_key, schema_version, collector_kind,
	// fencing_token, source_confidence, source_system,
	// source_fact_key, source_uri, source_record_id,
	// observed_at, is_tombstone, payload JSON).
	manifestFacts map[string][][]any
	// manifestFresh carries the manifest scope freshness per
	// repo id (active generation, status, observed_at);
	// repos absent here read as unknown scope.
	manifestFresh map[string][3]any
	// stmts records every query text the fake serves, backing
	// the L2 branches dispatch proof (L1 never consults it).
	mu    sync.Mutex
	stmts []string
	// fail forces the matching query fragment to error, for the
	// annotation/read-failure shapes.
	fail map[string]error
}

var repositoriesFakeSeedRegistry = struct {
	sync.Mutex
	next   uint64
	byName map[string]*repositoriesPGSeed
}{byName: make(map[string]*repositoriesPGSeed)}

// repositoriesFakeDB opens a *sql.DB over seed. The seed name is
// unique per call so parallel tests never share a world.
func repositoriesFakeDB(t *testing.T, seed *repositoriesPGSeed) *sql.DB {
	t.Helper()
	n := atomic.AddUint64(&repositoriesFakeSeedRegistry.next, 1)
	name := fmt.Sprintf("repositories-l1-seed-%d", n)
	repositoriesFakeSeedRegistry.Lock()
	repositoriesFakeSeedRegistry.byName[name] = seed
	repositoriesFakeSeedRegistry.Unlock()
	t.Cleanup(func() {
		repositoriesFakeSeedRegistry.Lock()
		delete(repositoriesFakeSeedRegistry.byName, name)
		repositoriesFakeSeedRegistry.Unlock()
	})
	db, err := sql.Open(repositoriesFakeDriverName, name)
	if err != nil {
		t.Fatalf("open fake PG: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// repositoriesFakeDriver is a database/sql driver serving canned
// rows per seed.
type repositoriesFakeDriver struct{}

func (repositoriesFakeDriver) Open(name string) (driver.Conn, error) {
	repositoriesFakeSeedRegistry.Lock()
	seed := repositoriesFakeSeedRegistry.byName[name]
	repositoriesFakeSeedRegistry.Unlock()
	if seed == nil {
		return nil, fmt.Errorf("repositories pg fake: unknown seed %q", name)
	}
	return &repositoriesFakeConn{seed: seed}, nil
}

// repositoriesFakeConn serves every query from its seed.
type repositoriesFakeConn struct {
	seed *repositoriesPGSeed
}

func (c *repositoriesFakeConn) Prepare(query string) (driver.Stmt, error) {
	return &repositoriesFakeStmt{conn: c, query: query}, nil
}

func (c *repositoriesFakeConn) Close() error { return nil }

func (c *repositoriesFakeConn) Begin() (driver.Tx, error) {
	return &repositoriesFakeTx{seed: c.seed}, nil
}

func (c *repositoriesFakeConn) BeginTx(_ context.Context, _ driver.TxOptions) (driver.Tx, error) {
	return &repositoriesFakeTx{seed: c.seed}, nil
}

// CheckNamedValue is this driver's authority: the standard
// database/sql scalar set passes through, ints widen to int64,
// and []string arrives wrapped for the slug and id-list legs.
// driver.Valuer wrappers resolve to their wire literal first
// (array.Of renders *array.StringArray for the L3 language and
// grant sets), mirroring what the live pgx driver sends.
// Named integer kinds (notably pgx.QueryExecMode, an int32 the
// manifest store passes as its exec-mode lead argument) widen
// like their underlying kind; the exec-mode slot itself is
// dropped by the manifest arms, mirroring pgx consuming it
// instead of binding it. Anything else fails closed.
func (c *repositoriesFakeConn) CheckNamedValue(nv *driver.NamedValue) error {
	if _, ok := nv.Value.(time.Time); !ok {
		if valuer, ok := nv.Value.(driver.Valuer); ok {
			resolved, err := valuer.Value()
			if err != nil {
				return fmt.Errorf("repositories pg fake: arg value: %w", err)
			}
			nv.Value = resolved
		}
	}
	switch v := nv.Value.(type) {
	case nil, string, bool, []byte, time.Time, int64, float64:
		return nil
	case int:
		nv.Value = int64(v)
		return nil
	case int32:
		nv.Value = int64(v)
		return nil
	case []string:
		nv.Value = repositoriesFakeStringList(v)
		return nil
	default:
		if n, ok := fakeNamedInt(nv.Value); ok {
			nv.Value = n
			return nil
		}
		return fmt.Errorf("repositories pg fake: unsupported arg type %T", nv.Value)
	}
}

func (c *repositoriesFakeConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.seed.mu.Lock()
	c.seed.stmts = append(c.seed.stmts, query)
	c.seed.mu.Unlock()
	if honorCtxErr(ctx, query, c.seed) {
		// Failure injection asked for the genuine context
		// failure (errFakeHonorCtx): block until the
		// caller's context ends and answer its error. The
		// backstop fails the test instead of hanging it
		// when a leg stops honoring its context.
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(30 * time.Second):
			return nil, fmt.Errorf("repositories pg fake: honor-ctx wait outran the route budget")
		}
	}
	cols, vals, err := c.seed.query(query, args)
	if os.Getenv("REPOSITORIES_L1_TRACE") != "" {
		fmt.Fprintf(os.Stderr, "pg-fake q=%.80q nargs=%d nrows=%d err=%v\n", query, len(args), len(vals), err)
	}
	if err != nil {
		return nil, err
	}
	return &repositoriesFakeRows{cols: cols, vals: vals}, nil
}

// repositoriesFakeStmt covers the Prepare path.
type repositoriesFakeStmt struct {
	conn  *repositoriesFakeConn
	query string
}

func (s *repositoriesFakeStmt) Close() error { return nil }

func (s *repositoriesFakeStmt) NumInput() int { return -1 }

func (s *repositoriesFakeStmt) Exec(_ []driver.Value) (driver.Result, error) {
	return nil, fmt.Errorf("repositories pg fake: writes are not supported")
}

func (s *repositoriesFakeStmt) Query(args []driver.Value) (driver.Rows, error) {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return s.conn.QueryContext(context.Background(), s.query, named)
}

// repositoriesFakeTx routes transactional reads at the same seed.
type repositoriesFakeTx struct {
	seed *repositoriesPGSeed
}

func (tx *repositoriesFakeTx) Commit() error   { return nil }
func (tx *repositoriesFakeTx) Rollback() error { return nil }

// repositoriesFakeRows is a canned driver.Rows.
type repositoriesFakeRows struct {
	cols []string
	vals [][]driver.Value
	pos  int
}

func (r *repositoriesFakeRows) Columns() []string { return r.cols }

func (r *repositoriesFakeRows) Close() error { return nil }

func (r *repositoriesFakeRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.vals) {
		return io.EOF
	}
	copy(dest, r.vals[r.pos])
	r.pos++
	return nil
}

// repositoriesFakeArgStrings flattens the string-bearing
// arguments: plain strings plus the wrapped id/slug lists.
func repositoriesFakeArgStrings(args []driver.NamedValue) []string {
	var out []string
	for _, arg := range args {
		switch v := arg.Value.(type) {
		case string:
			out = append(out, v)
		case repositoriesFakeStringList:
			out = append(out, v...)
		}
	}
	return out
}

// failFragments pins the dispatch order: more specific
// fragments first so the shared table names cannot shadow a
// narrower leg.
var repositoriesFakeFailOrder = []string{
	"repository_retirements",
	"resolved.repo_id",
	"JOIN ingestion_scopes AS s",
	"fact_work_items",
	"shared_projection_intents",
	"webhook_refresh_triggers",
	"repository_selection_observations",
	"MAX(observed_at)",
	"repo_slug') = ANY",
	"repo_id = ANY",
	"local_path' = $1",
	"FROM repository_refs",
	"language_rows AS MATERIALIZED",
	"COUNT(DISTINCT repo_id)",
	"per_repo AS",
	"language = ANY($2::text[])",
	"relative_path LIKE $2 ESCAPE",
	"AND relative_path = $2",
	"SELECT count(*) FROM content_files",
	"FROM content_entities",
	"coalesce(language, 'unknown') as language",
	"max(indexed_at)",
	"EXISTS (",
	"ORDER BY relative_path",
	"config_kind' = 'dependency'",
	"g.scope AS generation_source_scope_id",
	"WITH scoped_relationships",
	"count(DISTINCT r.target_repo_id)",
	"source_key = $1",
	"entity_type = 'Function'",
	"entity_type = ANY($2::text[])",
	"as file_count",
	"COALESCE(scope.active_generation_id",
	"delta_union_base_commit_sha",
	"btrim(content",
	"relative_path = ANY($2::text[])",
}

// query dispatches one pin SQL string to its canned rows. An
// unmatched query fails closed with its leading fragment. The
// L5 context legs dispatch through queryContext first (its
// fragments overlap the shared list reads), then the L3
// content-A legs through queryContentL3, the L4 content-B legs
// through queryContentB, and the L2 branches legs through
// queryBranches after the shared failure-injection check,
// keeping this switch exactly the L1 shape.
func (s *repositoriesPGSeed) query(query string, args []driver.NamedValue) ([]string, [][]driver.Value, error) {
	for _, frag := range repositoriesFakeFailOrder {
		if err, ok := s.fail[frag]; ok && strings.Contains(query, frag) {
			if err != nil {
				return nil, nil, err
			}
		}
	}
	if cols, vals, ok, err := s.queryContext(query, args); ok {
		return cols, vals, err
	}
	if cols, vals, ok, err := s.queryContentL3(query, args); ok {
		return cols, vals, err
	}
	if cols, vals, ok, err := s.queryContentB(query, args); ok {
		return cols, vals, err
	}
	if cols, vals, ok, err := s.queryBranches(query, args); ok {
		return cols, vals, err
	}
	strs := repositoriesFakeArgStrings(args)
	first := ""
	if len(strs) > 0 {
		first = strs[0]
	}
	switch {
	case strings.Contains(query, "FROM repository_retirements WHERE repo_id = $1"):
		cols := []string{"state", "retirement_id"}
		if row, ok := s.tombstone[first]; ok {
			return cols, [][]driver.Value{{row[0], row[1]}}, nil
		}
		return cols, nil, nil
	case strings.Contains(query, "resolved.repo_id"):
		cols := []string{"scope_id", "generation_id"}
		if row, ok := s.resolve[first]; ok {
			return cols, [][]driver.Value{{row[0], row[1]}}, nil
		}
		return cols, nil, nil
	case strings.Contains(query, "JOIN ingestion_scopes AS s"):
		cols := []string{
			"generation_id", "status", "trigger_kind", "is_delta", "activated_at",
			"source_commit_sha", "observed_at", "scope_kind", "repo_display",
		}
		if row, ok := s.generation[first]; ok {
			vals := make([]driver.Value, len(row))
			for i, v := range row {
				vals[i] = v
			}
			return cols, [][]driver.Value{vals}, nil
		}
		return cols, nil, nil
	case strings.Contains(query, "FROM fact_work_items"):
		cols := []string{"stage", "status", "count"}
		return cols, toDriverRows(s.stageCounts[first]), nil
	case strings.Contains(query, "FROM shared_projection_intents"):
		cols := []string{"projection_domain", "count"}
		return cols, toDriverRows(s.sharedPending[first]), nil
	case strings.Contains(query, "FROM webhook_refresh_triggers"):
		cols := []string{"target_sha", "ref", "received_at"}
		return cols, toDriverRows(s.webhook[first]), nil
	case strings.Contains(query, "FROM repository_selection_observations"):
		if strings.Contains(query, "ORDER BY scope_id, selector_id") {
			return s.batchObservations(strs)
		}
		cols := []string{
			"selector_id", "state", "last_listed_at", "state_since",
			"state_cycle_count", "evaluated_at", "liveness_window_seconds",
			"upstream_classification", "successor_slug", "classified_at",
		}
		return cols, toDriverRows(s.observations[first]), nil
	case strings.Contains(query, "MAX(observed_at)"):
		if strings.Contains(query, "GROUP BY scope_id") {
			cols := []string{"scope_id", "max"}
			var out [][]driver.Value
			for _, scope := range strs {
				// Scopes with no generation are absent from the
				// map and read as zero time; the pin scans into
				// a non-nullable time, so nil rows are omitted,
				// never returned.
				if at, ok := s.latestGen[scope]; ok && at != nil {
					out = append(out, []driver.Value{scope, at})
				}
			}
			return cols, out, nil
		}
		cols := []string{"max"}
		return cols, [][]driver.Value{{s.latestGen[first]}}, nil
	case strings.Contains(query, "repo_slug') = ANY"):
		cols := []string{"scope_id", "slug"}
		var out [][]driver.Value
		for _, slug := range strs {
			if scope, ok := s.slugToScope[strings.ToLower(slug)]; ok {
				out = append(out, []driver.Value{scope, strings.ToLower(slug)})
			}
		}
		return cols, out, nil
	case strings.Contains(query, "FROM repository_retirements WHERE repo_id = ANY"):
		cols := []string{"retirement_id", "repo_id", "scope_id", "state", "phase", "retired_at"}
		var out [][]driver.Value
		for _, id := range strs {
			if row, ok := s.retirements[id]; ok {
				vals := []driver.Value{row[0], id, row[1], row[2], row[3], row[4]}
				out = append(out, vals)
			}
		}
		return cols, out, nil
	case strings.Contains(query, "local_path' = $1"):
		cols := []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"}
		var out [][]driver.Value
		for _, entry := range s.catalog[first] {
			vals := make([]driver.Value, len(entry))
			for i, v := range entry {
				vals[i] = v
			}
			out = append(out, vals)
		}
		return cols, out, nil
	}
	head := query
	if len(head) > 120 {
		head = head[:120]
	}
	return nil, nil, fmt.Errorf("repositories pg fake: no canned response for query %.120q", head)
}

// batchObservations answers the page observation batch: the
// same row shape as the single read plus the scope id.
func (s *repositoriesPGSeed) batchObservations(strs []string) ([]string, [][]driver.Value, error) {
	cols := []string{
		"scope_id", "selector_id", "state", "last_listed_at", "state_since",
		"state_cycle_count", "evaluated_at", "liveness_window_seconds",
		"upstream_classification", "successor_slug", "classified_at",
	}
	var out [][]driver.Value
	for _, scope := range strs {
		for _, row := range s.observations[scope] {
			vals := make([]driver.Value, 0, len(row)+1)
			vals = append(vals, scope)
			for _, v := range row {
				vals = append(vals, v)
			}
			out = append(out, vals)
		}
	}
	return cols, out, nil
}

// toDriverRows adapts canned rows to driver values.
func toDriverRows(rows [][]any) [][]driver.Value {
	out := make([][]driver.Value, 0, len(rows))
	for _, row := range rows {
		vals := make([]driver.Value, len(row))
		for i, v := range row {
			vals[i] = v
		}
		out = append(out, vals)
	}
	return out
}

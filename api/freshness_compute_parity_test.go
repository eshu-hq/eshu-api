// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Freshness differential parity (Wave 2B Unit 2B-3; census
// docs/decisions/freshness-census.md):
// Compares flag-ON local execution through coreserve.NewCoreServeMux
// against standalone coreserve.NewCoreServeMux AND the flag-OFF core
// forward over that same mux for plain JSON and application/eshu.envelope+json:
//   - #226 GET /api/v0/freshness/changed-since (ledger OFF & ledger ON,
//     plus 200, 400, 404, trailing-slash 404, /api/v1 alias, HEAD)
//   - #227 GET /api/v0/freshness/generations (200, 400, 404, trailing-slash 404, v1)
//   - #228 GET /api/v0/freshness/services/changed-since (200, 404, 409 ambiguous,
//     400, trailing-slash 404, v1)

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
	"github.com/eshu-hq/eshu-api/internal/freshnessread"
)

const ledgerReadEnvVar = "ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED"

type freshnessScriptedConfig struct{}

type freshnessScriptedRecorder struct {
	mu      sync.Mutex
	queries []string
}

func (r *freshnessScriptedRecorder) record(q string) {
	r.mu.Lock()
	r.queries = append(r.queries, q)
	r.mu.Unlock()
}

func (r *freshnessScriptedRecorder) hasQueryContaining(sub string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, q := range r.queries {
		if strings.Contains(q, sub) {
			return true
		}
	}
	return false
}

type freshnessScriptedConnector struct {
	cfg freshnessScriptedConfig
	rec *freshnessScriptedRecorder
}

func (c *freshnessScriptedConnector) Connect(context.Context) (driver.Conn, error) {
	return &freshnessScriptedConn{cfg: c.cfg, rec: c.rec}, nil
}
func (*freshnessScriptedConnector) Driver() driver.Driver { return freshnessScriptedDriver{} }

type freshnessScriptedDriver struct{}

func (freshnessScriptedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type freshnessScriptedConn struct {
	cfg freshnessScriptedConfig
	rec *freshnessScriptedRecorder
}

type freshnessScriptedTx struct{}

func (freshnessScriptedTx) Commit() error   { return nil }
func (freshnessScriptedTx) Rollback() error { return nil }

func (*freshnessScriptedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (*freshnessScriptedConn) Close() error              { return nil }
func (*freshnessScriptedConn) Begin() (driver.Tx, error) { return freshnessScriptedTx{}, nil }
func (*freshnessScriptedConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return freshnessScriptedTx{}, nil
}
func (*freshnessScriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c *freshnessScriptedConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.rec != nil {
		c.rec.record(query)
	}
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	argStr := func(idx int) string {
		if idx < len(args) {
			if s, ok := args[idx].Value.(string); ok {
				return s
			}
		}
		return ""
	}

	switch {
	case strings.Contains(query, "FROM scope_generations AS generation") && strings.Contains(query, "COALESCE(queue.total_count, 0)"):
		cols := make([]string, 26)
		for i := range cols {
			cols[i] = "c"
		}
		if argStr(0) == "missing-scope" {
			return &freshnessScriptedRows{cols: cols}, nil
		}
		return &freshnessScriptedRows{
			cols: cols,
			rows: [][]driver.Value{{
				"scope-1", "gen-2", "repository", "git", "git_collector",
				"gen-2", true, "scheduled", "fresh", "active",
				t2, t2, t2, nil,
				int64(2), int64(0), int64(0), int64(0), int64(2), int64(0), int64(0),
				"", "", "", nil, "",
			}},
		}, nil

	case strings.Contains(query, "FROM ingestion_scopes AS scope"):
		cols := []string{"scope_id", "scope_kind", "repository", "current_active_generation_id", "current_observed_at", "current_is_delta", "has_pending"}
		if argStr(0) == "missing-scope" || argStr(1) == "missing/repo" {
			return &freshnessScriptedRows{cols: cols}, nil
		}
		return &freshnessScriptedRows{
			cols: cols,
			rows: [][]driver.Value{{"scope-1", "repository", "acme/api", "gen-2", t2, false, false}},
		}, nil

	case strings.Contains(query, "FROM scope_generations AS generation"):
		cols := []string{"generation_id", "observed_at", "is_delta"}
		if argStr(1) == "missing-gen" {
			return &freshnessScriptedRows{cols: cols}, nil
		}
		return &freshnessScriptedRows{
			cols: cols,
			rows: [][]driver.Value{{"gen-1", t1, false}},
		}, nil

	case strings.Contains(query, "FROM generation_retention_events"):
		return &freshnessScriptedRows{cols: []string{"retention_expired", "generation_observed_at"}}, nil

	case strings.Contains(query, "FROM changed_since_scope_cursor"):
		return &freshnessScriptedRows{
			cols: []string{"state_generation_id", "state_activation_seq", "digest_version"},
			rows: [][]driver.Value{{"gen-2", int64(2), int64(1)}},
		}, nil

	case strings.Contains(query, "WITH RECURSIVE chain AS"):
		return &freshnessScriptedRows{
			cols: []string{"generation_id", "prior_generation_id", "link_kind", "digest_version", "delta_rows", "files_keys", "content_entities_keys", "facts_keys"},
			rows: [][]driver.Value{{"gen-2", "gen-1", "delta", int64(1), int64(1), int64(0), int64(0), int64(1)}},
		}, nil

	case strings.Contains(query, "FROM changed_since_key_state") || strings.Contains(query, "FROM fact_records"):
		return &freshnessScriptedRows{cols: []string{"stable_fact_key", "fact_kind"}}, nil

	case strings.Contains(query, "FROM changed_since_link_deltas"):
		return &freshnessScriptedRows{
			cols: []string{"fact_category", "classification", "stable_fact_key", "prior_fact_kind", "current_fact_kind", "prior_state", "current_state", "current_tombstoned"},
			rows: [][]driver.Value{{"facts", "added", "fact-k1", "", "endpoint", "", "active", false}},
		}, nil

	case strings.Contains(query, "FROM buckets AS bucket"):
		return &freshnessScriptedRows{
			cols: []string{"fact_category", "classification", "key_count", "stable_fact_key", "fact_kind"},
			rows: [][]driver.Value{{"facts", "added", int64(1), "fact-k1", "endpoint"}},
		}, nil

	case strings.Contains(query, "FROM service_materialization_generations AS g"):
		cols := []string{"scope_id", "unattributed", "current_active_generation_id", "current_observed_at", "has_pending"}
		svcID := argStr(0)
		scopeArg := argStr(1)
		switch {
		case svcID == "missing-svc":
			return &freshnessScriptedRows{cols: cols}, nil
		case svcID == "ambiguous-svc" && scopeArg == "":
			return &freshnessScriptedRows{
				cols: cols,
				rows: [][]driver.Value{
					{"scope-a", false, "sg-a2", t2, false},
					{"scope-b", false, "sg-b2", t2, false},
				},
			}, nil
		default:
			return &freshnessScriptedRows{
				cols: cols,
				rows: [][]driver.Value{{"scope-1", false, "sg-2", t2, false}},
			}, nil
		}

	case strings.Contains(query, "SELECT EXISTS") && strings.Contains(query, "service_materialization_generations"):
		return &freshnessScriptedRows{cols: []string{"exists"}, rows: [][]driver.Value{{false}}}, nil

	case strings.Contains(query, "FROM service_materialization_generations"):
		return &freshnessScriptedRows{
			cols: []string{"generation_id", "observed_at"},
			rows: [][]driver.Value{{"sg-1", t1}},
		}, nil

	case strings.Contains(query, "SELECT evidence_family, classification, COUNT"):
		return &freshnessScriptedRows{
			cols: []string{"evidence_family", "classification", "key_count"},
			rows: [][]driver.Value{{"runtime", "added", int64(1)}},
		}, nil

	case strings.Contains(query, "SELECT service_evidence_key"):
		if argStr(2) == "runtime" && argStr(3) == "added" {
			return &freshnessScriptedRows{
				cols: []string{"service_evidence_key"},
				rows: [][]driver.Value{{"svc-ev-1"}},
			}, nil
		}
		return &freshnessScriptedRows{cols: []string{"service_evidence_key"}}, nil
	}

	return &freshnessScriptedRows{cols: []string{"ok"}}, nil
}

type freshnessScriptedRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *freshnessScriptedRows) Columns() []string { return r.cols }
func (r *freshnessScriptedRows) Close() error      { return nil }
func (r *freshnessScriptedRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func openFreshnessScriptedDB(t *testing.T, cfg freshnessScriptedConfig) (*sql.DB, *freshnessScriptedRecorder) {
	t.Helper()
	rec := &freshnessScriptedRecorder{}
	conn := codeflowread.WrapConnectorWithName(&freshnessScriptedConnector{cfg: cfg, rec: rec}, freshnessread.ReadSpanName)
	db := sql.OpenDB(conn)
	t.Cleanup(func() { _ = db.Close() })
	return db, rec
}

func buildFreshnessTestMux(t *testing.T, db *sql.DB, ledgerFlag string) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:    db,
		Graph: nil,
		Getenv: func(k string) string {
			if k == ledgerReadEnvVar {
				return ledgerFlag
			}
			return ""
		},
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		GovernanceAudit:           nil,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func TestFreshnessComputeDifferentialParity(t *testing.T) {
	t.Parallel()

	for _, ledgerVal := range []string{"", "true"} {
		t.Run("ledger="+ledgerVal, func(t *testing.T) {
			t.Parallel()
			db, sqlRec := openFreshnessScriptedDB(t, freshnessScriptedConfig{})
			lib := buildFreshnessTestMux(t, db, ledgerVal)

			upstream := newLingerServer(t, lib)
			t.Cleanup(upstream.Close)

			onHandler := NewServer("http://core.invalid", skeletonTestKey).
				WithFreshnessCompute(true).
				WithFreshnessComputeLibrary(lib).
				WithFreshnessDBReady(true).
				Handler(DefaultV0Sunset)
			offHandler := NewServer(upstream.URL, skeletonTestKey).
				WithFreshnessCompute(false).
				Handler(DefaultV0Sunset)

			cases := []struct {
				name       string
				method     string
				path       string
				accept     string
				wantStatus int
			}{
				{
					name:       "changed-since 200 plain",
					method:     http.MethodGet,
					path:       freshnessChangedSincePath + "?scope_id=scope-1&since_generation_id=gen-1",
					wantStatus: http.StatusOK,
				},
				{
					name:       "changed-since 200 envelope",
					method:     http.MethodGet,
					path:       freshnessChangedSincePath + "?scope_id=scope-1&since_generation_id=gen-1",
					accept:     EnvelopeMIME,
					wantStatus: http.StatusOK,
				},
				{
					name:       "changed-since v1 alias 200",
					method:     http.MethodGet,
					path:       "/api/v1/freshness/changed-since?scope_id=scope-1&since_generation_id=gen-1",
					wantStatus: http.StatusOK,
				},
				{
					name:       "changed-since HEAD 200",
					method:     http.MethodHead,
					path:       freshnessChangedSincePath + "?scope_id=scope-1&since_generation_id=gen-1",
					wantStatus: http.StatusOK,
				},
				{
					name:       "changed-since 400 missing selector",
					method:     http.MethodGet,
					path:       freshnessChangedSincePath + "?since_generation_id=gen-1",
					wantStatus: http.StatusBadRequest,
				},
				{
					name:       "changed-since 404 missing scope",
					method:     http.MethodGet,
					path:       freshnessChangedSincePath + "?scope_id=missing-scope&since_generation_id=gen-1",
					wantStatus: http.StatusNotFound,
				},
				{
					name:       "changed-since trailing slash 404",
					method:     http.MethodGet,
					path:       freshnessChangedSincePath + "/?scope_id=scope-1&since_generation_id=gen-1",
					wantStatus: http.StatusNotFound,
				},
				{
					name:       "generations 200 plain",
					method:     http.MethodGet,
					path:       freshnessGenerationsPath + "?limit=5",
					wantStatus: http.StatusOK,
				},
				{
					name:       "generations 200 envelope",
					method:     http.MethodGet,
					path:       freshnessGenerationsPath + "?limit=5",
					accept:     EnvelopeMIME,
					wantStatus: http.StatusOK,
				},
				{
					name:       "generations 400 invalid status",
					method:     http.MethodGet,
					path:       freshnessGenerationsPath + "?status=bogus",
					wantStatus: http.StatusBadRequest,
				},
				{
					name:       "generations 404 missing scope",
					method:     http.MethodGet,
					path:       freshnessGenerationsPath + "?scope_id=missing-scope",
					wantStatus: http.StatusNotFound,
				},
				{
					name:       "services changed-since 200 plain",
					method:     http.MethodGet,
					path:       freshnessServiceChangedSincePath + "?service_id=svc-1&since_generation_id=sg-1",
					wantStatus: http.StatusOK,
				},
				{
					name:       "services changed-since 200 envelope",
					method:     http.MethodGet,
					path:       freshnessServiceChangedSincePath + "?service_id=svc-1&since_generation_id=sg-1",
					accept:     EnvelopeMIME,
					wantStatus: http.StatusOK,
				},
				{
					name:       "services changed-since 400 missing service_id",
					method:     http.MethodGet,
					path:       freshnessServiceChangedSincePath + "?since_generation_id=sg-1",
					wantStatus: http.StatusBadRequest,
				},
				{
					name:       "services changed-since 404 missing service",
					method:     http.MethodGet,
					path:       freshnessServiceChangedSincePath + "?service_id=missing-svc&since_generation_id=sg-1",
					wantStatus: http.StatusNotFound,
				},
				{
					name:       "services changed-since 409 ambiguous plain",
					method:     http.MethodGet,
					path:       freshnessServiceChangedSincePath + "?service_id=ambiguous-svc&since_generation_id=sg-1",
					wantStatus: http.StatusConflict,
				},
				{
					name:       "services changed-since 409 ambiguous envelope",
					method:     http.MethodGet,
					path:       freshnessServiceChangedSincePath + "?service_id=ambiguous-svc&since_generation_id=sg-1",
					accept:     EnvelopeMIME,
					wantStatus: http.StatusConflict,
				},
				{
					name:       "services changed-since trailing slash 404",
					method:     http.MethodGet,
					path:       freshnessServiceChangedSincePath + "/?service_id=svc-1&since_generation_id=sg-1",
					wantStatus: http.StatusNotFound,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					hdr := map[string]string{"Authorization": "Bearer " + skeletonTestKey}
					if tc.accept != "" {
						hdr["Accept"] = tc.accept
					}
					onRec := freshnessServe(onHandler, tc.method, tc.path, hdr)
					offRec := freshnessServe(offHandler, tc.method, tc.path, hdr)
					muxPath := strings.Replace(tc.path, "/api/v1/", "/api/v0/", 1)
					muxRec := freshnessServe(lib, tc.method, muxPath, hdr)

					if onRec.Code != tc.wantStatus {
						t.Fatalf("ON status = %d %q, want %d", onRec.Code, onRec.Body.String(), tc.wantStatus)
					}
					if tc.method == http.MethodHead {
						if onRec.Code != offRec.Code || onRec.Code != muxRec.Code {
							t.Fatalf("HEAD status mismatch: ON=%d OFF=%d MUX=%d", onRec.Code, offRec.Code, muxRec.Code)
						}
						return
					}
					if onRec.Code != offRec.Code || onRec.Body.String() != offRec.Body.String() {
						t.Fatalf("ON vs OFF mismatch for %s:\nON  (%d): %s\nOFF (%d): %s",
							tc.path, onRec.Code, onRec.Body.String(), offRec.Code, offRec.Body.String())
					}
					if onRec.Code != muxRec.Code || onRec.Body.String() != muxRec.Body.String() {
						t.Fatalf("ON vs direct mux mismatch for %s:\nON  (%d): %s\nMUX (%d): %s",
							tc.path, onRec.Code, onRec.Body.String(), muxRec.Code, muxRec.Body.String())
					}
				})
			}

			gotCursorQuery := sqlRec.hasQueryContaining("FROM changed_since_scope_cursor")
			wantCursorQuery := ledgerVal == "true"
			if gotCursorQuery != wantCursorQuery {
				t.Fatalf("ledger=%q: cursor query issued = %v, want %v", ledgerVal, gotCursorQuery, wantCursorQuery)
			}
		})
	}
}

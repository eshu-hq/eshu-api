// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

type entitiesFakeDriverFactory struct{}

func (entitiesFakeDriverFactory) NewReadSession(_ context.Context) graphread.Session {
	return entitiesFakeSession{}
}
func (entitiesFakeDriverFactory) Close(context.Context) error { return nil }

type entitiesFakeSession struct{}

func (entitiesFakeSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	entityID, _ := params["entity_id"].(string)
	repoID, _ := params["repo_id"].(string)
	name, _ := params["name"].(string)

	switch {
	// #220 entity context Neo4j CALL () anchor.
	case strings.Contains(cypher, "CALL ()") && entityID == "ent-fn-1":
		return []map[string]any{{
			"id":            "ent-fn-1",
			"labels":        []any{"Function"},
			"name":          "handleWire",
			"repo_id":       "repo-1",
			"relative_path": "pkg/wire.go",
			"start_line":    int64(12),
			"end_line":      int64(42),
			"language":      "go",
			"relationships": []any{},
			"repository": map[string]any{
				"id":   "repo-1",
				"name": "example/app",
			},
		}}, nil
	// #408 entity resolve entity query.
	case strings.Contains(cypher, "entity_name") || (name == "handleWire" && (repoID == "" || repoID == "repo-1")):
		return []map[string]any{{
			"id":            "ent-fn-1",
			"labels":        []any{"Function"},
			"type":          "Function",
			"name":          "handleWire",
			"repo_id":       "repo-1",
			"repository_id": "repo-1",
			"relative_path": "pkg/wire.go",
			"file_path":     "pkg/wire.go",
			"start_line":    int64(12),
			"end_line":      int64(42),
			"language":      "go",
		}}, nil
	default:
		return nil, nil
	}
}

func (entitiesFakeSession) Close(context.Context) error { return nil }

type entitiesEmptyPGConnector struct{}

func (entitiesEmptyPGConnector) Connect(context.Context) (driver.Conn, error) {
	return entitiesEmptyPGConn{}, nil
}
func (entitiesEmptyPGConnector) Driver() driver.Driver { return entitiesEmptyPGDriver{} }

type entitiesEmptyPGDriver struct{}

func (entitiesEmptyPGDriver) Open(string) (driver.Conn, error) { return entitiesEmptyPGConn{}, nil }

type entitiesEmptyPGConn struct{}

func (entitiesEmptyPGConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("no prepare") }
func (entitiesEmptyPGConn) Close() error                        { return nil }
func (entitiesEmptyPGConn) Begin() (driver.Tx, error)           { return entitiesEmptyPGTx{}, nil }
func (entitiesEmptyPGConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return entitiesEmptyPGTx{}, nil
}
func (entitiesEmptyPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (entitiesEmptyPGConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "FROM content_entities") && strings.Contains(query, "JOIN ingestion_scopes") {
		return &entitiesResolvedRows{
			rows: [][]driver.Value{{
				"ent-fn-1", "repo-1", "pkg/wire.go", "function", "handleWire",
				int64(12), int64(42), "go", "func handleWire() {}", []byte(`{}`), "example/app",
			}},
		}, nil
	}
	if strings.Contains(query, "SELECT EXISTS") {
		return &entitiesSingleBoolRows{val: false}, nil
	}
	return &entitiesEmptyRows{}, nil
}

type entitiesResolvedRows struct {
	rows [][]driver.Value
	next int
}

func (entitiesResolvedRows) Columns() []string {
	return []string{
		"entity_id", "repo_id", "relative_path", "entity_type", "entity_name",
		"start_line", "end_line", "language", "source_cache", "metadata", "repo_name",
	}
}
func (entitiesResolvedRows) Close() error { return nil }
func (r *entitiesResolvedRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}

type entitiesEmptyPGTx struct{}

func (entitiesEmptyPGTx) Commit() error   { return nil }
func (entitiesEmptyPGTx) Rollback() error { return nil }

type entitiesEmptyRows struct{}

func (entitiesEmptyRows) Columns() []string           { return []string{"col"} }
func (entitiesEmptyRows) Close() error                { return nil }
func (entitiesEmptyRows) Next(_ []driver.Value) error { return io.EOF }

type entitiesSingleBoolRows struct {
	val  bool
	done bool
}

func (entitiesSingleBoolRows) Columns() []string { return []string{"ready"} }
func (entitiesSingleBoolRows) Close() error      { return nil }
func (r *entitiesSingleBoolRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = r.val
	return nil
}

func newEntitiesParityLibrary(t *testing.T) http.Handler {
	t.Helper()
	q, err := graphread.NewQueryRunner(entitiesFakeDriverFactory{}, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	db := sql.OpenDB(entitiesEmptyPGConnector{})
	t.Cleanup(func() { _ = db.Close() })

	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     q.ForEntitiesLane(),
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// TestEntitiesDifferentialParity proves byte-identical parity for #220
// and #408 through a real graphread.QueryRunner.ForEntitiesLane()
// (exercising Cypher write-scanning of CALL () { ... } anchors) against
// both the flag-OFF relay and the direct standalone coreserve mux.
func TestEntitiesDifferentialParity(t *testing.T) {
	t.Parallel()
	library := newEntitiesParityLibrary(t)
	upstream := newLingerServer(t, library)
	t.Cleanup(upstream.Close)

	onHandler := NewServer(upstream.URL, skeletonTestKey).
		WithEntitiesCompute(true).
		WithEntitiesLibrary(library).
		WithEntitiesGraphReady(true).
		WithEntitiesDBReady(true).
		Handler(DefaultV0Sunset)
	offHandler := NewServer(upstream.URL, skeletonTestKey).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		method     string
		target     string
		body       string
		accept     string
		wantStatus int
	}{
		{"context 200 (CALL () anchor)", http.MethodGet, "/api/v0/entities/ent-fn-1/context", "", "", http.StatusOK},
		{"context v1 alias 200", http.MethodGet, "/api/v1/entities/ent-fn-1/context", "", "", http.StatusOK},
		{"context envelope 200", http.MethodGet, "/api/v0/entities/ent-fn-1/context", "", "application/eshu.envelope+json", http.StatusOK},
		{"context unknown 404", http.MethodGet, "/api/v0/entities/ent-missing/context", "", "", http.StatusNotFound},
		{"context trailing slash 404", http.MethodGet, "/api/v0/entities/ent-fn-1/context/", "", "", http.StatusNotFound},
		{"resolve 200", http.MethodPost, "/api/v0/entities/resolve", `{"name":"handleWire","entity_type":"Function"}`, "", http.StatusOK},
		{"resolve repo-scoped 200", http.MethodPost, "/api/v0/entities/resolve", `{"name":"handleWire","entity_type":"Function","repo_id":"repo-1"}`, "", http.StatusOK},
		{"resolve name-first 200", http.MethodPost, "/api/v0/entities/resolve", `{"name":"handleWire"}`, "", http.StatusOK},
		{"resolve v1 alias 200", http.MethodPost, "/api/v1/entities/resolve", `{"name":"handleWire","entity_type":"Function"}`, "", http.StatusOK},
		{"resolve envelope 200", http.MethodPost, "/api/v0/entities/resolve", `{"name":"handleWire","entity_type":"Function"}`, "application/eshu.envelope+json", http.StatusOK},
		{"resolve bad json 400", http.MethodPost, "/api/v0/entities/resolve", `{not-json`, "", http.StatusBadRequest},
		{"resolve empty body 400", http.MethodPost, "/api/v0/entities/resolve", `{}`, "", http.StatusBadRequest},
		{"resolve trailing slash 404", http.MethodPost, "/api/v0/entities/resolve/", `{"name":"handleWire"}`, "", http.StatusNotFound},
	}

	send := func(h http.Handler, method, target, body, accept string) (int, string, http.Header) {
		req := authedRequest(method, target)
		if body != "" {
			req.Body = io.NopCloser(strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String(), rec.Header()
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			onCode, onBody, onHdr := send(onHandler, tc.method, tc.target, tc.body, tc.accept)
			offCode, offBody, offHdr := send(offHandler, tc.method, tc.target, tc.body, tc.accept)
			libCode, libBody, _ := send(library, tc.method, strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1), tc.body, tc.accept)

			if onCode != tc.wantStatus {
				t.Fatalf("ON status = %d, want %d (body=%s)", onCode, tc.wantStatus, onBody)
			}
			if onCode != offCode || onBody != offBody {
				t.Errorf("ON (%d %s) != OFF (%d %s)", onCode, onBody, offCode, offBody)
			}
			if !strings.HasSuffix(tc.target, "/") && (onCode != libCode || onBody != libBody) {
				t.Errorf("ON (%d %s) != direct library (%d %s)", onCode, onBody, libCode, libBody)
			}
			if onHdr.Get("Content-Type") != offHdr.Get("Content-Type") {
				t.Errorf("Content-Type ON=%q OFF=%q", onHdr.Get("Content-Type"), offHdr.Get("Content-Type"))
			}
		})
	}
}

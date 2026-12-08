// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

type deployConfigSeedRow struct {
	entityID     string
	repoID       string
	relativePath string
	entityType   string
	entityName   string
	startLine    int64
	endLine      int64
	language     string
	metadata     string
}

var deployConfigCols = []string{
	"entity_id",
	"repo_id",
	"relative_path",
	"entity_type",
	"entity_name",
	"start_line",
	"end_line",
	"language",
	"source_cache",
	"metadata",
}

type deployConfigSQLRecord struct {
	query string
	args  []driver.NamedValue
}

type deployConfigDBStub struct {
	mu      sync.Mutex
	seed    []deployConfigSeedRow
	queries []deployConfigSQLRecord
}

func (s *deployConfigDBStub) record(query string, args []driver.NamedValue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := make([]driver.NamedValue, len(args))
	copy(copied, args)
	s.queries = append(s.queries, deployConfigSQLRecord{query: query, args: copied})
}

func (s *deployConfigDBStub) recordedQueries() []deployConfigSQLRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]deployConfigSQLRecord, len(s.queries))
	copy(out, s.queries)
	return out
}

type deployConfigDriver struct {
	stub *deployConfigDBStub
}

func (d deployConfigDriver) Open(string) (driver.Conn, error) {
	return deployConfigConn(d), nil
}

type deployConfigConn struct {
	stub *deployConfigDBStub
}

func (deployConfigConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (deployConfigConn) Close() error                        { return nil }
func (deployConfigConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }

func (c deployConfigConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.stub.record(query, args)
	if !strings.Contains(query, "FROM content_entities") {
		return &v0911EmptyRows{cols: []string{"c"}}, nil
	}
	filtered := filterDeployConfigSeed(c.stub.seed, query, args)
	return &deployConfigRows{rows: filtered}, nil
}

func filterDeployConfigSeed(seed []deployConfigSeedRow, query string, args []driver.NamedValue) []deployConfigSeedRow {
	var wantRepo string
	var afterRepo, afterPath, afterEntity string
	var hasRepoFilter, hasCursor bool
	var wantKind string
	var limit int

	// Match the deterministic parameter order from pgdeployconfig.buildListQuery:
	// optional repo_id (= $1 or ANY($1::text[])), optional config_kind,
	// optional 4-tuple cursor, trailing LIMIT $N.
	argIdx := 0
	nextStr := func() string {
		if argIdx >= len(args) {
			return ""
		}
		v, _ := args[argIdx].Value.(string)
		argIdx++
		return v
	}
	if strings.Contains(query, "AND repo_id = ") && !strings.Contains(query, "ANY(") {
		wantRepo = nextStr()
		hasRepoFilter = true
	}
	if strings.Contains(query, "AND metadata->>'config_kind' = ") {
		wantKind = nextStr()
	}
	if strings.Contains(query, "AND (repo_id, relative_path, start_line, entity_id) >") {
		hasCursor = true
		afterRepo = nextStr()
		afterPath = nextStr()
		argIdx++ // start_line
		afterEntity = nextStr()
	}
	if argIdx < len(args) {
		if n, ok := args[argIdx].Value.(int64); ok {
			limit = int(n)
		}
	}

	out := make([]deployConfigSeedRow, 0, len(seed))
	for _, r := range seed {
		if hasRepoFilter && r.repoID != wantRepo {
			continue
		}
		if wantKind != "" && !strings.Contains(r.metadata, `"config_kind":"`+wantKind+`"`) {
			continue
		}
		if hasCursor && r.repoID == afterRepo && r.relativePath == afterPath && r.entityID <= afterEntity {
			continue
		}
		out = append(out, r)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

type deployConfigRows struct {
	rows []deployConfigSeedRow
	idx  int
}

func (r *deployConfigRows) Columns() []string { return deployConfigCols }
func (r *deployConfigRows) Close() error      { return nil }
func (r *deployConfigRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	row := r.rows[r.idx]
	r.idx++
	dest[0] = row.entityID
	dest[1] = row.repoID
	dest[2] = row.relativePath
	dest[3] = row.entityType
	dest[4] = row.entityName
	dest[5] = row.startLine
	dest[6] = row.endLine
	dest[7] = row.language
	dest[8] = ""
	dest[9] = []byte(row.metadata)
	return nil
}

type deployConfigGraphStub struct{}

func (deployConfigGraphStub) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	if strings.Contains(cypher, "MATCH (w:Workload)") {
		if name, _ := params["service_name"].(string); name == "payments" {
			return []map[string]any{
				{"id": "svc-payments", "repo_id": "repo-a", "defining": []any{"repo-a"}},
			}, nil
		}
	}
	return nil, nil
}

func (deployConfigGraphStub) RunSingle(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
	if strings.Contains(cypher, "MATCH (r:Repository") {
		switch id, _ := params["repo_id"].(string); id {
		case "repo-a":
			return map[string]any{"id": "repo-a", "name": "payments"}, nil
		case "repo-b":
			return map[string]any{"id": "repo-b", "name": "billing"}, nil
		}
	}
	return nil, nil
}

var deployConfigDriverSeq atomic.Int64

func newDeployConfigSeed() []deployConfigSeedRow {
	return []deployConfigSeedRow{
		{
			entityID:     "ent-1",
			repoID:       "repo-a",
			relativePath: "src/main/resources/application.properties",
			entityType:   "Variable",
			entityName:   "spring.datasource.url",
			startLine:    10,
			endLine:      12,
			language:     "properties",
			metadata:     `{"config_kind":"datasource","provider":"postgres","host":"db.internal","password":"must-not-leak"}`,
		},
		{
			entityID:     "ent-2",
			repoID:       "repo-a",
			relativePath: "src/main/resources/jndi.xml",
			entityType:   "Variable",
			entityName:   "jdbc/OrdersDS",
			startLine:    20,
			endLine:      22,
			language:     "xml",
			metadata:     `{"config_kind":"jndi_resource","jndi_name":"jdbc/OrdersDS"}`,
		},
		{
			entityID:     "ent-3",
			repoID:       "repo-b",
			relativePath: "deploy/secrets.yaml",
			entityType:   "Variable",
			entityName:   "API_SECRET",
			startLine:    5,
			endLine:      6,
			language:     "yaml",
			metadata:     `{"config_kind":"secret_reference","provider":"vault"}`,
		},
	}
}

func newDeployConfigCoreMux(t *testing.T, stub *deployConfigDBStub, extra func(*coreserve.CoreServeDeps)) http.Handler {
	t.Helper()
	name := "eshu_api_deploy_cfg_" + time.Now().UTC().Format("150405.000000000") + "_" + string(rune('a'+deployConfigDriverSeq.Add(1)%26))
	sql.Register(name, deployConfigDriver{stub: stub})
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatalf("open sql db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	deps := coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     deployConfigGraphStub{},
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
	}
	if extra != nil {
		extra(&deps)
	}
	mux, err := coreserve.NewCoreServeMux(deps)
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func doDeployConfigPOST(h http.Handler, target, body, key, accept string) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(http.MethodPost, target, rdr)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

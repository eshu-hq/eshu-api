// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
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
	scopes  []deployConfigScopeRow
	queries []deployConfigSQLRecord
}

type deployConfigScopeRow struct {
	id, name, path, localPath, remoteURL, repoSlug, scopeID string
	hasRemote                                               bool
}

func defaultDeployConfigScopes() []deployConfigScopeRow {
	return []deployConfigScopeRow{
		{id: "repo-a", name: "payments", repoSlug: "acme/payments", scopeID: "repo-a"},
		{id: "repo-b", name: "billing", repoSlug: "acme/billing", scopeID: "repo-b"},
	}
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

func (deployConfigConn) Prepare(string) (driver.Stmt, error)      { return nil, driver.ErrSkip }
func (deployConfigConn) Close() error                             { return nil }
func (deployConfigConn) Begin() (driver.Tx, error)                { return nil, driver.ErrSkip }
func (deployConfigConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c deployConfigConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.stub.record(query, args)
	switch {
	case strings.Contains(query, "FROM ingestion_scopes") && strings.Contains(query, "scope_id = $1"):
		sel := ""
		if len(args) > 0 {
			sel, _ = args[0].Value.(string)
		}
		return &deployConfigScopeRows{rows: matchDeployConfigScopes(c.stub.scopes, sel)}, nil
	case strings.Contains(query, "FROM content_entities"):
		filtered := filterDeployConfigSeed(c.stub.seed, query, args)
		return &deployConfigRows{rows: filtered}, nil
	default:
		return &v0911EmptyRows{cols: []string{"c"}}, nil
	}
}

func matchDeployConfigScopes(scopes []deployConfigScopeRow, selector string) []deployConfigScopeRow {
	if len(scopes) == 0 {
		scopes = defaultDeployConfigScopes()
	}
	var out []deployConfigScopeRow
	for _, r := range scopes {
		if selector == r.id || selector == r.scopeID || selector == r.name ||
			(r.repoSlug != "" && selector == r.repoSlug) ||
			(r.path != "" && selector == r.path) ||
			(r.localPath != "" && selector == r.localPath) {
			out = append(out, r)
		}
	}
	return out
}

func filterDeployConfigSeed(seed []deployConfigSeedRow, query string, args []driver.NamedValue) []deployConfigSeedRow {
	var wantRepos []string
	var afterRepo, afterPath, afterEntity string
	var afterStartLine int64
	var hasRepoFilter, hasCursor bool
	var wantKind, wantProvider, wantJNDI, wantHost string
	var limit int

	// Match the deterministic parameter order from pgdeployconfig.buildListQuery:
	// optional repo_id (= $1 or ANY($1::text[])), optional config_kind,
	// provider, jndi_name, host, optional 4-tuple cursor, trailing LIMIT $N.
	argIdx := 0
	nextStr := func() string {
		if argIdx >= len(args) {
			return ""
		}
		v, _ := args[argIdx].Value.(string)
		argIdx++
		return v
	}
	nextStrSlice := func() []string {
		if argIdx >= len(args) {
			return nil
		}
		v := args[argIdx].Value
		argIdx++
		switch s := v.(type) {
		case []string:
			return s
		case string:
			return []string{s}
		default:
			return nil
		}
	}
	nextInt64 := func() int64 {
		if argIdx >= len(args) {
			return 0
		}
		v := args[argIdx].Value
		argIdx++
		switch n := v.(type) {
		case int:
			return int64(n)
		case int64:
			return n
		default:
			return 0
		}
	}

	if strings.Contains(query, "AND repo_id = ANY(") {
		wantRepos = nextStrSlice()
		hasRepoFilter = true
	} else if strings.Contains(query, "AND repo_id = ") {
		wantRepos = []string{nextStr()}
		hasRepoFilter = true
	}
	if strings.Contains(query, "AND metadata->>'config_kind' = ") {
		wantKind = nextStr()
	}
	if strings.Contains(query, "AND metadata->>'provider' = ") {
		wantProvider = nextStr()
	}
	if strings.Contains(query, "AND metadata->>'jndi_name' = ") {
		wantJNDI = nextStr()
	}
	if strings.Contains(query, "AND metadata->>'host' = ") {
		wantHost = nextStr()
	}
	if strings.Contains(query, "AND (repo_id, relative_path, start_line, entity_id) >") {
		hasCursor = true
		afterRepo = nextStr()
		afterPath = nextStr()
		afterStartLine = nextInt64()
		afterEntity = nextStr()
	}
	if argIdx < len(args) {
		limit = int(nextInt64())
	}

	ordered := slices.Clone(seed)
	slices.SortFunc(ordered, func(a, b deployConfigSeedRow) int {
		if a.repoID != b.repoID {
			return strings.Compare(a.repoID, b.repoID)
		}
		if a.relativePath != b.relativePath {
			return strings.Compare(a.relativePath, b.relativePath)
		}
		if a.startLine != b.startLine {
			return cmp.Compare(a.startLine, b.startLine)
		}
		return strings.Compare(a.entityID, b.entityID)
	})

	out := make([]deployConfigSeedRow, 0, len(ordered))
	for _, r := range ordered {
		if hasRepoFilter && !slices.Contains(wantRepos, r.repoID) {
			continue
		}
		if wantKind != "" || wantProvider != "" || wantJNDI != "" || wantHost != "" {
			var meta map[string]any
			_ = json.Unmarshal([]byte(r.metadata), &meta)
			if wantKind != "" && meta["config_kind"] != wantKind {
				continue
			}
			if wantProvider != "" && meta["provider"] != wantProvider {
				continue
			}
			if wantJNDI != "" && meta["jndi_name"] != wantJNDI {
				continue
			}
			if wantHost != "" && meta["host"] != wantHost {
				continue
			}
		}
		if hasCursor && deployConfigBeforeOrAtCursor(r, afterRepo, afterPath, afterStartLine, afterEntity) {
			continue
		}
		out = append(out, r)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func deployConfigBeforeOrAtCursor(r deployConfigSeedRow, repo, path string, startLine int64, entityID string) bool {
	if r.repoID != repo {
		return r.repoID < repo
	}
	if r.relativePath != path {
		return r.relativePath < path
	}
	if r.startLine != startLine {
		return r.startLine < startLine
	}
	return r.entityID <= entityID
}

type deployConfigScopeRows struct {
	rows []deployConfigScopeRow
	idx  int
}

func (r *deployConfigScopeRows) Columns() []string {
	return []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"}
}
func (r *deployConfigScopeRows) Close() error { return nil }
func (r *deployConfigScopeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	row := r.rows[r.idx]
	r.idx++
	dest[0] = row.id
	dest[1] = row.name
	dest[2] = row.path
	dest[3] = row.localPath
	dest[4] = row.remoteURL
	dest[5] = row.repoSlug
	dest[6] = row.hasRemote
	dest[7] = row.scopeID
	return nil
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
		id, hasID := params["service_id"].(string)
		name, hasName := params["service_name"].(string)
		idOK := !hasID || id == "svc-payments"
		nameOK := !hasName || name == "payments"
		if (hasID || hasName) && idOK && nameOK {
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

func newDeployConfigCoreMux(t *testing.T, stub *deployConfigDBStub, extra func(*localquery.CoreServeDeps)) http.Handler {
	t.Helper()
	name := "eshu_api_deploy_cfg_" + time.Now().UTC().Format("150405.000000000") + "_" + string(rune('a'+deployConfigDriverSeq.Add(1)%26))
	sql.Register(name, deployConfigDriver{stub: stub})
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatalf("open sql db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	deps := localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     deployConfigGraphStub{},
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   localquery.QueryProfile("production"),
		GraphBackend:              localquery.GraphBackendNeo4j,
	}
	if extra != nil {
		extra(&deps)
	}
	mux, err := localquery.NewCoreServeMux(deps)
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

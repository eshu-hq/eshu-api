// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Content search fast-path parity (#12314): exercises the REAL pinned
// coreserve content mux wired behind eshu-api's content compute lane for
// POST /api/v0/content/files/search across SearchFilesGrouped
// (group_by="repo_id"), SearchFilesUnordered (order="unordered"),
// default deterministic SearchFilesUnscoped (order="ordered"), and 400
// validation rejections for invalid group_by/order combinations.

type contentSearchPGStore struct {
	mu      sync.Mutex
	invoked []string
}

func (s *contentSearchPGStore) record(method string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invoked = append(s.invoked, method)
}

func (s *contentSearchPGStore) takeInvoked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]string(nil), s.invoked...)
	s.invoked = nil
	return out
}

type contentSearchPGConnector struct{ store *contentSearchPGStore }

func (c contentSearchPGConnector) Connect(context.Context) (driver.Conn, error) {
	return &contentSearchPGConn{store: c.store}, nil
}
func (c contentSearchPGConnector) Driver() driver.Driver { return contentSearchPGDriver{} }

type contentSearchPGDriver struct{}

func (contentSearchPGDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use connector")
}

type contentSearchPGConn struct{ store *contentSearchPGStore }

func (*contentSearchPGConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (*contentSearchPGConn) Close() error              { return nil }
func (*contentSearchPGConn) Begin() (driver.Tx, error) { return contentSearchPGTx{}, nil }
func (*contentSearchPGConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return contentSearchPGTx{}, nil
}
func (*contentSearchPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (*contentSearchPGConn) ExecContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(0), nil
}

func (c *contentSearchPGConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(query, "set_config('statement_timeout'"):
		return newStaticRows([]string{"set_config"}, [][]driver.Value{{"2000ms"}}), nil
	case strings.Contains(query, "eshu_require_content_"):
		return newStaticRows([]string{"ok"}, nil), nil
	case strings.Contains(query, "GROUP BY repo_id") && strings.Contains(query, "FROM content_files"):
		c.store.record("SearchFilesGrouped")
		return newStaticRows(
			[]string{"repo_id", "match_count"},
			[][]driver.Value{
				{"repo-alpha", int64(5)},
				{"repo-beta", int64(2)},
			},
		), nil
	case strings.Contains(query, "FROM ingestion_scopes"):
		c.store.record("MatchRepositoriesByIDs")
		return newStaticRows(
			[]string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"},
			[][]driver.Value{
				{"repo-alpha", "acme/alpha", "/alpha", "/alpha", "https://github.com/acme/alpha", "acme/alpha", true, "repo-alpha"},
				{"repo-beta", "acme/beta", "/beta", "/beta", "https://github.com/acme/beta", "acme/beta", true, "repo-beta"},
			},
		), nil
	case strings.Contains(query, "UNION ALL") && strings.Contains(query, "'hit' AS kind"):
		c.store.record("SearchFilesUnscoped")
		return newStaticRows(
			[]string{"kind", "repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type"},
			[][]driver.Value{
				{"hit", "repo-alpha", "pkg/svc.go", "def456", "", "hash-a", int64(80), "go", "source"},
				{"hit", "repo-beta", "cmd/app.go", "abc123", "", "hash-b", int64(40), "go", "source"},
			},
		), nil
	case strings.Contains(query, "FROM content_files") &&
		strings.Contains(query, "content_lower LIKE") &&
		!strings.Contains(query, "ORDER BY"):
		c.store.record("SearchFilesUnordered")
		return newStaticRows(
			[]string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type"},
			[][]driver.Value{
				{"repo-beta", "cmd/app.go", "abc123", "", "hash-b", int64(40), "go", "source"},
				{"repo-alpha", "pkg/svc.go", "def456", "", "hash-a", int64(80), "go", "source"},
			},
		), nil
	case strings.Contains(query, "FROM content_files"):
		return newStaticRows(
			[]string{"repo_id", "relative_path", "snippet", "line"},
			[][]driver.Value{
				{"repo-alpha", "pkg/svc.go", "terraform provider", int64(3)},
				{"repo-beta", "cmd/app.go", "terraform module", int64(7)},
			},
		), nil
	default:
		return newStaticRows([]string{"col"}, nil), nil
	}
}

type contentSearchPGTx struct{}

func (contentSearchPGTx) Commit() error   { return nil }
func (contentSearchPGTx) Rollback() error { return nil }

type staticDriverRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func newStaticRows(cols []string, rows [][]driver.Value) *staticDriverRows {
	return &staticDriverRows{cols: cols, rows: rows}
}

func (r *staticDriverRows) Columns() []string { return r.cols }
func (r *staticDriverRows) Close() error      { return nil }
func (r *staticDriverRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func newContentSearchFastPathLibrary(t *testing.T) (http.Handler, *contentSearchPGStore) {
	t.Helper()
	store := &contentSearchPGStore{}
	db := sql.OpenDB(contentSearchPGConnector{store: store})
	t.Cleanup(func() { _ = db.Close() })

	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux, store
}

func TestContentFilesSearchFastPathCoreserveParity(t *testing.T) {
	t.Parallel()

	library, store := newContentSearchFastPathLibrary(t)
	onHandler := NewServer(skeletonTestKey).
		WithContentComputeFlags(contentEnvOf(map[string]string{
			ContentFilesSearchComputeEnvVar: "1",
		})).
		WithContentLibrary(library).
		Handler(DefaultV0Sunset)

	post := func(h http.Handler, body, accept string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, contentAuthedPost("/api/v0/content/files/search", body, accept))
		return rec
	}

	t.Run("grouped repo_id invokes SearchFilesGrouped and returns groups shape", func(t *testing.T) {
		body := `{"query":"terraform","group_by":"repo_id","limit":10}`
		store.takeInvoked()
		on := post(onHandler, body, "application/json")
		onCalls := store.takeInvoked()
		lib := post(library, body, "application/json")
		_ = store.takeInvoked()

		if on.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", on.Code, on.Body.String())
		}
		if on.Body.String() != lib.Body.String() {
			t.Fatalf("ON body != standalone coreserve body\nON:  %s\nLIB: %s", on.Body.String(), lib.Body.String())
		}
		if !slices.Equal(onCalls, []string{"SearchFilesGrouped", "MatchRepositoriesByIDs"}) {
			t.Fatalf("invoked = %v, want [SearchFilesGrouped MatchRepositoriesByIDs]", onCalls)
		}
		var resp struct {
			GroupBy string `json:"group_by"`
			Count   int    `json:"count"`
			Groups  []struct {
				RepoID     string `json:"repo_id"`
				RepoName   string `json:"repo_name"`
				MatchCount int    `json:"match_count"`
			} `json:"groups"`
		}
		if err := json.Unmarshal(on.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode grouped response: %v", err)
		}
		if resp.GroupBy != "repo_id" || resp.Count != 2 || len(resp.Groups) != 2 {
			t.Fatalf("unexpected grouped shape: %+v", resp)
		}
		if resp.Groups[0].RepoID != "repo-alpha" || resp.Groups[0].RepoName != "acme/alpha" || resp.Groups[0].MatchCount != 5 {
			t.Fatalf("groups[0] = %+v, want repo-alpha/acme/alpha count=5", resp.Groups[0])
		}
		if resp.Groups[1].RepoID != "repo-beta" || resp.Groups[1].RepoName != "acme/beta" || resp.Groups[1].MatchCount != 2 {
			t.Fatalf("groups[1] = %+v, want repo-beta/acme/beta count=2", resp.Groups[1])
		}
	})

	t.Run("order unordered invokes SearchFilesUnordered and stamps order field", func(t *testing.T) {
		body := `{"query":"terraform","order":"unordered","limit":10}`
		store.takeInvoked()
		on := post(onHandler, body, "application/json")
		onCalls := store.takeInvoked()
		lib := post(library, body, "application/json")
		_ = store.takeInvoked()

		if on.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", on.Code, on.Body.String())
		}
		if on.Body.String() != lib.Body.String() {
			t.Fatalf("ON body != standalone coreserve body\nON:  %s\nLIB: %s", on.Body.String(), lib.Body.String())
		}
		if !slices.Equal(onCalls, []string{"SearchFilesUnordered"}) {
			t.Fatalf("invoked = %v, want [SearchFilesUnordered]", onCalls)
		}
		var resp map[string]any
		if err := json.Unmarshal(on.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode unordered response: %v", err)
		}
		if resp["order"] != "unordered" {
			t.Fatalf("order = %#v, want \"unordered\"", resp["order"])
		}
		results, ok := resp["results"].([]any)
		if !ok || len(results) != 2 {
			t.Fatalf("results = %#v, want 2 unordered files", resp["results"])
		}
	})

	t.Run("default and explicit order ordered invoke SearchFilesUnscoped", func(t *testing.T) {
		for _, body := range []string{
			`{"query":"terraform","limit":10}`,
			`{"query":"terraform","order":"ordered","limit":10}`,
		} {
			store.takeInvoked()
			on := post(onHandler, body, "application/json")
			onCalls := store.takeInvoked()
			lib := post(library, body, "application/json")
			_ = store.takeInvoked()

			if on.Code != http.StatusOK {
				t.Fatalf("body=%s status = %d, want 200 (%s)", body, on.Code, on.Body.String())
			}
			if on.Body.String() != lib.Body.String() {
				t.Fatalf("body=%s ON != standalone coreserve\nON:  %s\nLIB: %s", body, on.Body.String(), lib.Body.String())
			}
			if !slices.Equal(onCalls, []string{"SearchFilesUnscoped"}) {
				t.Fatalf("body=%s invoked = %v, want [SearchFilesUnscoped]", body, onCalls)
			}
			var resp map[string]any
			if err := json.Unmarshal(on.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode ordered response: %v", err)
			}
			if _, hasOrder := resp["order"]; hasOrder {
				t.Fatalf("body=%s ordered response unexpectedly carried order=%v", body, resp["order"])
			}
			results, ok := resp["results"].([]any)
			if !ok || len(results) != 2 {
				t.Fatalf("body=%s results = %#v, want 2 ordered files", body, resp["results"])
			}
			first := results[0].(map[string]any)
			if first["repo_id"] != "repo-alpha" {
				t.Fatalf("body=%s results[0].repo_id = %v, want repo-alpha", body, first["repo_id"])
			}
		}
	})

	t.Run("invalid group_by and order values return 400 without touching store", func(t *testing.T) {
		cases := []struct {
			name    string
			body    string
			wantSub string
		}{
			{"invalid group_by", `{"query":"terraform","group_by":"language"}`, `group_by must be "repo_id"`},
			{"invalid order", `{"query":"terraform","order":"random"}`, `order must be "ordered" or "unordered"`},
			{"group_by with unordered", `{"query":"terraform","group_by":"repo_id","order":"unordered"}`, `cannot be used together`},
			{"unordered with offset", `{"query":"terraform","order":"unordered","offset":5}`, `cannot be used together`},
			{"grouped without trigram", `{"query":"ab","group_by":"repo_id"}`, `3-character alphanumeric trigram`},
		}
		for _, tc := range cases {
			store.takeInvoked()
			on := post(onHandler, tc.body, "application/json")
			onCalls := store.takeInvoked()
			lib := post(library, tc.body, "application/json")
			_ = store.takeInvoked()

			if on.Code != http.StatusBadRequest {
				t.Fatalf("%s: status = %d, want 400 (body=%s)", tc.name, on.Code, on.Body.String())
			}
			if on.Code != lib.Code || on.Body.String() != lib.Body.String() {
				t.Fatalf("%s: ON (%d %s) != standalone (%d %s)", tc.name, on.Code, on.Body.String(), lib.Code, lib.Body.String())
			}
			var errResp struct {
				Detail string `json:"detail"`
				Error  string `json:"error"`
			}
			if err := json.Unmarshal(on.Body.Bytes(), &errResp); err != nil {
				t.Fatalf("%s: decode 400 body %q: %v", tc.name, on.Body.String(), err)
			}
			if !strings.Contains(errResp.Detail, tc.wantSub) {
				t.Fatalf("%s: detail = %q, want substring %q", tc.name, errResp.Detail, tc.wantSub)
			}
			if len(onCalls) != 0 {
				t.Fatalf("%s: invoked = %v, want zero store calls on 400", tc.name, onCalls)
			}
		}
	})
}

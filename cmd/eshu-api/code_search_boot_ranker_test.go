// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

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
	"sync/atomic"
	"testing"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"

	"github.com/eshu-hq/eshu-api/api"
)

// codeSearchBootRankerBody is a valid search request naming a
// canonical repository id with a query nothing matches: the lane
// answers the content-fallback empty page (200), consulting the
// threaded ranker on the empty page when one is set.
const codeSearchBootRankerBody = `{"query":"NoSuchEntityZZZ","repo_id":"repository:r1"}`

// codeSearchBootRankerSentinel is the query substring no scripted
// row contains. Legs answer zero rows for it, so the lane reaches
// the content fallback (and the threaded ranker) with an empty
// page.
const codeSearchBootRankerSentinel = "NoSuchEntityZZZ"

// codeSearchBootReversingRanker is a counting fake ranker with an
// observable effect: it reverses the page and reports applied, so
// the lane must serve the reranked page carrying the hybrid
// backend mark. A builder that dropped the ranker serves the
// lexical page with zero calls — every leg below fails.
type codeSearchBootReversingRanker struct{ calls atomic.Int32 }

func (r *codeSearchBootReversingRanker) Rerank(_ context.Context, _, _ string, results []map[string]any) ([]map[string]any, bool) {
	r.calls.Add(1)
	out := make([]map[string]any, len(results))
	for i, row := range results {
		out[len(results)-1-i] = row
	}
	return out, true
}

// codeSearchBootScriptedDB is a database/sql connector answering
// core's content-entity search statements with two scripted rows,
// mirroring the api lane tests so the boot builder drives the
// real coreserve mount without a server.
type codeSearchBootScriptedDB struct{ queries atomic.Int32 }

func (d *codeSearchBootScriptedDB) Connect(context.Context) (driver.Conn, error) {
	return codeSearchBootScriptedConn{d}, nil
}

func (d *codeSearchBootScriptedDB) Driver() driver.Driver {
	return codeSearchBootScriptedDriver{}
}

type codeSearchBootScriptedDriver struct{}

func (codeSearchBootScriptedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type codeSearchBootScriptedConn struct{ d *codeSearchBootScriptedDB }

func (codeSearchBootScriptedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}

func (codeSearchBootScriptedConn) Close() error { return nil }

func (codeSearchBootScriptedConn) Begin() (driver.Tx, error) {
	return nil, errors.New("no transactions")
}

func (codeSearchBootScriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c codeSearchBootScriptedConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	switch {
	case strings.Contains(query, "ingestion_scopes"):
		return &codeSearchBootScriptedRows{cols: []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"}}, nil
	case strings.Contains(query, "entity_name ILIKE"):
		cols := []string{"entity_id", "repo_id", "relative_path", "entity_type", "entity_name", "start_line", "end_line", "language", "source_cache", "metadata", "indexed_at"}
		if strings.Contains(query, "repo_id = $1") {
			if codeSearchBootQueryMatchesNone(args) {
				return &codeSearchBootScriptedRows{cols: cols}, nil
			}
			return &codeSearchBootScriptedRows{
				cols: cols,
				rows: [][]driver.Value{append(codeSearchBootHandleRow(), nil), append(codeSearchBootRenderRow(), nil)},
			}, nil
		}
		if codeSearchBootQueryMatchesNone(args) {
			return &codeSearchBootScriptedRows{}, nil
		}
		return &codeSearchBootScriptedRows{rows: [][]driver.Value{codeSearchBootHandleRow(), codeSearchBootRenderRow()}}, nil
	case strings.Contains(query, "source_cache ILIKE"):
		if codeSearchBootQueryMatchesNone(args) {
			return &codeSearchBootScriptedRows{}, nil
		}
		return &codeSearchBootScriptedRows{rows: [][]driver.Value{codeSearchBootHandleRow()}}, nil
	default:
		return nil, errors.New("codeSearchBootScriptedDB: unexpected statement")
	}
}

func codeSearchBootQueryMatchesNone(args []driver.NamedValue) bool {
	for _, arg := range args {
		if s, ok := arg.Value.(string); ok && strings.Contains(s, codeSearchBootRankerSentinel) {
			return true
		}
	}
	return false
}

func codeSearchBootHandleRow() []driver.Value {
	return []driver.Value{"entity-handle", "repository:r1", "orders/handle.go", "function", "HandleOrder", int64(10), int64(20), "go", "func HandleOrder() { handle the order }", nil}
}

func codeSearchBootRenderRow() []driver.Value {
	return []driver.Value{"entity-render", "repository:r1", "ui/render.go", "function", "renderApp", int64(1), int64(5), "go", "func renderApp() { render the app }", nil}
}

type codeSearchBootScriptedRows struct {
	rows [][]driver.Value
	cols []string
	pos  int
}

func (r *codeSearchBootScriptedRows) Columns() []string {
	if len(r.cols) != 0 {
		return r.cols
	}
	return []string{"entity_id", "repo_id", "relative_path", "entity_type", "entity_name", "start_line", "end_line", "language", "source_cache", "metadata"}
}

func (r *codeSearchBootScriptedRows) Close() error { return nil }

func (r *codeSearchBootScriptedRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.pos])
	r.pos++
	return nil
}

// codeSearchBootServeRaw serves one search POST through a raw
// mount, injecting the shared principal the way the local lane
// injects it.
func codeSearchBootServeRaw(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", accept)
	req = req.WithContext(localquery.ContextWithSharedAuthContext(req.Context()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// codeSearchBootDirectMount is the pinned coreserve search mount
// over db with ranker, the reference the boot builder must equal.
func codeSearchBootDirectMount(t *testing.T, db *sql.DB, ranker codeSearchRanker) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := codequery.MountCodeSearch(mux, codequery.CodeSearchDeps{
		Content:      localquery.NewCodeContentReader(db, nil),
		HybridRanker: ranker,
	}); err != nil {
		t.Fatalf("MountCodeSearch: %v", err)
	}
	return mux
}

// TestCodeSearchLaneHandlerThreadsRanker pins the boot builder
// contract: codeSearchLaneHandler over the shared stores threads
// the boot-evaluated ranker into the pinned coreserve search
// mount — byte-identical to a direct mount of the same deps. Both
// sides thread a counting reverser (separate instances so each
// side's consultation is pinned) over the no-match request, the
// one leg that reaches the ranker. Mutating
// `HybridRanker: ranker` to nil in the builder breaks parity,
// silences the builder-side fake, and restores the lexical page —
// every leg fails.
func TestCodeSearchLaneHandlerThreadsRanker(t *testing.T) {
	t.Parallel()

	builderRanker := &codeSearchBootReversingRanker{}
	builderDB := &codeSearchBootScriptedDB{}
	builderPool := sql.OpenDB(builderDB)
	t.Cleanup(func() { _ = builderPool.Close() })
	got := codeSearchLaneHandler(&codeStores{contentDB: builderPool}, builderRanker)
	if got == nil {
		t.Fatal("codeSearchLaneHandler returned nil with a content pool and ranker")
	}

	directRanker := &codeSearchBootReversingRanker{}
	directDB := &codeSearchBootScriptedDB{}
	directPool := sql.OpenDB(directDB)
	t.Cleanup(func() { _ = directPool.Close() })
	direct := codeSearchBootDirectMount(t, directPool, directRanker)

	for _, accept := range []string{"", api.EnvelopeMIME} {
		beforeDirect := directRanker.calls.Load()
		want := codeSearchBootServeRaw(direct, "/api/v0/code/search", codeSearchBootRankerBody, accept)
		if directRanker.calls.Load() == beforeDirect {
			t.Errorf("Accept %q: direct mount never consulted its ranker", accept)
		}

		beforeBuilder := builderRanker.calls.Load()
		rec := codeSearchBootServeRaw(got, "/api/v0/code/search", codeSearchBootRankerBody, accept)
		if builderRanker.calls.Load() == beforeBuilder {
			t.Errorf("Accept %q: boot builder never consulted the threaded ranker (HybridRanker dropped?)", accept)
		}

		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("Accept %q: boot builder %d %q, want direct %d %q", accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}

		if !strings.Contains(rec.Body.String(), "hybrid") {
			t.Errorf("Accept %q: body carries no hybrid mark on the reranked leg: %q", accept, rec.Body.String())
		}

		nilDB := &codeSearchBootScriptedDB{}
		nilPool := sql.OpenDB(nilDB)
		t.Cleanup(func() { _ = nilPool.Close() })
		lexical := codeSearchBootServeRaw(codeSearchBootDirectMount(t, nilPool, nil), "/api/v0/code/search", codeSearchBootRankerBody, accept)
		if rec.Code != http.StatusOK || lexical.Code != http.StatusOK {
			t.Fatalf("Accept %q: builder = %d, lexical reference = %d, want both 200", accept, rec.Code, lexical.Code)
		}
		if rec.Body.String() == lexical.Body.String() {
			t.Errorf("Accept %q: boot builder response matches the nil-ranker lexical page, the threaded ranker had no effect", accept)
		}
	}
}

// TestApplyCodeSearchComputeThreadsBootRanker pins the boot
// chain end to end: flag ON with the semantic-search local
// embedder set evaluates a non-nil ranker from the environment
// and the wired lane serves the no-match leg 200,
// byte-identical to a direct mount with the same env-built
// ranker. The shipped hash embedder is deterministic and
// CPU-only, so no network or credentials are involved.
func TestApplyCodeSearchComputeThreadsBootRanker(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{
		codeStoresGraphURIEnv:                 "bolt://127.0.0.1:1",
		"ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER": "hash",
	}}
	if ranker := localquery.NewCodeHybridRankerFromEnv(env.get); ranker == nil {
		t.Fatal("NewCodeHybridRankerFromEnv with the local hash embedder = nil, want the boot-wired ranker")
	}

	d := &codeSearchBootScriptedDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	srv := api.NewServer("key")
	src := &searchCountingSource{stores: &codeStores{contentDB: db}}
	if err := applyCodeSearchCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("ON with semantic env = %v", err)
	}

	rec := bootServeSearch(srv, codeSearchBootRankerBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("boot-wired lane = %d %q, want 200", rec.Code, rec.Body.String())
	}

	directDB := &codeSearchBootScriptedDB{}
	directPool := sql.OpenDB(directDB)
	t.Cleanup(func() { _ = directPool.Close() })
	want := codeSearchBootServeRaw(codeSearchBootDirectMount(t, directPool, localquery.NewCodeHybridRankerFromEnv(env.get)), "/api/v0/code/search", codeSearchBootRankerBody, "")
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("boot-wired lane %d %q, want direct same-env-ranker %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const manifestDepsPath = "/api/v0/repository/manifest-dependencies"

// manifestFakeDB is a minimal scripted SQL connector serving the three
// statements core's manifest read issues on a full-generation repo:
// active page, delta targets, and freshness lookup.
type manifestFakeDB struct{}

func (d manifestFakeDB) Connect(context.Context) (driver.Conn, error) { return manifestFakeConn{}, nil }
func (d manifestFakeDB) Driver() driver.Driver                        { return manifestFakeDriver{} }

type manifestFakeDriver struct{}

func (manifestFakeDriver) Open(string) (driver.Conn, error) { return nil, errors.New("connector only") }

type manifestFakeConn struct{}

func (manifestFakeConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (manifestFakeConn) Close() error                             { return nil }
func (manifestFakeConn) Begin() (driver.Tx, error)                { return manifestFakeTx{}, nil }
func (manifestFakeConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (manifestFakeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return manifestFakeTx{}, nil
}

type manifestFakeTx struct{}

func (manifestFakeTx) Commit() error   { return nil }
func (manifestFakeTx) Rollback() error { return nil }

func (manifestFakeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	observed := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	switch {
	case strings.Contains(query, "WHERE fact.fact_kind = 'content_entity'"):
		row1 := []driver.Value{
			"fact-dep-1", "repo-alpha", "gen-1", "content_entity", "content_entity:dep:1",
			"1.0.0", "git", int64(1), "exact", "git", "src-1", "", "", observed, false,
			[]byte(`{"entity_type":"Variable","entity_name":"lodash","relative_path":"package.json","entity_metadata":{"config_kind":"dependency","package_manager":"npm","version":"^4.17.21","section":"dependencies"}}`),
		}
		row2 := []driver.Value{
			"fact-dep-2", "repo-alpha", "gen-1", "content_entity", "content_entity:dep:2",
			"1.0.0", "git", int64(1), "exact", "git", "src-2", "", "", observed.Add(time.Second), false,
			[]byte(`{"entity_type":"Variable","entity_name":"vitest","relative_path":"package.json","entity_metadata":{"config_kind":"dependency","package_manager":"npm","version":"^2.0.0","section":"devDependencies","development_dependency":true,"dependency_scope":"dev"}}`),
		}
		return &manifestFakeRows{
			cols: []string{
				"fact_id", "scope_id", "generation_id", "fact_kind", "stable_fact_key",
				"schema_version", "collector_kind", "fencing_token", "source_confidence",
				"source_system", "source_fact_key", "source_uri", "source_record_id",
				"observed_at", "is_tombstone", "payload",
			},
			rows: [][]driver.Value{row1, row2},
		}, nil
	case strings.Contains(query, "WHERE active.is_delta = true"):
		return &manifestFakeRows{
			cols: []string{"scope_id", "generation_id", "baseline", "union_base", "candidates"},
		}, nil
	case strings.Contains(query, "LEFT JOIN scope_generations AS generation"):
		return &manifestFakeRows{
			cols: []string{"active_generation_id", "status", "observed_at"},
			rows: [][]driver.Value{{"gen-1", "active", observed}},
		}, nil
	default:
		return &manifestFakeRows{cols: []string{"x"}}, nil
	}
}

type manifestFakeRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *manifestFakeRows) Columns() []string { return r.cols }
func (r *manifestFakeRows) Close() error      { return nil }
func (r *manifestFakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func newManifestCoreMux(t testing.TB) http.Handler {
	t.Helper()
	db := sql.OpenDB(manifestFakeDB{})
	t.Cleanup(func() { _ = db.Close() })
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("coreserve.NewCoreServeMux: %v", err)
	}
	return mux
}

func TestManifestDependenciesParityAndDenials(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	mux := newManifestCoreMux(t)
	srv := NewServer(core.URL, skeletonTestKey).
		WithManifestCompute(true).
		WithManifestHandler(mux).
		WithManifestReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	t.Run("200 and 400 byte-for-byte parity with direct coreserve mux", func(t *testing.T) {
		cases := []struct {
			name       string
			target     string
			wantStatus int
			wantSubstr string
		}{
			{"ok_default", manifestDepsPath + "?repository_id=repo-alpha", http.StatusOK, `"lodash"`},
			{"ok_paged_with_dev", manifestDepsPath + "?repository_id=repo-alpha&include_dev_dependencies=true&limit=1", http.StatusOK, `"next_cursor"`},
			{"bad_missing_repo", manifestDepsPath, http.StatusBadRequest, "repository_id is required"},
			{"bad_limit_zero", manifestDepsPath + "?repository_id=repo-alpha&limit=0", http.StatusBadRequest, "limit must be between"},
			{"bad_limit_over", manifestDepsPath + "?repository_id=repo-alpha&limit=201", http.StatusBadRequest, "limit must be between"},
			{"bad_half_cursor", manifestDepsPath + "?repository_id=repo-alpha&after_fact_id=fact-1", http.StatusBadRequest, "must be provided together"},
			{"bad_include_dev", manifestDepsPath + "?repository_id=repo-alpha&include_dev_dependencies=maybe", http.StatusBadRequest, "true or false"},
		}
		for _, tc := range cases {
			localRec := httptest.NewRecorder()
			handler.ServeHTTP(localRec, waveReq(http.MethodGet, tc.target, "", "Bearer "+skeletonTestKey, ""))
			refRec := httptest.NewRecorder()
			mux.ServeHTTP(refRec, waveReq(http.MethodGet, tc.target, "", "Bearer "+skeletonTestKey, ""))
			if localRec.Code != tc.wantStatus {
				t.Errorf("%s: local status = %d, want %d (%s)", tc.name, localRec.Code, tc.wantStatus, localRec.Body.String())
			}
			if localRec.Code != refRec.Code || localRec.Body.String() != refRec.Body.String() {
				t.Errorf("%s: parity mismatch\nlocal (%d): %s\nref   (%d): %s",
					tc.name, localRec.Code, localRec.Body.String(), refRec.Code, refRec.Body.String())
			}
			if !strings.Contains(localRec.Body.String(), tc.wantSubstr) {
				t.Errorf("%s: body %s lacks %q", tc.name, localRec.Body.String(), tc.wantSubstr)
			}
		}
	})

	t.Run("401 keyless and malformed auth denial parity", func(t *testing.T) {
		for _, auth := range []string{"", "Bearer ", "Basic dXNlcjpwYXNz"} {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, waveReq(http.MethodGet, manifestDepsPath+"?repository_id=repo-alpha", "", auth, ""))
			refRec := httptest.NewRecorder()
			mux.ServeHTTP(refRec, waveReq(http.MethodGet, manifestDepsPath+"?repository_id=repo-alpha", "", auth, ""))
			if rec.Code != http.StatusUnauthorized || refRec.Code != http.StatusUnauthorized {
				t.Errorf("auth=%q local=%d ref=%d, both must be 401", auth, rec.Code, refRec.Code)
			}
		}
	})

	t.Run("403 deny branch shape", func(t *testing.T) {
		idx := mustWaveComputeLaneIndex(WaveLaneManifest)
		denyRec := httptest.NewRecorder()
		srv.serveWaveComputeLocalAs(
			denyRec,
			waveReq(http.MethodGet, manifestDepsPath+"?repository_id=repo-alpha", "", "Bearer "+skeletonTestKey, ""),
			false, idx, authorizeG2SharedKey, g2FamilyDenyMessage,
		)
		if denyRec.Code != http.StatusForbidden || !strings.Contains(denyRec.Body.String(), g2FamilyDenyMessage) {
			t.Fatalf("deny = %d %q, want 403 %q", denyRec.Code, denyRec.Body.String(), g2FamilyDenyMessage)
		}
	})

	t.Run("503 fail-closed when unwired or unready with zero core hits", func(t *testing.T) {
		unwired := NewServer(core.URL, skeletonTestKey).WithManifestCompute(true).Handler(DefaultV0Sunset)
		rec := httptest.NewRecorder()
		unwired.ServeHTTP(rec, waveReq(http.MethodGet, manifestDepsPath+"?repository_id=repo-alpha", "", "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unwired = %d %q, want local 503", rec.Code, rec.Body.String())
		}
		unready := NewServer(core.URL, skeletonTestKey).
			WithManifestCompute(true).WithManifestHandler(mux).WithManifestReady(false).
			Handler(DefaultV0Sunset)
		rec2 := httptest.NewRecorder()
		unready.ServeHTTP(rec2, waveReq(http.MethodGet, manifestDepsPath+"?repository_id=repo-alpha", "", "Bearer "+skeletonTestKey, ""))
		if rec2.Code != http.StatusServiceUnavailable {
			t.Fatalf("unready = %d %q, want local 503", rec2.Code, rec2.Body.String())
		}
	})

	if coreHits.Load() != 0 {
		t.Fatalf("flag-ON core hits = %d, want 0", coreHits.Load())
	}

	t.Run("flag OFF restores core forward rollback and foreign bearer relays when ON", func(t *testing.T) {
		foreignRec := httptest.NewRecorder()
		handler.ServeHTTP(foreignRec, waveReq(http.MethodGet, manifestDepsPath+"?repository_id=repo-alpha", "", "Bearer foreign-scoped-token", ""))
		if foreignRec.Code != http.StatusOK || foreignRec.Body.String() != `{"relayed":true}` || coreHits.Load() != 1 {
			t.Fatalf("foreign bearer ON = %d %q coreHits=%d, want relayed 200", foreignRec.Code, foreignRec.Body.String(), coreHits.Load())
		}
		offHandler := NewServer(core.URL, skeletonTestKey).Handler(DefaultV0Sunset)
		rec := httptest.NewRecorder()
		offHandler.ServeHTTP(rec, waveReq(http.MethodGet, manifestDepsPath+"?repository_id=repo-alpha", "", "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || coreHits.Load() != 2 {
			t.Fatalf("flag-OFF = %d %q coreHits=%d, want relayed 200", rec.Code, rec.Body.String(), coreHits.Load())
		}
	})
}

// TestManifestDependenciesZeroCoreDefaultTransport verifies that a
// flag-ON manifest compute request makes zero outbound HTTP calls on
// http.DefaultTransport and zero calls to core. Not parallel: swaps
// http.DefaultTransport.
func TestManifestDependenciesZeroCoreDefaultTransport(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	mux := newManifestCoreMux(t)
	handler := NewServer(core.URL, skeletonTestKey).
		WithManifestCompute(true).
		WithManifestHandler(mux).
		WithManifestReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range []string{
		manifestDepsPath + "?repository_id=repo-alpha",
		manifestDepsPath,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, waveReq(http.MethodGet, target, "", "Bearer "+skeletonTestKey, ""))
		if rec.Code >= http.StatusInternalServerError {
			t.Fatalf("%s = %d %q, want non-5xx", target, rec.Code, rec.Body.String())
		}
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", got)
	}
	if got := coreHits.Load(); got != 0 {
		t.Fatalf("core hits = %d, want 0", got)
	}
}

// BenchmarkManifestDependenciesLocalVsRelay compares the dest-side cost
// of the flag-ON local compute seam against the flag-OFF relay path.
func BenchmarkManifestDependenciesLocalVsRelay(b *testing.B) {
	target := manifestDepsPath + "?repository_id=repo-alpha"

	b.Run("Local", func(b *testing.B) {
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		upstream := newLingerServer(b, core.handler())
		b.Cleanup(upstream.Close)
		mux := newManifestCoreMux(b)
		handler := NewServer(upstream.URL, skeletonTestKey).
			WithManifestCompute(true).
			WithManifestHandler(mux).
			WithManifestReady(true).
			Handler(DefaultV0Sunset)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodGet, target))
		if rec.Code != http.StatusOK || core.hits != 0 {
			b.Fatalf("warmup local = %d coreHits=%d, want 200/0", rec.Code, core.hits)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			r := httptest.NewRecorder()
			handler.ServeHTTP(r, authedRequest(http.MethodGet, target))
		}
	})

	b.Run("Relay", func(b *testing.B) {
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		upstream := newLingerServer(b, core.handler())
		b.Cleanup(upstream.Close)
		handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodGet, target))
		if rec.Code != http.StatusOK || core.hits != 1 {
			b.Fatalf("warmup relay = %d coreHits=%d, want 200/1", rec.Code, core.hits)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			r := httptest.NewRecorder()
			handler.ServeHTTP(r, authedRequest(http.MethodGet, target))
		}
	})
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
	"github.com/eshu-hq/eshu-api/internal/deltaunionread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// recordingEnv is a getenv over vars that records every key read.
type recordingEnv struct {
	mu   sync.Mutex
	vars map[string]string
	read []string
}

func (e *recordingEnv) get(key string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.read = append(e.read, key)
	return e.vars[key]
}

func (e *recordingEnv) keys() map[string]bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	seen := map[string]bool{}
	for _, k := range e.read {
		seen[k] = true
	}
	return seen
}

// graphEnv is a complete, valid graph-read environment on the neo4j
// backend. The URI never resolves: Open does not dial.
func graphEnv(extra map[string]string) map[string]string {
	vars := map[string]string{
		api.DeltaUnionComputeEnvVar: "true",
		graphBackendEnvVar:          "neo4j",
		graphread.EnvURI:            "bolt://127.0.0.1:1",
		graphread.EnvUsername:       "reader",
		graphread.EnvPassword:       "pw",
		graphread.EnvDatabase:       "neo4j",
	}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

// fakeDeltaSource is the test seam for the dedicated reader: it returns
// the scripted store, ceiling, missing pieces, and error, counting calls
// so the OFF test proves it is never consulted.
func fakeDeltaSource(calls *atomic.Int32, store *adminread.Store, conns int, missing []string, err error) deltaUnionReadSource {
	return func() (*adminread.Store, int, []string, error) {
		if calls != nil {
			calls.Add(1)
		}
		return store, conns, missing, err
	}
}

// emptyDeltaRows is a pgx.Rows with no rows: every ACTIVE statement
// answers empty, so the read skips before any graph contact.
type emptyDeltaRows struct{}

func (emptyDeltaRows) Close()                                       {}
func (emptyDeltaRows) Err() error                                   { return nil }
func (emptyDeltaRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (emptyDeltaRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (emptyDeltaRows) Next() bool                                   { return false }
func (emptyDeltaRows) Scan(...any) error                            { return io.EOF }
func (emptyDeltaRows) Values() ([]any, error)                       { return nil, nil }
func (emptyDeltaRows) RawValues() [][]byte                          { return nil }
func (emptyDeltaRows) Conn() *pgx.Conn                              { return nil }
func (emptyDeltaRows) TypeMap() *pgtype.Map                         { return nil }

// emptyDeltaPool is an adminread.Pool answering every statement with no
// rows. It lets the converse test bind a real *adminread.Store whose
// ACTIVE read returns the empty snapshot.
type emptyDeltaPool struct{}

func (emptyDeltaPool) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return emptyDeltaRows{}, nil
}
func (emptyDeltaPool) Close() {}

// bootServe runs one shared-key completeness call through srv.
func bootServe(srv *api.Server) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v0/admin/delta-union/completeness?scope=s1", nil)
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyDeltaUnionComputeOffReadsOnlyTheFlag pins the dark default:
// with the flag off nothing is wired, the dedicated reader source is
// never called, and no graph, dedicated-DSN, or shared-DSN variable is
// even read, so a mounted credential changes nothing.
func TestApplyDeltaUnionComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	env := &recordingEnv{vars: graphEnv(map[string]string{
		api.DeltaUnionComputeEnvVar: "",
		"ESHU_API_ADMIN_READ_DSN":   "postgres://shared:5768/x",
		deltaunionread.DSNEnv:       "postgres://delta:1/x",
		deltaunionread.MaxConnsEnv:  "5",
	})}
	srv := api.NewServer(core.URL, "key")
	var calls atomic.Int32
	if err := applyDeltaUnionCompute(srv, env.get, fakeDeltaSource(&calls, nil, 0, nil, nil), newGraphReadRuntime(&boot{}, env.get), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v, want no error", err)
	}
	for key := range env.keys() {
		if key != api.DeltaUnionComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if calls.Load() != 0 {
		t.Errorf("OFF called the reader source %d times, want 0", calls.Load())
	}
}

// TestApplyDeltaUnionComputeRefusesInvalidGraphConfig pins that a live
// lane refuses to boot on any graph config error.
func TestApplyDeltaUnionComputeRefusesInvalidGraphConfig(t *testing.T) {
	t.Parallel()

	for name, extra := range map[string]map[string]string{
		"wrong backend":  {graphBackendEnvVar: "nornicdb"},
		"no database":    {graphread.EnvDatabase: ""},
		"system db":      {graphread.EnvDatabase: "system"},
		"oversized pool": {graphread.EnvMaxConns: "9"},
	} {
		srv := api.NewServer("http://core.invalid", "key")
		get := bootEnv(graphEnv(extra))
		err := applyDeltaUnionCompute(srv, get, fakeDeltaSource(nil, adminread.NewStoreFromPool(emptyDeltaPool{}), 3, nil, nil), newGraphReadRuntime(&boot{}, get), slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err == nil || strings.Contains(err.Error(), "pw") {
			t.Errorf("%s: err = %v, want a refusal without the password", name, err)
		}
	}
}

// TestApplyDeltaUnionComputeMissingHalfStaysUnconfigured pins the
// half-configured lane: ON with no graph opt-in or no dedicated reader
// boots, logs one error naming the missing half, and answers the core
// unconfigured 503 without forwarding.
func TestApplyDeltaUnionComputeMissingHalfStaysUnconfigured(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		vars    map[string]string
		source  deltaUnionReadSource
		missing string
	}{
		{
			"no graph",
			map[string]string{api.DeltaUnionComputeEnvVar: "1"},
			fakeDeltaSource(nil, adminread.NewStoreFromPool(emptyDeltaPool{}), 3, nil, nil), graphread.EnvURI,
		},
		{
			"no dedicated reader", graphEnv(nil),
			fakeDeltaSource(nil, nil, 0, []string{"reader pool (" + deltaunionread.DSNEnv + ")"}, nil), deltaunionread.DSNEnv,
		},
	} {
		core := screamingCore(t)
		var logs bytes.Buffer
		srv := api.NewServer(core.URL, "key")
		get := bootEnv(tc.vars)
		if err := applyDeltaUnionCompute(srv, get, tc.source, newGraphReadRuntime(&boot{}, get), slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
			t.Fatalf("%s: err = %v, want a boot with no runner opened", tc.name, err)
		}
		if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), tc.missing) {
			t.Errorf("%s: logs = %s, want one error naming %s", tc.name, logs.String(), tc.missing)
		}
		rec := bootServe(srv)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"status":"unavailable"`) {
			t.Errorf("%s: %d %s, want the unconfigured 503", tc.name, rec.Code, rec.Body.String())
		}
		core.Close()
	}
}

// TestApplyDeltaUnionComputeNeverRepinsTheSharedReader pins the
// anti-re-pin: flag ON with the shared admin DSN mounted but the
// dedicated DSN unset stays unconfigured, and the shared DSN is never
// even read, so no code path can fall back to it.
func TestApplyDeltaUnionComputeNeverRepinsTheSharedReader(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	env := &recordingEnv{vars: graphEnv(map[string]string{"ESHU_API_ADMIN_READ_DSN": "postgres://shared:1/db"})}
	srv := api.NewServer(core.URL, "key")
	var calls atomic.Int32
	missing := []string{"reader pool (" + deltaunionread.DSNEnv + ")"}
	if err := applyDeltaUnionCompute(srv, env.get, fakeDeltaSource(&calls, nil, 0, missing, nil), newGraphReadRuntime(&boot{}, env.get), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with no runner opened", err)
	}
	if env.keys()["ESHU_API_ADMIN_READ_DSN"] {
		t.Error("the shared admin DSN was read; the lane must never re-pin it")
	}
	if calls.Load() != 1 {
		t.Errorf("source calls = %d, want exactly one", calls.Load())
	}
	if rec := bootServe(srv); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("wired = %d %s, want the unconfigured 503 (no fallback to the shared pool)", rec.Code, rec.Body.String())
	}
}

// TestApplyDeltaUnionComputeWiresTheDedicatedStore pins the converse:
// with the shared admin DSN unset and the dedicated source wired, the
// lane serves locally. With no active rows the check skips before any
// graph read, so the unreachable graph is never dialed and the call
// answers a 200 skipped report, never a core forward.
func TestApplyDeltaUnionComputeWiresTheDedicatedStore(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	env := &recordingEnv{vars: graphEnv(nil)}
	srv := api.NewServer(core.URL, "key")
	store := adminread.NewStoreFromPool(emptyDeltaPool{})
	graph := newGraphReadRuntime(&boot{}, env.get)
	err := applyDeltaUnionCompute(srv, env.get, fakeDeltaSource(nil, store, 3, nil, nil), graph, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil || graph.source == nil {
		t.Fatalf("source = %v, err = %v, want the opened shared source", graph.source, err)
	}
	t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
	if env.keys()["ESHU_API_ADMIN_READ_DSN"] {
		t.Error("the shared admin DSN was read; the wired lane must serve only from the dedicated pool")
	}
	rec := bootServe(srv)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"outcome":"skipped"`) {
		t.Errorf("wired = %d %s, want the local report (no active rows, no graph read)", rec.Code, rec.Body.String())
	}
}

// TestApplyDeltaUnionComputeRefusals pins the boot refusals: a source
// error (invalid dedicated config or primary-line overflow) refuses, as
// does an admission the dedicated pool cannot exceed.
func TestApplyDeltaUnionComputeRefusals(t *testing.T) {
	t.Parallel()

	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	boom := fmt.Errorf("primary-line pool budget (auth 0 + adminwrite 0 + delta-union reader 125 per replica, share 124): over")
	for name, tc := range map[string]struct {
		source deltaUnionReadSource
		vars   map[string]string
		want   string
	}{
		"invalid dedicated config": {fakeDeltaSource(nil, nil, 0, nil, fmt.Errorf("deltaunionread: %s must be an integer from 2 to 1000", deltaunionread.MaxConnsEnv)), graphEnv(nil), deltaunionread.MaxConnsEnv},
		"primary-line overflow":    {fakeDeltaSource(nil, nil, 0, nil, boom), graphEnv(nil), "primary-line pool budget"},
		"reader pool too small":    {fakeDeltaSource(nil, adminread.NewStoreFromPool(emptyDeltaPool{}), 2, nil, nil), graphEnv(nil), "delta-union reader pool 2 must exceed the admission 2"},
		"graph cap too small": {
			fakeDeltaSource(nil, adminread.NewStoreFromPool(emptyDeltaPool{}), 5, nil, nil),
			graphEnv(map[string]string{graphread.EnvMaxConns: "1"}), "admission",
		},
	} {
		srv := api.NewServer("http://core.invalid", "key")
		get := bootEnv(tc.vars)
		err := applyDeltaUnionCompute(srv, get, tc.source, newGraphReadRuntime(&boot{}, get), discard)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want a refusal naming %q", name, err, tc.want)
		}
	}
}

// TestApplyDeltaUnionComputeRefusesWithoutSource pins the nil-source
// guard: a build with no reader runtime stays a missing piece, never a
// nil dereference.
func TestApplyDeltaUnionComputeRefusesWithoutSource(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	get := bootEnv(graphEnv(nil))
	if err := applyDeltaUnionCompute(srv, get, nil, newGraphReadRuntime(&boot{}, get), slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with no runner opened", err)
	}
	if !strings.Contains(logs.String(), "delta-union reader (no source in this build)") {
		t.Errorf("logs = %s, want the missing source piece", logs.String())
	}
}

// TestApplyDeltaUnionComputeNilLogger keeps a nil logger safe.
func TestApplyDeltaUnionComputeNilLogger(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{api.DeltaUnionComputeEnvVar: "1"})
	if err := applyDeltaUnionCompute(api.NewServer("http://c", "k"), get, nil, newGraphReadRuntime(&boot{}, get), nil); err != nil {
		t.Errorf("nil logger: err = %v", err)
	}
}

// TestHandlerDeltaUnionOnWithoutReaderBoots pins the handler wiring:
// flag ON with neither half mounted still boots (the lane stays
// unconfigured), so a graph or reader gap never blocks the API.
func TestHandlerDeltaUnionOnWithoutReaderBoots(t *testing.T) {
	t.Setenv(api.DeltaUnionComputeEnvVar, "true")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv(deltaunionread.DSNEnv, "")
	t.Setenv(deltaunionread.MaxConnsEnv, "")
	t.Setenv(graphread.EnvURI, "")
	srv := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := testHandler(t, srv); err != nil {
		t.Fatalf("build() = %v, want a boot", err)
	}
}

// TestBuildRefusesInvalidDeltaUnionReaderConfiguration pins the boot
// refusal: flag ON with a dedicated ceiling but no dedicated DSN
// refuses the build and opens nothing.
func TestBuildRefusesInvalidDeltaUnionReaderConfiguration(t *testing.T) {
	t.Setenv(api.DeltaUnionComputeEnvVar, "true")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_COMPUTE", "")
	t.Setenv(deltaunionread.DSNEnv, "")
	t.Setenv(deltaunionread.MaxConnsEnv, "4")
	t.Setenv(graphread.EnvURI, "")
	srv := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, err := srv.build()
	if err == nil || !strings.Contains(err.Error(), deltaunionread.MaxConnsEnv) {
		t.Fatalf("build() = %v, want the dedicated reader configuration refusal", err)
	}
}

// TestBuildRefusesDeltaUnionPrimaryLineOverflow pins that a dedicated
// ceiling past the primary share refuses the build even though the pool
// opens lazily.
func TestBuildRefusesDeltaUnionPrimaryLineOverflow(t *testing.T) {
	t.Setenv(api.DeltaUnionComputeEnvVar, "true")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_COMPUTE", "")
	t.Setenv(deltaunionread.DSNEnv, "postgres://delta:5768/db?sslmode=disable")
	t.Setenv(deltaunionread.MaxConnsEnv, "125")
	t.Setenv(graphBackendEnvVar, "neo4j")
	t.Setenv(graphread.EnvURI, "bolt://127.0.0.1:1")
	t.Setenv(graphread.EnvUsername, "reader")
	t.Setenv(graphread.EnvPassword, "pw")
	t.Setenv(graphread.EnvDatabase, "neo4j")
	srv := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, err := srv.build()
	if err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
		t.Fatalf("build() = %v, want the primary-line refusal", err)
	}
}

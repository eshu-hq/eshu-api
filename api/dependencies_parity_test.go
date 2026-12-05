// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Dependencies differential parity (eshu-hq/eshu-api#212; census
// docs/decisions/dependencies-census.md "Differential request set"):
// GET /api/v0/dependencies with ESHU_API_DEPENDENCIES_COMPUTE ON must
// answer byte-identically to standalone coreserve.NewCoreServeMux and
// to the flag-OFF core forward over that same mux, for plain JSON and
// Accept: application/eshu.envelope+json. Covers forward (unanchored
// and anchored + ecosystem), reverse (anchored and missing-package
// 400), limit valid & 400s, cursor valid & mismatched 400s, invalid
// direction 400, trailing slash twin 404, /api/v1/dependencies alias,
// empty page, Neo4j errors (503/504/500/499), and request budget expiry.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// depsGraphFake is a graphread.SessionFactory backing the production
// QueryRunner for dependency tests: serves realistic ForwardCypher and
// reverseCypher row projections, filters by package/ecosystem/cursor,
// respects limit, records every Cypher statement, and injects errors or
// blocking delays.
type depsGraphFake struct {
	err      error
	empty    bool
	block    bool
	noRecord bool

	mu    sync.Mutex
	stmts []string
	calls atomic.Int64
}

func (g *depsGraphFake) NewReadSession(context.Context) graphread.Session {
	return depsGraphSession{g}
}

func (g *depsGraphFake) Close(context.Context) error { return nil }

type depsGraphSession struct{ g *depsGraphFake }

func (depsGraphSession) Close(context.Context) error { return nil }

func (s depsGraphSession) Run(ctx context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	g := s.g
	g.calls.Add(1)
	if !g.noRecord {
		g.mu.Lock()
		g.stmts = append(g.stmts, cypher)
		g.mu.Unlock()
	}
	if g.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if g.err != nil {
		return nil, g.err
	}
	if g.empty {
		return nil, nil
	}
	pkg, _ := params["package"].(string)
	eco, _ := params["ecosystem"].(string)
	afterName, _ := params["after_name"].(string)
	afterEdge, _ := params["after_edge"].(string)
	limit, _ := params["limit"].(int)

	var seed []map[string]any
	if strings.Contains(cypher, "RETURN 'reverse' AS direction") {
		seed = depsReverseSeed()
	} else {
		seed = depsForwardSeed()
	}

	rows := make([]map[string]any, 0, len(seed))
	for _, row := range seed {
		if pkg != "" && row["anchor_package"] != pkg {
			continue
		}
		if eco != "" && row["anchor_ecosystem"] != eco {
			continue
		}
		cn, _ := row["cursor_name"].(string)
		eid, _ := row["edge_id"].(string)
		if afterName != "" {
			if cn < afterName || (cn == afterName && eid <= afterEdge) {
				continue
			}
		}
		rows = append(rows, row)
		if limit > 0 && len(rows) >= limit {
			break
		}
	}
	return rows, nil
}

func (g *depsGraphFake) statements() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.stmts...)
}

func depsForwardSeed() []map[string]any {
	row := func(aid, apkg, aeco, ver, rid, rpkg, reco, rng, dtype string, opt bool, eid string) map[string]any {
		return map[string]any{
			"direction": "forward", "anchor_package_id": aid, "anchor_package": apkg,
			"anchor_ecosystem": aeco, "declaring_version": ver, "related_package_id": rid,
			"related_package": rpkg, "related_ecosystem": reco, "dependency_range": rng,
			"dependency_type": dtype, "optional": opt, "edge_id": eid, "cursor_name": rpkg,
		}
	}
	return []map[string]any{
		row("pkg:npm/@eshu/core", "@eshu/core", "npm", "1.2.0", "pkg:npm/chalk", "chalk", "npm", "^5.0.0", "runtime", false, "edge-1"),
		row("pkg:npm/@eshu/core", "@eshu/core", "npm", "1.2.0", "pkg:npm/tslib", "tslib", "npm", "^2.6.0", "runtime", false, "edge-2"),
		row("pkg:pypi/eshu-cli", "eshu-cli", "pypi", "0.9.0", "pkg:pypi/urllib3", "urllib3", "pypi", ">=2.0", "runtime", true, "edge-3"),
	}
}

func depsReverseSeed() []map[string]any {
	row := func(aid, apkg, aeco, ver, rid, rpkg, reco, rng, dtype string, opt bool, eid string) map[string]any {
		return map[string]any{
			"direction": "reverse", "anchor_package_id": aid, "anchor_package": apkg,
			"anchor_ecosystem": aeco, "declaring_version": ver, "related_package_id": rid,
			"related_package": rpkg, "related_ecosystem": reco, "dependency_range": rng,
			"dependency_type": dtype, "optional": opt, "edge_id": eid, "cursor_name": rid,
		}
	}
	return []map[string]any{
		row("pkg:npm/tslib", "tslib", "npm", "1.2.0", "pkg:npm/@eshu/core", "@eshu/core", "npm", "^2.6.0", "runtime", false, "edge-2"),
		row("pkg:npm/tslib", "tslib", "npm", "2.0.0", "pkg:npm/@eshu/sdk", "@eshu/sdk", "npm", "^2.6.0", "dev", true, "edge-4"),
	}
}

func depsQueryRunner(t testing.TB, fake *depsGraphFake) *graphread.QueryRunner {
	t.Helper()
	q, err := graphread.NewQueryRunner(fake, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	return q.WithCoreCallerDeadline()
}

func depsMux(t testing.TB, graph coreserve.GraphQuery) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     graph,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		GovernanceAudit:           nil,
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackend("neo4j"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func depsSeededMux(t testing.TB, fake *depsGraphFake) http.Handler {
	t.Helper()
	return depsMux(t, depsQueryRunner(t, fake))
}

func depsServer(t testing.TB, library http.Handler, graphReady bool) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithDependenciesCompute(true).
		WithDependenciesLibrary(library).
		WithDependenciesGraphReady(graphReady)
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

func serveDeps(handler http.Handler, target, accept string, headers map[string]string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodGet, target)
	if headers != nil {
		req.Header.Del("Authorization")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "deps-parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

type depsCase struct {
	name   string
	target string
}

func depsParityCases() []depsCase {
	return []depsCase{
		{"forward default", dependenciesPath},
		{"forward explicit", dependenciesPath + "?direction=forward"},
		{"forward case insensitive", dependenciesPath + "?direction=FORWARD&limit=200"},
		{"forward limit 1 truncates", dependenciesPath + "?limit=1"},
		{"forward anchored", dependenciesPath + "?direction=forward&package=@eshu/core"},
		{"forward anchored ecosystem", dependenciesPath + "?direction=forward&package=@eshu/core&ecosystem=npm&limit=10"},
		{"forward ecosystem only", dependenciesPath + "?ecosystem=pypi&limit=10"},
		{"forward cursor", dependenciesPath + "?direction=forward&after_name=chalk&after_edge=edge-1&limit=10"},
		{"reverse anchored", dependenciesPath + "?direction=reverse&package=tslib&limit=10"},
		{"reverse ecosystem limit 1", dependenciesPath + "?direction=reverse&package=tslib&ecosystem=npm&limit=1"},
		{"reverse cursor", dependenciesPath + "?direction=reverse&package=tslib&after_name=pkg:npm/@eshu/core&after_edge=edge-2&limit=10"},
		{"reverse missing package 400", dependenciesPath + "?direction=reverse"},
		{"invalid direction 400", dependenciesPath + "?direction=sideways"},
		{"limit 0 400", dependenciesPath + "?limit=0"},
		{"limit 201 400", dependenciesPath + "?limit=201"},
		{"limit non-int 400", dependenciesPath + "?limit=abc"},
		{"half cursor after_name 400", dependenciesPath + "?after_name=chalk"},
		{"half cursor after_edge 400", dependenciesPath + "?after_edge=edge-1"},
		{"trailing slash 404", dependenciesPath + "/"},
		{"v1 alias", "/api/v1/dependencies?direction=forward&package=@eshu/core&limit=10"},
	}
}

func runDepsDifferential(t *testing.T, label string, library http.Handler, cases []depsCase) {
	t.Helper()
	srv, handler, _, onCounter := depsServer(t, library, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	coreHits := &countingLibrary{body: "unused"}
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.calls.Add(1)
		library.ServeHTTP(w, r)
	})
	coreServer := newLingerServer(t, coreOrigin)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(coreServer.URL, skeletonTestKey).
		WithDependenciesLibrary(library).
		WithDependenciesGraphReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			name := label + "/" + tc.name + "/accept=" + accept
			want := serveDeps(standalone, tc.target, accept, nil)
			got := serveDeps(handler, tc.target, accept, nil)
			assertRepositoriesParity(t, name+"/standalone", got, want)

			fwd.WithDependenciesCompute(false)
			before := coreHits.callCount()
			off := serveDeps(fwdHandler, tc.target, accept, nil)
			if hits := coreHits.callCount(); hits != before+1 {
				t.Errorf("%s: OFF leg core-origin hits %d -> %d, want 1 forward", name, before, hits)
			}
			fwd.WithDependenciesCompute(true)
			on := serveDeps(fwdHandler, tc.target, accept, nil)
			if hits := coreHits.callCount() - (before + 1); hits != 0 {
				t.Errorf("%s: ON leg core-origin hits = %d, want 0", name, hits)
			}
			assertRepositoriesParity(t, name+"/off-forward", on, off)
		}
	}
	onCounter.AssertZero(t, "dependencies differential "+label)
}

func TestDependenciesParityShaped(t *testing.T) {
	t.Parallel()

	fake := &depsGraphFake{}
	runDepsDifferential(t, "shaped", depsSeededMux(t, fake), depsParityCases())
	if fake.calls.Load() == 0 {
		t.Fatal("graph calls = 0: shaped differential is vacuous")
	}
}

func TestDependenciesParityStatusClassesAndCursorFollow(t *testing.T) {
	t.Parallel()

	_, handler, _, counter := depsServer(t, depsSeededMux(t, &depsGraphFake{}), true)
	for _, tc := range []struct {
		target string
		code   int
		substr string
	}{
		{dependenciesPath, http.StatusOK, `"direction":"forward"`},
		{dependenciesPath + "?direction=reverse&package=tslib", http.StatusOK, `"direction":"reverse"`},
		{dependenciesPath + "?direction=reverse", http.StatusBadRequest, `package is required for direction=reverse`},
		{dependenciesPath + "?direction=sideways", http.StatusBadRequest, `direction must be \"forward\" or \"reverse\"`},
		{dependenciesPath + "?limit=0", http.StatusBadRequest, `limit must be between 1 and 200`},
		{dependenciesPath + "?limit=201", http.StatusBadRequest, `limit must be between 1 and 200`},
		{dependenciesPath + "?after_name=chalk", http.StatusBadRequest, `after_name and after_edge must be provided together`},
		{dependenciesPath + "?after_edge=edge-1", http.StatusBadRequest, `after_name and after_edge must be provided together`},
		{dependenciesPath + "/", http.StatusNotFound, `404 page not found`},
	} {
		rec := serveDeps(handler, tc.target, "", nil)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.substr) {
			t.Errorf("%s = %d %q, want %d containing %q", tc.target, rec.Code, rec.Body.String(), tc.code, tc.substr)
		}
	}

	// Follow next_cursor from page 1 (limit=1) to page 2.
	p1 := serveDeps(handler, dependenciesPath+"?limit=1", "", nil)
	if p1.Code != http.StatusOK {
		t.Fatalf("page 1 = %d %q", p1.Code, p1.Body.String())
	}
	var body1, body2 struct {
		Dependencies []struct {
			RelatedPackage string `json:"related_package"`
			EdgeID         string `json:"edge_id"`
		} `json:"dependencies"`
		Truncated  bool `json:"truncated"`
		NextCursor *struct {
			AfterName string `json:"after_name"`
			AfterEdge string `json:"after_edge"`
		} `json:"next_cursor"`
	}
	if err := json.Unmarshal(p1.Body.Bytes(), &body1); err != nil {
		t.Fatalf("unmarshal page 1: %v", err)
	}
	if !body1.Truncated || body1.NextCursor == nil || len(body1.Dependencies) != 1 {
		t.Fatalf("page 1 = %+v, want 1 truncated row with next_cursor", body1)
	}
	nextTarget := dependenciesPath + "?limit=1&after_name=" + body1.NextCursor.AfterName + "&after_edge=" + body1.NextCursor.AfterEdge
	p2 := serveDeps(handler, nextTarget, "", nil)
	if p2.Code != http.StatusOK {
		t.Fatalf("page 2 = %d %q", p2.Code, p2.Body.String())
	}
	if err := json.Unmarshal(p2.Body.Bytes(), &body2); err != nil {
		t.Fatalf("unmarshal page 2: %v", err)
	}
	if len(body2.Dependencies) != 1 || body2.Dependencies[0].EdgeID == body1.Dependencies[0].EdgeID {
		t.Fatalf("page 2 = %+v, want distinct next dependency after %q", body2, body1.Dependencies[0].EdgeID)
	}
	counter.AssertZero(t, "dependencies status classes and cursor follow")
}

func TestDependenciesParityEmptyAndGraphErrors(t *testing.T) {
	t.Parallel()

	probe := []depsCase{
		{"forward", dependenciesPath + "?limit=10"},
		{"reverse", dependenciesPath + "?direction=reverse&package=tslib&limit=10"},
	}
	runDepsDifferential(t, "empty", depsSeededMux(t, &depsGraphFake{empty: true}), probe)

	for name, tc := range map[string]struct {
		err            error
		code           int
		substr         string
		wantRetryAfter bool
	}{
		"graph outage 503": {
			err:            &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"},
			code:           http.StatusServiceUnavailable,
			wantRetryAfter: true,
		},
		"graph deadline 504": {
			err:  &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"},
			code: http.StatusGatewayTimeout,
		},
		"graph failure 500": {
			err:    &graphread.ReadError{Sentinel: graphread.ErrGraphReadFailed, Reason: "server", Code: "Neo.DatabaseError.General.UnknownError"},
			code:   http.StatusInternalServerError,
			substr: "dependency graph read failed",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			library := depsSeededMux(t, &depsGraphFake{err: tc.err})
			runDepsDifferential(t, name, library, probe)
			_, handler, _, counter := depsServer(t, library, true)
			rec := serveDeps(handler, dependenciesPath+"?limit=10", "", nil)
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.substr) {
				t.Errorf("%s = %d %q, want %d containing %q", name, rec.Code, rec.Body.String(), tc.code, tc.substr)
			}
			if tc.wantRetryAfter && rec.Header().Get("Retry-After") == "" {
				t.Errorf("%s missing Retry-After header", name)
			}
			if strings.Contains(rec.Body.String(), "Neo.") || strings.Contains(rec.Body.String(), "connectivity") {
				t.Errorf("%s leaks driver detail: %q", name, rec.Body.String())
			}
			counter.AssertZero(t, name)
		})
	}

	// Caller-canceled context -> 499 parity against standalone coreserve mux.
	t.Run("caller canceled 499", func(t *testing.T) {
		t.Parallel()
		library := depsSeededMux(t, &depsGraphFake{block: true})
		srv, handler, _, counter := depsServer(t, library, true)
		standalone := deprecationHeadersMiddleware(
			v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

		for _, accept := range []string{"", EnvelopeMIME} {
			canceledCtx, cancel := context.WithCancel(context.Background())
			cancel()
			reqGot := authedRequest(http.MethodGet, dependenciesPath+"?limit=10").WithContext(canceledCtx)
			reqWant := authedRequest(http.MethodGet, dependenciesPath+"?limit=10").WithContext(canceledCtx)
			if accept != "" {
				reqGot.Header.Set("Accept", accept)
				reqWant.Header.Set("Accept", accept)
			}
			reqGot.Header.Set(correlationHeader, "deps-cancel-corr")
			reqWant.Header.Set(correlationHeader, "deps-cancel-corr")
			got, want := httptest.NewRecorder(), httptest.NewRecorder()
			handler.ServeHTTP(got, reqGot)
			standalone.ServeHTTP(want, reqWant)
			if got.Code != 499 {
				t.Errorf("accept=%q status = %d %q, want 499", accept, got.Code, got.Body.String())
			}
			assertRepositoriesParity(t, "cancel/accept="+accept, got, want)
		}
		counter.AssertZero(t, "dependencies caller canceled 499")
	})
}

func TestDependenciesBudgetExpiry(t *testing.T) {
	t.Parallel()

	blocking := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	tel := NewTelemetry(nil)
	srv, _, core, counter := depsServer(t, blocking, true)
	srv.WithTelemetry(tel).WithDependenciesBudget(20 * time.Millisecond)
	handler := srv.Handler(DefaultV0Sunset)

	rec := serveDeps(handler, dependenciesPath+"?limit=10", "", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("budget expiry status = %d %q, want 503", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") != dependenciesBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", rec.Header().Get("Retry-After"), dependenciesBudgetRetryAfter)
	}
	if !strings.Contains(rec.Body.String(), dependenciesBudgetMessage) {
		t.Errorf("body = %q, want %q", rec.Body.String(), dependenciesBudgetMessage)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "dependencies budget expiry")
	snap := tel.snapshot()
	if got := snap.dispatches["dependencies"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("dispatches[dependencies][native][local_retryable_503] = %d, want 1", got)
	}
}

func TestDependenciesComputeEnabledFlagValues(t *testing.T) {
	t.Parallel()

	for val, want := range map[string]bool{
		"":       false,
		"0":      false,
		"false":  false,
		"yes":    false,
		"1":      true,
		"true":   true,
		" TRUE ": true,
		" 1 ":    true,
	} {
		got := DependenciesComputeEnabled(func(k string) string {
			if k == DependenciesComputeEnvVar {
				return val
			}
			return "true"
		})
		if got != want {
			t.Errorf("DependenciesComputeEnabled(%q) = %v, want %v", val, got, want)
		}
	}
}

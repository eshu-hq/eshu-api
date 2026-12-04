// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry leaf test scaffolding (epic #69, issues #248-#254).
// Every leaf of the family proves the same five things against the
// pinned coreserve library: differential byte parity (flag ON through
// the lane vs a direct library mount over the same scripted graph),
// the deny matrix, flag-OFF identity, zero core origin, and the lane
// telemetry. This file holds the reusable pieces so a leaf adds only
// its inputs and its expectations:
//
//   - packageRegistryFakeGraph: a dispatching graphread.SessionFactory
//     serving the aggregate Cypher of the pinned handlers from a canned
//     (:Package) corpus. An unmatched statement fails closed with an
//     error naming its head, never an empty success, so a missing
//     dispatch is a handler 500 on both parity legs instead of a silent
//     pass. Sibling leaves whose handlers issue other Cypher set the
//     extra hook.
//   - packageRegistryLibraryOver: the direct coreserve mount a leaf
//     compares against, over the fake graph and an optional DB handle.
//   - newPackageRegistryHarness: the ON-lane server (stub core, core
//     call counter, telemetry sink) a leaf drives.
//   - runPackageRegistryDualDifferential: the two byte-parity legs.
//   - packageRegistryLibrarySpans: observation of the library's own
//     OpenTelemetry handler spans, filtered per request by trace id.

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"go.opentelemetry.io/otel"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// packageRegistryFakeGraph is a graphread.SessionFactory serving the
// package-registry aggregate Cypher from a canned (:Package) corpus:
// the filtered total, the per-ecosystem rollup, and the inventory
// grouped page. Row counts are int64, the way the Bolt driver decodes
// count(*). The fail map forces matching Cypher fragments to error,
// for graph-error injection; nil disables it.
type packageRegistryFakeGraph struct {
	mu sync.Mutex
	// packages is the canned corpus; each row carries ecosystem,
	// registry, namespace, package_manager, and visibility strings.
	packages []map[string]any
	// stmts records every statement run, in order.
	stmts []string
	// fail forces a Cypher fragment to error. Nil disables injection.
	fail map[string]error
	// extra, when set, is offered every statement first; handled=true
	// short-circuits the built-in aggregate dispatch. Leaves whose
	// handlers read other shapes add their arms here.
	extra func(cypher string, params map[string]any) (rows []map[string]any, handled bool)
}

// newPackageRegistryFakeGraph builds a fake over a copy of packages.
func newPackageRegistryFakeGraph(packages []map[string]any) *packageRegistryFakeGraph {
	return &packageRegistryFakeGraph{packages: append([]map[string]any(nil), packages...)}
}

// statements returns a copy of the statements run so far.
func (f *packageRegistryFakeGraph) statements() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stmts...)
}

func (f *packageRegistryFakeGraph) NewReadSession(context.Context) graphread.Session {
	return &packageRegistryFakeSession{f: f}
}

func (f *packageRegistryFakeGraph) Close(context.Context) error { return nil }

// packageRegistryFakeSession serves one statement from the canned world.
type packageRegistryFakeSession struct{ f *packageRegistryFakeGraph }

func (s *packageRegistryFakeSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	f := s.f
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stmts = append(f.stmts, cypher)
	for frag, err := range f.fail {
		if strings.Contains(cypher, frag) {
			return nil, err
		}
	}
	if f.extra != nil {
		if rows, handled := f.extra(cypher, params); handled {
			return rows, nil
		}
	}
	matched := filterPackageRegistryRows(f.packages, params)
	switch {
	case strings.Contains(cypher, "count(p) AS total"):
		return []map[string]any{{"total": int64(len(matched))}}, nil
	case strings.Contains(cypher, "bucket_count"):
		return packageRegistryBucketRows(matched, cypher, params), nil
	default:
		return nil, fmt.Errorf("package registry graph fake: no canned response for cypher %.120q", cypher)
	}
}

func (s *packageRegistryFakeSession) RunSingle(ctx context.Context, cypher string, params map[string]any, timeout time.Duration) (map[string]any, error) {
	rows, err := s.Run(ctx, cypher, params, timeout)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func (s *packageRegistryFakeSession) Close(context.Context) error { return nil }

// packageRegistryScopeFields are the five aggregate filter parameters,
// each matched against the same-named (:Package) property, with an
// empty parameter meaning no filter (the pinned Cypher's empty-string arm).
var packageRegistryScopeFields = []string{"ecosystem", "registry", "namespace", "package_manager", "visibility"}

func filterPackageRegistryRows(rows []map[string]any, params map[string]any) []map[string]any {
	var out []map[string]any
	for _, row := range rows {
		keep := true
		for _, field := range packageRegistryScopeFields {
			want, _ := params[field].(string)
			if got, _ := row[field].(string); want != "" && got != want {
				keep = false
				break
			}
		}
		if keep {
			out = append(out, row)
		}
	}
	return out
}

var packageRegistryBucketProp = regexp.MustCompile(`CASE WHEN p\.(\w+) IS NULL`)

// packageRegistryBucketRows emulates the grouped read: bucket by the
// property named in the CASE expression (empty and missing map to
// 'unknown'), order by count desc then bucket, then SKIP/LIMIT when the
// statement carries them.
func packageRegistryBucketRows(rows []map[string]any, cypher string, params map[string]any) []map[string]any {
	prop := "ecosystem"
	if m := packageRegistryBucketProp.FindStringSubmatch(cypher); m != nil {
		prop = m[1]
	}
	counts := map[string]int64{}
	for _, row := range rows {
		bucket, _ := row[prop].(string)
		if bucket == "" {
			bucket = "unknown"
		}
		counts[bucket]++
	}
	out := make([]map[string]any, 0, len(counts))
	for bucket, n := range counts {
		out = append(out, map[string]any{"bucket": bucket, "bucket_count": n})
	}
	sort.Slice(out, func(i, j int) bool {
		ni, nj := out[i]["bucket_count"].(int64), out[j]["bucket_count"].(int64)
		if ni != nj {
			return ni > nj
		}
		return out[i]["bucket"].(string) < out[j]["bucket"].(string)
	})
	if strings.Contains(cypher, "SKIP $offset") {
		offset, limit := intParam(params, "offset"), intParam(params, "limit")
		if offset > len(out) {
			return nil
		}
		out = out[offset:]
		if limit >= 0 && len(out) > limit {
			out = out[:limit]
		}
	}
	return out
}

// packageRegistrySeedPackages is a small generic corpus: four
// ecosystems, two registries, mixed visibility, one row with an empty
// ecosystem (the 'unknown' bucket) and namespace-less rows.
func packageRegistrySeedPackages() []map[string]any {
	pkg := func(ecosystem, registry, namespace, manager, visibility string) map[string]any {
		return map[string]any{
			"ecosystem": ecosystem, "registry": registry, "namespace": namespace,
			"package_manager": manager, "visibility": visibility,
		}
	}
	return []map[string]any{
		pkg("npm", "registry.npmjs.org", "@acme", "npm", "public"),
		pkg("npm", "registry.npmjs.org", "", "npm", "public"),
		pkg("npm", "npm.acme.example", "@acme", "npm", "private"),
		pkg("pypi", "pypi.org", "", "pip", "public"),
		pkg("pypi", "pypi.org", "", "pip", "unknown"),
		pkg("gomod", "proxy.golang.org", "github.com/acme", "go", "public"),
		pkg("maven", "repo.maven.example", "com.acme", "maven", "private"),
		pkg("", "repo.maven.example", "", "", ""),
	}
}

// packageRegistryTestQueryRunner builds the shared graphread runner
// over the dispatching fake sessions.
func packageRegistryTestQueryRunner(t *testing.T, factory graphread.SessionFactory) *graphread.QueryRunner {
	t.Helper()
	q, err := graphread.NewQueryRunner(factory, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	return q
}

// packageRegistryLibraryOver builds the pinned library mux over the
// fake graph and db, with the boot's profile and backend pins. A nil
// db is valid for graph-only routes; PG-legged leaves pass their own.
func packageRegistryLibraryOver(t *testing.T, db *sql.DB, fake *packageRegistryFakeGraph) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     packageRegistryTestQueryRunner(t, fake),
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackend("neo4j"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// packageRegistryHarness is the ON-lane server a leaf drives: lane
// flag ON, graph ready, the given library and db readiness, a live
// stub core, a core call counter, and a telemetry sink.
type packageRegistryHarness struct {
	srv     *Server
	handler http.Handler
	core    *stubCore
	counter *CoreCallCounter
	tel     *Telemetry
}

// newPackageRegistryHarness builds the harness over library. The core
// stub answers `{"relayed":true}` so a forward is recognizable.
func newPackageRegistryHarness(t *testing.T, library http.Handler, dbReady bool) *packageRegistryHarness {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	tel := NewTelemetry(nil)
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).
		WithPackageRegistryCompute(true).WithPackageRegistryLibrary(library).
		WithPackageRegistryGraphReady(true).WithPackageRegistryDBReady(dbReady)
	counter := InstallCoreCallCounter(srv)
	return &packageRegistryHarness{srv: srv, handler: srv.Handler(DefaultV0Sunset), core: core, counter: counter, tel: tel}
}

// packageRegistryParityInput is one differential row.
type packageRegistryParityInput struct {
	name   string
	target string
	accept string
}

// servePackageRegistryIdentical issues one shared-key GET with a
// pinned correlation id, for byte comparison.
func servePackageRegistryIdentical(handler http.Handler, target, accept string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodGet, target)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// servePackageRegistryClass issues one GET of the named credential
// class: shared-key, foreign (non-key Bearer), session, junk cookie,
// or none.
func servePackageRegistryClass(t *testing.T, handler http.Handler, target, class string) *httptest.ResponseRecorder {
	t.Helper()
	req := authedRequest(http.MethodGet, target)
	switch class {
	case "shared-key":
	case "foreign":
		req.Header.Set("Authorization", "Bearer scoped-token-value")
	case "session":
		req.Header.Del("Authorization")
		req.Header.Set("Cookie", "eshu_session=sess_123")
	case "junk":
		req.Header.Del("Authorization")
		req.Header.Set("Cookie", "tracking=abc")
	case "none":
		req.Header.Del("Authorization")
	default:
		t.Fatalf("unknown credential class %q", class)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// assertPackageRegistryParity compares status, every handler-set
// header, and the body byte for byte.
func assertPackageRegistryParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", name, got.Code, want.Code)
	}
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  %q\nwant %q", name, got.Body.String(), want.Body.String())
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for key := range h {
			if seen[key] || scannerParitySkipHeaders[key] {
				continue
			}
			seen[key] = true
			if gotV, wantV := got.Header().Values(key), want.Header().Values(key); !equalStrings(gotV, wantV) {
				t.Errorf("%s: header %s = %q, want %q", name, key, gotV, wantV)
			}
		}
	}
}

// runPackageRegistryDualDifferential runs both byte-parity legs for
// one flipped route over a fresh library per call: ON through the lane
// vs the library mounted directly behind the same middleware, and the
// flag-OFF forward (to a core origin running that library) vs ON, with
// per-leg core-origin counting so a stuck-ON or stuck-OFF switch
// cannot pass. fake is the shared scripted graph.
func runPackageRegistryDualDifferential(t *testing.T, route string, inputs []packageRegistryParityInput, fake *packageRegistryFakeGraph) {
	t.Helper()
	runPackageRegistryDualDifferentialOver(t, route, inputs, packageRegistryLibraryOver(t, nil, fake))
}

// runPackageRegistryDualDifferentialOver is the same two legs over a
// caller-built library: a PG-legged leaf builds it over its scripted
// Postgres world (api/package_registry_pg_helpers_test.go) and its
// graph fake.
func runPackageRegistryDualDifferentialOver(t *testing.T, route string, inputs []packageRegistryParityInput, library http.Handler) {
	t.Helper()
	h := newPackageRegistryHarness(t, library, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(h.srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range inputs {
		want := servePackageRegistryIdentical(standalone, in.target, in.accept)
		got := servePackageRegistryIdentical(h.handler, in.target, in.accept)
		assertPackageRegistryParity(t, route+"/"+in.name, got, want)
	}
	if h.core.hits != 0 {
		t.Errorf("%s: core hits = %d, want 0", route, h.core.hits)
	}
	h.counter.AssertZero(t, "package registry "+route+" parity")

	var originHits atomic.Int64
	origin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHits.Add(1)
		library.ServeHTTP(w, r)
	})
	coreServer := newLingerServer(t, origin)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(coreServer.URL, skeletonTestKey).
		WithPackageRegistryLibrary(library).WithPackageRegistryGraphReady(true).WithPackageRegistryDBReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)
	for _, in := range inputs {
		fwd.WithPackageRegistryCompute(false)
		before := originHits.Load()
		want := servePackageRegistryIdentical(fwdHandler, in.target, in.accept)
		if got := originHits.Load(); got != before+1 {
			t.Errorf("%s/%s: OFF leg core-origin hits %d -> %d, want exactly one forward", route, in.name, before, got)
		}
		fwd.WithPackageRegistryCompute(true)
		got := servePackageRegistryIdentical(fwdHandler, in.target, in.accept)
		if hits := originHits.Load(); hits != before+1 {
			t.Errorf("%s/%s: ON leg core-origin hits %d -> %d, want no core contact", route, in.name, before+1, hits)
		}
		assertPackageRegistryParity(t, route+"/off-forward/"+in.name, got, want)
	}
}

// packageRegistryCountingMux wraps a library and counts entrances,
// proving the gate judges before any terminal.
type packageRegistryCountingMux struct {
	http.Handler
	calls atomic.Int64
}

func (m *packageRegistryCountingMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.calls.Add(1)
	m.Handler.ServeHTTP(w, r)
}

// packageRegistryDeadDB opens a dead but non-nil DB: any PG touch fails
// at once instead of panicking. A graph-only route served over it
// proves it never reads Postgres.
func packageRegistryDeadDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", "postgres://parity:parity@127.0.0.1:1/parity?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatalf("open dead DB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// packageRegistryLibrarySpans observes the library's own handler
// spans. The library's tracer is captured from the OpenTelemetry global
// at its package init, so the recording provider must be the process's
// first SetTracerProvider; the helper installs it once and never
// resets it, and the dest sets no global provider in this package's
// tests. A span is attributed to a request by the trace id of the
// parent span the test puts in the request context.
type packageRegistryLibrarySpans struct {
	recorder *tracetest.SpanRecorder
	provider *sdktrace.TracerProvider
}

var (
	packageRegistrySpansOnce sync.Once
	packageRegistrySpans     *packageRegistryLibrarySpans
)

// installPackageRegistryLibrarySpans returns the process-wide library
// span observer, installing it on first use.
func installPackageRegistryLibrarySpans() *packageRegistryLibrarySpans {
	packageRegistrySpansOnce.Do(func() {
		recorder := tracetest.NewSpanRecorder()
		provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
		otel.SetTracerProvider(provider)
		packageRegistrySpans = &packageRegistryLibrarySpans{recorder: recorder, provider: provider}
	})
	return packageRegistrySpans
}

// withRequestScope returns req carrying a fresh parent span and the
// trace id its library spans will share.
func (o *packageRegistryLibrarySpans) withRequestScope(req *http.Request) (*http.Request, string, func()) {
	ctx, span := o.provider.Tracer("package-registry-leaf-test").Start(req.Context(), "package-registry-leaf-request")
	return req.WithContext(ctx), span.SpanContext().TraceID().String(), func() { span.End() }
}

// spanNamesFor lists the ended span names recorded under traceID,
// excluding the scope's own parent span.
func (o *packageRegistryLibrarySpans) spanNamesFor(traceID string) []string {
	var names []string
	for _, span := range o.recorder.Ended() {
		if span.SpanContext().TraceID().String() == traceID {
			names = append(names, span.Name())
		}
	}
	return names
}

// packageRegistryAssertBody fails t unless body contains every want.
func packageRegistryAssertBody(t *testing.T, name, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("%s: body lacks %s: %.400q", name, strconv.Quote(want), body)
		}
	}
}

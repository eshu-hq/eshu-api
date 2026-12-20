// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Impact #415 pilot differential parity (epic #69, census
// docs/decisions/impact-census.md, arbiter ruling Required proof
// 1, 2, 4): the dest seam's flag-ON graph-ready blast-radius
// answer must be byte-identical to the pinned coreserve library
// mux served standalone on identical inputs, and byte-identical
// to the flag-OFF answer relayed from a core origin that IS that
// same library mux. Both muxes run over a graphread QueryRunner
// on fake sessions (empty graph: every valid body answers the
// handler's real empty affected set), so the suite proves the
// seam adds no byte, the bridged sentinels keep core's 503/504
// verdicts, and the nil-DB build answers like the dead-DB build.
// Data parity over real graph rows is L8 live proof. The
// recorded-statement scanner corpus lives in
// api/impact_corpus_test.go.

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// fakeGraphSessions is a graphread SessionFactory test double:
// every session returns the same rows or error and records the
// statements it was handed.
type fakeGraphSessions struct {
	mu     sync.Mutex
	rows   []map[string]any
	runErr error
	stmts  []string
}

func (f *fakeGraphSessions) NewReadSession(context.Context) graphread.Session {
	return &fakeGraphSession{f: f}
}

func (f *fakeGraphSessions) Close(context.Context) error { return nil }

type fakeGraphSession struct{ f *fakeGraphSessions }

func (s *fakeGraphSession) Run(_ context.Context, cypher string, _ map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.stmts = append(s.f.stmts, cypher)
	return s.f.rows, s.f.runErr
}

func (s *fakeGraphSession) Close(context.Context) error { return nil }

// testQueryRunner builds a QueryRunner over fake sessions.
func testQueryRunner(t *testing.T, fake *fakeGraphSessions) *graphread.QueryRunner {
	t.Helper()
	q, err := graphread.NewQueryRunner(fake, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	return q
}

// impactBlastMux builds the pinned library mux over db (nil for
// the settlement leg) and graph, the minimal enforcement shape
// the suppression suite settled.
func impactBlastMux(t *testing.T, db *sql.DB, graph coreserve.GraphQuery) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// deadImpactDB opens a dead but non-nil DB: PG legs fail at once
// with the library's fixed store errors instead of panicking.
func deadImpactDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", "postgres://parity:parity@127.0.0.1:1/parity?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Fatalf("open dead DB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// impactBlastServer builds a dest server with the impact lane ON
// and graph-ready over library, a live stub core, and a counting
// transport.
func impactBlastServer(t *testing.T, library http.Handler) (*Server, http.Handler, *stubCore) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	srv := NewServer(skeletonTestKey).
		WithImpactCompute(true).WithImpactGraphReady(true)
	if library != nil {
		srv.WithImpactLibrary(library)
	}
	return srv, srv.Handler(DefaultV0Sunset), core
}

const blastRepositoryBody = `{"target":"payments","target_type":"repository"}`

// blastParityInputs is the differential matrix: all four target
// types, both negotiated shapes, the invalid bodies the handler
// judges before any store call, the trailing-slash spelling,
// and the v1 alias.
var blastParityInputs = []struct {
	name   string
	target string
	body   string
	accept string
}{
	{"repository", impactBlastRadiusPath, blastRepositoryBody, ""},
	{"repository envelope", impactBlastRadiusPath, blastRepositoryBody, EnvelopeMIME},
	{"terraform_module", impactBlastRadiusPath, `{"target":"vpc","target_type":"terraform_module"}`, ""},
	{"crossplane_xrd", impactBlastRadiusPath, `{"target":"databases","target_type":"crossplane_xrd"}`, ""},
	{"sql_table", impactBlastRadiusPath, `{"target":"orders","target_type":"sql_table"}`, ""},
	{"missing target", impactBlastRadiusPath, `{"target_type":"repository"}`, ""},
	{"missing target_type", impactBlastRadiusPath, `{"target":"payments"}`, ""},
	{"unsupported target_type", impactBlastRadiusPath, `{"target":"payments","target_type":"banana"}`, ""},
	{"malformed json", impactBlastRadiusPath, `{"target":`, ""},
	{"trailing json value", impactBlastRadiusPath, blastRepositoryBody + ` {}`, ""},
	{"empty body", impactBlastRadiusPath, ``, ""},
	{"trailing slash", impactBlastRadiusPath + "/", blastRepositoryBody, ""},
	{"v1 alias", "/api/v1/impact/blast-radius", blastRepositoryBody, ""},
	{"v1 trailing slash", "/api/v1/impact/blast-radius/", blastRepositoryBody, ""},
}

// serveBlastIdentical issues one shared-key blast-radius POST
// with a pinned correlation ID for byte comparison.
func serveBlastIdentical(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodPost, target)
	req.Body = io.NopCloser(strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestImpactBlastParityVsLibraryStandalone is dual differential
// leg one: dest flag-ON vs the same library mux standalone.
func TestImpactBlastParityVsLibraryStandalone(t *testing.T) {
	t.Parallel()

	library := impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{}))
	srv, handler, core := impactBlastServer(t, library)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range blastParityInputs {
		want := serveBlastIdentical(standalone, in.target, in.body, in.accept)
		got := serveBlastIdentical(handler, in.target, in.body, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}

	// The valid leg really is the handler's empty affected set.
	rec := serveBlastIdentical(handler, impactBlastRadiusPath, blastRepositoryBody, "")
	if rec.Code != http.StatusOK {
		t.Errorf("valid blast-radius = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
}

// TestImpactBlastParityVsStandaloneMux pins post-P8 parity: flag OFF
// answers fail-closed local 503 (reason unconfigured), and flag-ON
// local compute matches the standalone coreserve library mux byte
// for byte across every matrix input.
func TestImpactBlastParityVsStandaloneMux(t *testing.T) {
	t.Parallel()

	library := impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{}))
	coreServer := newLingerServer(t, library)
	t.Cleanup(coreServer.Close)

	standaloneSrv, _, _ := impactBlastServer(t, library)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(standaloneSrv.instrumented(viaNative, library)), DefaultV0Sunset)

	srv := NewServer(skeletonTestKey).
		WithImpactLibrary(library).WithImpactGraphReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	for _, in := range blastParityInputs {
		want := serveBlastIdentical(standalone, in.target, in.body, in.accept)
		srv.WithImpactCompute(false)
		off := serveBlastIdentical(handler, in.target, in.body, in.accept)
		if off.Code != http.StatusServiceUnavailable || !strings.Contains(off.Body.String(), `"reason":"unconfigured"`) {
			t.Errorf("%s off: status = %d %q, want local 503 unconfigured", in.name, off.Code, off.Body.String())
		}
		srv.WithImpactCompute(true)
		got := serveBlastIdentical(handler, in.target, in.body, in.accept)
		assertScannerParity(t, in.name, got, want)
	}
}

// TestImpactBlastSentinelBridgeDifferential is Required proof
// 2: fake sessions failing connectivity-transient and deadline
// through the real pilot route answer byte-equal 503/504
// envelopes to the standalone mux; an unclassified failure
// answers the handler's fixed 500. No driver text, host, or
// statement reaches any body.
func TestImpactBlastSentinelBridgeDifferential(t *testing.T) {
	t.Parallel()

	canary := errors.New("driver exploded at bolt://canary-host:7687 password=hunter2")
	cases := []struct {
		name   string
		runErr error
		status int
	}{
		{"unavailable", &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}, http.StatusServiceUnavailable},
		{"deadline", &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"}, http.StatusGatewayTimeout},
		{"unclassified", canary, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			library := impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{runErr: tc.runErr}))
			srv, handler, core := impactBlastServer(t, library)
			standalone := deprecationHeadersMiddleware(
				v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
			want := serveBlastIdentical(standalone, impactBlastRadiusPath, blastRepositoryBody, "")
			got := serveBlastIdentical(handler, impactBlastRadiusPath, blastRepositoryBody, "")
			assertScannerParity(t, tc.name, got, want)
			if got.Code != tc.status {
				t.Errorf("status = %d, want %d (body %q)", got.Code, tc.status, got.Body.String())
			}
			for _, leak := range []string{"canary-host", "hunter2", "bolt://", "MATCH"} {
				if strings.Contains(got.Body.String(), leak) {
					t.Errorf("body leaks %q: %q", leak, got.Body.String())
				}
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
		})
	}
}

// TestImpactBlastNilDBSettlement is Required proof 4: valid-body
// POSTs through the dest lane over a DB:nil mux answer without
// panic, byte-equal to the dead-but-non-nil-DB mux.
func TestImpactBlastNilDBSettlement(t *testing.T) {
	t.Parallel()

	nilMux := impactBlastMux(t, nil, testQueryRunner(t, &fakeGraphSessions{}))
	deadMux := impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{}))
	_, nilHandler, _ := impactBlastServer(t, nilMux)
	_, deadHandler, _ := impactBlastServer(t, deadMux)
	for _, body := range []string{
		blastRepositoryBody,
		`{"target":"vpc","target_type":"terraform_module"}`,
		`{"target":"databases","target_type":"crossplane_xrd"}`,
		`{"target":"orders","target_type":"sql_table"}`,
	} {
		want := serveBlastIdentical(deadHandler, impactBlastRadiusPath, body, "")
		got := serveBlastIdentical(nilHandler, impactBlastRadiusPath, body, "")
		assertScannerParity(t, body, got, want)
		if got.Code != http.StatusOK {
			t.Errorf("nil-DB %s = %d %q, want the handler 200", body, got.Code, got.Body.String())
		}
	}
}

// TestImpactBlastFlagOnAuthMatrixFailClosed401 pins the auth matrix under
// flag ON: foreign credentials (non-key Bearers, session cookies),
// junk cookies, and credential-less callers all answer local 401 with
// zero core contact and zero library calls.
func TestImpactBlastFlagOnAuthMatrixFailClosed401(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core := impactBlastServer(t, library)

	serve := func(headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, impactBlastRadiusPath, strings.NewReader(blastRepositoryBody))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	for name, headers := range map[string]map[string]string{
		"scoped bearer":   {"Authorization": "Bearer scoped-token"},
		"oidc bearer":     {"Authorization": "Bearer oidc-token"},
		"browser session": {"Cookie": "eshu_session=sess_123"},
		"host-prefixed":   {"Cookie": "__Host-eshu_session=secure"},
	} {
		before := core.hits
		rec := serve(headers)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("%s: %d %q with core hits %d->%d, want fail-closed 401 with 0 core hits", name, rec.Code, rec.Body.String(), before, core.hits)
		}
	}
	for name, headers := range map[string]map[string]string{
		"junk cookie":     {"Cookie": "tracking=abc"},
		"credential-less": {},
	} {
		before := core.hits
		rec := serve(headers)
		if rec.Code != http.StatusUnauthorized || core.hits != before {
			t.Errorf("%s: %d with core hits %d->%d, want the standing 401 and no core contact", name, rec.Code, before, core.hits)
		}
	}
	if got := library.callCount(); got != 0 {
		t.Errorf("library calls = %d, want 0: the gate judges before any terminal", got)
	}
}

// TestImpactBlastOnUsesNoDefaultClient pins the full runtime
// zero-core claim on the real library serve, with a store span
// as the local-compute evidence. Not parallel: it swaps
// http.DefaultTransport.
func TestImpactBlastOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := impactBlastMux(t, nil, testQueryRunner(t, &fakeGraphSessions{}))
	_, handler, core := impactBlastServer(t, library)

	recorder := &storespans.RecordingStoreSpans{}
	req := authedRequest(http.MethodPost, impactBlastRadiusPath)
	req.Body = io.NopCloser(strings.NewReader(blastRepositoryBody))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("serve = %d %q, want the local handler 200", rec.Code, rec.Body.String())
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	spans := recorder.Snapshot()
	found := false
	for _, span := range spans {
		if span.Name == graphread.ImpactSpanName && span.System == storespans.StoreSystemNeo4j {
			found = true
		}
	}
	if !found {
		t.Errorf("store spans = %v, want at least one %s neo4j span", spans, graphread.ImpactSpanName)
	}
}

// TestZeroCore_ImpactBlastRadiusClaim is the static half of the
// pilot's zero-core claim: the flag-ON blast-radius closure
// reaches no core sink for the shared-key class. Foreign
// credential classes keep their documented relay through the
// wave gate and are not claimed.
func TestZeroCore_ImpactBlastRadiusClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/impact/blast-radius", Handler: "Server.serveImpactBlastRadiusLocal", Credential: "shared-key"},
	})
}

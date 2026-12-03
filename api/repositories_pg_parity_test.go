// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Repositories L1 PG differential parity (epic #69, repositories
// wave, census docs/decisions/repositories-census.md L1): each
// flipped route's flag-ON answer must be byte-identical to the
// pinned coreserve library mux served standalone and to the
// flag-OFF answer relayed from a core origin running that same
// mux. The muxes run over the canned PG seed and the shaped
// graph, so verdicts (retiring/retired/not_selected/current/
// unknown), selector reads (catalog, graph, 404 no-match, 409
// ambiguous), annotation labels, and list projections exercise
// the pin's real handler paths on both legs. Clock fields the
// handlers stamp per request (freshness as_of and the truth
// observed_at) are normalized before the byte compare and
// asserted live separately; every other byte compares exactly,
// including both Accept shapes, trailing-slash twins, and the
// v1 alias. Dead-DB, failure-injection, and readiness shapes
// live in the zero suite. Scoped-class denial shapes are proven
// by ON-relay vs OFF-relay equality.

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// repositoriesParityInput is one differential row: a GET target
// plus the negotiated shape.
type repositoriesParityInput struct {
	name   string
	target string
	accept string
}

// serveRepositoriesIdentical issues one shared-key GET with a
// pinned correlation ID for byte comparison.
func serveRepositoriesIdentical(handler http.Handler, target, accept string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodGet, target)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// repositoriesClockNormalize rewrites the two request-clock
// fields before the byte compare: the freshness data as_of and
// the truth freshness observed_at. Both stamp the serving
// instant at second precision, so two legs can straddle a
// second; the canned snapshot fields stay fixed and compare
// exactly. TestRepositoriesL1FreshnessClockIsLive proves the
// normalized fields are real timestamps on the local leg.
var repositoriesAsOfPattern = regexp.MustCompile(`"as_of":"[^"]*"`)

func repositoriesClockNormalize(body string) string {
	body = repositoriesAsOfPattern.ReplaceAllString(body, `"as_of":"NORMALIZED"`)
	today := time.Now().UTC().Format("2006-01-02")
	return strings.ReplaceAll(body, `"observed_at":"`+today, `"observed_at":"NORMALIZED`)
}

// repositoriesL1Server builds a dest server with the lane ON
// and graph-ready over library, a live stub core, and a
// counting transport.
func repositoriesL1Server(t *testing.T, library http.Handler, dbReady bool) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithRepositoriesCompute(true).WithRepositoriesLibrary(library).
		WithRepositoriesGraphReady(true).WithRepositoriesDBReady(dbReady)
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// runRepositoriesDualDifferential runs both byte-parity legs for
// one flipped route: ON vs the standalone seeded mux, and OFF
// forward vs ON through a core origin running the same mux.
func runRepositoriesDualDifferential(t *testing.T, route string, inputs []repositoriesParityInput) {
	t.Helper()

	library := repositoriesSeededMux(t, repositoriesL1Seed())
	srv, handler, core, counter := repositoriesL1Server(t, library, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)
	for _, in := range inputs {
		want := serveRepositoriesIdentical(standalone, in.target, in.accept)
		got := serveRepositoriesIdentical(handler, in.target, in.accept)
		assertRepositoriesParity(t, route+"/"+in.name, got, want)
	}
	if core.hits != 0 {
		t.Errorf("%s: core hits = %d, want 0", route, core.hits)
	}
	counter.AssertZero(t, "repositories l1 "+route+" parity")

	// The OFF leg must prove it forwarded, not just match bytes:
	// the core origin is a second mux instance behind a counting
	// wrapper, so a stuck-ON switch (both legs served locally)
	// cannot pass — the OFF leg increments the core count, the ON
	// leg must not.
	coreHits := &countingLibrary{body: "unused"}
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.calls.Add(1)
		library.ServeHTTP(w, r)
	})
	coreServer := newLingerServer(t, coreOrigin)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(coreServer.URL, skeletonTestKey).
		WithRepositoriesLibrary(library).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)
	for _, in := range inputs {
		fwd.WithRepositoriesCompute(false)
		before := coreHits.callCount()
		want := serveRepositoriesIdentical(fwdHandler, in.target, in.accept)
		if got := coreHits.callCount(); got != before+1 {
			t.Errorf("%s/%s: OFF leg core-origin hits %d -> %d, want exactly one forward", route, in.name, before, got)
		}
		fwd.WithRepositoriesCompute(true)
		got := serveRepositoriesIdentical(fwdHandler, in.target, in.accept)
		if hits := coreHits.callCount(); hits != before+1 {
			t.Errorf("%s/%s: ON leg core-origin hits %d -> %d, want no core contact", route, in.name, before+1, hits)
		}
		assertRepositoriesParity(t, route+"/off-forward/"+in.name, got, want)
	}
}

// assertRepositoriesParity compares status, headers, and body
// after clock normalization.
func assertRepositoriesParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	normGot, normWant := repositoriesClockNormalize(got.Body.String()), repositoriesClockNormalize(want.Body.String())
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", name, got.Code, want.Code)
	}
	if normGot != normWant {
		t.Errorf("%s: body differs\ngot  %q\nwant %q", name, normGot, normWant)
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

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// repositoriesL1ListInputs is the #257 corpus: default and
// explicit projections in both Accepts, the closed-projection
// and name-bound 400s, paging, trailing-slash and v1 spellings,
// the d4SlashSkip twins riding the flipped list subtree, and
// the flipped-subtree garbage spellings the local lane 404s
// exactly as the core forward does.
var repositoriesL1ListInputs = []repositoriesParityInput{
	{"default full page", "/api/v0/repositories", ""},
	{"default envelope", "/api/v0/repositories", EnvelopeMIME},
	{"full explicit", "/api/v0/repositories?projection=full", ""},
	{"compact", "/api/v0/repositories?projection=compact", ""},
	{"compact envelope", "/api/v0/repositories?projection=compact", EnvelopeMIME},
	{"bad projection", "/api/v0/repositories?projection=banana", ""},
	{"overlong name", "/api/v0/repositories?name=" + strings.Repeat("n", 201), ""},
	{"name filter", "/api/v0/repositories?name=svc", ""},
	{"name filter slug", "/api/v0/repositories?name=billing", ""},
	{"empty name filter", "/api/v0/repositories?name=%20", ""},
	{"limit probe", "/api/v0/repositories?limit=2", ""},
	{"offset page", "/api/v0/repositories?limit=2&offset=4", ""},
	{"past end page", "/api/v0/repositories?limit=2&offset=40", ""},
	{"trailing slash", "/api/v0/repositories/", ""},
	{"trailing slash envelope", "/api/v0/repositories/", EnvelopeMIME},
	{"v1 alias", "/api/v1/repositories", ""},
	{"v1 trailing slash", "/api/v1/repositories/", ""},
	{"slash-skip twin by-language", "/api/v0/repositories/by-language/", ""},
	{"slash-skip twin language-inventory", "/api/v0/repositories/language-inventory/", ""},
	{"garbage subpath", "/api/v0/repositories/garbage", ""},
	{"bogus leg", "/api/v0/repositories/repo-current/bogusleg", ""},
	{"deep by-language", "/api/v0/repositories/by-language/extra/deep", ""},
	{"deep freshness", "/api/v0/repositories/repo-current/freshness/extra", ""},
}

// repositoriesL1FreshnessInputs is the #264 corpus: the verdict
// vocabulary (current, not_selected, retiring, retired,
// unknown), expected_commit gating, catalog and graph selector
// reads, the 404 no-match and 409 ambiguous shapes, Accepts,
// and the spelling twins.
var repositoriesL1FreshnessInputs = []repositoriesParityInput{
	{"current", "/api/v0/repositories/repo-current/freshness", ""},
	{"current envelope", "/api/v0/repositories/repo-current/freshness", EnvelopeMIME},
	{"not selected", "/api/v0/repositories/repo-notselected/freshness", ""},
	{"not selected envelope", "/api/v0/repositories/repo-notselected/freshness", EnvelopeMIME},
	{"retiring", "/api/v0/repositories/repo-retiring/freshness", ""},
	{"retired", "/api/v0/repositories/repo-retired/freshness", ""},
	{"unknown", "/api/v0/repositories/repo-unknown/freshness", ""},
	{"behind", "/api/v0/repositories/repo-current/freshness?expected_commit=zzz", ""},
	{"expected match", "/api/v0/repositories/repo-current/freshness?expected_commit=abc123", ""},
	{"expected blank", "/api/v0/repositories/repo-current/freshness?expected_commit=%20", ""},
	{"catalog selector", "/api/v0/repositories/payments/freshness", ""},
	{"catalog selector envelope", "/api/v0/repositories/payments/freshness", EnvelopeMIME},
	{"graph selector", "/api/v0/repositories/billing-svc/freshness", ""},
	{"unknown selector", "/api/v0/repositories/no-such-repo/freshness", ""},
	{"unknown selector envelope", "/api/v0/repositories/no-such-repo/freshness", EnvelopeMIME},
	{"ambiguous selector", "/api/v0/repositories/ambig/freshness", ""},
	{"ambiguous selector envelope", "/api/v0/repositories/ambig/freshness", EnvelopeMIME},
	{"trailing slash", "/api/v0/repositories/repo-current/freshness/", ""},
	{"v1 alias", "/api/v1/repositories/repo-current/freshness", ""},
	{"v1 trailing slash", "/api/v1/repositories/repo-current/freshness/", ""},
}

func TestRepositoriesL1ListParity(t *testing.T) {
	t.Parallel()
	runRepositoriesDualDifferential(t, "repositories-list", repositoriesL1ListInputs)
	rec := serveRepositoriesIdentical(mustRepositoriesL1Handler(t), "/api/v0/repositories", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("valid list = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"total":`, `"projection":"full"`, `"selection"`, `"index_state"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("valid list body lacks %s: %.200q", want, rec.Body.String())
		}
	}
	rec = serveRepositoriesIdentical(mustRepositoriesL1Handler(t), "/api/v0/repositories?projection=compact", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("valid compact list = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"selection"`) {
		t.Errorf("compact list carries a selection block: %.200q", rec.Body.String())
	}
	for _, want := range []string{`"projection":"compact"`, `"index_state":"retiring"`, `"index_state":"retired"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("compact list body lacks %s: %.300q", want, rec.Body.String())
		}
	}
}

// mustRepositoriesL1Handler builds a fresh flag-ON db-ready dest
// server over the shaped seed for validity spot checks.
func mustRepositoriesL1Handler(t *testing.T) http.Handler {
	t.Helper()
	_, handler, _, _ := repositoriesL1Server(t, repositoriesSeededMux(t, repositoriesL1Seed()), true)
	return handler
}

func TestRepositoriesL1FreshnessParity(t *testing.T) {
	t.Parallel()
	runRepositoriesDualDifferential(t, "repositories-freshness", repositoriesL1FreshnessInputs)
	for _, tc := range []struct {
		target  string
		verdict string
	}{
		{"/api/v0/repositories/repo-current/freshness", `"verdict":"current"`},
		{"/api/v0/repositories/repo-notselected/freshness", `"verdict":"not_selected"`},
		{"/api/v0/repositories/repo-retiring/freshness", `"verdict":"retiring"`},
		{"/api/v0/repositories/repo-retired/freshness", `"verdict":"retired"`},
		{"/api/v0/repositories/repo-unknown/freshness", `"verdict":"unknown"`},
		{"/api/v0/repositories/repo-current/freshness?expected_commit=zzz", `"verdict":"behind"`},
	} {
		rec := serveRepositoriesIdentical(mustRepositoriesL1Handler(t), tc.target, "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s = %d %q, want the handler 200", tc.target, rec.Code, rec.Body.String())
			continue
		}
		if !strings.Contains(rec.Body.String(), tc.verdict) {
			t.Errorf("%s body lacks %s: %.300q", tc.target, tc.verdict, rec.Body.String())
		}
	}
	rec := serveRepositoriesIdentical(mustRepositoriesL1Handler(t), "/api/v0/repositories/repo-retiring/freshness", "")
	if !strings.Contains(rec.Body.String(), `"retirement":{"retirement_id":"ret-1"`) {
		t.Errorf("retiring body lacks its tombstone block: %.300q", rec.Body.String())
	}
	rec = serveRepositoriesIdentical(mustRepositoriesL1Handler(t), "/api/v0/repositories/repo-notselected/freshness", "")
	if !strings.Contains(rec.Body.String(), `"reason":"rule_excluded"`) {
		t.Errorf("not_selected body lacks its exclusion reason: %.300q", rec.Body.String())
	}
	rec = serveRepositoriesIdentical(mustRepositoriesL1Handler(t), "/api/v0/repositories/no-such-repo/freshness", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown selector = %d %q, want the 404 no-match shape", rec.Code, rec.Body.String())
	}
	rec = serveRepositoriesIdentical(mustRepositoriesL1Handler(t), "/api/v0/repositories/ambig/freshness", "")
	if rec.Code != http.StatusConflict {
		t.Errorf("ambiguous selector = %d %q, want the 409 shape", rec.Code, rec.Body.String())
	}
}

// TestRepositoriesL1FreshnessClockIsLive proves the normalized
// clock fields are real request timestamps on the local leg,
// not canned parity constants.
func TestRepositoriesL1FreshnessClockIsLive(t *testing.T) {
	t.Parallel()
	before := time.Now().UTC().Truncate(time.Second)
	rec := serveRepositoriesIdentical(mustRepositoriesL1Handler(t), "/api/v0/repositories/repo-current/freshness", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("freshness = %d %q, want 200", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	start := strings.Index(body, `"as_of":"`)
	if start < 0 {
		t.Fatalf("freshness body lacks as_of: %.200q", body)
	}
	rest := body[start+len(`"as_of":"`):]
	end := strings.Index(rest, `"`)
	if end < 0 {
		t.Fatalf("freshness as_of unterminated: %.200q", body)
	}
	asOf, err := time.Parse(time.RFC3339, rest[:end])
	if err != nil {
		t.Fatalf("as_of %q does not parse as RFC3339: %v", rest[:end], err)
	}
	if asOf.Before(before.Add(-2*time.Minute)) || asOf.After(time.Now().UTC().Add(2*time.Minute)) {
		t.Errorf("as_of %v is not the request instant (test started %v)", asOf, before)
	}
}

// repositoriesCountingMux wraps the dest library and counts
// entrances, proving the gate judges before any terminal.
type repositoriesCountingMux struct {
	http.Handler
	calls atomic.Int64
}

func (m *repositoriesCountingMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.calls.Add(1)
	m.Handler.ServeHTTP(w, r)
}

// TestRepositoriesL1ScopedRelayEquality pins the denial leg: a
// foreign-class caller relays in both flag states, so ON and OFF
// answers are core's bytes identically, and the library is never
// touched by the gate.
func TestRepositoriesL1ScopedRelayEquality(t *testing.T) {
	t.Parallel()

	library := &repositoriesCountingMux{Handler: repositoriesSeededMux(t, repositoriesL1Seed())}
	coreServer := newLingerServer(t, library.Handler)
	t.Cleanup(coreServer.Close)
	srv := NewServer(coreServer.URL, skeletonTestKey).
		WithRepositoriesLibrary(library).WithRepositoriesGraphReady(true).WithRepositoriesDBReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	serve := func(target, class string) *httptest.ResponseRecorder {
		req := authedRequest(http.MethodGet, target)
		// Mirror the D4 gate contract (api/d4_terminate.go): a
		// non-key Bearer is the foreign class, a session cookie
		// without a Bearer is the browser-session class, junk
		// cookies fall through to the standing 401.
		switch class {
		case "scoped bearer", "oidc bearer":
			req.Header.Set("Authorization", "Bearer [REDACTED]")
		case "browser session", "host-prefixed":
			req.Header.Del("Authorization")
		case "junk cookie":
			req.Header.Del("Authorization")
			req.Header.Set("Cookie", "tracking=abc")
		case "credential-less":
			req.Header.Del("Authorization")
		}
		if class == "host-prefixed" {
			req.Header.Set("Cookie", "__Host-eshu_session=secure")
		}
		if class == "browser session" {
			req.Header.Set("Cookie", "eshu_session=sess_123")
		}
		req.Header.Set(correlationHeader, "parity-correlation")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	targets := []string{
		"/api/v0/repositories",
		"/api/v0/repositories/repo-current/freshness",
	}
	for _, target := range targets {
		for _, name := range []string{"scoped bearer", "oidc bearer", "browser session", "host-prefixed"} {
			srv.WithRepositoriesCompute(false)
			want := serve(target, name)
			srv.WithRepositoriesCompute(true)
			got := serve(target, name)
			assertRepositoriesParity(t, target+"/scoped-relay/"+name, got, want)
		}
		for _, name := range []string{"junk cookie", "credential-less"} {
			srv.WithRepositoriesCompute(false)
			wantOff := serve(target, name)
			srv.WithRepositoriesCompute(true)
			gotOn := serve(target, name)
			assertRepositoriesParity(t, target+"/deny/"+name, gotOn, wantOff)
			if gotOn.Code != http.StatusUnauthorized {
				t.Errorf("%s %s: ON = %d, want the standing dest 401", target, name, gotOn.Code)
			}
		}
	}
	if got := library.calls.Load(); got != 0 {
		t.Errorf("library calls = %d, want 0: the gate judges before any terminal", got)
	}
}

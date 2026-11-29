// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/credresolver"
)

// Auth-G2 L1 (eshu-hq/eshu-api#514): the three session/self reads
// (#183 GET browser-session, #194 GET sessions, #190 GET profile) and
// their trailing-slash twins ride one seam in the d8 loop. Flag off they
// keep the d8 lane exactly; flag on they bypass d8Gate and the N3 front
// and serve the pinned library mux verbatim, or the G1 local 503 when no
// library mux is wired.

// g2Probe is one G2 request spelling.
type g2Probe struct {
	method, path, family string
}

// g2Probes lists every G2 spelling: the three exact paths and their
// trailing-slash twins.
func g2Probes() []g2Probe {
	var out []g2Probe
	for _, p := range []struct{ path, family string }{
		{"/api/v0/auth/browser-session", "browser_session"},
		{"/api/v0/auth/sessions", "session_list"},
		{"/api/v0/auth/profile", "profile"},
	} {
		out = append(out, g2Probe{http.MethodGet, p.path, p.family}, g2Probe{http.MethodGet, p.path + "/", p.family})
	}
	return out
}

// g2Credential sets one credential class on a request.
type g2Credential struct {
	name  string
	apply func(*http.Request)
}

func g2Credentials() []g2Credential {
	return []g2Credential{
		{"none", func(*http.Request) {}},
		{"shared_key", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+skeletonTestKey) }},
		{"scoped_bearer", func(r *http.Request) { r.Header.Set("Authorization", "Bearer esk_scoped_probe") }},
		{"session_cookie", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "cookie-probe"}) }},
		{"junk_cookie", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "other", Value: "x"}) }},
		{"basic_scheme", func(r *http.Request) { r.Header.Set("Authorization", "Basic Zm9vOmJhcg==") }},
	}
}

// countingCore is a core origin that counts every request it receives.
type countingCore struct {
	srv   *httptest.Server
	calls atomic.Int64
}

func newCountingCore(t *testing.T) *countingCore {
	t.Helper()
	c := &countingCore{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		c.calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte(`{"core":"answered"}`))
	}))
	t.Cleanup(c.srv.Close)
	return c
}

// recordingLibrary stands in for the library mux: it records every path
// it served and answers fixed, deliberately non-canonical bytes so any
// re-encoding by the lane shows up.
type recordingLibrary struct {
	mu    sync.Mutex
	paths []string
}

const g2LibraryBody = "{\"z\":1,  \"a\":\"<raw>\"}\n\n"

func (l *recordingLibrary) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	l.paths = append(l.paths, r.Method+" "+r.URL.Path)
	l.mu.Unlock()
	w.Header().Set("Content-Type", "application/x-library")
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Add("X-Library", "one")
	w.Header().Add("X-Library", "two")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(g2LibraryBody))
}

func (l *recordingLibrary) served() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.paths...)
}

// g2Serve runs one request through the full production handler chain.
func g2Serve(srv *Server, method, path string, cred func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Correlation-ID", "corr-g2")
	cred(req)
	rec := httptest.NewRecorder()
	srv.Handler("").ServeHTTP(rec, req)
	return rec
}

// g2HeadersSansDate renders h, sorted by key, without the relayed core
// Date header, which moves with the wall clock between two requests.
func g2HeadersSansDate(h http.Header) string {
	c := h.Clone()
	c.Del("Date")
	return fmt.Sprint(c)
}

// TestAuthG2RouteTableIsTheThreeReads pins the wave table to exactly the
// three G2 patterns, each also a d8 gated route (the seam lives there).
func TestAuthG2RouteTableIsTheThreeReads(t *testing.T) {
	got, ok := authG2RouteTable().([]string)
	if !ok {
		t.Fatalf("authG2RouteTable() = %T, want []string", authG2RouteTable())
	}
	want := []string{"GET /api/v0/auth/browser-session", "GET /api/v0/auth/sessions", "GET /api/v0/auth/profile"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("authG2RouteTable() = %v, want %v", got, want)
	}
	gated := map[string]bool{}
	for _, r := range d8GatedRoutes {
		gated[r] = true
	}
	for _, r := range got {
		if !gated[r] {
			t.Errorf("G2 route %q is not a d8 gated route; the seam would never see it", r)
		}
	}
}

// TestAuthG2FlagOffKeepsTheD8Lane pins the dark default: with the flag
// off and a library attached, every G2 spelling and credential class
// answers exactly as a server without the library does, and the library
// never runs.
func TestAuthG2FlagOffKeepsTheD8Lane(t *testing.T) {
	core := newCountingCore(t)
	lib := &recordingLibrary{}
	withLib := NewServer(core.srv.URL, skeletonTestKey).WithAuthG2Library(lib)
	plain := NewServer(core.srv.URL, skeletonTestKey)
	for _, p := range g2Probes() {
		for _, c := range g2Credentials() {
			got := g2Serve(withLib, p.method, p.path, c.apply)
			want := g2Serve(plain, p.method, p.path, c.apply)
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Errorf("%s %s [%s] flag off = %d %q, want the d8 lane %d %q",
					p.method, p.path, c.name, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			if g, w := g2HeadersSansDate(got.Header()), g2HeadersSansDate(want.Header()); g != w {
				t.Errorf("%s %s [%s] flag off headers = %s, want the d8 lane %s", p.method, p.path, c.name, g, w)
			}
		}
	}
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("library served %v with the flag off, want nothing", served)
	}
	if core.calls.Load() == 0 {
		t.Fatal("positive control: the flag-off d8 lane never reached core; the core detector is broken")
	}
}

// TestAuthG2FlagOnUnconfiguredAnswersG1Local503 pins the fail-closed
// unconfigured lane: flag on with no library mux answers the G1 local
// 503 bytes (the providers lane with no store) for every spelling and
// credential class, with zero core calls.
func TestAuthG2FlagOnUnconfiguredAnswersG1Local503(t *testing.T) {
	core := newCountingCore(t)
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true)
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	if g1.Code != http.StatusServiceUnavailable {
		t.Fatalf("G1 reference = %d, want 503", g1.Code)
	}
	for _, p := range g2Probes() {
		for _, c := range g2Credentials() {
			got := g2Serve(srv, p.method, p.path, c.apply)
			if got.Code != http.StatusServiceUnavailable || got.Body.String() != g1.Body.String() {
				t.Errorf("%s %s [%s] = %d %q, want the G1 local 503 %q", p.method, p.path, c.name, got.Code, got.Body.String(), g1.Body.String())
			}
			if got.Header().Get("Retry-After") != "" {
				t.Errorf("%s %s [%s] carries Retry-After; the local 503 is permanent", p.method, p.path, c.name)
			}
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG2FlagOnNilCoreAnswersG1NilCore503 mirrors the G1 nil-core leg.
func TestAuthG2FlagOnNilCoreAnswersG1NilCore503(t *testing.T) {
	srv := NewServer("", skeletonTestKey).WithAuthCompute(true).WithAuthG2Library(&recordingLibrary{})
	g1 := g2Serve(srv, http.MethodGet, "/api/v0/auth/providers", func(*http.Request) {})
	for _, p := range g2Probes() {
		got := g2Serve(srv, p.method, p.path, func(*http.Request) {})
		if got.Code != http.StatusServiceUnavailable || got.Body.String() != g1.Body.String() {
			t.Errorf("%s %s = %d %q, want the G1 nil-core 503 %q", p.method, p.path, got.Code, got.Body.String(), g1.Body.String())
		}
	}
}

// TestAuthG2FlagOnServesLibraryVerbatim pins the mount: every spelling
// and credential class reaches the library (d8Gate bypassed, so even a
// credential-less request does), its status, headers, and bytes come
// back unmodified, and core is never contacted.
func TestAuthG2FlagOnServesLibraryVerbatim(t *testing.T) {
	core := newCountingCore(t)
	lib := &recordingLibrary{}
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithAuthG2Library(lib)
	want := 0
	for _, p := range g2Probes() {
		for _, c := range g2Credentials() {
			want++
			got := g2Serve(srv, p.method, p.path, c.apply)
			if got.Code != http.StatusAccepted || got.Body.String() != g2LibraryBody {
				t.Errorf("%s %s [%s] = %d %q, want the library 202 bytes", p.method, p.path, c.name, got.Code, got.Body.String())
			}
			h := got.Header()
			if h.Get("Content-Type") != "application/x-library" || h.Get("Cache-Control") != "no-store, private" ||
				strings.Join(h.Values("X-Library"), ",") != "one,two" {
				t.Errorf("%s %s [%s] headers = %v, want the library headers verbatim", p.method, p.path, c.name, h)
			}
		}
	}
	if served := lib.served(); len(served) != want {
		t.Fatalf("library served %d requests, want %d", len(served), want)
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG2FlagOnBypassesTheN3Front pins that the unified credential
// front never judges a G2 request with the flag on: an enabled resolver
// would 401 a junk cookie, but the library still answers.
func TestAuthG2FlagOnBypassesTheN3Front(t *testing.T) {
	core := newCountingCore(t)
	lib := &recordingLibrary{}
	res := credresolver.New(skeletonTestKey, nil)
	res.Enabled = true
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithAuthG2Library(lib).WithCredentialResolver(res)
	for _, p := range g2Probes() {
		got := g2Serve(srv, p.method, p.path, func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "junk"})
		})
		if got.Code != http.StatusAccepted {
			t.Errorf("%s %s with the N3 front on = %d, want the library 202", p.method, p.path, got.Code)
		}
	}
	if n := core.calls.Load(); n != 0 {
		t.Fatalf("core calls = %d, want 0", n)
	}
}

// TestAuthG2FlagOnMountsNoOtherRoute pins the mount scope: with the flag
// on, the other d8 routes (including the browser-session writes on the
// same path) and an unrelated library route never reach the library.
func TestAuthG2FlagOnMountsNoOtherRoute(t *testing.T) {
	core := newCountingCore(t)
	lib := &recordingLibrary{}
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithAuthG2Library(lib)
	key := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+skeletonTestKey) }
	for _, route := range append(append([]string(nil), d8Routes...), "GET /api/v0/auth/local/api-tokens", "GET /api/v0/repositories") {
		if authG2RouteSet[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		path = routeTableWildcard.ReplaceAllString(path, "p")
		g2Serve(srv, method, path, key)
	}
	if served := lib.served(); len(served) != 0 {
		t.Fatalf("library served non-G2 routes %v, want none", served)
	}
}

// TestAuthG2FlagOnFilesLocalOutcomes pins the dispatch signal: a library
// answer files local_ok (or local_503 / local_retryable_503 when the
// library itself answers 503), the unconfigured lane files local_503, and
// no core latency is ever recorded.
func TestAuthG2FlagOnFilesLocalOutcomes(t *testing.T) {
	core := newCountingCore(t)
	tel := NewTelemetry(discardLogger())
	srv := NewServer(core.srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).WithAuthG2Library(&recordingLibrary{})
	g2Serve(srv, http.MethodGet, "/api/v0/auth/profile", func(*http.Request) {})
	lib503 := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	srv.WithAuthG2Library(lib503)
	g2Serve(srv, http.MethodGet, "/api/v0/auth/profile", func(*http.Request) {})
	srv.WithAuthG2Library(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	g2Serve(srv, http.MethodGet, "/api/v0/auth/profile", func(*http.Request) {})
	srv.WithAuthG2Library(nil)
	g2Serve(srv, http.MethodGet, "/api/v0/auth/profile", func(*http.Request) {})
	native := tel.snapshot().dispatches["profile"]["native"]
	for outcome, want := range map[string]uint64{outcomeLocalOK: 1, outcomeLocalRetryable: 1, outcomeLocal503: 2} {
		if got := native[outcome]; got != want {
			t.Errorf("dispatches[profile][native][%s] = %d, want %d (all: %v)", outcome, got, want, native)
		}
	}
	for outcome := range native {
		if strings.HasPrefix(outcome, "core") {
			t.Errorf("flag-on lane filed core outcome %q", outcome)
		}
	}
}

// TestAuthG2RequestLogRetryAfterIsTruthful pins the request log line: a
// library 503 with Retry-After logs outcome local_retryable_503 beside
// retry_after=true, a bare library 503 logs local_503 beside
// retry_after=false, and the library bytes are unchanged either way.
func TestAuthG2RequestLogRetryAfterIsTruthful(t *testing.T) {
	cases := []struct {
		name, retryAfter, outcome string
		wantRetry                 bool
	}{
		{name: "retryable", retryAfter: "1", outcome: outcomeLocalRetryable, wantRetry: true},
		{name: "bare", outcome: outcomeLocal503},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
			lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(g2LibraryBody))
			})
			srv := NewServer(newCountingCore(t).srv.URL, skeletonTestKey).WithAuthCompute(true).WithTelemetry(tel).WithAuthG2Library(lib)
			rec := g2Serve(srv, http.MethodGet, "/api/v0/auth/profile", func(*http.Request) {})
			if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != g2LibraryBody || rec.Header().Get("Retry-After") != tc.retryAfter {
				t.Fatalf("answer = %d %q Retry-After %q, want the library bytes", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
			}
			var line map[string]any
			for _, raw := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
				var m map[string]any
				if json.Unmarshal([]byte(raw), &m) == nil && m["msg"] == "api request" {
					line = m
				}
			}
			if line == nil {
				t.Fatalf("no api request line in %s", logs.String())
			}
			if line["outcome"] != tc.outcome || line["retry_after"] != tc.wantRetry {
				t.Fatalf("request log outcome=%v retry_after=%v, want %s and %v", line["outcome"], line["retry_after"], tc.outcome, tc.wantRetry)
			}
		})
	}
}

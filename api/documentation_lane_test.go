// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Documentation lane seam (eshu-hq/eshu-api#213–#218): the documentation
// case of d4FamilyTerminal hands exactly the six documentation entries,
// and so the ten patterns routes() registers for them (six routes plus
// four slash twins), to their flag switches; every other D4 entry keeps
// its own terminal and serveD4Terminated stays the plain forward; flag
// OFF forwards byte for byte; flag ON with the lane not ready answers
// the local 503 and never relays; the dispatch outcomes land under the
// documentation family.

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// TestDocumentationSelectorClaimsExactlyTheSixRoutes pins the selector
// over the D4 wave table: the six documentation entries, and nothing
// else, reach the documentation selector; the findings selector
// claims them too (one shared lane) and still no W8a or IaC entry.
func TestDocumentationSelectorClaimsExactlyTheSixRoutes(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	flipped := map[string]bool{}
	for _, p := range documentationFlippedPatterns {
		flipped[p] = true
	}
	claimed := 0
	for _, entry := range d4Wave {
		got := srv.documentationTerminal(entry.Path) != nil
		if got != flipped[entry.Path] {
			t.Errorf("%s %s: documentation selector claims = %v, want %v", entry.Method, entry.Path, got, flipped[entry.Path])
		}
		if got {
			claimed++
			if entry.Family != "documentation" || entry.Method != http.MethodGet {
				t.Errorf("%s %s: claimed entry is family %q, want a documentation GET", entry.Method, entry.Path, entry.Family)
			}
			if srv.findingsTerminal(entry.Path) == nil {
				t.Errorf("%s: the shared findings selector must claim the documentation route", entry.Path)
			}
		}
	}
	if claimed != len(documentationFlippedPatterns) {
		t.Fatalf("documentation selector claimed %d D4 entries, want %d", claimed, len(documentationFlippedPatterns))
	}
	for _, entry := range w8aWave {
		if srv.documentationTerminal(entry.Path) != nil {
			t.Errorf("W8a entry %s claimed by the documentation selector", entry.Path)
		}
	}
}

// documentationSamplePath fills each {wildcard} of a wave path.
func documentationSamplePath(path string) string {
	var b strings.Builder
	for {
		open := strings.IndexByte(path, '{')
		if open < 0 {
			b.WriteString(path)
			return b.String()
		}
		end := strings.IndexByte(path[open:], '}')
		b.WriteString(path[:open] + "w1")
		path = path[open+end+1:]
	}
}

// TestDocumentationPatternsPinTheirTerminals pins, against the real
// routes() mux, every documentation pattern the router registers —
// each route and its slash twin, and the slash spellings the
// d4SlashSkip rule folds into the findings twin — to the flag switch
// d4FamilyTerminal picks for the wave entry that owns it; every other
// D4 entry gets no documentation switch.
func TestDocumentationPatternsPinTheirTerminals(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey)
	mux := srv.routes()
	pointer := func(h http.HandlerFunc) uintptr { return reflect.ValueOf(h).Pointer() }
	entries := map[string]d4Route{}
	for _, entry := range d4Wave {
		entries[entry.Method+" "+entry.Path] = entry
	}
	findings := pointer(srv.serveDocumentationFindingsRouted)
	facts := pointer(srv.serveDocumentationFactsRouted)
	want := map[string]struct {
		pattern  string
		terminal uintptr
	}{
		"/api/v0/documentation/evidence-packets/w1/freshness":  {"GET /api/v0/documentation/evidence-packets/{packet_id}/freshness", pointer(srv.serveDocumentationPacketFreshnessRouted)},
		"/api/v0/documentation/evidence-packets/w1/freshness/": {"GET /api/v0/documentation/evidence-packets/{packet_id}/freshness/", pointer(srv.serveDocumentationPacketFreshnessRouted)},
		"/api/v0/documentation/facts":                          {"GET /api/v0/documentation/facts", facts},
		"/api/v0/documentation/facts/":                         {"GET /api/v0/documentation/facts/", facts},
		"/api/v0/documentation/facts/extra":                    {"GET /api/v0/documentation/facts/", facts},
		"/api/v0/documentation/findings":                       {"GET /api/v0/documentation/findings", findings},
		"/api/v0/documentation/findings/":                      {"GET /api/v0/documentation/findings/", findings},
		"/api/v0/documentation/findings/count/":                {"GET /api/v0/documentation/findings/", findings},
		"/api/v0/documentation/findings/inventory/":            {"GET /api/v0/documentation/findings/", findings},
		"/api/v0/documentation/findings/a/b/c":                 {"GET /api/v0/documentation/findings/", findings},
		"/api/v0/documentation/findings/count":                 {"GET /api/v0/documentation/findings/count", pointer(srv.serveDocumentationFindingsCountRouted)},
		"/api/v0/documentation/findings/inventory":             {"GET /api/v0/documentation/findings/inventory", pointer(srv.serveDocumentationFindingsInventoryRouted)},
		"/api/v0/documentation/findings/w1/evidence-packet":    {"GET /api/v0/documentation/findings/{finding_id}/evidence-packet", pointer(srv.serveDocumentationFindingPacketRouted)},
		"/api/v0/documentation/findings/w1/evidence-packet/":   {"GET /api/v0/documentation/findings/{finding_id}/evidence-packet/", pointer(srv.serveDocumentationFindingPacketRouted)},
	}
	patterns := map[string]bool{}
	for path, w := range want {
		_, got := mux.Handler(httptest.NewRequest(http.MethodGet, path, nil))
		if got != w.pattern {
			t.Errorf("%s: router registered pattern %q, want %q", path, got, w.pattern)
			continue
		}
		patterns[got] = true
		// routes() registers one gated handler for an entry and its
		// slash twin when it has one, so a twin's terminal is its
		// entry's terminal (count and inventory have none; their slash
		// spellings resolve to the findings twin above).
		entry, ok := entries[strings.TrimSuffix(got, "/")]
		if !ok {
			t.Errorf("%s (%s): no D4 wave entry owns the pattern", path, got)
			continue
		}
		if routed := srv.d4FamilyTerminal(entry); pointer(routed) != w.terminal {
			t.Errorf("%s (%s): d4FamilyTerminal picks the wrong terminal", path, got)
		}
	}
	if len(patterns) != 10 {
		t.Errorf("pinned %d documentation patterns, want 10 (six routes, four slash twins)", len(patterns))
	}
	documentation := map[uintptr]bool{}
	for _, routed := range []http.HandlerFunc{
		srv.serveDocumentationPacketFreshnessRouted, srv.serveDocumentationFactsRouted,
		srv.serveDocumentationFindingsRouted, srv.serveDocumentationFindingsCountRouted,
		srv.serveDocumentationFindingsInventoryRouted, srv.serveDocumentationFindingPacketRouted,
	} {
		documentation[pointer(routed)] = true
	}
	others := 0
	for _, entry := range d4Wave {
		if entry.Family == "documentation" {
			continue
		}
		others++
		if documentation[pointer(srv.d4FamilyTerminal(entry))] {
			t.Errorf("%s %s (family %s): d4FamilyTerminal picks a documentation switch", entry.Method, entry.Path, entry.Family)
		}
	}
	if others == 0 {
		t.Fatal("no non-documentation D4 entry: the negative half is vacuous")
	}
}

// TestServeD4TerminatedIgnoresDocumentationPatterns pins that the
// documentation flip lives only in d4FamilyTerminal: serveD4Terminated
// is the plain core forward again, so a call reaching it directly with
// a documentation pattern, the documentation flag ON and a ready
// library still forwards once and never touches the library.
func TestServeD4TerminatedIgnoresDocumentationPatterns(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithFindingsFlags(FindingsFlags{Documentation: true}).
		WithFindingsLibrary(library).WithFindingsDBReady(true)
	for _, pattern := range []string{
		"GET /api/v0/documentation/findings",
		"GET /api/v0/documentation/findings/",
		"GET /api/v0/documentation/facts",
	} {
		req := authedRequest(http.MethodGet, strings.TrimPrefix(pattern, "GET "))
		req.Pattern = pattern
		before := core.hits
		rec := httptest.NewRecorder()
		srv.serveD4Terminated(rec, req)
		if core.hits != before+1 || rec.Body.String() != `{"relayed":true}` {
			t.Errorf("%s: %d %q with core hits %d->%d, want the plain forward", pattern, rec.Code, rec.Body.String(), before, core.hits)
		}
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestDocumentationSwitchLeavesOtherD4FamiliesForwarding pins that the
// documentation case of d4FamilyTerminal reaches no other D4 entry:
// with the documentation flag ON and a ready library, a shared-key
// call to every non-documentation D4 route — the repositories routes
// whose flag-OFF branch is serveD4Terminated included — still forwards
// to core exactly once and never touches the library.
func TestDocumentationSwitchLeavesOtherD4FamiliesForwarding(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithFindingsFlags(FindingsFlags{Documentation: true, SecretsIAM: true, IaC: true, IaCDead: true}).
		WithFindingsLibrary(library).WithFindingsDBReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	repositories := 0
	for _, entry := range d4Wave {
		if entry.Family == "documentation" {
			continue
		}
		if entry.Family == "repositories" {
			repositories++
		}
		path := documentationSamplePath(entry.Path)
		before := core.hits
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(entry.Method, path))
		if core.hits != before+1 || rec.Body.String() != `{"relayed":true}` {
			t.Errorf("%s %s (%s): %d %q with core hits %d->%d, want the untouched forward", entry.Method, path, entry.Family, rec.Code, rec.Body.String(), before, core.hits)
		}
	}
	if repositories == 0 {
		t.Fatal("no repositories entry exercised: the OFF-branch proof is vacuous")
	}
	if library.callCount() != 0 {
		t.Errorf("library calls = %d, want 0", library.callCount())
	}
}

// TestDocumentationFlagOffForwardsByteForByte is the flag-OFF control:
// a ready library attached and the documentation flag off (every other
// findings flag on), every route's shared-key call forwards to core exactly once with its path
// and query, and the library is never touched.
func TestDocumentationFlagOffForwardsByteForByte(t *testing.T) {
	t.Parallel()

	for _, target := range documentationRouteTargets {
		library := &countingLibrary{body: `{"local":true}`}
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		upstream := newLingerServer(t, core.handler())
		t.Cleanup(upstream.Close)
		srv := NewServer(upstream.URL, skeletonTestKey).
			WithFindingsFlags(FindingsFlags{SecretsIAM: true, IaC: true, IaCDead: true}).
			WithFindingsLibrary(library).WithFindingsDBReady(true)
		counter := InstallCoreCallCounter(srv)
		rec := httptest.NewRecorder()
		srv.Handler(DefaultV0Sunset).ServeHTTP(rec, authedRequest(http.MethodGet, target))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Errorf("%s: OFF = %d %q, want the core bytes", target, rec.Code, rec.Body.String())
		}
		if core.hits != 1 || counter.Calls() != 1 || library.callCount() != 0 {
			t.Errorf("%s: OFF core hits %d, counted %d, library %d; want 1, 1, 0", target, core.hits, counter.Calls(), library.callCount())
		}
		path, query, _ := strings.Cut(target, "?")
		if core.lastPath != path || core.lastQuery != query {
			t.Errorf("%s: forwarded %s?%s, want the caller's path and query", target, core.lastPath, core.lastQuery)
		}
	}
}

// TestDocumentationNotReadyNeverRelays pins flag ON with the lane not
// ready (no probed reader, or no library): every route and its slash
// spellings answer the local 503 with zero core contact and an
// untouched library.
func TestDocumentationNotReadyNeverRelays(t *testing.T) {
	t.Parallel()

	targets := append([]string{
		"/api/v0/documentation/facts/",
		"/api/v0/documentation/findings/",
		"/api/v0/documentation/findings/count/",
		"/api/v0/documentation/findings/inventory/",
	}, documentationRouteTargets...)
	for _, target := range targets {
		for name, build := range map[string]func() (http.Handler, *stubCore, *CoreCallCounter, *countingLibrary){
			"db not ready": func() (http.Handler, *stubCore, *CoreCallCounter, *countingLibrary) {
				library := &countingLibrary{body: `{"local":true}`}
				_, h, core, counter := documentationServer(t, library, false)
				return h, core, counter, library
			},
			"no library": func() (http.Handler, *stubCore, *CoreCallCounter, *countingLibrary) {
				_, h, core, counter := documentationServer(t, nil, true)
				return h, core, counter, &countingLibrary{}
			},
		} {
			handler, core, counter, library := build()
			rec := serveSecretsIAMIdentical(handler, target, "", nil)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "findings compute is not configured") {
				t.Errorf("%s %s = %d %q, want the not-configured 503", name, target, rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s %s: the not-configured 503 carries Retry-After, want none", name, target)
			}
			if core.hits != 0 || library.callCount() != 0 {
				t.Errorf("%s %s: core %d library %d, want 0 and 0", name, target, core.hits, library.callCount())
			}
			counter.AssertZero(t, "documentation "+name+" "+target)
		}
	}
}

// TestDocumentationDispatchOutcomes pins the dispatch outcomes the
// lane files through the real dispatch: local_ok, local_503,
// local_retryable_503, all on the native lane under the documentation
// family, and none on the relay lane.
func TestDocumentationDispatchOutcomes(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).
		WithFindingsFlags(FindingsFlags{Documentation: true}).WithFindingsDBReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	serve := func(library http.Handler) {
		srv.WithFindingsLibrary(library)
		handler.ServeHTTP(httptest.NewRecorder(), authedRequest(http.MethodGet, documentationRouteTargets[3]))
	}
	serve(&countingLibrary{body: `{"local":true}`})
	serve(retryableStatusLibrary{})
	serve(plainStatusLibrary{})
	serve(nil)
	rows := tel.snapshot().dispatches["documentation"][viaNative]
	for outcome, want := range map[string]uint64{outcomeLocalOK: 1, outcomeLocalRetryable: 1, outcomeLocal503: 2} {
		if got := rows[outcome]; got != want {
			t.Errorf("%s = %d, want %d (rows %v)", outcome, got, want, rows)
		}
	}
	if relay := tel.snapshot().dispatches["documentation"][viaRelay]; len(relay) != 0 {
		t.Errorf("relay rows = %v, want none for shared-key calls", relay)
	}
}

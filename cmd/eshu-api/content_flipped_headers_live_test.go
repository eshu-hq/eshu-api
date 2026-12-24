// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// Header and path-shape proofs for one flipped content route, run as
// subtests of TestContentFlippedRoutesLive. The core origin is the
// reference mux inside coreAPIChain, so the flag-off forward relays
// what a deployed core-api answers, Deprecation and Sunset included.

// contentSkewSunset is a valid RFC 1123 date different from
// api.DefaultV0Sunset: the core origin's date in the sunset-skew proof.
const contentSkewSunset = "Fri, 01 Jan 2027 00:00:00 GMT"

// contentSubtreePaths are spellings under route the wave's twin pattern
// routes to the lane but no core pattern serves.
func contentSubtreePaths(route string) []string {
	return []string{route + "/x", route + "/x/y"}
}

// contentV1Path is path's /api/v1/ alias spelling.
func contentV1Path(path string) string {
	return "/api/v1/" + strings.TrimPrefix(path, "/api/v0/")
}

// assertContentV0Deprecation fails unless answer carries exactly
// Deprecation: true and one non-empty Sunset (every /api/v0/ answer on
// both sides of the flag does).
func assertContentV0Deprecation(t *testing.T, side, path string, answer contentAnswer) {
	t.Helper()
	if d, s := answer.headers.Values("Deprecation"), answer.headers.Values("Sunset"); len(d) != 1 || d[0] != "true" || len(s) != 1 || s[0] == "" {
		t.Errorf("%s POST %s: Deprecation %q Sunset %q, want true and one non-empty date", side, path, d, s)
	}
}

// withoutDeprecation is answer with its Deprecation and Sunset headers
// removed.
func withoutDeprecation(answer contentAnswer) contentAnswer {
	answer.headers = answer.headers.Clone()
	answer.headers.Del("Deprecation")
	answer.headers.Del("Sunset")
	return answer
}

// assertContentSubtreeParity pins the subtree spellings under P8 zero-relay
// semantics: contentLocalTerminal rejects non-exact subtree paths with core's
// standard 404 before checking whether the library is configured, so bare,
// unconfigured (noDSN), and configured servers all answer local 404 matching
// the reference chain with zero core and zero library contact.
func assertContentSubtreeParity(t *testing.T, bare, off, on *contentDest, reference http.Handler, c contentOpCorpus) {
	t.Helper()
	body := c.cases[0].body
	refChain := coreAPIChain(reference, api.DefaultV0Sunset)
	for _, path := range contentSubtreePaths(c.route) {
		want, bareCore, bareLibrary := bare.serve(contentLivePost(path, body))
		gotOff, offCore, offLibrary := off.serve(contentLivePost(path, body))
		gotOn, onCore, onLibrary := on.serve(contentLivePost(path, body))
		refWant := contentAnswerOf(serveContentLive(refChain, contentLivePost(path, body)))
		if bareCore != 0 || bareLibrary != 0 || want.status != http.StatusNotFound || want.body != "404 page not found\n" {
			t.Errorf("no-wiring POST %s = %d %q (core %d lib %d), want local 404 with zero contact", path, want.status, want.body, bareCore, bareLibrary)
		}
		if offCore != 0 || offLibrary != 0 {
			t.Errorf("OFF POST %s: core %d library %d, want 0/0", path, offCore, offLibrary)
		}
		if d := diffContentAnswers(gotOff, want); d != "" {
			t.Errorf("OFF POST %s differs from no wiring: %s", path, d)
		}
		if onCore != 0 || onLibrary != 0 || gotOn.status != http.StatusNotFound || gotOn.body != "404 page not found\n" {
			t.Errorf("ON POST %s = %d %q (core %d lib %d), want local 404 with zero contact", path, gotOn.status, gotOn.body, onCore, onLibrary)
		}
		if d := diffContentAnswers(gotOn, refWant); d != "" {
			t.Errorf("ON POST %s differs from reference: %s", path, d)
		}
		if d := diffContentAnswers(want, refWant); d != "" {
			t.Errorf("no-wiring POST %s differs from reference: %s", path, d)
		}
		assertContentV0Deprecation(t, "ON", path, gotOn)
	}
}

// contentV1Rows are the route's first 200 row and first error row.
func contentV1Rows(t *testing.T, c contentOpCorpus) []contentDifferentialCase {
	t.Helper()
	rows := []contentDifferentialCase{firstContentCase(t, c, http.StatusOK)}
	for _, tc := range c.cases {
		if tc.want >= http.StatusBadRequest && tc.path == c.route {
			return append(rows, tc)
		}
	}
	t.Fatalf("%s has no error row", c.route)
	return nil
}

// assertContentV1Delta pins /api/v1/ parity (eshu-hq/eshu-api#715): status,
// body, and headers match byte-for-byte against the reference chain on
// flag-ON, flag-OFF fails closed locally with 503 unconfigured, and
// neither carries Deprecation or Sunset.
func assertContentV1Delta(t *testing.T, off, on *contentDest, reference http.Handler, c contentOpCorpus) {
	t.Helper()
	for _, tc := range contentV1Rows(t, c) {
		assertContentV1Row(t, off, on, reference, tc, contentLivePost)
	}
	for _, tc := range contentEnvelopeRows(t, c) {
		enveloped := assertContentV1Row(t, off, on, reference, tc, contentEnvelopePost)
		plain, _, _ := on.serve(contentLivePost(contentV1Path(tc.path), tc.body))
		assertContentEnvelopeShape(t, tc, enveloped, plain)
	}
}

// assertContentV1Row checks one row, built by post, on the /api/v1/
// alias and returns the flag-on answer.
func assertContentV1Row(t *testing.T, off, on *contentDest, reference http.Handler, tc contentDifferentialCase, post func(path, body string) *http.Request) contentAnswer {
	t.Helper()
	path := contentV1Path(tc.path)
	reqRef := post(path, tc.body)
	reqRef.Header.Set("X-Correlation-ID", contentDestCorrelationID)
	want := contentAnswerOf(serveContentLive(coreAPIChain(reference, api.DefaultV0Sunset), reqRef))
	gotOff, offCore, offLibrary := off.serve(post(path, tc.body))
	gotOn, onCore, onLibrary := on.serve(post(path, tc.body))
	if offCore != 0 || offLibrary != 0 || onCore != 0 || onLibrary != 1 {
		t.Errorf("POST %s: OFF core %d library %d, ON core %d library %d; want 0/0 OFF and 0/1 ON", path, offCore, offLibrary, onCore, onLibrary)
	}
	if gotOff.status != http.StatusServiceUnavailable || !strings.Contains(gotOff.body, "unconfigured") {
		t.Errorf("POST %s OFF = %d %q, want 503 unconfigured", path, gotOff.status, gotOff.body)
	}
	if gotOn.status != tc.want || gotOn.body != want.body {
		t.Errorf("POST %s %s: ON %d %q, ref %d %q, want %d", path, tc.body, gotOn.status, gotOn.body, want.status, want.body, tc.want)
	}
	if d, s := gotOff.headers.Values("Deprecation"), gotOff.headers.Values("Sunset"); len(d) != 0 || len(s) != 0 {
		t.Errorf("OFF POST %s: Deprecation %q Sunset %q, want neither (#715)", path, d, s)
	}
	if d, s := gotOn.headers.Values("Deprecation"), gotOn.headers.Values("Sunset"); len(d) != 0 || len(s) != 0 {
		t.Errorf("ON POST %s: Deprecation %q Sunset %q, want neither", path, d, s)
	}
	if d := diffContentAnswers(gotOn, want); d != "" {
		t.Errorf("POST %s: ON differs from reference: %s", path, d)
	}
	return gotOn
}

// assertContentSunsetSkew pins P8 standalone Sunset headers: flag-ON
// answers dest's configured Sunset (never coreSkewSunset) with zero
// core calls and matches the reference mux modulo Sunset; flag-OFF fails
// closed locally with zero core calls.
func assertContentSunsetSkew(t *testing.T, h *contentLive, c contentOpCorpus) {
	t.Helper()
	off := h.dest(t, contentDestOptions{env: map[string]string{contentEmbedderEnv: "hash"}, noDSN: true, coreSunset: contentSkewSunset})
	on := h.dest(t, contentDestOptions{env: map[string]string{contentEmbedderEnv: "hash"}, coreDown: true, coreSunset: contentSkewSunset})
	tc := firstContentCase(t, c, http.StatusOK)
	reqRef := contentLivePost(tc.path, tc.body)
	reqRef.Header.Set("X-Correlation-ID", contentDestCorrelationID)
	want := contentAnswerOf(serveContentLive(coreAPIChain(h.reference, api.DefaultV0Sunset), reqRef))
	gotOff, offCore, _ := off.serve(contentLivePost(tc.path, tc.body))
	gotOn, onCore, onLibrary := on.serve(contentLivePost(tc.path, tc.body))
	if offCore != 0 || onCore != 0 || onLibrary != 1 {
		t.Fatalf("POST %s: OFF core %d, ON core %d library %d; want 0/0/1", tc.path, offCore, onCore, onLibrary)
	}
	if gotOff.status != http.StatusServiceUnavailable {
		t.Errorf("OFF POST %s = %d, want 503", tc.path, gotOff.status)
	}
	assertContentV0Deprecation(t, "ON", tc.path, gotOn)
	if got := gotOn.headers.Get("Sunset"); got != api.DefaultV0Sunset {
		t.Errorf("ON POST %s Sunset = %q, want dest's %q", tc.path, got, api.DefaultV0Sunset)
	}
	if d := diffContentAnswers(withoutDeprecation(gotOn), withoutDeprecation(want)); d != "" {
		t.Errorf("POST %s: ON differs from reference beyond Sunset: %s", tc.path, d)
	}
}

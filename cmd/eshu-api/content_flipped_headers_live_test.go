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

// assertContentSubtreeParity pins the subtree spellings: the flag-off
// forward relays core's standard 404 (byte for byte what a server with
// no content wiring answers), and the flag-on lane answers the same
// bytes with zero core contact and no library call.
func assertContentSubtreeParity(t *testing.T, bare, off, on *contentDest, c contentOpCorpus) {
	t.Helper()
	body := c.cases[0].body
	for _, path := range contentSubtreePaths(c.route) {
		want, _, _ := bare.serve(contentLivePost(path, body))
		gotOff, offCore, offLibrary := off.serve(contentLivePost(path, body))
		gotOn, onCore, onLibrary := on.serve(contentLivePost(path, body))
		if want.status != http.StatusNotFound || want.body != "404 page not found\n" {
			t.Errorf("no-wiring POST %s = %d %q, want core's standard 404", path, want.status, want.body)
		}
		if offCore != 1 || offLibrary != 0 {
			t.Errorf("OFF POST %s: core %d library %d, want the one forward", path, offCore, offLibrary)
		}
		if d := diffContentAnswers(gotOff, want); d != "" {
			t.Errorf("OFF POST %s differs from no wiring: %s", path, d)
		}
		if onCore != 0 || onLibrary != 0 {
			t.Errorf("ON POST %s: core %d library %d, want neither", path, onCore, onLibrary)
		}
		if d := diffContentAnswers(gotOn, gotOff); d != "" {
			t.Errorf("ON POST %s differs from the forward: %s", path, d)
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

// assertContentV1Delta pins the declared /api/v1/ delta (ruling on
// eshu-hq/eshu-api#69; follow-up eshu-hq/eshu-api#715): status and body
// match, and the headers match except that the flag-off forward relays
// core-api's Deprecation: true and Sunset (core's chain stamps them on
// the rewritten /api/v0/ request) while the flag-on lane carries
// neither (dest's chain sees the /api/v1/ spelling).
func assertContentV1Delta(t *testing.T, off, on *contentDest, c contentOpCorpus) {
	t.Helper()
	for _, tc := range contentV1Rows(t, c) {
		assertContentV1Row(t, off, on, tc, contentLivePost)
	}
	for _, tc := range contentEnvelopeRows(t, c) {
		enveloped := assertContentV1Row(t, off, on, tc, contentEnvelopePost)
		plain, _, _ := on.serve(contentLivePost(contentV1Path(tc.path), tc.body))
		assertContentEnvelopeShape(t, tc, enveloped, plain)
	}
}

// assertContentV1Row checks one row, built by post, on the /api/v1/
// alias and returns the flag-on answer.
func assertContentV1Row(t *testing.T, off, on *contentDest, tc contentDifferentialCase, post func(path, body string) *http.Request) contentAnswer {
	t.Helper()
	path := contentV1Path(tc.path)
	gotOff, offCore, offLibrary := off.serve(post(path, tc.body))
	gotOn, onCore, onLibrary := on.serve(post(path, tc.body))
	if offCore != 1 || offLibrary != 0 || onCore != 0 || onLibrary != 1 {
		t.Errorf("POST %s: OFF core %d library %d, ON core %d library %d; want the forward OFF and the library ON", path, offCore, offLibrary, onCore, onLibrary)
	}
	if gotOff.status != tc.want || gotOn.status != gotOff.status || gotOn.body != gotOff.body {
		t.Errorf("POST %s %s: OFF %d %q, ON %d %q, want %d and equal bodies", path, tc.body, gotOff.status, gotOff.body, gotOn.status, gotOn.body, tc.want)
	}
	if d, s := gotOff.headers.Values("Deprecation"), gotOff.headers.Values("Sunset"); len(d) != 1 || d[0] != "true" || len(s) != 1 || s[0] != api.DefaultV0Sunset {
		t.Errorf("OFF POST %s: Deprecation %q Sunset %q, want core-api's true and %q", path, d, s, api.DefaultV0Sunset)
	}
	if d, s := gotOn.headers.Values("Deprecation"), gotOn.headers.Values("Sunset"); len(d) != 0 || len(s) != 0 {
		t.Errorf("ON POST %s: Deprecation %q Sunset %q, want neither", path, d, s)
	}
	if d := diffContentAnswers(gotOn, withoutDeprecation(gotOff)); d != "" {
		t.Errorf("POST %s: ON differs from OFF beyond Deprecation and Sunset: %s", path, d)
	}
	return gotOn
}

// assertContentSunsetSkew pins the skew rule behind the enablement
// condition: with core-api's Sunset different from dest's, the flag-off
// forward relays core's date on /api/v0/ and the flag-on lane answers
// dest's; nothing else differs.
func assertContentSunsetSkew(t *testing.T, h *contentLive, c contentOpCorpus) {
	t.Helper()
	off := h.dest(t, contentDestOptions{env: onlyContentFlag(c.route, "false"), coreSunset: contentSkewSunset})
	on := h.dest(t, contentDestOptions{env: onlyContentFlag(c.route, "true"), coreDown: true, coreSunset: contentSkewSunset})
	tc := firstContentCase(t, c, http.StatusOK)
	gotOff, offCore, _ := off.serve(contentLivePost(tc.path, tc.body))
	gotOn, onCore, onLibrary := on.serve(contentLivePost(tc.path, tc.body))
	if offCore != 1 || onCore != 0 || onLibrary != 1 {
		t.Fatalf("POST %s: OFF core %d, ON core %d library %d; want the forward OFF and the library ON", tc.path, offCore, onCore, onLibrary)
	}
	assertContentV0Deprecation(t, "OFF", tc.path, gotOff)
	assertContentV0Deprecation(t, "ON", tc.path, gotOn)
	if got := gotOff.headers.Get("Sunset"); got != contentSkewSunset {
		t.Errorf("OFF POST %s Sunset = %q, want core's %q", tc.path, got, contentSkewSunset)
	}
	if got := gotOn.headers.Get("Sunset"); got != api.DefaultV0Sunset {
		t.Errorf("ON POST %s Sunset = %q, want dest's %q", tc.path, got, api.DefaultV0Sunset)
	}
	if d := diffContentAnswers(withoutDeprecation(gotOn), withoutDeprecation(gotOff)); d != "" {
		t.Errorf("POST %s: ON differs from OFF beyond Sunset: %s", tc.path, d)
	}
}

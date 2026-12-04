// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

// contentRelayedCredentials are the credential classes dest cannot
// resolve: each relays to core explicitly (core judges it).
var contentRelayedCredentials = []struct{ name, header, value string }{
	{"scoped token", "Authorization", "Bearer eshu_st_live_relay_token"},
	{"OIDC bearer", "Authorization", "Bearer eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJsaXZlIn0.c2ln"},
	{"session cookie", "Cookie", "eshu_session=live-relay-session"},
}

// contentLocal401Credentials carry no credential dest or core accepts:
// each gets the standing dest 401 with zero core contact.
var contentLocal401Credentials = []struct{ name, header, value string }{
	{"no credential", "", ""},
	{"junk cookie", "Cookie", "theme=dark; eshu_sessionx=1"},
}

// TestContentFlippedRoutesLive is the per-route proof every flipped
// content route owes (epic eshu-hq/eshu-api#69 content section, proof
// checklist in docs/decisions/content-census.md). For each route
// contentLiveFlipped marks, over its own corpus, through dest servers
// built by the real boot path over the manifest role:
//
//   - flag off (the flag set to "false": the rollback state) forwards
//     every row to core once, never builds the library, and answers
//     byte for byte what a server with no content wiring answers;
//   - flag on with the core origin unreachable answers every row from
//     the library with zero core contact and byte for byte what the
//     flag-off forward answered (status, headers, body), Deprecation:
//     true and the shared Sunset included. The core origin runs
//     core-api's chain (coreAPIChain), so this byte-for-byte rollback
//     holds for /api/v0/ with the same ESHU_API_V0_SUNSET_DATE on both
//     sides only;
//   - the subtree spellings <route>/x and <route>/x/y answer core's
//     standard 404 on both sides, the flag-on lane with no core or
//     library contact;
//   - the /api/v1/ alias differs only by the declared delta: the
//     forward relays core-api's Deprecation and Sunset, the lane
//     carries neither (eshu-hq/eshu-api#715);
//   - with core-api's Sunset skewed from dest's, the forward relays
//     core's date on /api/v0/ and the lane answers dest's;
//   - scoped token, OIDC bearer, and session cookie still relay (one
//     core hit, core's bytes, no library call); no credential and a
//     junk cookie get the dest 401 with no core or library contact;
//   - an unset reader DSN answers the local 503 through the route,
//     never a forward;
//   - the local lane appends no governance-audit row over this corpus.
//     That count is an observation, not the guarantee: the manifest
//     role holds no INSERT, so even a wired appender would write
//     nothing here. The guarantee that the dest mux carries no audit
//     appender is TestContentMuxDepsCarryNoResolverOrAudit.
//
// The search leaves get the same proof by flipping their rows. It
// needs ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres-content CI job selects it by name and fails on a skip.
func TestContentFlippedRoutesLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the flipped content routes need a live database")
	}
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	bare := h.dest(t, contentDestOptions{bare: true})
	flipped := 0
	for _, c := range contentCorpora {
		if !contentLiveFlipped[c.route] {
			continue
		}
		flipped++
		t.Run(c.route, func(t *testing.T) { assertContentFlippedRoute(t, h, bare, c) })
	}
	if flipped == 0 {
		t.Fatal("no content route is flipped: this proof covers nothing")
	}
}

// assertContentFlippedRoute runs the per-route proof for corpus c.
func assertContentFlippedRoute(t *testing.T, h *contentLive, bare *contentDest, c contentOpCorpus) {
	t.Helper()
	off := h.dest(t, contentDestOptions{env: onlyContentFlag(c.route, "false")})
	on := h.dest(t, contentDestOptions{env: onlyContentFlag(c.route, "true"), coreDown: true})
	if off.library != nil || on.library == nil {
		t.Fatalf("library built: off %v, on %v; want none OFF and one ON\noff: %s\non: %s", off.library != nil, on.library != nil, off.logs, on.logs)
	}

	t.Run("flag off forwards; flag on answers the same bytes locally with core unreachable", func(t *testing.T) {
		for _, tc := range c.cases {
			want, _, _ := bare.serve(contentLivePost(tc.path, tc.body))
			gotOff, offCore, offLibrary := off.serve(contentLivePost(tc.path, tc.body))
			gotOn, onCore, onLibrary := on.serve(contentLivePost(tc.path, tc.body))
			if offCore != 1 || offLibrary != 0 {
				t.Errorf("OFF POST %s %s: core %d library %d, want the one forward", tc.path, tc.body, offCore, offLibrary)
			}
			if d := diffContentAnswers(gotOff, want); d != "" || gotOff.status != tc.want {
				t.Errorf("OFF POST %s %s = %d, want %d byte for byte as no wiring: %s", tc.path, tc.body, gotOff.status, tc.want, d)
			}
			if onCore != 0 || onLibrary != 1 {
				t.Errorf("ON POST %s %s: core %d library %d, want the library only", tc.path, tc.body, onCore, onLibrary)
			}
			if d := diffContentAnswers(gotOn, gotOff); d != "" {
				t.Errorf("ON POST %s %s = %d, differs from the forward: %s", tc.path, tc.body, gotOn.status, d)
			}
			assertContentV0Deprecation(t, "OFF", tc.path, gotOff)
			assertContentV0Deprecation(t, "ON", tc.path, gotOn)
		}
		metrics := on.metrics(t)
		for _, absent := range []string{`via="relay"`, `outcome="core_`} {
			if strings.Contains(metrics, absent) {
				t.Errorf("ON metrics carry %s: the flipped route must not reach core\n%s", absent, metrics)
			}
		}
		if !strings.Contains(metrics, `eshu_api_dispatch_total{family="content",via="native",outcome="local_ok"}`) {
			t.Errorf("ON metrics lack the native local_ok series\n%s", metrics)
		}
	})

	t.Run("subtree spellings answer core's 404 on both sides; the lane reaches neither core nor library", func(t *testing.T) {
		assertContentSubtreeParity(t, bare, off, on, c)
	})

	t.Run("v1 alias differs only by the declared Deprecation and Sunset delta", func(t *testing.T) {
		assertContentV1Delta(t, off, on, c)
	})

	t.Run("sunset skew: the forward relays core's Sunset, the lane answers dest's", func(t *testing.T) {
		assertContentSunsetSkew(t, h, c)
	})

	tc := firstContentCase(t, c, http.StatusOK)
	t.Run("unresolvable credentials relay; no credential and a junk cookie get the dest 401", func(t *testing.T) {
		relay := h.dest(t, contentDestOptions{env: onlyContentFlag(c.route, "true")})
		for _, cred := range contentRelayedCredentials {
			got, core, library := relay.serve(contentCredentialPost(tc, cred.header, cred.value))
			direct := contentCredentialPost(tc, cred.header, cred.value)
			direct.Header.Set("X-Correlation-ID", contentDestCorrelationID)
			want := contentAnswerOf(serveContentLive(h.reference, direct))
			if core != 1 || library != 0 || got.status != want.status || got.body != want.body {
				t.Errorf("%s: core %d library %d = %d %q, want one relay with core's %d %q", cred.name, core, library, got.status, got.body, want.status, want.body)
			}
		}
		for _, cred := range contentLocal401Credentials {
			got, core, library := relay.serve(contentCredentialPost(tc, cred.header, cred.value))
			if got.status != http.StatusUnauthorized || core != 0 || library != 0 {
				t.Errorf("%s: %d (core %d library %d), want the dest 401 with no contact", cred.name, got.status, core, library)
			}
		}
	})

	t.Run("unset reader DSN answers the local 503 through the route", func(t *testing.T) {
		unset := h.dest(t, contentDestOptions{env: onlyContentFlag(c.route, "true"), noDSN: true})
		got, core, library := unset.serve(contentLivePost(tc.path, tc.body))
		if got.status != http.StatusServiceUnavailable || core != 0 || library != 0 || unset.library != nil {
			t.Fatalf("unset DSN: %d (core %d library %d) %s, want the local 503 with no contact", got.status, core, library, got.body)
		}
		if !strings.Contains(got.body, "compute is not configured") || len(got.headers.Values("Retry-After")) != 0 {
			t.Fatalf("unset DSN: body %s Retry-After %v, want the fixed unconfigured 503 with no retry", got.body, got.headers.Values("Retry-After"))
		}
	})

	// An observation over this corpus; the wiring guarantee is
	// TestContentMuxDepsCarryNoResolverOrAudit (the role holds no
	// INSERT, so a wired appender would pass this count too).
	t.Run("the local lane appends no governance-audit row (wiring guarantee: TestContentMuxDepsCarryNoResolverOrAudit)", func(t *testing.T) {
		before := h.db.count(t, `SELECT count(*) FROM governance_audit_events`)
		for _, row := range c.cases {
			on.serve(contentLivePost(row.path, row.body))
		}
		for _, cred := range contentLocal401Credentials {
			on.serve(contentCredentialPost(tc, cred.header, cred.value))
		}
		if after := h.db.count(t, `SELECT count(*) FROM governance_audit_events`); after != before {
			t.Fatalf("governance audit rows %d -> %d across the local lane, want unchanged", before, after)
		}
	})
}

// firstContentCase returns the first row of c answering status.
func firstContentCase(t *testing.T, c contentOpCorpus, status int) contentDifferentialCase {
	t.Helper()
	for _, tc := range c.cases {
		if tc.want == status && tc.path == c.route {
			return tc
		}
	}
	t.Fatalf("%s has no %d row", c.route, status)
	return contentDifferentialCase{}
}

// contentCredentialPost is tc's POST carrying one credential header
// (none when header is empty) instead of the shared key.
func contentCredentialPost(tc contentDifferentialCase, header, value string) *http.Request {
	req := contentLivePost(tc.path, tc.body)
	req.Header.Del("Authorization")
	if header != "" {
		req.Header.Set(header, value)
	}
	return req
}

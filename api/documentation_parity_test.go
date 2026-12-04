// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Documentation differential parity (eshu-hq/eshu-api#213–#218, census
// docs/decisions/documentation-census.md "Handler-valid differential
// requests"): each flipped route's flag-ON answer must be byte-identical
// to the pinned coreserve library mux served standalone and to the
// flag-OFF answer relayed from a core origin running that same mux,
// with and without the envelope Accept and a fixed X-Correlation-ID.
// Hermetically the set covers every census 400, the empty 200s, the
// 404 packets, the slash and subtree spellings the findings and facts
// registrations own, the /api/v1 alias, the store-failure 500 (no
// driver text), and the relay classes. The seeded 200, 403, and 404
// rows run live (cmd/eshu-api TestDocumentationReaderLive).

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// documentationParityTargets is the hermetic census request set.
func documentationParityTargets() []secretsIAMParityInput {
	const base = "/api/v0/documentation/"
	var out []secretsIAMParityInput
	add := func(name, target string) { out = append(out, secretsIAMParityInput{name, base + target}) }
	// #213 freshness.
	add("freshness", "evidence-packets/pkt_1/freshness")
	add("freshness version", "evidence-packets/pkt_1/freshness?packet_version=v1")
	add("freshness blank id", "evidence-packets/%20/freshness")
	add("freshness slash", "evidence-packets/pkt_1/freshness/")
	// #214 facts.
	add("facts scope", "facts?scope_id=s1")
	add("facts kind", "facts?scope_id=s1&fact_kind=source")
	add("facts target", "facts?target_id=t1")
	add("facts source q", "facts?source_id=src1&q=hello")
	add("facts empty scope", "facts?scope_id=s2")
	add("facts generation", "facts?scope_id=s1&generation_id=g1")
	add("facts repo", "facts?repo=name1")
	add("facts no anchor", "facts")
	add("facts bogus kind", "facts?scope_id=s1&fact_kind=bogus")
	add("facts limit 0", "facts?scope_id=s1&limit=0")
	add("facts cursor -1", "facts?scope_id=s1&cursor=-1")
	add("facts updated_since", "facts?scope_id=s1&updated_since=x")
	add("facts slash", "facts/?scope_id=s1")
	add("facts subtree", "facts/extra?scope_id=s1")
	// #215 findings.
	add("findings", "findings")
	add("findings scope", "findings?scope_id=s1")
	add("findings generation", "findings?scope_id=s1&generation_id=g1")
	add("findings repo", "findings?repo=r1")
	add("findings target miss", "findings?target_id=zzz&scope_id=s1")
	add("findings target kind", "findings?target_id=t1&target_kind=repository")
	add("findings limit 201", "findings?limit=201")
	add("findings cursor -1", "findings?cursor=-1")
	add("findings updated_since", "findings?updated_since=x")
	add("findings slash", "findings/")
	add("findings count slash", "findings/count/")
	add("findings inventory slash", "findings/inventory/")
	add("findings unknown", "findings/a/b/c/d")
	// #216 count.
	add("count", "findings/count")
	add("count filtered", "findings/count?scope_id=s1&status=open")
	add("count unknown param", "findings/count?generation_id=g1&bogus=1")
	// #217 inventory.
	add("inventory", "findings/inventory")
	add("inventory group", "findings/inventory?group_by=source_id&limit=1")
	add("inventory empty scope", "findings/inventory?scope_id=nope")
	add("inventory bogus group", "findings/inventory?group_by=bogus")
	add("inventory limit 501", "findings/inventory?limit=501")
	add("inventory offset 10001", "findings/inventory?offset=10001")
	// #218 packet.
	add("packet", "findings/find_1/evidence-packet")
	add("packet blank id", "findings/%20/evidence-packet")
	add("packet slash", "findings/find_1/evidence-packet/")
	// The /api/v1 alias.
	for _, route := range []string{
		"evidence-packets/pkt_1/freshness", "facts?scope_id=s1", "findings?scope_id=s1",
		"findings/count", "findings/inventory", "findings/find_1/evidence-packet",
	} {
		out = append(out, secretsIAMParityInput{"v1 " + route, "/api/v1/documentation/" + route})
	}
	return out
}

// runDocumentationDifferential runs both byte-parity legs over fake: ON
// vs the standalone library mux, and OFF forward vs ON through a core
// origin running the same mux. headers nil is the shared key.
func runDocumentationDifferential(t *testing.T, label string, fake *documentationFakeDB, inputs []secretsIAMParityInput, headers map[string]string, wantLocal bool) {
	t.Helper()
	library := documentationMux(t, fake)
	srv, handler, _, _ := documentationServer(t, library, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	coreHits := &countingLibrary{body: "unused"}
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.calls.Add(1)
		library.ServeHTTP(w, r)
	})
	coreServer := newLingerServer(t, coreOrigin)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(coreServer.URL, skeletonTestKey).WithFindingsLibrary(library).WithFindingsDBReady(true)
	fwdCounter := InstallCoreCallCounter(fwd)
	fwdHandler := fwd.Handler(DefaultV0Sunset)

	for _, in := range inputs {
		for _, accept := range []string{"", EnvelopeMIME} {
			name := label + "/" + in.name + "/accept=" + accept
			if wantLocal {
				want := serveSecretsIAMIdentical(standalone, in.target, accept, headers)
				got := serveSecretsIAMIdentical(handler, in.target, accept, headers)
				assertRepositoriesParity(t, name+"/standalone", got, want)
			}
			fwd.WithFindingsFlags(FindingsFlags{})
			before, beforeCounted := coreHits.callCount(), fwdCounter.Calls()
			off := serveSecretsIAMIdentical(fwdHandler, in.target, accept, headers)
			if got := coreHits.callCount(); got != before+1 {
				t.Errorf("%s: OFF leg core-origin hits %d -> %d, want exactly one forward", name, before, got)
			}
			fwd.WithFindingsFlags(FindingsFlags{Documentation: true})
			on := serveSecretsIAMIdentical(fwdHandler, in.target, accept, headers)
			onHits := coreHits.callCount() - (before + 1)
			if wantLocal && onHits != 0 {
				t.Errorf("%s: ON leg core-origin hits = %d, want no core contact", name, onHits)
			}
			if !wantLocal && onHits != 1 {
				t.Errorf("%s: ON leg core-origin hits = %d, want the explicit relay", name, onHits)
			}
			if !wantLocal && fwdCounter.Calls()-beforeCounted != 2 {
				t.Errorf("%s: counted core calls = %d, want 2 (OFF forward and ON relay)", name, fwdCounter.Calls()-beforeCounted)
			}
			assertRepositoriesParity(t, name+"/off-forward", on, off)
		}
	}
}

// TestDocumentationParity runs the hermetic census request set.
func TestDocumentationParity(t *testing.T) {
	t.Parallel()

	fake := &documentationFakeDB{}
	runDocumentationDifferential(t, "empty", fake, documentationParityTargets(), nil, true)
	if fake.queries.Load() == 0 {
		t.Fatal("the differential ran no store statement: the parity is vacuous")
	}
}

// TestDocumentationParityStatusClasses pins that the hermetic set
// exercises every status class the census names for it, so a library
// that answered 404 everywhere cannot pass the differential.
func TestDocumentationParityStatusClasses(t *testing.T) {
	t.Parallel()

	_, handler, _, _ := documentationServer(t, documentationMux(t, &documentationFakeDB{}), true)
	const base = "/api/v0/documentation/"
	for target, want := range map[string]struct {
		code int
		body string
	}{
		base + "evidence-packets/pkt_1/freshness":       {http.StatusNotFound, `"error_code":"not_found"`},
		base + "evidence-packets/%20/freshness":         {http.StatusBadRequest, `"error_code":"invalid_argument"`},
		base + "facts?scope_id=s1":                      {http.StatusOK, `"facts":[]`},
		base + "facts":                                  {http.StatusBadRequest, `"error_code":"invalid_argument"`},
		base + "facts?scope_id=s1&fact_kind=bogus":      {http.StatusBadRequest, `"error_code":"invalid_argument"`},
		base + "findings":                               {http.StatusOK, `"findings":[]`},
		base + "findings?limit=201":                     {http.StatusBadRequest, `"error_code":"invalid_argument"`},
		base + "findings/count":                         {http.StatusOK, `"total_findings":0`},
		base + "findings/inventory":                     {http.StatusOK, `"buckets":[]`},
		base + "findings/inventory?group_by=bogus":      {http.StatusBadRequest, `"error":"Bad Request"`},
		base + "findings/find_1/evidence-packet":        {http.StatusNotFound, `documentation evidence packet not found`},
		base + "findings/%20/evidence-packet":           {http.StatusBadRequest, `"error_code":"invalid_argument"`},
		base + "findings/":                              {http.StatusNotFound, `404 page not found`},
		base + "findings/count/":                        {http.StatusNotFound, `404 page not found`},
		"/api/v1/documentation/findings/count":          {http.StatusOK, `"total_findings":0`},
		base + "findings/inventory?limit=501&offset=-1": {http.StatusBadRequest, `"error":"Bad Request"`},
	} {
		rec := serveSecretsIAMIdentical(handler, target, "", nil)
		if rec.Code != want.code || !strings.Contains(rec.Body.String(), want.body) {
			t.Errorf("%s = %d %q, want %d containing %q", target, rec.Code, rec.Body.String(), want.code, want.body)
		}
	}
}

// TestDocumentationParityStoreFailure runs the store-failure 500
// through both legs on every route and pins that store error text
// never reaches the client.
func TestDocumentationParityStoreFailure(t *testing.T) {
	t.Parallel()

	var inputs []secretsIAMParityInput
	for _, target := range documentationRouteTargets {
		inputs = append(inputs, secretsIAMParityInput{target, target})
	}
	runDocumentationDifferential(t, "store-failure", &documentationFakeDB{fail: true}, inputs, nil, true)

	_, handler, _, _ := documentationServer(t, documentationMux(t, &documentationFakeDB{fail: true}), true)
	for _, target := range documentationRouteTargets {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := serveSecretsIAMIdentical(handler, target, accept, nil)
			if rec.Code != http.StatusInternalServerError {
				t.Errorf("%s accept=%q = %d %q, want the fixed 500", target, accept, rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Retry-After") != "" {
				t.Errorf("%s: the store 500 carries Retry-After, want none", target)
			}
			if strings.Contains(rec.Body.String(), "internal-db-7") || strings.Contains(rec.Body.String(), "fact_records") {
				t.Errorf("%s leaks store error text: %q", target, rec.Body.String())
			}
		}
	}
}

// TestDocumentationBudgetExpiresInPostgresLeg pins what each flipped
// route answers when the seam's request budget expires inside a
// PostgreSQL statement: the library writes its own fixed 500, so the
// seam's budget 503 does not fire, no Retry-After is set, and core is
// never asked.
func TestDocumentationBudgetExpiresInPostgresLeg(t *testing.T) {
	t.Parallel()

	for _, target := range documentationRouteTargets {
		fake := &documentationFakeDB{stall: true}
		srv, handler, core, counter := documentationServer(t, documentationMux(t, fake), true)
		srv.findingsBudget = 50 * time.Millisecond
		rec := serveSecretsIAMIdentical(handler, target, "", nil)
		body := rec.Body.String()
		if rec.Code != http.StatusInternalServerError || rec.Header().Get("Retry-After") != "" || strings.Contains(body, "request budget") {
			t.Errorf("%s = %d %q Retry-After %q, want the library's fixed 500 alone", target, rec.Code, body, rec.Header().Get("Retry-After"))
		}
		if fake.queries.Load() == 0 {
			t.Errorf("%s: no statement started, the expiry is vacuous", target)
		}
		if core.hits != 0 {
			t.Errorf("%s: core hits = %d, want 0", target, core.hits)
		}
		counter.AssertZero(t, "documentation budget expiry in the PostgreSQL leg")
	}
}

// TestDocumentationParityRelayClasses pins the relay classes: a
// non-key Bearer and a session cookie relay on both legs (the library
// behind the core origin judges them), so ON-relay bytes equal
// OFF-relay bytes and the local lane is never asked.
func TestDocumentationParityRelayClasses(t *testing.T) {
	t.Parallel()

	var inputs []secretsIAMParityInput
	for _, target := range documentationRouteTargets {
		inputs = append(inputs, secretsIAMParityInput{target, target})
	}
	for name, headers := range map[string]map[string]string{
		"scoped bearer":   {"Authorization": "Bearer scoped-token-abc"},
		"browser session": {"Cookie": "eshu_session=sess_123"},
	} {
		runDocumentationDifferential(t, "relay/"+name, &documentationFakeDB{}, inputs, headers, false)
	}
}

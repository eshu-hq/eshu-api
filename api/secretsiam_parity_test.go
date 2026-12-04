// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Secrets/IAM differential parity (findings drive PR1, census
// docs/decisions/secrets-iam-census.md "Handler-valid differential
// request set"): each flipped route's flag-ON answer must be
// byte-identical to the pinned coreserve library mux served
// standalone and to the flag-OFF answer relayed from a core origin
// running that same mux, with and without the envelope Accept. The
// set covers success (every limit edge, every anchor, every filter,
// every after cursor), shaped rows (truncated and next_cursor), the
// empty page, every 400 with no store call, the slash twins and
// subtree spellings the library 404s, the v1 alias, a store failure
// (fixed 500, no driver text), a decode failure, and the relay
// classes (non-key Bearer, session cookie) whose ON-relay must equal
// the OFF-relay.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// secretsIAMParityInput is one differential row.
type secretsIAMParityInput struct {
	name   string
	target string
}

// secretsIAMParityTargets is the census request set (all Accept
// shapes are crossed in by the runner).
func secretsIAMParityTargets() []secretsIAMParityInput {
	const base = "/api/v0/secrets-iam/"
	var out []secretsIAMParityInput
	add := func(name, target string) { out = append(out, secretsIAMParityInput{name, base + target}) }
	for _, route := range []string{"identity-trust-chains", "privilege-posture-observations", "secret-access-paths", "posture-gaps"} {
		add(route+" scope limit 10", route+"?scope_id=S&limit=10")
		add(route+" scope limit 1 truncates", route+"?scope_id=S&limit=1")
		add(route+" scope limit 2 truncates", route+"?scope_id=S&limit=2")
		add(route+" scope limit 200", route+"?scope_id=S&limit=200")
		add(route+" no limit", route+"?scope_id=S")
		add(route+" limit 0", route+"?scope_id=S&limit=0")
		add(route+" limit 201", route+"?scope_id=S&limit=201")
		add(route+" limit x", route+"?scope_id=S&limit=x")
		add(route+" no anchor", route+"?limit=10")
		add(route+" no anchor no limit", route)
		add(route+" slash twin", route+"/?scope_id=S&limit=10")
		add(route+" subtree spelling", route+"/extra?scope_id=S&limit=10")
		add(route+" v1 alias", "../../v1/secrets-iam/"+route+"?scope_id=S&limit=10")
	}
	add("chains chain_id", "identity-trust-chains?chain_id=chain-a&limit=10")
	add("chains workload_object_id", "identity-trust-chains?workload_object_id=wl-1&limit=10")
	add("chains service_account_join_key", "identity-trust-chains?service_account_join_key=sa-1&limit=10")
	add("chains iam_role_fingerprint", "identity-trust-chains?iam_role_fingerprint=role-1&limit=10")
	add("chains state", "identity-trust-chains?scope_id=S&state=exact&limit=10")
	add("chains after", "identity-trust-chains?scope_id=S&after_chain_id=chain-a&limit=10")
	add("observations observation_id", "privilege-posture-observations?observation_id=obs-a&limit=10")
	add("observations filters", "privilege-posture-observations?scope_id=S&risk_type=wildcard&severity=low&state=open&limit=10")
	add("observations after", "privilege-posture-observations?scope_id=S&after_observation_id=obs-a&limit=10")
	add("paths path_id", "secret-access-paths?path_id=path-a&limit=10")
	add("paths chain_id", "secret-access-paths?chain_id=chain-a&limit=10")
	add("paths vault_mount_join_key", "secret-access-paths?vault_mount_join_key=kv-1&limit=10")
	add("paths state", "secret-access-paths?scope_id=S&state=exact&limit=10")
	add("paths after", "secret-access-paths?scope_id=S&after_path_id=path-a&limit=10")
	add("gaps gap_id", "posture-gaps?gap_id=gap-a&limit=10")
	add("gaps service_account_join_key", "posture-gaps?service_account_join_key=sa-1&limit=10")
	add("gaps filters", "posture-gaps?scope_id=S&gap_type=missing_binding&state=open&limit=10")
	add("gaps after", "posture-gaps?scope_id=S&after_gap_id=gap-a&limit=10")
	for i := range out {
		out[i].target = strings.Replace(out[i].target, "/api/v0/secrets-iam/../../v1/", "/api/v1/", 1)
	}
	return out
}

// serveSecretsIAMIdentical issues one GET with a pinned correlation ID
// under the given credential headers.
func serveSecretsIAMIdentical(handler http.Handler, target, accept string, headers map[string]string) *httptest.ResponseRecorder {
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
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// runSecretsIAMDifferential runs both byte-parity legs over fake: ON
// vs the standalone library mux, and OFF forward vs ON through a core
// origin running the same mux. headers nil is the shared key.
func runSecretsIAMDifferential(t *testing.T, label string, fake *secretsIAMFakeDB, inputs []secretsIAMParityInput, headers map[string]string, wantLocal bool) {
	t.Helper()
	runSecretsIAMLibraryDifferential(t, label, secretsIAMSeededMux(t, fake), inputs, headers, wantLocal)
}

// runSecretsIAMLibraryDifferential runs both byte-parity legs over an
// already-built library mux (the posture-summary suite passes one with
// a graph). Every server reports both stores ready.
func runSecretsIAMLibraryDifferential(t *testing.T, label string, library http.Handler, inputs []secretsIAMParityInput, headers map[string]string, wantLocal bool) {
	t.Helper()
	srv, handler, _, _ := secretsIAMServer(t, library, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	coreHits := &countingLibrary{body: "unused"}
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.calls.Add(1)
		library.ServeHTTP(w, r)
	})
	coreServer := newLingerServer(t, coreOrigin)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(coreServer.URL, skeletonTestKey).WithFindingsLibrary(library).WithFindingsDBReady(true).WithFindingsGraphReady(true)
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
			fwd.WithFindingsFlags(FindingsFlags{SecretsIAM: true})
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

// TestSecretsIAMParityShaped runs the census request set over the
// shaped seed.
func TestSecretsIAMParityShaped(t *testing.T) {
	t.Parallel()

	fake := secretsIAMSeed()
	runSecretsIAMDifferential(t, "shaped", fake, secretsIAMParityTargets(), nil, true)
	// The shaped seed really reached the library and the store.
	if fake.queries.Load() == 0 {
		t.Fatal("the shaped differential ran no store statement: the parity is vacuous")
	}
}

// TestSecretsIAMParityStatusClasses pins that the shaped set actually
// exercises every status class the census names, so a fake that
// answered 404 everywhere cannot pass the differential.
func TestSecretsIAMParityStatusClasses(t *testing.T) {
	t.Parallel()

	library := secretsIAMSeededMux(t, secretsIAMSeed())
	_, handler, _, _ := secretsIAMServer(t, library, true)
	for target, want := range map[string]struct {
		code int
		body string
	}{
		"/api/v0/secrets-iam/posture-gaps?scope_id=S&limit=1":          {http.StatusOK, `"truncated":true`},
		"/api/v0/secrets-iam/posture-gaps?scope_id=S&limit=10":         {http.StatusOK, `gap-c`},
		"/api/v0/secrets-iam/secret-access-paths?scope_id=S&limit=2":   {http.StatusOK, `"next_cursor"`},
		"/api/v0/secrets-iam/identity-trust-chains?scope_id=S":         {http.StatusBadRequest, `limit is required`},
		"/api/v0/secrets-iam/identity-trust-chains?scope_id=S&limit=0": {http.StatusBadRequest, `limit must be between 1 and 200`},
		"/api/v0/secrets-iam/privilege-posture-observations?limit=10":  {http.StatusBadRequest, `scope_id or observation_id is required`},
		"/api/v0/secrets-iam/secret-access-paths?limit=10":             {http.StatusBadRequest, `scope_id, path_id, chain_id, or vault_mount_join_key is required`},
		"/api/v0/secrets-iam/posture-gaps?limit=10":                    {http.StatusBadRequest, `scope_id, gap_id, or service_account_join_key is required`},
		"/api/v0/secrets-iam/identity-trust-chains?limit=10":           {http.StatusBadRequest, `scope_id, chain_id, workload_object_id, service_account_join_key, or iam_role_fingerprint is required`},
		"/api/v0/secrets-iam/posture-gaps/?scope_id=S&limit=10":        {http.StatusNotFound, ``},
	} {
		rec := serveSecretsIAMIdentical(handler, target, "", nil)
		if rec.Code != want.code || !strings.Contains(rec.Body.String(), want.body) {
			t.Errorf("%s = %d %q, want %d containing %q", target, rec.Code, rec.Body.String(), want.code, want.body)
		}
	}
}

// TestSecretsIAMParityEmptyAndFailure runs the empty page, the store
// failure 500, and the decode failure 500 through both legs, and pins
// that store error text never reaches the client.
func TestSecretsIAMParityEmptyAndFailure(t *testing.T) {
	t.Parallel()

	inputs := []secretsIAMParityInput{
		{"chains", "/api/v0/secrets-iam/identity-trust-chains?scope_id=S&limit=10"},
		{"observations", "/api/v0/secrets-iam/privilege-posture-observations?scope_id=S&limit=10"},
		{"paths", "/api/v0/secrets-iam/secret-access-paths?scope_id=S&limit=10"},
		{"gaps", "/api/v0/secrets-iam/posture-gaps?scope_id=S&limit=10"},
	}
	runSecretsIAMDifferential(t, "empty", &secretsIAMFakeDB{}, inputs, nil, true)
	runSecretsIAMDifferential(t, "store-failure", &secretsIAMFakeDB{fail: true}, inputs, nil, true)
	runSecretsIAMDifferential(t, "decode-failure", secretsIAMMalformedSeed(), inputs, nil, true)

	library := secretsIAMSeededMux(t, &secretsIAMFakeDB{fail: true})
	_, handler, _, _ := secretsIAMServer(t, library, true)
	for _, in := range inputs {
		rec := serveSecretsIAMIdentical(handler, in.target, "", nil)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "query failed") {
			t.Errorf("%s = %d %q, want the fixed 500", in.name, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "internal-db-7") || strings.Contains(rec.Body.String(), "fact_records") {
			t.Errorf("%s leaks store error text: %q", in.name, rec.Body.String())
		}
	}
	empty := secretsIAMSeededMux(t, &secretsIAMFakeDB{})
	_, handler, _, _ = secretsIAMServer(t, empty, true)
	if rec := serveSecretsIAMIdentical(handler, inputs[3].target, "", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "[]") {
		t.Errorf("empty page = %d %q, want a 200 with an empty list", rec.Code, rec.Body.String())
	}
}

// TestSecretsIAMParityRelayClasses pins the relay classes: a non-key
// Bearer and a session cookie relay on both legs (the library behind
// the core origin judges them), so ON-relay bytes equal OFF-relay
// bytes and the local lane is never asked.
func TestSecretsIAMParityRelayClasses(t *testing.T) {
	t.Parallel()

	inputs := []secretsIAMParityInput{
		{"chains", "/api/v0/secrets-iam/identity-trust-chains?scope_id=S&limit=10"},
		{"gaps out-of-anchor", "/api/v0/secrets-iam/posture-gaps?gap_id=gap-a&limit=10"},
	}
	for name, headers := range map[string]map[string]string{
		"scoped bearer":   {"Authorization": "Bearer [REDACTED]"},
		"browser session": {"Cookie": "eshu_session=sess_123"},
	} {
		runSecretsIAMDifferential(t, "relay/"+name, secretsIAMSeed(), inputs, headers, false)
	}
}

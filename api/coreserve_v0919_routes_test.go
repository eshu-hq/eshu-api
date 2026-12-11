// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

var v0919ReadSpecKeys = []string{
	ownershipResolvePath,
}

func v0919RealCoreMux(
	t *testing.T,
	db *sql.DB,
	graph *codeownersFakeGraph,
	customize func(*coreserve.CoreServeDeps),
) (http.Handler, coreserve.CoreServeDeps) {
	t.Helper()
	var graphQuery coreserve.GraphQuery
	if graph != nil {
		runner, err := graphread.NewQueryRunner(graph, graphread.Config{
			URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
			Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
		})
		if err != nil {
			t.Fatalf("NewQueryRunner: %v", err)
		}
		graphQuery = runner
	}
	deps := coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graphQuery,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
	}
	if customize != nil {
		customize(&deps)
	}
	mux, err := coreserve.NewCoreServeMux(deps)
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux, deps
}

func v0919DoReq(h http.Handler, method, target, body, bearer, cookie, accept string) *httptest.ResponseRecorder {
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("X-Correlation-ID", "v0919-parity-corr-id")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestZeroCore_V0919OwnershipClaim is the static zero-core proof for
// POST /api/v0/ownership/resolve: Server.serveOwnershipResolveLocal's call
// graph reaches zero core sinks.
func TestZeroCore_V0919OwnershipClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/ownership/resolve", Handler: "Server.serveOwnershipResolveLocal", Credential: "shared-key"},
	})
}

func TestV0919ReadRoutesAuthFlagReadinessAndRouting(t *testing.T) {
	t.Parallel()

	t.Run("flag off terminates locally without calling library", func(t *testing.T) {
		t.Parallel()
		var hits int
		lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits++
			w.WriteHeader(http.StatusOK)
		})
		tel := NewTelemetry(nil)
		srv := NewServer(skeletonTestKey).
			WithTelemetry(tel).
			WithCodeownersCompute(false).
			WithCodeownersLibrary(lib).
			WithCodeownersGraphReady(true).
			WithCodeownersDBReady(true)
		handler := srv.Handler(DefaultV0Sunset)

		for _, target := range []string{ownershipResolvePath, ownershipResolvePath + "/"} {
			rec := v0919DoReq(handler, http.MethodPost, target, `{"resources":["repo-a"]}`, skeletonTestKey, "", "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("flag-off POST %s = %d %s, want 503", target, rec.Code, rec.Body.String())
			}
		}
		if hits != 0 {
			t.Fatalf("flag-off library hits = %d, want 0", hits)
		}
		if got := tel.snapshot().dispatches["codeowners"][viaNative][outcomeLocal503]; got != 2 {
			t.Errorf("dispatches[codeowners][native][local_503] = %d, want 2", got)
		}
	})

	t.Run("flag on fail-closed readiness gates", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name       string
			hasLib     bool
			graphReady bool
			dbReady    bool
		}{
			{"nil library", false, true, true},
			{"graph not ready", true, false, true},
			{"db not ready", true, true, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var hits int
				var lib http.Handler
				if tc.hasLib {
					lib = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						hits++
						w.WriteHeader(http.StatusOK)
					})
				}
				srv := NewServer(skeletonTestKey).
					WithCodeownersCompute(true).
					WithCodeownersLibrary(lib).
					WithCodeownersGraphReady(tc.graphReady).
					WithCodeownersDBReady(tc.dbReady)
				rec := v0919DoReq(srv.Handler(DefaultV0Sunset), http.MethodPost, ownershipResolvePath, `{"resources":["repo-a"]}`, skeletonTestKey, "", "")
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("%s = %d %s, want 503", tc.name, rec.Code, rec.Body.String())
				}
				if hits != 0 {
					t.Fatalf("%s library hits = %d, want 0", tc.name, hits)
				}
			})
		}
	})

	t.Run("flag on ready enforces legacy auth matrix, bad method isolation, and v0/v1 routing", func(t *testing.T) {
		t.Parallel()
		var seen []string
		lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seen = append(seen, r.Method+" "+r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"results":[],"count":0,"resolved_count":0,"ambiguous_count":0,"unresolved_count":0}`)
		})
		tel := NewTelemetry(nil)
		srv := NewServer(skeletonTestKey).
			WithTelemetry(tel).
			WithCodeownersCompute(true).
			WithCodeownersLibrary(lib).
			WithCodeownersGraphReady(true).
			WithCodeownersDBReady(true)
		handler := srv.Handler(DefaultV0Sunset)

		// Legacy auth rejects keyless, wrong-key, foreign Bearer token, and junk cookie with 401.
		for _, authCase := range []struct {
			label  string
			bearer string
			cookie string
		}{
			{"keyless", "", ""},
			{"wrong-key", "wrong-key", ""},
			{"foreign-token", "scoped-token-without-unified-auth", ""},
			{"junk-cookie", "", "junk=1"},
		} {
			for _, target := range []string{ownershipResolvePath, ownershipResolvePath + "/"} {
				rec := v0919DoReq(handler, http.MethodPost, target, `{"resources":["repo-a"]}`, authCase.bearer, authCase.cookie, "")
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("POST %s (%s) = %d, want 401", target, authCase.label, rec.Code)
				}
			}
		}

		// Bad method GET never reaches the library.
		for _, target := range []string{ownershipResolvePath, ownershipResolvePath + "/"} {
			rec := v0919DoReq(handler, http.MethodGet, target, "", skeletonTestKey, "", "")
			if rec.Code == http.StatusOK {
				t.Fatalf("bad-method GET %s unexpectedly answered 200", target)
			}
		}
		if len(seen) != 0 {
			t.Fatalf("auth denials and bad-method GET hit library %d times (%v), want 0", len(seen), seen)
		}

		for _, target := range []string{
			ownershipResolvePath,
			ownershipResolvePath + "/",
			"/api/v1/ownership/resolve",
		} {
			rec := v0919DoReq(handler, http.MethodPost, target, `{"resources":["repo-a"]}`, skeletonTestKey, "", "")
			if rec.Code != http.StatusOK {
				t.Errorf("authenticated POST %s = %d %s, want 200", target, rec.Code, rec.Body.String())
			}
		}

		if len(seen) != 3 {
			t.Fatalf("library hits = %d (%v), want 3", len(seen), seen)
		}
		if got := tel.snapshot().dispatches["codeowners"][viaNative][outcomeLocalOK]; got != 3 {
			t.Errorf("dispatches[codeowners][native][local_ok] = %d, want 3", got)
		}
	})
}

// TestV0919OwnershipResolve_CoreserveParity proves byte-for-byte parity
// against standalone coreserve.NewCoreServeMux across /api/v0 and /api/v1
// for both plain JSON and EnvelopeMIME with zero outbound HTTP calls.
// Not parallel: swaps http.DefaultTransport.
func TestV0919OwnershipResolve_CoreserveParity(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	graph := newCodeownersFakeGraph()
	pg := newCodeownersFakePG()
	coreMux, _ := v0919RealCoreMux(t, codeownersPGDB(t, pg), graph, nil)
	armed := NewServer(skeletonTestKey).
		WithCodeownersCompute(true).
		WithCodeownersLibrary(coreMux).
		WithCodeownersGraphReady(true).
		WithCodeownersDBReady(true).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		body       string
		wantStatus int
		wantTokens []string
	}{
		{
			name:       "200 batch resolved repo-a and repo-b",
			body:       `{"resources":["repo-a","repo-b"]}`,
			wantStatus: http.StatusOK,
			wantTokens: []string{`"resolved_count":2`, `"team-catalog-a"`, `"service_catalog"`, `"@org/base"`, `"codeowners"`},
		},
		{
			name:       "200 unresolved selector",
			body:       `{"resources":["no-such-resource"]}`,
			wantStatus: http.StatusOK,
			wantTokens: []string{`"unresolved_count":1`, `"status":"unresolved"`, `"reason":"not_found"`},
		},
		{
			name:       "400 empty resources",
			body:       `{"resources":[]}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "400 unknown field",
			body:       `{"resources":["repo-a"],"unexpected":true}`,
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			want := v0919DoReq(coreMux, http.MethodPost, ownershipResolvePath, tc.body, skeletonTestKey, "", accept)
			if want.Code != tc.wantStatus {
				t.Fatalf("%s (accept=%q): standalone coreserve = %d (%s), want %d", tc.name, accept, want.Code, want.Body.String(), tc.wantStatus)
			}
			for _, tok := range tc.wantTokens {
				if !strings.Contains(want.Body.String(), tok) {
					t.Fatalf("%s (accept=%q): standalone body missing %s: %s", tc.name, accept, tok, want.Body.String())
				}
			}
			gotV0 := v0919DoReq(armed, http.MethodPost, ownershipResolvePath, tc.body, skeletonTestKey, "", accept)
			if gotV0.Code != want.Code || gotV0.Body.String() != want.Body.String() {
				t.Fatalf("%s v0 (accept=%q) mismatch:\ngot  %d %s\nwant %d %s", tc.name, accept, gotV0.Code, gotV0.Body.String(), want.Code, want.Body.String())
			}
			gotV1 := v0919DoReq(armed, http.MethodPost, "/api/v1/ownership/resolve", tc.body, skeletonTestKey, "", accept)
			if gotV1.Code != want.Code || gotV1.Body.String() != want.Body.String() {
				t.Fatalf("%s v1 (accept=%q) mismatch:\ngot  %d %s\nwant %d %s", tc.name, accept, gotV1.Code, gotV1.Body.String(), want.Code, want.Body.String())
			}
		}
	}

	if tripwire.calls.Load() != 0 {
		t.Fatalf("http.DefaultTransport received %d outbound calls, want 0", tripwire.calls.Load())
	}
}

// TestV0919OwnershipResolve_ScopedTokenAndSharedKeyParity pins scoped-token
// isolation under unified auth: an empty-grant token short-circuits 200
// unresolved/not_found with 0 graph and 0 PG queries; a repo-a-only token
// resolves repo-a and hides repo-b as unresolved/not_found (resource == nil);
// and all caller classes match standalone coreserve byte-for-byte.
func TestV0919OwnershipResolve_ScopedTokenAndSharedKeyParity(t *testing.T) {
	t.Parallel()

	const (
		emptyToken   = "v0919-scoped-empty"
		grantedToken = "v0919-scoped-repo-a"
	)
	resolver := standaloneScopedResolver{tokens: map[string]coreserve.AuthContext{
		emptyToken: {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-empty",
		},
		grantedToken: {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-repo-a",
			AllowedRepositoryIDs: []string{"repo-a"},
		},
	}}

	graph := newCodeownersFakeGraph()
	pg := newCodeownersFakePG()
	coreMux, authDeps := v0919RealCoreMux(t, codeownersPGDB(t, pg), graph, func(d *coreserve.CoreServeDeps) {
		d.ScopedTokenResolver = resolver
	})
	armed := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(authDeps).
		WithCodeownersCompute(true).
		WithCodeownersLibrary(coreMux).
		WithCodeownersGraphReady(true).
		WithCodeownersDBReady(true).
		Handler(DefaultV0Sunset)

	const reqBody = `{"resources":["repo-a","repo-b"]}`

	type resolveResult struct {
		Selector       string          `json:"selector"`
		Status         string          `json:"status"`
		Reason         string          `json:"reason"`
		RepositoryID   string          `json:"repository_id"`
		Resource       json.RawMessage `json:"resource"`
		EffectiveOwner *struct {
			OwnerRef string `json:"owner_ref"`
			Source   string `json:"source"`
		} `json:"effective_owner"`
	}
	type resolveResp struct {
		Count           int             `json:"count"`
		ResolvedCount   int             `json:"resolved_count"`
		AmbiguousCount  int             `json:"ambiguous_count"`
		UnresolvedCount int             `json:"unresolved_count"`
		Results         []resolveResult `json:"results"`
	}

	// (a) Empty-grant scoped token: 200 unresolved/not_found with 0 graph and 0 PG queries.
	beforeGraph := len(graph.statements())
	beforePG := len(pg.repoReads())
	emptyRec := v0919DoReq(armed, http.MethodPost, ownershipResolvePath, reqBody, emptyToken, "", "")
	if emptyRec.Code != http.StatusOK {
		t.Fatalf("empty-grant POST %s = %d %s, want 200", ownershipResolvePath, emptyRec.Code, emptyRec.Body.String())
	}
	if delta := len(graph.statements()) - beforeGraph; delta != 0 {
		t.Fatalf("empty-grant scoped token ran %d graph queries, want 0", delta)
	}
	if delta := len(pg.repoReads()) - beforePG; delta != 0 {
		t.Fatalf("empty-grant scoped token ran %d PG queries, want 0", delta)
	}
	var emptyBody resolveResp
	if err := json.Unmarshal(emptyRec.Body.Bytes(), &emptyBody); err != nil {
		t.Fatalf("decode empty-grant body: %v", err)
	}
	if emptyBody.Count != 2 || emptyBody.ResolvedCount != 0 || emptyBody.UnresolvedCount != 2 {
		t.Fatalf("empty-grant summary = %+v, want count=2 resolved=0 unresolved=2", emptyBody)
	}
	for i, item := range emptyBody.Results {
		if item.Status != "unresolved" || item.Reason != "not_found" || len(item.Resource) != 0 {
			t.Errorf("empty-grant results[%d] = %+v, want unresolved/not_found with nil resource", i, item)
		}
	}
	wantEmpty := v0919DoReq(coreMux, http.MethodPost, ownershipResolvePath, reqBody, emptyToken, "", "")
	if emptyRec.Body.String() != wantEmpty.Body.String() {
		t.Fatalf("empty-grant parity mismatch:\ngot  %s\nwant %s", emptyRec.Body.String(), wantEmpty.Body.String())
	}

	// (b) Scoped token granted only repo-a resolves repo-a and hides repo-b as unresolved/not_found.
	grantedRec := v0919DoReq(armed, http.MethodPost, ownershipResolvePath, reqBody, grantedToken, "", "")
	wantGranted := v0919DoReq(coreMux, http.MethodPost, ownershipResolvePath, reqBody, grantedToken, "", "")
	if grantedRec.Code != http.StatusOK || grantedRec.Body.String() != wantGranted.Body.String() {
		t.Fatalf("granted-scope parity mismatch:\ngot  %d %s\nwant %d %s", grantedRec.Code, grantedRec.Body.String(), wantGranted.Code, wantGranted.Body.String())
	}
	var grantedBody resolveResp
	if err := json.Unmarshal(grantedRec.Body.Bytes(), &grantedBody); err != nil {
		t.Fatalf("decode granted-scope body: %v", err)
	}
	if grantedBody.Count != 2 || grantedBody.ResolvedCount != 1 || grantedBody.UnresolvedCount != 1 {
		t.Fatalf("granted-scope summary = %+v, want count=2 resolved=1 unresolved=1", grantedBody)
	}
	if grantedBody.Results[0].Status != "resolved" || grantedBody.Results[0].RepositoryID != "repo-a" ||
		grantedBody.Results[0].EffectiveOwner == nil || grantedBody.Results[0].EffectiveOwner.OwnerRef != "team-catalog-a" {
		t.Fatalf("granted-scope results[0] = %+v, want repo-a resolved with team-catalog-a", grantedBody.Results[0])
	}
	if grantedBody.Results[1].Status != "unresolved" || grantedBody.Results[1].Reason != "not_found" ||
		grantedBody.Results[1].RepositoryID != "" || len(grantedBody.Results[1].Resource) != 0 {
		t.Fatalf("granted-scope results[1] = %+v, want repo-b hidden as unresolved/not_found with nil resource", grantedBody.Results[1])
	}

	// (c) Shared key under unified auth matches standalone coreserve byte-for-byte.
	sharedRec := v0919DoReq(armed, http.MethodPost, ownershipResolvePath, reqBody, skeletonTestKey, "", "")
	wantShared := v0919DoReq(coreMux, http.MethodPost, ownershipResolvePath, reqBody, skeletonTestKey, "", "")
	if sharedRec.Code != http.StatusOK || sharedRec.Body.String() != wantShared.Body.String() {
		t.Fatalf("shared-key unified-auth parity mismatch:\ngot  %d %s\nwant %d %s", sharedRec.Code, sharedRec.Body.String(), wantShared.Code, wantShared.Body.String())
	}
}

func TestOpenAPISpec_V0919RoutesServed(t *testing.T) {
	t.Parallel()

	paths := d5ServedPaths(t, "")
	resolveItem, ok := paths[ownershipResolvePath].(map[string]any)
	if !ok {
		t.Fatalf("openapi.json missing %s", ownershipResolvePath)
	}
	postOp, ok := resolveItem["post"].(map[string]any)
	if !ok || postOp["operationId"] != "resolveResourceOwners" {
		t.Fatalf("openapi %s post op = %v, want operationId=resolveResourceOwners", ownershipResolvePath, postOp)
	}
	ownersItem, _ := paths[codeownersTarget].(map[string]any)
	ownersGet, _ := ownersItem["get"].(map[string]any)
	rawParams, _ := ownersGet["parameters"].([]any)
	paramNames := map[string]bool{}
	for _, raw := range rawParams {
		if m, ok := raw.(map[string]any); ok {
			if name, ok := m["name"].(string); ok {
				paramNames[name] = true
			}
		}
	}
	for _, wantParam := range []string{"repository_id", "repository_ids", "owner_ref", "after_repository_id"} {
		if !paramNames[wantParam] {
			t.Errorf("openapi GET %s missing parameter %q (got %v)", codeownersTarget, wantParam, paramNames)
		}
	}
}

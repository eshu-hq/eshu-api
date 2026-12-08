// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// v0912ReadSpecKeys claims the new GET path mounted in Wave 2B
// (go/coreserve v0.9.12) for TestD5Wiring_NoUndocumentedGETs.
var v0912ReadSpecKeys = []string{securityToxicCombinationsPath}

type v0912FakeGraph struct{ calls atomic.Int64 }

func (g *v0912FakeGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	g.calls.Add(1)
	if strings.Contains(cypher, "MATCH (f:ToxicCombinationFinding)") {
		if allowed, ok := params["allowed_scope_ids"].([]string); ok && !slices.Contains(allowed, "scope-prod") {
			return nil, nil
		}
		if hostUID, ok := params["uid"].(string); ok && hostUID != "cr:ec2:i-0abc1234" {
			return nil, nil
		}
		return []map[string]any{{
			"uid": "tcf:ec2:i-0abc1234:public-imds-admin", "rule_id": "ec2_public_imdsv1_broad_iam",
			"title": "Internet-exposed EC2 host with IMDSv1 and broad IAM role", "severity": "critical",
			"risk_score": int64(90), "factor_count": int64(3),
			"factors_json":       `[{"factor_id":"public_ip","category":"exposure","weight":30,"summary":"Host has public IP","evidence_ids":["ev-1"],"provenance":"aws_ec2"}]`,
			"evidence_ids":       []any{"ev-1", "ev-2"},
			"omitted_collectors": []any{"ssm"},
			"host_uid":           "cr:ec2:i-0abc1234", "host_arn": "arn:aws:ec2:us-east-1:123456789012:instance/i-0abc1234",
			"host_resource_id": "i-0abc1234", "host_name": "payments-api-prod-1",
			"account_id": "123456789012", "region": "us-east-1", "environment": "prod",
		}}, nil
	}
	if strings.Contains(cypher, "MATCH (h:CloudResource") {
		uid, _ := params["uid"].(string)
		inst, _ := params["instance_id"].(string)
		if uid == "cr:ec2:i-0abc1234" || inst == "i-0abc1234" {
			return []map[string]any{{
				"uid": "cr:ec2:i-0abc1234", "arn": "arn:aws:ec2:us-east-1:123456789012:instance/i-0abc1234",
				"resource_id": "i-0abc1234", "name": "payments-api-prod-1",
				"resource_type": "aws_ec2_instance", "state": "running",
				"account_id": "123456789012", "region": "us-east-1", "environment": "prod",
				"instance_profile_arn": "arn:aws:iam::123456789012:instance-profile/payments-role",
				"scope_id":             "scope-prod", "repo_id": "repo-payments", "owning_repo_id": "repo-payments",
				"public_ip_associated": true, "imds_v2_required": false,
				"imds_http_endpoint": "enabled", "imds_http_put_hop_limit": int64(2),
				"labels": []any{"CloudResource"},
			}}, nil
		}
	}
	return nil, nil
}

func (g *v0912FakeGraph) RunSingle(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
	g.calls.Add(1)
	return nil, nil
}

func v0912RealCoreMux(t *testing.T, graph coreserve.GraphQuery, customize func(*coreserve.CoreServeDeps)) (http.Handler, coreserve.CoreServeDeps) {
	t.Helper()
	deps := coreserve.CoreServeDeps{
		DB:                        nil, // graph-only: proves zero Postgres dependency
		Graph:                     graph,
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

func v0912DoReq(h http.Handler, method, target, body, bearer, cookie string) *httptest.ResponseRecorder {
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
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestV0912ReadRoutes_FlagReadinessAndAuthMatrix pins flag OFF/ON,
// trailing-slash twins, graph-only readiness (DB unready still serves
// 200 while graph unready fails closed 503 before touching the
// library), auth denials, and bad-method isolation.
func TestV0912ReadRoutes_FlagReadinessAndAuthMatrix(t *testing.T) {
	t.Parallel()

	graph := &v0912FakeGraph{}
	coreMux, _ := v0912RealCoreMux(t, graph, nil)
	var libCalls atomic.Int64
	countedLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		libCalls.Add(1)
		coreMux.ServeHTTP(w, r)
	})

	// DB intentionally unready (WithImpactDBReady(false)) to prove needsDB=false.
	armedGraphOnly := NewServer(skeletonTestKey).
		WithImpactCompute(true).
		WithImpactLibrary(countedLib).
		WithImpactGraphReady(true).
		WithImpactDBReady(false).
		Handler(DefaultV0Sunset)

	off := NewServer(skeletonTestKey).
		WithImpactCompute(false).
		WithImpactLibrary(countedLib).
		WithImpactGraphReady(true).
		Handler(DefaultV0Sunset)

	unreadyGraph := NewServer(skeletonTestKey).
		WithImpactCompute(true).
		WithImpactLibrary(countedLib).
		WithImpactGraphReady(false).
		WithImpactDBReady(true).
		Handler(DefaultV0Sunset)

	unwiredLib := NewServer(skeletonTestKey).
		WithImpactCompute(true).
		WithImpactGraphReady(true).
		Handler(DefaultV0Sunset)

	routes := []struct {
		name      string
		method    string
		badMethod string
		path      string
		body      string
	}{
		{
			name:      "toxic-combinations",
			method:    http.MethodGet,
			badMethod: http.MethodPost,
			path:      securityToxicCombinationsPath,
		},
		{
			name:      "host-blast-radius",
			method:    http.MethodPost,
			badMethod: http.MethodGet,
			path:      impactHostBlastRadiusPath,
			body:      `{"instance_id":"i-0abc1234"}`,
		},
	}

	for _, rt := range routes {
		// Unauthenticated, wrong key, foreign token without unified auth, junk cookie -> 401.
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
			for _, target := range []string{rt.path, rt.path + "/"} {
				rec := v0912DoReq(armedGraphOnly, rt.method, target, rt.body, authCase.bearer, authCase.cookie)
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("%s %s (%s) = %d, want 401", rt.method, target, authCase.label, rec.Code)
				}
			}
		}

		// Flag OFF -> local 503 on exact path and trailing-slash twin, zero library contact.
		for _, target := range []string{rt.path, rt.path + "/"} {
			rec := v0912DoReq(off, rt.method, target, rt.body, skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("flag OFF %s %s = %d, want 503", rt.method, target, rec.Code)
			}
			assertBackendUnavailable(t, rec)
		}

		// Flag ON + graph unready or library nil -> local 503 before touching library.
		for _, unready := range []struct {
			label string
			h     http.Handler
		}{
			{"graph-unready", unreadyGraph},
			{"library-nil", unwiredLib},
		} {
			rec := v0912DoReq(unready.h, rt.method, rt.path, rt.body, skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s %s %s = %d, want 503", unready.label, rt.method, rt.path, rec.Code)
			}
			assertBackendUnavailable(t, rec)
		}

		// Bad HTTP method on eshu-api never reaches impactLibrary (401 unauth, local 503 authed);
		// on standalone coreserve it answers 405 Method Not Allowed.
		if rec := v0912DoReq(armedGraphOnly, rt.badMethod, rt.path, "", "", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("bad method unauth %s %s = %d, want 401", rt.badMethod, rt.path, rec.Code)
		}
		if rec := v0912DoReq(armedGraphOnly, rt.badMethod, rt.path, "", skeletonTestKey, ""); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("bad method authed %s %s = %d, want 503", rt.badMethod, rt.path, rec.Code)
		}
		if rec := v0912DoReq(coreMux, rt.badMethod, rt.path, "", skeletonTestKey, ""); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("standalone coreserve bad method %s %s = %d, want 405", rt.badMethod, rt.path, rec.Code)
		}
	}

	if got := libCalls.Load(); got != 0 {
		t.Fatalf("library was invoked %d times by unauth/off/unready/bad-method probes, want 0", got)
	}

	// Flag ON + graph ready + DB UNREADY -> STILL serves 200 (proves needsDB=false)!
	for _, rt := range routes {
		rec := v0912DoReq(armedGraphOnly, rt.method, rt.path, rt.body, skeletonTestKey, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("graph-only (DB unready) %s %s = %d (%s), want 200", rt.method, rt.path, rec.Code, rec.Body.String())
		}
		// Trailing-slash twin delegates to coreserve library (matches core's 404).
		slashRec := v0912DoReq(armedGraphOnly, rt.method, rt.path+"/", rt.body, skeletonTestKey, "")
		wantSlash := v0912DoReq(coreMux, rt.method, rt.path+"/", rt.body, skeletonTestKey, "")
		if slashRec.Code != wantSlash.Code {
			t.Fatalf("trailing-slash %s %s/ = %d, want coreserve %d", rt.method, rt.path, slashRec.Code, wantSlash.Code)
		}
	}
	if libCalls.Load() < 4 {
		t.Fatalf("expected >=4 library calls for exact + slash twins, got %d", libCalls.Load())
	}
}

// TestV0912ReadRoutes_CoreserveParity proves byte-for-byte parity
// against standalone coreserve.NewCoreServeMux across /api/v0 and
// /api/v1 with zero outbound HTTP transport calls. Not parallel: swaps
// http.DefaultTransport.
func TestV0912ReadRoutes_CoreserveParity(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	graph := &v0912FakeGraph{}
	coreMux, _ := v0912RealCoreMux(t, graph, nil)
	armed := NewServer(skeletonTestKey).
		WithImpactCompute(true).
		WithImpactLibrary(coreMux).
		WithImpactGraphReady(true).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		method     string
		v0Target   string
		v1Target   string
		body       string
		wantStatus int
		wantTokens []string
	}{
		{
			name:       "toxic-combinations 200 with finding",
			method:     http.MethodGet,
			v0Target:   "/api/v0/security/toxic-combinations?severity=critical&limit=10",
			v1Target:   "/api/v1/security/toxic-combinations?severity=critical&limit=10",
			wantStatus: http.StatusOK,
			wantTokens: []string{`"tcf:ec2:i-0abc1234:public-imds-admin"`, `"risk_score":90`, `"i-0abc1234"`},
		},
		{
			name:       "toxic-combinations 400 invalid severity",
			method:     http.MethodGet,
			v0Target:   "/api/v0/security/toxic-combinations?severity=bogus",
			v1Target:   "/api/v1/security/toxic-combinations?severity=bogus",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "host-blast-radius 200 resolved host dossier",
			method:     http.MethodPost,
			v0Target:   "/api/v0/impact/host-blast-radius",
			v1Target:   "/api/v1/impact/host-blast-radius",
			body:       `{"instance_id":"i-0abc1234","limit":10}`,
			wantStatus: http.StatusOK,
			wantTokens: []string{`"found":true`, `"payments-api-prod-1"`, `"ingress_edge"`, `"host_posture_and_cves"`, `"iam_blast_radius"`, `"vpc_lateral_reachability"`, `"code_and_iac_ownership"`, `"forensic_log_locations"`},
		},
		{
			name:       "host-blast-radius 200 unknown host",
			method:     http.MethodPost,
			v0Target:   "/api/v0/impact/host-blast-radius",
			v1Target:   "/api/v1/impact/host-blast-radius",
			body:       `{"instance_id":"i-missing"}`,
			wantStatus: http.StatusOK,
			wantTokens: []string{`"found":false`},
		},
		{
			name:       "host-blast-radius 400 missing selector",
			method:     http.MethodPost,
			v0Target:   "/api/v0/impact/host-blast-radius",
			v1Target:   "/api/v1/impact/host-blast-radius",
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "host-blast-radius 400 unknown field",
			method:     http.MethodPost,
			v0Target:   "/api/v0/impact/host-blast-radius",
			v1Target:   "/api/v1/impact/host-blast-radius",
			body:       `{"instance_id":"i-0abc1234","unexpected":true}`,
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		want := v0912DoReq(coreMux, tc.method, tc.v0Target, tc.body, skeletonTestKey, "")
		if want.Code != tc.wantStatus {
			t.Fatalf("%s: standalone coreserve = %d (%s), want %d", tc.name, want.Code, want.Body.String(), tc.wantStatus)
		}
		for _, tok := range tc.wantTokens {
			if !strings.Contains(want.Body.String(), tok) {
				t.Fatalf("%s: standalone coreserve body missing %s: %s", tc.name, tok, want.Body.String())
			}
		}
		gotV0 := v0912DoReq(armed, tc.method, tc.v0Target, tc.body, skeletonTestKey, "")
		if gotV0.Code != want.Code || gotV0.Body.String() != want.Body.String() {
			t.Fatalf("%s v0 mismatch:\ngot  %d %s\nwant %d %s", tc.name, gotV0.Code, gotV0.Body.String(), want.Code, want.Body.String())
		}
		gotV1 := v0912DoReq(armed, tc.method, tc.v1Target, tc.body, skeletonTestKey, "")
		if gotV1.Code != want.Code || gotV1.Body.String() != want.Body.String() {
			t.Fatalf("%s v1 mismatch:\ngot  %d %s\nwant %d %s", tc.name, gotV1.Code, gotV1.Body.String(), want.Code, want.Body.String())
		}
	}

	if tripwire.calls.Load() != 0 {
		t.Fatalf("http.DefaultTransport received %d outbound calls, want 0", tripwire.calls.Load())
	}
}

// TestV0912ReadRoutes_ScopedTokenAndSharedKeyParity pins scoped-token
// isolation (empty grant short-circuits with zero graph reads; granted
// scope returns scoped results matching standalone coreserve) alongside
// shared-key parity under unified auth.
func TestV0912ReadRoutes_ScopedTokenAndSharedKeyParity(t *testing.T) {
	t.Parallel()

	const (
		emptyToken   = "v0912-scoped-empty"
		grantedToken = "v0912-scoped-prod"
	)
	resolver := standaloneScopedResolver{tokens: map[string]coreserve.AuthContext{
		emptyToken: {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-empty",
		},
		grantedToken: {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-prod",
			AllowedRepositoryIDs: []string{"scope-prod", "repo-payments"},
		},
	}}

	graph := &v0912FakeGraph{}
	coreMux, authDeps := v0912RealCoreMux(t, graph, func(d *coreserve.CoreServeDeps) {
		d.ScopedTokenResolver = resolver
	})
	armed := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(authDeps).
		WithImpactCompute(true).
		WithImpactLibrary(coreMux).
		WithImpactGraphReady(true).
		Handler(DefaultV0Sunset)

	// Empty grant short-circuits with zero graph reads on both routes.
	before := graph.calls.Load()
	emptyToxic := v0912DoReq(armed, http.MethodGet, securityToxicCombinationsPath, "", emptyToken, "")
	if emptyToxic.Code != http.StatusOK || !strings.Contains(emptyToxic.Body.String(), `"count":0`) || !strings.Contains(emptyToxic.Body.String(), `"scoped":true`) {
		t.Fatalf("empty-grant toxic-combinations = %d %s", emptyToxic.Code, emptyToxic.Body.String())
	}
	emptyHost := v0912DoReq(armed, http.MethodPost, impactHostBlastRadiusPath, `{"instance_id":"i-0abc1234"}`, emptyToken, "")
	if emptyHost.Code != http.StatusOK || !strings.Contains(emptyHost.Body.String(), `"found":false`) || !strings.Contains(emptyHost.Body.String(), `"scoped":true`) {
		t.Fatalf("empty-grant host-blast-radius = %d %s", emptyHost.Code, emptyHost.Body.String())
	}
	if delta := graph.calls.Load() - before; delta != 0 {
		t.Fatalf("empty-grant scoped tokens executed %d graph queries, want 0", delta)
	}

	// Granted scoped token & shared key both match standalone coreserve byte-for-byte.
	for _, token := range []string{grantedToken, skeletonTestKey} {
		for _, tc := range []struct {
			method string
			path   string
			body   string
		}{
			{http.MethodGet, securityToxicCombinationsPath, ""},
			{http.MethodPost, impactHostBlastRadiusPath, `{"instance_id":"i-0abc1234"}`},
		} {
			want := v0912DoReq(coreMux, tc.method, tc.path, tc.body, token, "")
			got := v0912DoReq(armed, tc.method, tc.path, tc.body, token, "")
			if got.Code != http.StatusOK || got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("token %q %s %s mismatch:\ngot  %d %s\nwant %d %s", token, tc.method, tc.path, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
		}
	}
}

// TestV0912ReadRoutes_DefaultTerminalFamilyAndZeroCore pins family
// classification, the default fallback terminal, and static zero-core
// certification for both Wave 2B local terminals.
func TestV0912ReadRoutes_DefaultTerminalFamilyAndZeroCore(t *testing.T) {
	t.Parallel()

	if got := classifyFamily(securityToxicCombinationsPath); got != "security" {
		t.Fatalf("classifyFamily(toxic-combinations) = %q, want security", got)
	}
	if got := classifyFamily("/api/v1/security/toxic-combinations"); got != "security" {
		t.Fatalf("classifyFamily(v1 toxic-combinations) = %q, want security", got)
	}
	if got := classifyFamily(impactHostBlastRadiusPath); got != "impact" {
		t.Fatalf("classifyFamily(host-blast-radius) = %q, want impact", got)
	}

	srv := NewServer(skeletonTestKey)
	rec := httptest.NewRecorder()
	srv.v0912ReadTerminal(v0912ReadRoute{Method: http.MethodGet, Path: "/api/v0/unknown"})(rec, httptest.NewRequest(http.MethodGet, "/api/v0/unknown", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("default terminal status = %d, want 503", rec.Code)
	}

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET " + securityToxicCombinationsPath, Handler: "Server.serveSecurityToxicCombinationsLocal", Credential: "shared-key"},
		{Pattern: "POST " + impactHostBlastRadiusPath, Handler: "Server.serveImpactHostBlastRadiusLocal", Credential: "shared-key"},
	})
}

// TestOpenAPISpec_V0912RoutesServed proves GET /api/v0/openapi.json
// serves both Wave 2B operations and the #12372 Cloudflare provider
// enum additions.
func TestOpenAPISpec_V0912RoutesServed(t *testing.T) {
	t.Parallel()

	handler := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)
	rec := v0912DoReq(handler, http.MethodGet, "/api/v0/openapi.json", "", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v0/openapi.json = %d, want 200", rec.Code)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("unmarshal openapi.json: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	for _, want := range []struct {
		path   string
		method string
		opID   string
	}{
		{securityToxicCombinationsPath, "get", "listToxicCombinations"},
		{impactHostBlastRadiusPath, "post", "investigateHostBlastRadius"},
	} {
		item, ok := paths[want.path].(map[string]any)
		if !ok {
			t.Fatalf("openapi.json missing path %q", want.path)
		}
		op, ok := item[want.method].(map[string]any)
		if !ok {
			t.Fatalf("openapi.json missing %s under %q", want.method, want.path)
		}
		if got, _ := op["operationId"].(string); got != want.opID {
			t.Fatalf("%s %s operationId = %q, want %q", want.method, want.path, got, want.opID)
		}
	}
	if !strings.Contains(rec.Body.String(), `"cloudflare"`) {
		t.Fatalf("openapi.json missing #12372 cloudflare provider enum")
	}
}

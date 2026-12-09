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

// v0913ReadSpecKeys claims the new GET path mounted in Wave 2B
// (go/coreserve v0.9.13) for TestD5Wiring_NoUndocumentedGETs.
var v0913ReadSpecKeys = []string{securityFindingsPath}

type v0913FakeGraph struct{ calls atomic.Int64 }

func (g *v0913FakeGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	g.calls.Add(1)
	if strings.Contains(cypher, "MATCH (f:CloudSecurityFinding {uid: target_finding_uid})-[:AFFECTS]->(r:CloudResource)") {
		return []map[string]any{{
			"finding_uid":   "csf:aws:123456789012:us-east-1:gd-finding-1",
			"uid":           "cr:ec2:i-0abc1234",
			"arn":           "arn:aws:ec2:us-east-1:123456789012:instance/i-0abc1234",
			"resource_id":   "i-0abc1234",
			"resource_type": "aws_ec2_instance",
		}}, nil
	}
	if strings.Contains(cypher, "<-[:AFFECTS]-(f:CloudSecurityFinding)") {
		if strings.Contains(cypher, "NOT ") {
			return nil, nil
		}
		if allowed, ok := params["allowed_scope_ids"].([]string); ok && !slices.Contains(allowed, "scope-prod") {
			return nil, nil
		}
		return []map[string]any{{
			"uid":                   "csf:aws:123456789012:us-east-1:gd-finding-1",
			"source_service":        "guardduty",
			"source_services":       []any{"guardduty", "securityhub"},
			"finding_id":            "gd-finding-1",
			"finding_type":          "UnauthorizedAccess:EC2/SSHBruteForce",
			"severity_label":        "HIGH",
			"severity_rank":         int64(4),
			"record_state":          "ACTIVE",
			"category":              "unauthorized_access",
			"title":                 "SSH brute force against EC2 host",
			"severity_score":        8.0,
			"last_seen_at":          "2026-12-08T12:00:00Z",
			"console_url":           "https://us-east-1.console.aws.amazon.com/guardduty/home?region=us-east-1#/findings?search=id%3Dgd-finding-1",
			"scope_id":              "scope-prod",
			"scope_ids":             []any{"scope-prod"},
			"matched_resource_uid":  "cr:ec2:i-0abc1234",
			"matched_resource_arn":  "arn:aws:ec2:us-east-1:123456789012:instance/i-0abc1234",
			"matched_resource_id":   "i-0abc1234",
			"matched_resource_type": "aws_ec2_instance",
		}}, nil
	}
	if strings.Contains(cypher, "MATCH (f:CloudSecurityFinding)") {
		if allowed, ok := params["allowed_scope_ids"].([]string); ok && !slices.Contains(allowed, "scope-prod") {
			return nil, nil
		}
		return []map[string]any{{
			"uid":                     "csf:aws:123456789012:us-east-1:gd-finding-1",
			"provider":                "aws",
			"source_service":          "guardduty",
			"source_services":         []any{"guardduty", "securityhub"},
			"account_id":              "123456789012",
			"region":                  "us-east-1",
			"finding_id":              "gd-finding-1",
			"dedup_key":               "dk-1",
			"finding_type":            "UnauthorizedAccess:EC2/SSHBruteForce",
			"severity_label":          "HIGH",
			"severity_rank":           int64(4),
			"record_state":            "ACTIVE",
			"product_name":            "GuardDuty",
			"finding_arn":             "arn:aws:guardduty:us-east-1:123456789012:detector/det1/finding/gd-finding-1",
			"detector_id":             "det1",
			"category":                "unauthorized_access",
			"title":                   "SSH brute force against EC2 host",
			"severity_score":          8.0,
			"workflow_status":         "NEW",
			"first_seen_at":           "2026-12-01T00:00:00Z",
			"last_seen_at":            "2026-12-08T12:00:00Z",
			"event_count":             int64(7),
			"action_type":             "NETWORK_CONNECTION",
			"action_summary_json":     `{"service":"ec2"}`,
			"actor_summary_json":      `{"ip":"198.51.100.10"}`,
			"affected_resources_json": `[]`,
			"console_url":             "https://us-east-1.console.aws.amazon.com/guardduty/home?region=us-east-1#/findings?search=id%3Dgd-finding-1",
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

func (g *v0913FakeGraph) RunSingle(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
	g.calls.Add(1)
	return nil, nil
}

// TestV0913ReadRoutes_FlagReadinessAndAuthMatrix pins flag OFF/ON,
// trailing-slash twins, graph-only readiness (DB unready still serves
// 200 while graph unready fails closed 503 before touching the
// library), auth denials, and bad-method isolation.
func TestV0913ReadRoutes_FlagReadinessAndAuthMatrix(t *testing.T) {
	t.Parallel()

	graph := &v0913FakeGraph{}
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
		for _, target := range []string{securityFindingsPath, securityFindingsPath + "/"} {
			rec := v0912DoReq(armedGraphOnly, http.MethodGet, target, "", authCase.bearer, authCase.cookie)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("GET %s (%s) = %d, want 401", target, authCase.label, rec.Code)
			}
		}
	}

	// Flag OFF -> local 503 on exact path and trailing-slash twin, zero library contact.
	for _, target := range []string{securityFindingsPath, securityFindingsPath + "/"} {
		rec := v0912DoReq(off, http.MethodGet, target, "", skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("flag OFF GET %s = %d, want 503", target, rec.Code)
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
		rec := v0912DoReq(unready.h, http.MethodGet, securityFindingsPath, "", skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s GET %s = %d, want 503", unready.label, securityFindingsPath, rec.Code)
		}
		assertBackendUnavailable(t, rec)
	}

	// Bad HTTP method on eshu-api never reaches impactLibrary (401 unauth, local 503 authed);
	// on standalone coreserve it answers 405 Method Not Allowed.
	if rec := v0912DoReq(armedGraphOnly, http.MethodPost, securityFindingsPath, "", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad method unauth POST %s = %d, want 401", securityFindingsPath, rec.Code)
	}
	if rec := v0912DoReq(armedGraphOnly, http.MethodPost, securityFindingsPath, "", skeletonTestKey, ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("bad method authed POST %s = %d, want 503", securityFindingsPath, rec.Code)
	}
	if rec := v0912DoReq(coreMux, http.MethodPost, securityFindingsPath, "", skeletonTestKey, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("standalone coreserve bad method POST %s = %d, want 405", securityFindingsPath, rec.Code)
	}

	if got := libCalls.Load(); got != 0 {
		t.Fatalf("library was invoked %d times by unauth/off/unready/bad-method probes, want 0", got)
	}

	// Flag ON + graph ready + DB UNREADY -> STILL serves 200 (proves needsDB=false)!
	rec := v0912DoReq(armedGraphOnly, http.MethodGet, securityFindingsPath, "", skeletonTestKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("graph-only (DB unready) GET %s = %d (%s), want 200", securityFindingsPath, rec.Code, rec.Body.String())
	}
	// Trailing-slash twin delegates to coreserve library (matches core's 404).
	slashRec := v0912DoReq(armedGraphOnly, http.MethodGet, securityFindingsPath+"/", "", skeletonTestKey, "")
	wantSlash := v0912DoReq(coreMux, http.MethodGet, securityFindingsPath+"/", "", skeletonTestKey, "")
	if slashRec.Code != wantSlash.Code {
		t.Fatalf("trailing-slash GET %s/ = %d, want coreserve %d", securityFindingsPath, slashRec.Code, wantSlash.Code)
	}
	if libCalls.Load() < 2 {
		t.Fatalf("expected >=2 library calls for exact + slash twins, got %d", libCalls.Load())
	}
}

// TestV0913ReadRoutes_CoreserveParity proves byte-for-byte parity
// against standalone coreserve.NewCoreServeMux across /api/v0 and
// /api/v1 for GET /api/v0/security/findings and the 7th
// active_security_findings section on POST /api/v0/impact/host-blast-radius,
// with zero outbound HTTP transport calls. Not parallel: swaps
// http.DefaultTransport.
func TestV0913ReadRoutes_CoreserveParity(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	graph := &v0913FakeGraph{}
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
			name:       "security-findings 200 with finding and affected resource",
			method:     http.MethodGet,
			v0Target:   "/api/v0/security/findings?severity=HIGH&limit=10",
			v1Target:   "/api/v1/security/findings?severity=HIGH&limit=10",
			wantStatus: http.StatusOK,
			wantTokens: []string{`"csf:aws:123456789012:us-east-1:gd-finding-1"`, `"gd-finding-1"`, `"guardduty"`, `"i-0abc1234"`},
		},
		{
			name:       "security-findings 400 invalid severity",
			method:     http.MethodGet,
			v0Target:   "/api/v0/security/findings?severity=bogus",
			v1Target:   "/api/v1/security/findings?severity=bogus",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "security-findings 400 invalid status",
			method:     http.MethodGet,
			v0Target:   "/api/v0/security/findings?status=BOGUS",
			v1Target:   "/api/v1/security/findings?status=BOGUS",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "host-blast-radius 200 includes 7th active_security_findings section",
			method:     http.MethodPost,
			v0Target:   "/api/v0/impact/host-blast-radius",
			v1Target:   "/api/v1/impact/host-blast-radius",
			body:       `{"instance_id":"i-0abc1234","limit":10}`,
			wantStatus: http.StatusOK,
			wantTokens: []string{`"found":true`, `"active_security_findings"`, `"gd-finding-1"`},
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

// TestV0913ReadRoutes_ScopedTokenAndSharedKeyParity pins scoped-token
// isolation (empty grant short-circuits with zero graph reads; granted
// scope returns scoped results matching standalone coreserve) alongside
// shared-key parity under unified auth.
func TestV0913ReadRoutes_ScopedTokenAndSharedKeyParity(t *testing.T) {
	t.Parallel()

	const (
		emptyToken   = "v0913-scoped-empty"
		grantedToken = "v0913-scoped-prod"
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

	graph := &v0913FakeGraph{}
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

	// Empty grant short-circuits with zero graph reads.
	before := graph.calls.Load()
	emptyFindings := v0912DoReq(armed, http.MethodGet, securityFindingsPath, "", emptyToken, "")
	if emptyFindings.Code != http.StatusOK || !strings.Contains(emptyFindings.Body.String(), `"count":0`) || !strings.Contains(emptyFindings.Body.String(), `"scoped":true`) {
		t.Fatalf("empty-grant security/findings = %d %s", emptyFindings.Code, emptyFindings.Body.String())
	}
	if delta := graph.calls.Load() - before; delta != 0 {
		t.Fatalf("empty-grant scoped token executed %d graph queries, want 0", delta)
	}

	// Granted scoped token & shared key both match standalone coreserve byte-for-byte.
	for _, token := range []string{grantedToken, skeletonTestKey} {
		for _, tc := range []struct {
			method string
			path   string
			body   string
		}{
			{http.MethodGet, securityFindingsPath, ""},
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

// TestV0913ReadRoutes_DefaultTerminalFamilyAndZeroCore pins family
// classification, the default fallback terminal, and static zero-core
// certification for the v0.9.13 local terminal.
func TestV0913ReadRoutes_DefaultTerminalFamilyAndZeroCore(t *testing.T) {
	t.Parallel()

	if got := classifyFamily(securityFindingsPath); got != "security" {
		t.Fatalf("classifyFamily(security/findings) = %q, want security", got)
	}
	if got := classifyFamily("/api/v1/security/findings"); got != "security" {
		t.Fatalf("classifyFamily(v1 security/findings) = %q, want security", got)
	}

	srv := NewServer(skeletonTestKey)
	rec := httptest.NewRecorder()
	srv.v0913ReadTerminal(v0913ReadRoute{Method: http.MethodGet, Path: "/api/v0/unknown"})(rec, httptest.NewRequest(http.MethodGet, "/api/v0/unknown", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("default terminal status = %d, want 503", rec.Code)
	}

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET " + securityFindingsPath, Handler: "Server.serveSecurityFindingsLocal", Credential: "shared-key"},
	})
}

// TestOpenAPISpec_V0913RoutesServed proves GET /api/v0/openapi.json
// serves GET /api/v0/security/findings and documents the 7th
// active_security_findings section on POST /api/v0/impact/host-blast-radius.
func TestOpenAPISpec_V0913RoutesServed(t *testing.T) {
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
	item, ok := paths[securityFindingsPath].(map[string]any)
	if !ok {
		t.Fatalf("openapi.json missing path %q", securityFindingsPath)
	}
	op, ok := item["get"].(map[string]any)
	if !ok {
		t.Fatalf("openapi.json missing get under %q", securityFindingsPath)
	}
	if got, _ := op["operationId"].(string); got != "listCloudSecurityFindings" {
		t.Fatalf("GET %s operationId = %q, want listCloudSecurityFindings", securityFindingsPath, got)
	}
	if scoped, ok := op["x-scoped-token-support"].(bool); !ok || !scoped {
		t.Fatalf("GET %s x-scoped-token-support = %v, want true", securityFindingsPath, op["x-scoped-token-support"])
	}
	if !strings.Contains(rec.Body.String(), `"active_security_findings"`) {
		t.Fatalf("openapi.json missing active_security_findings section on host-blast-radius")
	}
}

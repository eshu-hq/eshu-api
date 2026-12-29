// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

// edgeCloudflareFakeGraph answers the Cloudflare edge Cypher with one
// DNS record row, one zone row, and a summary row so a mounted route
// renders a non-empty envelope. It counts calls so a test can prove
// the graph leg was (or was not) reached.
type edgeCloudflareFakeGraph struct{ calls atomic.Int64 }

func (g *edgeCloudflareFakeGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	g.calls.Add(1)
	switch {
	case strings.Contains(cypher, "resource_type: 'cloudflare_dns_record'") && strings.Contains(cypher, "RETURN r.uid AS uid"):
		return []map[string]any{{
			"uid": "cf:dns:api-example", "resource_id": "rec-1", "name": "api.example.com",
			"account_id": "cf-acct-1", "state": "active", "proxied": true,
			"origin_bypass_state": "protected", "origin_bypass_risk": false,
			"origin_bypass_reason": "", "matched_origin_uid": "",
		}}, nil
	case params["resource_type"] == "cloudflare_zone":
		return []map[string]any{{
			"uid": "cf:zone:example", "resource_id": "zone-1", "resource_type": "cloudflare_zone",
			"name": "example.com", "account_id": "cf-acct-1", "state": "active",
		}}, nil
	default:
		return nil, nil
	}
}

func (g *edgeCloudflareFakeGraph) RunSingle(_ context.Context, cypher string, _ map[string]any) (map[string]any, error) {
	g.calls.Add(1)
	if strings.Contains(cypher, "AS total_dns_records") {
		return map[string]any{
			"total_dns_records": int64(1), "proxied_records": int64(1),
			"origin_bypass_risks": int64(0), "protected_records": int64(1),
		}, nil
	}
	return nil, nil
}

// edgeCloudflareTargets are the console's two live request shapes from
// eshu-hq/eshu-api#929 plus the bare path.
var edgeCloudflareTargets = []string{
	securityEdgeCloudflarePath,
	securityEdgeCloudflarePath + "?limit=25&offset=0&section=all",
	securityEdgeCloudflarePath + "?limit=100",
}

// TestEdgeCloudflareRoute_ServedNativelyNotCatchAll is the #929
// regression: before the mount, every console shape fell through to
// the /api/ catch-all and answered 503 backend_unavailable
// (reason=unconfigured, via=relay). Armed on the impact lane it must
// answer 200 with the security.edge.cloudflare truth envelope.
func TestEdgeCloudflareRoute_ServedNativelyNotCatchAll(t *testing.T) {
	t.Parallel()

	graph := &edgeCloudflareFakeGraph{}
	coreMux, _ := v0912RealCoreMux(t, graph, nil)
	armed := NewServer(skeletonTestKey).
		WithImpactLibrary(coreMux).WithImpactGraphReady(true).WithImpactDBReady(false).
		Handler(DefaultV0Sunset)

	for _, target := range edgeCloudflareTargets {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		req.Header.Set("Accept", localquery.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		armed.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("armed GET %s = %d %s, want 200 (graph-only route must not need the impact DB)", target, rec.Code, rec.Body.String())
		}
		var env struct {
			Data struct {
				DNSRecords []struct {
					UID string `json:"uid"`
				} `json:"dns_records"`
				Pagination        map[string]any            `json:"pagination"`
				SectionPagination map[string]map[string]any `json:"section_pagination"`
			} `json:"data"`
			Truth *struct {
				Capability string `json:"capability"`
				Basis      string `json:"basis"`
			} `json:"truth"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("armed GET %s body is not an envelope: %v: %s", target, err, rec.Body.String())
		}
		if len(env.Data.DNSRecords) != 1 || env.Data.DNSRecords[0].UID != "cf:dns:api-example" {
			t.Fatalf("armed GET %s dns_records = %+v, want the one graph row", target, env.Data.DNSRecords)
		}
		if env.Data.Pagination == nil || env.Data.SectionPagination["dns_records"] == nil {
			t.Fatalf("armed GET %s missing pagination metadata: %s", target, rec.Body.String())
		}
		if env.Truth == nil || env.Truth.Capability != "security.edge.cloudflare" || env.Truth.Basis != "authoritative_graph" {
			t.Fatalf("armed GET %s truth = %+v, want capability security.edge.cloudflare basis authoritative_graph: %s", target, env.Truth, rec.Body.String())
		}
	}
	if graph.calls.Load() == 0 {
		t.Fatal("armed route never reached the graph: the impact lane did not serve it")
	}
}

// TestEdgeCloudflareRoute_FlagReadinessAndAuthMatrix pins the gate 401s,
// the lane-off, graph-not-ready, and unwired local 503s, and the
// trailing-slash twin, with the library untouched on every refused leg.
// The unready body names the impact lane, proving the request no longer
// reaches the catch-all's "local compute lane is not configured" 503.
func TestEdgeCloudflareRoute_FlagReadinessAndAuthMatrix(t *testing.T) {
	t.Parallel()

	coreMux, _ := v0912RealCoreMux(t, &edgeCloudflareFakeGraph{}, nil)
	var libCalls atomic.Int64
	countedLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		libCalls.Add(1)
		coreMux.ServeHTTP(w, r)
	})

	armed := NewServer(skeletonTestKey).
		WithImpactLibrary(countedLib).WithImpactGraphReady(true).WithImpactDBReady(false).
		Handler(DefaultV0Sunset)
	unready := NewServer(skeletonTestKey).
		WithImpactLibrary(countedLib).WithImpactGraphReady(false).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)
	unwired := NewServer(skeletonTestKey).
		WithImpactGraphReady(true).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)

	for _, p := range []string{securityEdgeCloudflarePath, securityEdgeCloudflarePath + "/"} {
		for _, bearer := range []string{"", "wrong-key"} {
			if rec := v0912DoReq(armed, http.MethodGet, p, "", bearer, ""); rec.Code != http.StatusUnauthorized {
				t.Fatalf("GET %s bearer=%q = %d, want 401", p, bearer, rec.Code)
			}
		}
		for name, h := range map[string]http.Handler{"unready": unready, "unwired": unwired} {
			rec := v0912DoReq(h, http.MethodGet, p, "", skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s GET %s = %d %s, want local 503", name, p, rec.Code, rec.Body.String())
			}
			assertBackendUnavailable(t, rec)
			if body := rec.Body.String(); !strings.Contains(body, "impact compute is not configured") {
				t.Fatalf("%s GET %s answered by the catch-all, not the impact lane: %s", name, p, body)
			}
		}
	}
	if got := libCalls.Load(); got != 0 {
		t.Fatalf("library invoked %d times on refused legs, want 0", got)
	}

	got := v0912DoReq(armed, http.MethodGet, securityEdgeCloudflarePath+"/", "", skeletonTestKey, "")
	want := v0912DoReq(coreMux, http.MethodGet, securityEdgeCloudflarePath+"/", "", skeletonTestKey, "")
	if got.Code != want.Code {
		t.Fatalf("trailing-slash GET = %d, want coreserve %d", got.Code, want.Code)
	}
}

// TestEdgeCloudflareRoute_CoreserveParity proves byte-for-byte parity
// with a standalone localquery.NewCoreServeMux across /api/v0 and /api/v1
// for the console shapes and the bounds errors, with zero outbound HTTP
// transport calls. Not parallel: swaps http.DefaultTransport.
func TestEdgeCloudflareRoute_CoreserveParity(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	coreMux, _ := v0912RealCoreMux(t, &edgeCloudflareFakeGraph{}, nil)
	armed := NewServer(skeletonTestKey).
		WithImpactLibrary(coreMux).WithImpactGraphReady(true).
		Handler(DefaultV0Sunset)

	cases := []struct {
		target     string
		wantStatus int
	}{
		{edgeCloudflareTargets[0], http.StatusOK},
		{edgeCloudflareTargets[1], http.StatusOK},
		{edgeCloudflareTargets[2], http.StatusOK},
		{securityEdgeCloudflarePath + "?section=zones&zones_offset=0&limit=10", http.StatusOK},
		{securityEdgeCloudflarePath + "?limit=101", http.StatusBadRequest},
		{securityEdgeCloudflarePath + "?limit=0", http.StatusBadRequest},
		{securityEdgeCloudflarePath + "?section=bogus", http.StatusBadRequest},
	}
	for _, tc := range cases {
		want := v0912DoReq(coreMux, http.MethodGet, tc.target, "", skeletonTestKey, "")
		if want.Code != tc.wantStatus {
			t.Fatalf("standalone coreserve GET %s = %d (%s), want %d", tc.target, want.Code, want.Body.String(), tc.wantStatus)
		}
		v1 := strings.Replace(tc.target, "/api/v0/", "/api/v1/", 1)
		for _, target := range []string{tc.target, v1} {
			got := v0912DoReq(armed, http.MethodGet, target, "", skeletonTestKey, "")
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("GET %s mismatch:\ngot  %d %s\nwant %d %s", target, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
		}
	}
	if tripwire.calls.Load() != 0 {
		t.Fatalf("http.DefaultTransport received %d outbound calls, want 0", tripwire.calls.Load())
	}
}

// TestEdgeCloudflareRoute_ScopedTokenParity pins the unified auth path
// the console uses: an empty-grant scoped token answers 200 without
// touching the graph, and a granted scoped token and the shared key both
// match a standalone localquery.NewCoreServeMux byte for byte.
func TestEdgeCloudflareRoute_ScopedTokenParity(t *testing.T) {
	t.Parallel()

	const (
		emptyToken   = "edge-cf-scoped-empty"
		grantedToken = "edge-cf-scoped-prod"
	)
	resolver := standaloneScopedResolver{tokens: map[string]localquery.AuthContext{
		emptyToken:   {Mode: localquery.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1", SubjectClass: "service_principal", SubjectIDHash: "sub-empty"},
		grantedToken: {Mode: localquery.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1", SubjectClass: "service_principal", SubjectIDHash: "sub-prod", AllowedRepositoryIDs: []string{"scope-cf"}},
	}}

	graph := &edgeCloudflareFakeGraph{}
	coreMux, authDeps := v0912RealCoreMux(t, graph, func(d *localquery.CoreServeDeps) {
		d.ScopedTokenResolver = resolver
	})
	armed := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).WithUnifiedAuthDeps(authDeps).
		WithImpactLibrary(coreMux).WithImpactGraphReady(true).
		Handler(DefaultV0Sunset)

	before := graph.calls.Load()
	for _, p := range edgeCloudflareTargets {
		rec := v0912DoReq(armed, http.MethodGet, p, "", emptyToken, "")
		want := v0912DoReq(coreMux, http.MethodGet, p, "", emptyToken, "")
		if rec.Code != http.StatusOK || rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Fatalf("empty-grant GET %s mismatch:\ngot  %d %s\nwant %d %s", p, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
	}
	if delta := graph.calls.Load() - before; delta != 0 {
		t.Fatalf("empty-grant scoped token executed %d graph queries, want 0", delta)
	}

	for _, token := range []string{grantedToken, skeletonTestKey} {
		for _, p := range edgeCloudflareTargets {
			want := v0912DoReq(coreMux, http.MethodGet, p, "", token, "")
			got := v0912DoReq(armed, http.MethodGet, p, "", token, "")
			if got.Code != http.StatusOK || got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("token %q GET %s mismatch:\ngot  %d %s\nwant %d %s", token, p, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
		}
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// v0922PostureFakeGraph answers the replatforming posture and rogue
// Cypher with one shaped row each and every other statement (the
// security-group and remediation-resource reads) with no rows. It
// counts calls so a test can prove the graph leg was reached.
type v0922PostureFakeGraph struct{ calls atomic.Int64 }

func (g *v0922PostureFakeGraph) Run(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
	g.calls.Add(1)
	switch {
	case strings.Contains(cypher, "RETURN provider, account_id, resource_type"):
		return []map[string]any{{
			"provider": "aws", "account_id": "123456789012", "resource_type": "aws_s3_bucket",
			"total": int64(3), "terraform_managed": int64(1), "kubernetes_managed": int64(0),
			"crossplane_managed": int64(1), "iac_managed": int64(2),
		}}, nil
	case strings.Contains(cypher, "RETURN r.uid AS uid, r.name AS name"):
		return []map[string]any{{
			"uid": "cr:aws:s3:rogue-bucket", "name": "rogue-bucket", "resource_id": "rogue-bucket",
			"resource_type": "aws_s3_bucket", "provider": "aws", "account_id": "123456789012",
			"region": "us-east-1", "arn": "arn:aws:s3:::rogue-bucket",
		}}, nil
	default:
		return nil, nil
	}
}

func (g *v0922PostureFakeGraph) RunSingle(_ context.Context, cypher string, _ map[string]any) (map[string]any, error) {
	g.calls.Add(1)
	if strings.Contains(cypher, "AS total_count") {
		return map[string]any{"total_count": int64(1)}, nil
	}
	return nil, nil
}

var v0922PostureTargets = []string{
	replatformingPosturePath,
	replatformingRogueResourcesPath,
	securityNetworkGroupsPath,
	securityRemediationResources,
}

// TestV0922PostureRoutes_FlagReadinessAndAuthMatrix pins flag OFF, the
// graph-not-ready and unwired local 503s, the gate 401s, and the
// trailing-slash twins for all four routes, with the library untouched
// on every refused leg. The armed server marks both lanes' PG stores
// not ready: every route is graph-only, so each still answers 200.
func TestV0922PostureRoutes_FlagReadinessAndAuthMatrix(t *testing.T) {
	t.Parallel()

	graph := &v0922PostureFakeGraph{}
	coreMux, _ := v0912RealCoreMux(t, graph, nil)
	var libCalls atomic.Int64
	countedLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		libCalls.Add(1)
		coreMux.ServeHTTP(w, r)
	})

	armed := NewServer(skeletonTestKey).
		WithFindingsFlags(FindingsFlags{IaC: true}).
		WithFindingsLibrary(countedLib).WithFindingsDBReady(false).WithFindingsGraphReady(true).
		WithImpactCompute(true).WithImpactLibrary(countedLib).WithImpactGraphReady(true).WithImpactDBReady(false).
		Handler(DefaultV0Sunset)
	off := NewServer(skeletonTestKey).
		WithFindingsFlags(FindingsFlags{}).
		WithFindingsLibrary(countedLib).WithFindingsDBReady(true).WithFindingsGraphReady(true).
		WithImpactCompute(false).WithImpactLibrary(countedLib).WithImpactGraphReady(true).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)
	unready := NewServer(skeletonTestKey).
		WithFindingsFlags(FindingsFlags{IaC: true}).
		WithFindingsLibrary(countedLib).WithFindingsDBReady(true).WithFindingsGraphReady(false).
		WithImpactCompute(true).WithImpactLibrary(countedLib).WithImpactGraphReady(false).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)
	unwired := NewServer(skeletonTestKey).
		WithFindingsFlags(FindingsFlags{IaC: true}).WithFindingsDBReady(true).WithFindingsGraphReady(true).
		WithImpactCompute(true).WithImpactGraphReady(true).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range v0922PostureTargets {
		for _, p := range []string{target, target + "/"} {
			for _, bearer := range []string{"", "wrong-key"} {
				if rec := v0912DoReq(armed, http.MethodGet, p, "", bearer, ""); rec.Code != http.StatusUnauthorized {
					t.Fatalf("GET %s bearer=%q = %d, want 401", p, bearer, rec.Code)
				}
			}
			rec := v0912DoReq(off, http.MethodGet, p, "", skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("flag OFF GET %s = %d %s, want 503", p, rec.Code, rec.Body.String())
			}
			assertBackendUnavailable(t, rec)
		}
		for name, h := range map[string]http.Handler{"unready": unready, "unwired": unwired} {
			rec := v0912DoReq(h, http.MethodGet, target, "", skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s GET %s = %d %s, want local 503", name, target, rec.Code, rec.Body.String())
			}
			assertBackendUnavailable(t, rec)
		}
	}
	if got := libCalls.Load(); got != 0 {
		t.Fatalf("library invoked %d times on refused legs, want 0", got)
	}

	for _, target := range v0922PostureTargets {
		if rec := v0912DoReq(armed, http.MethodGet, target, "", skeletonTestKey, ""); rec.Code != http.StatusOK {
			t.Fatalf("armed GET %s = %d %s, want 200 with PG stores not ready", target, rec.Code, rec.Body.String())
		}
		got := v0912DoReq(armed, http.MethodGet, target+"/", "", skeletonTestKey, "")
		want := v0912DoReq(coreMux, http.MethodGet, target+"/", "", skeletonTestKey, "")
		if got.Code != want.Code {
			t.Fatalf("trailing-slash GET %s/ = %d, want coreserve %d", target, got.Code, want.Code)
		}
	}
	if graph.calls.Load() == 0 {
		t.Fatal("armed routes never reached the graph: the local lane did not serve them")
	}
}

// TestV0922PostureRoutes_CoreserveParity proves byte-for-byte parity
// with a standalone coreserve.NewCoreServeMux across /api/v0 and /api/v1
// for all four routes, with zero outbound HTTP transport calls. Not
// parallel: swaps http.DefaultTransport.
func TestV0922PostureRoutes_CoreserveParity(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	graph := &v0922PostureFakeGraph{}
	coreMux, _ := v0912RealCoreMux(t, graph, nil)
	armed := NewServer(skeletonTestKey).
		WithFindingsFlags(FindingsFlags{IaC: true}).
		WithFindingsLibrary(coreMux).WithFindingsGraphReady(true).
		WithImpactCompute(true).WithImpactLibrary(coreMux).WithImpactGraphReady(true).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name, target string
		wantStatus   int
		wantTokens   []string
	}{
		{"posture 200", replatformingPosturePath, http.StatusOK, []string{`"aws_s3_bucket"`, `"123456789012"`}},
		{"posture target 200", replatformingPosturePath + "?target_cloud=gcp", http.StatusOK, []string{`"aws_s3_bucket"`}},
		{"posture bad target 400", replatformingPosturePath + "?target_cloud=bogus", http.StatusBadRequest, nil},
		{"rogue 200", replatformingRogueResourcesPath + "?limit=10", http.StatusOK, []string{`"rogue-bucket"`}},
		{"rogue bad limit 400", replatformingRogueResourcesPath + "?limit=0", http.StatusBadRequest, nil},
		{"security groups 200", securityNetworkGroupsPath, http.StatusOK, nil},
		{"remediation resources 200", securityRemediationResources, http.StatusOK, nil},
	}
	for _, tc := range cases {
		want := v0912DoReq(coreMux, http.MethodGet, tc.target, "", skeletonTestKey, "")
		if want.Code != tc.wantStatus {
			t.Fatalf("%s: standalone coreserve = %d (%s), want %d", tc.name, want.Code, want.Body.String(), tc.wantStatus)
		}
		for _, tok := range tc.wantTokens {
			if !strings.Contains(want.Body.String(), tok) {
				t.Fatalf("%s: standalone coreserve body missing %s: %s", tc.name, tok, want.Body.String())
			}
		}
		v1 := strings.Replace(tc.target, "/api/v0/", "/api/v1/", 1)
		for _, target := range []string{tc.target, v1} {
			got := v0912DoReq(armed, http.MethodGet, target, "", skeletonTestKey, "")
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("%s %s mismatch:\ngot  %d %s\nwant %d %s", tc.name, target, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
		}
	}
	if tripwire.calls.Load() != 0 {
		t.Fatalf("http.DefaultTransport received %d outbound calls, want 0", tripwire.calls.Load())
	}
}

// TestV0922PostureRoutes_ScopedTokenAndSharedKeyParity pins the unified
// auth path the console uses: an empty-grant scoped token reaches every
// route without touching the graph, and a granted scoped token and the
// shared key both match a standalone coreserve.NewCoreServeMux byte for
// byte.
func TestV0922PostureRoutes_ScopedTokenAndSharedKeyParity(t *testing.T) {
	t.Parallel()

	const (
		emptyToken   = "v0922-scoped-empty"
		grantedToken = "v0922-scoped-prod"
	)
	resolver := standaloneScopedResolver{tokens: map[string]coreserve.AuthContext{
		emptyToken:   {Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1", SubjectClass: "service_principal", SubjectIDHash: "sub-empty"},
		grantedToken: {Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1", SubjectClass: "service_principal", SubjectIDHash: "sub-prod", AllowedRepositoryIDs: []string{"scope-prod", "repo-payments"}},
	}}

	graph := &v0922PostureFakeGraph{}
	coreMux, authDeps := v0912RealCoreMux(t, graph, func(d *coreserve.CoreServeDeps) {
		d.ScopedTokenResolver = resolver
	})
	armed := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).WithUnifiedAuthDeps(authDeps).
		WithFindingsFlags(FindingsFlags{IaC: true}).
		WithFindingsLibrary(coreMux).WithFindingsGraphReady(true).
		WithImpactCompute(true).WithImpactLibrary(coreMux).WithImpactGraphReady(true).
		Handler(DefaultV0Sunset)

	before := graph.calls.Load()
	for _, p := range v0922PostureTargets {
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
		for _, p := range v0922PostureTargets {
			want := v0912DoReq(coreMux, http.MethodGet, p, "", token, "")
			got := v0912DoReq(armed, http.MethodGet, p, "", token, "")
			if got.Code != http.StatusOK || got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("token %q GET %s mismatch:\ngot  %d %s\nwant %d %s", token, p, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
		}
	}
}

// TestV0922PostureRoutes_LaneIsolation pins that replatforming posture routes
// serve exclusively through the findings/IaC lane (ESHU_API_IAC_COMPUTE) and
// Wave 2 security routes serve exclusively through the impact lane
// (ESHU_API_IMPACT_COMPUTE), so swapping the two lanes or flags fails.
func TestV0922PostureRoutes_LaneIsolation(t *testing.T) {
	t.Parallel()

	coreMux, _ := v0912RealCoreMux(t, &v0922PostureFakeGraph{}, nil)
	var findingsCalls, impactCalls atomic.Int64
	findingsLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		findingsCalls.Add(1)
		coreMux.ServeHTTP(w, r)
	})
	impactLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		impactCalls.Add(1)
		coreMux.ServeHTTP(w, r)
	})

	iacOnly := NewServer(skeletonTestKey).
		WithFindingsFlags(FindingsFlags{IaC: true}).
		WithFindingsLibrary(findingsLib).WithFindingsDBReady(false).WithFindingsGraphReady(true).
		WithImpactCompute(false).WithImpactLibrary(impactLib).WithImpactGraphReady(true).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)

	for _, p := range []string{replatformingPosturePath, replatformingRogueResourcesPath} {
		if rec := v0912DoReq(iacOnly, http.MethodGet, p, "", skeletonTestKey, ""); rec.Code != http.StatusOK {
			t.Fatalf("iacOnly GET %s = %d %s, want 200", p, rec.Code, rec.Body.String())
		}
	}
	for _, p := range []string{securityNetworkGroupsPath, securityRemediationResources} {
		rec := v0912DoReq(iacOnly, http.MethodGet, p, "", skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("iacOnly GET %s = %d %s, want 503", p, rec.Code, rec.Body.String())
		}
		assertBackendUnavailable(t, rec)
	}
	if findingsCalls.Load() != 2 || impactCalls.Load() != 0 {
		t.Fatalf("iacOnly lane calls = (findings=%d, impact=%d), want (2, 0)", findingsCalls.Load(), impactCalls.Load())
	}

	findingsCalls.Store(0)
	impactCalls.Store(0)

	impactOnly := NewServer(skeletonTestKey).
		WithFindingsFlags(FindingsFlags{}).
		WithFindingsLibrary(findingsLib).WithFindingsDBReady(true).WithFindingsGraphReady(true).
		WithImpactCompute(true).WithImpactLibrary(impactLib).WithImpactGraphReady(true).WithImpactDBReady(false).
		Handler(DefaultV0Sunset)

	for _, p := range []string{securityNetworkGroupsPath, securityRemediationResources} {
		if rec := v0912DoReq(impactOnly, http.MethodGet, p, "", skeletonTestKey, ""); rec.Code != http.StatusOK {
			t.Fatalf("impactOnly GET %s = %d %s, want 200", p, rec.Code, rec.Body.String())
		}
	}
	for _, p := range []string{replatformingPosturePath, replatformingRogueResourcesPath} {
		rec := v0912DoReq(impactOnly, http.MethodGet, p, "", skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("impactOnly GET %s = %d %s, want 503", p, rec.Code, rec.Body.String())
		}
		assertBackendUnavailable(t, rec)
	}
	if findingsCalls.Load() != 0 || impactCalls.Load() != 2 {
		t.Fatalf("impactOnly lane calls = (findings=%d, impact=%d), want (0, 2)", findingsCalls.Load(), impactCalls.Load())
	}
}

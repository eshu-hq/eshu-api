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

// v0924FakeGraph answers every Cypher statement with no rows and counts
// calls, so the dual-store cloud legs and the graph-only
// security-group rules leg are observable without a live graph.
type v0924FakeGraph struct{ calls atomic.Int64 }

func (g *v0924FakeGraph) Run(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	g.calls.Add(1)
	return nil, nil
}

func (g *v0924FakeGraph) RunSingle(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
	g.calls.Add(1)
	return nil, nil
}

const v0924RelationshipsConcrete = "/api/v0/cloud/resources/cr:aws:ec2:i-1/relationships"

var v0924ConcreteTargets = []string{
	cloudResourceTypesPath,
	v0924RelationshipsConcrete,
	cloudSecurityGroupRulesPath,
}

// v0924CoreMux builds the standalone coreserve mux over the empty
// read-model DB and the fake graph, matching the dual-store cloud boot
// and the graph-only impact boot deps.
func v0924CoreMux(t *testing.T, graph coreserve.GraphQuery) http.Handler {
	t.Helper()
	mux, _ := v0912RealCoreMux(t, graph, func(d *coreserve.CoreServeDeps) {
		d.DB = v0911OpenEmptyDB(t)
	})
	return mux
}

func v0924Armed(coreMux http.Handler) http.Handler {
	return NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneCloudResources, true).
		WithWaveComputeHandler(WaveLaneCloudResources, coreMux).
		WithWaveComputeReady(WaveLaneCloudResources, true).
		WithImpactCompute(true).WithImpactLibrary(coreMux).
		WithImpactGraphReady(true).WithImpactDBReady(false).
		Handler(DefaultV0Sunset)
}

// TestV0924Routes_FlagReadinessAndAuthMatrix pins flag OFF, the
// unready and unwired local 503s, and the gate 401s for all three
// routes, with the library untouched on every refused leg. The armed
// server marks the impact PG store not ready: the security-group
// rules route is graph-only, so it still serves.
func TestV0924Routes_FlagReadinessAndAuthMatrix(t *testing.T) {
	t.Parallel()

	graph := &v0924FakeGraph{}
	coreMux := v0924CoreMux(t, graph)
	var libCalls atomic.Int64
	countedLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		libCalls.Add(1)
		coreMux.ServeHTTP(w, r)
	})

	armed := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneCloudResources, true).
		WithWaveComputeHandler(WaveLaneCloudResources, countedLib).
		WithWaveComputeReady(WaveLaneCloudResources, true).
		WithImpactCompute(true).WithImpactLibrary(countedLib).
		WithImpactGraphReady(true).WithImpactDBReady(false).
		Handler(DefaultV0Sunset)
	off := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneCloudResources, false).
		WithWaveComputeHandler(WaveLaneCloudResources, countedLib).
		WithWaveComputeReady(WaveLaneCloudResources, true).
		WithImpactCompute(false).WithImpactLibrary(countedLib).
		WithImpactGraphReady(true).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)
	unready := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneCloudResources, true).
		WithWaveComputeHandler(WaveLaneCloudResources, countedLib).
		WithWaveComputeReady(WaveLaneCloudResources, false).
		WithImpactCompute(true).WithImpactLibrary(countedLib).
		WithImpactGraphReady(false).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)
	unwired := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneCloudResources, true).
		WithWaveComputeReady(WaveLaneCloudResources, true).
		WithImpactCompute(true).WithImpactGraphReady(true).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)

	for _, target := range v0924ConcreteTargets {
		for _, bearer := range []string{"", "wrong-key"} {
			if rec := v0912DoReq(armed, http.MethodGet, target, "", bearer, ""); rec.Code != http.StatusUnauthorized {
				t.Fatalf("GET %s bearer=%q = %d, want 401", target, bearer, rec.Code)
			}
		}
		rec := v0912DoReq(off, http.MethodGet, target, "", skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("flag OFF GET %s = %d %s, want 503", target, rec.Code, rec.Body.String())
		}
		assertBackendUnavailable(t, rec)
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

	for _, target := range v0924ConcreteTargets {
		want := v0912DoReq(coreMux, http.MethodGet, target, "", skeletonTestKey, "")
		got := v0912DoReq(armed, http.MethodGet, target, "", skeletonTestKey, "")
		if got.Code != want.Code || got.Body.String() != want.Body.String() {
			t.Fatalf("armed GET %s mismatch:\ngot  %d %s\nwant %d %s", target, got.Code, got.Body.String(), want.Code, want.Body.String())
		}
	}
	if graph.calls.Load() == 0 {
		t.Fatal("armed routes never reached the graph: the local lanes did not serve them")
	}
}

// TestV0924Routes_CoreserveParity proves byte-for-byte parity with a
// standalone coreserve.NewCoreServeMux across /api/v0 and /api/v1 for
// all three routes (plus trailing-slash twins), with zero outbound
// HTTP transport calls. Not parallel: swaps http.DefaultTransport.
func TestV0924Routes_CoreserveParity(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	graph := &v0924FakeGraph{}
	coreMux := v0924CoreMux(t, graph)
	armed := v0924Armed(coreMux)

	cases := []struct {
		name, target string
	}{
		{"resource-types", cloudResourceTypesPath},
		{"resource-types filtered", cloudResourceTypesPath + "?provider=aws&service_kind=ec2"},
		{"resource-types bad limit", cloudResourceTypesPath + "?limit=0"},
		{"relationships", v0924RelationshipsConcrete},
		{"relationships filtered", v0924RelationshipsConcrete + "?limit=5"},
		{"sg rules", cloudSecurityGroupRulesPath},
		{"sg rules filtered", cloudSecurityGroupRulesPath + "?direction=ingress"},
		{"sg rules bad direction", cloudSecurityGroupRulesPath + "?direction=sideways"},
	}
	for _, tc := range cases {
		want := v0912DoReq(coreMux, http.MethodGet, tc.target, "", skeletonTestKey, "")
		v1 := strings.Replace(tc.target, "/api/v0/", "/api/v1/", 1)
		for _, target := range []string{tc.target, v1, tc.target + "/"} {
			wantFor := want
			if strings.HasSuffix(target, "/") && !strings.HasSuffix(tc.target, "/") {
				wantFor = v0912DoReq(coreMux, http.MethodGet, tc.target+"/", "", skeletonTestKey, "")
			}
			got := v0912DoReq(armed, http.MethodGet, target, "", skeletonTestKey, "")
			if got.Code != wantFor.Code || got.Body.String() != wantFor.Body.String() {
				t.Fatalf("%s %s mismatch:\ngot  %d %s\nwant %d %s", tc.name, target, got.Code, got.Body.String(), wantFor.Code, wantFor.Body.String())
			}
		}
	}
	if tripwire.calls.Load() != 0 {
		t.Fatalf("http.DefaultTransport received %d outbound calls, want 0", tripwire.calls.Load())
	}
}

// TestV0924Routes_TelemetryFamilyPins pins the telemetry family of
// every v0.9.24 route: the security-group rules route classifies as
// "security" (its security.Handler home on the impact lane), never
// "cloud" or "infra", even though its path sits under /cloud/; the
// two cloud catalog routes classify as "infra" with the other cloud
// resource reads. The route table's Family field must agree.
func TestV0924Routes_TelemetryFamilyPins(t *testing.T) {
	t.Parallel()

	if got := classifyFamily(cloudSecurityGroupRulesPath); got != "security" {
		t.Fatalf("classifyFamily(%s) = %q, want security", cloudSecurityGroupRulesPath, got)
	}
	if got := classifyFamily(cloudResourceTypesPath); got != "infra" {
		t.Fatalf("classifyFamily(%s) = %q, want infra", cloudResourceTypesPath, got)
	}
	if got := classifyFamily(v0924RelationshipsConcrete); got != "infra" {
		t.Fatalf("classifyFamily(%s) = %q, want infra", v0924RelationshipsConcrete, got)
	}
	for _, entry := range v0924ReadRoutes {
		concrete := strings.Replace(entry.Path, "{id}", "cr:aws:ec2:i-1", 1)
		if got := classifyFamily(concrete); got != entry.Family {
			t.Fatalf("route %s table family %q != classifyFamily %q", entry.Path, entry.Family, got)
		}
	}
}

// TestV0924Routes_LaneIsolation pins that the two catalog routes serve
// exclusively through the cloud-resources wave lane
// (ESHU_API_CLOUD_RESOURCES_COMPUTE) and security-group rules serve
// exclusively through the impact lane (ESHU_API_IMPACT_COMPUTE), so
// swapping the lanes or flags fails.
func TestV0924Routes_LaneIsolation(t *testing.T) {
	t.Parallel()

	coreMux := v0924CoreMux(t, &v0924FakeGraph{})
	var cloudCalls, impactCalls atomic.Int64
	cloudLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cloudCalls.Add(1)
		coreMux.ServeHTTP(w, r)
	})
	impactLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		impactCalls.Add(1)
		coreMux.ServeHTTP(w, r)
	})

	cloudOnly := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneCloudResources, true).
		WithWaveComputeHandler(WaveLaneCloudResources, cloudLib).
		WithWaveComputeReady(WaveLaneCloudResources, true).
		WithImpactCompute(false).WithImpactLibrary(impactLib).
		WithImpactGraphReady(true).WithImpactDBReady(true).
		Handler(DefaultV0Sunset)
	for _, p := range []string{cloudResourceTypesPath, v0924RelationshipsConcrete} {
		want := v0912DoReq(coreMux, http.MethodGet, p, "", skeletonTestKey, "")
		got := v0912DoReq(cloudOnly, http.MethodGet, p, "", skeletonTestKey, "")
		if got.Code != want.Code || got.Body.String() != want.Body.String() {
			t.Fatalf("cloudOnly GET %s mismatch:\ngot  %d %s\nwant %d %s", p, got.Code, got.Body.String(), want.Code, want.Body.String())
		}
	}
	rec := v0912DoReq(cloudOnly, http.MethodGet, cloudSecurityGroupRulesPath, "", skeletonTestKey, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("cloudOnly GET %s = %d %s, want 503", cloudSecurityGroupRulesPath, rec.Code, rec.Body.String())
	}
	assertBackendUnavailable(t, rec)
	if cloudCalls.Load() != 2 || impactCalls.Load() != 0 {
		t.Fatalf("cloudOnly lane calls = (cloud=%d, impact=%d), want (2, 0)", cloudCalls.Load(), impactCalls.Load())
	}

	cloudCalls.Store(0)
	impactCalls.Store(0)

	impactOnly := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneCloudResources, false).
		WithWaveComputeHandler(WaveLaneCloudResources, cloudLib).
		WithWaveComputeReady(WaveLaneCloudResources, true).
		WithImpactCompute(true).WithImpactLibrary(impactLib).
		WithImpactGraphReady(true).WithImpactDBReady(false).
		Handler(DefaultV0Sunset)
	want := v0912DoReq(coreMux, http.MethodGet, cloudSecurityGroupRulesPath, "", skeletonTestKey, "")
	got := v0912DoReq(impactOnly, http.MethodGet, cloudSecurityGroupRulesPath, "", skeletonTestKey, "")
	if got.Code != want.Code || got.Body.String() != want.Body.String() {
		t.Fatalf("impactOnly GET %s mismatch:\ngot  %d %s\nwant %d %s", cloudSecurityGroupRulesPath, got.Code, got.Body.String(), want.Code, want.Body.String())
	}
	for _, p := range []string{cloudResourceTypesPath, v0924RelationshipsConcrete} {
		rec := v0912DoReq(impactOnly, http.MethodGet, p, "", skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("impactOnly GET %s = %d %s, want 503", p, rec.Code, rec.Body.String())
		}
		assertBackendUnavailable(t, rec)
	}
	if cloudCalls.Load() != 0 || impactCalls.Load() != 1 {
		t.Fatalf("impactOnly lane calls = (cloud=%d, impact=%d), want (0, 1)", cloudCalls.Load(), impactCalls.Load())
	}
}

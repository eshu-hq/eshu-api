// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// v0914KubernetesTargets are concrete request targets for the three
// live Kubernetes routes (#12232/#12426).
var v0914KubernetesTargets = []string{
	kubernetesResourcesPath,
	kubernetesResourcesSummaryPath + "?group_by=kind&limit=10",
	"/api/v0/kubernetes/topology/" + v0914EscapedObjectID,
}

// TestV0914KubernetesRoutes_FlagReadinessAndAuthMatrix pins the live
// Kubernetes routes on the existing ESHU_API_KUBERNETES_COMPUTE lane:
// fail-closed 401 for every non-key credential shape, the local 503
// with the flag off or the lane unwired/unready (zero library contact),
// and dispatch to the lane's library mux (exact path and slash twin)
// with the flag on.
func TestV0914KubernetesRoutes_FlagReadinessAndAuthMatrix(t *testing.T) {
	t.Parallel()

	var libCalls atomic.Int64
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		libCalls.Add(1)
		w.WriteHeader(http.StatusTeapot)
	})
	armed := NewServer(skeletonTestKey).
		WithKubernetesCompute(true).WithKubernetesHandler(lib).WithKubernetesReady(true).
		Handler(DefaultV0Sunset)
	off := NewServer(skeletonTestKey).
		WithKubernetesCompute(false).WithKubernetesHandler(lib).WithKubernetesReady(true).
		Handler(DefaultV0Sunset)
	unwired := NewServer(skeletonTestKey).
		WithKubernetesCompute(true).WithKubernetesReady(true).
		Handler(DefaultV0Sunset)
	unready := NewServer(skeletonTestKey).
		WithKubernetesCompute(true).WithKubernetesHandler(lib).WithKubernetesReady(false).
		Handler(DefaultV0Sunset)

	for _, target := range v0914KubernetesTargets {
		for _, authCase := range []struct{ label, bearer, cookie string }{
			{"keyless", "", ""},
			{"wrong-key", "wrong-key", ""},
			{"foreign-token", "scoped-token-without-unified-auth", ""},
			{"junk-cookie", "", "junk=1"},
		} {
			if rec := v0912DoReq(armed, http.MethodGet, target, "", authCase.bearer, authCase.cookie); rec.Code != http.StatusUnauthorized {
				t.Fatalf("GET %s (%s) = %d, want 401", target, authCase.label, rec.Code)
			}
		}
		for _, h := range []struct {
			label string
			h     http.Handler
		}{{"flag-off", off}, {"unwired", unwired}, {"unready", unready}} {
			rec := v0912DoReq(h.h, http.MethodGet, target, "", skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s GET %s = %d (%s), want 503", h.label, target, rec.Code, rec.Body.String())
			}
			assertBackendUnavailable(t, rec)
		}
	}
	if got := libCalls.Load(); got != 0 {
		t.Fatalf("library invoked %d times by unauth/off/unwired/unready probes, want 0", got)
	}

	for _, target := range v0914KubernetesTargets {
		path, query, _ := strings.Cut(target, "?")
		twin := path + "/"
		if query != "" {
			twin += "?" + query
		}
		for _, spelling := range []string{target, twin} {
			before := libCalls.Load()
			rec := v0912DoReq(armed, http.MethodGet, spelling, "", skeletonTestKey, "")
			if rec.Code != http.StatusTeapot {
				t.Fatalf("armed GET %s = %d (%s), want library 418", spelling, rec.Code, rec.Body.String())
			}
			if libCalls.Load() != before+1 {
				t.Fatalf("armed GET %s did not reach the kubernetes library exactly once", spelling)
			}
		}
	}
}

// TestV0914KubernetesTopology_EscapedObjectIDPreserved proves an
// object_id carrying URL-escaped slashes reaches the library as ONE
// path value on both /api/v0 and /api/v1 (RawPath kept through the v1
// rewrite): no 301 clean-path redirect, no 404, and the real pinned
// topology handler binds the unescaped object_id to its anchor lookup.
func TestV0914KubernetesTopology_EscapedObjectIDPreserved(t *testing.T) {
	t.Parallel()

	recorder := newPathValueRecorder()
	routed := NewServer(skeletonTestKey).
		WithKubernetesCompute(true).WithKubernetesHandler(recorder).WithKubernetesReady(true).
		Handler(DefaultV0Sunset)
	for _, prefix := range []string{"/api/v0", "/api/v1"} {
		target := prefix + "/kubernetes/topology/" + v0914EscapedObjectID + "?cluster_id=cluster-a"
		rec := v0912DoReq(routed, http.MethodGet, target, "", skeletonTestKey, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d (Location %q), want 200 from the recorder", target, rec.Code, rec.Header().Get("Location"))
		}
	}
	ids, raw := recorder.seen()
	if want := []string{v0914ObjectID, v0914ObjectID}; !slices.Equal(ids, want) {
		t.Fatalf("library PathValue(object_id) = %q, want %q", ids, want)
	}
	for _, p := range raw {
		if p != "/api/v0/kubernetes/topology/"+v0914EscapedObjectID {
			t.Fatalf("library escaped path = %q, want the v0 path with %%2F preserved", p)
		}
	}

	world := &k8sLiveWorld{}
	graph := &k8sLiveGraph{}
	core := v0914KubernetesCoreMux(t, world, graph)
	armed := NewServer(skeletonTestKey).
		WithKubernetesCompute(true).WithKubernetesHandler(core).WithKubernetesReady(true).
		Handler(DefaultV0Sunset)
	want := v0912DoReq(core, http.MethodGet, "/api/v0/kubernetes/topology/"+v0914EscapedObjectID+"?cluster_id=cluster-a", "", skeletonTestKey, "")
	if want.Code != http.StatusOK {
		t.Fatalf("standalone coreserve topology = %d (%s), want 200", want.Code, want.Body.String())
	}
	for _, prefix := range []string{"/api/v0", "/api/v1"} {
		target := prefix + "/kubernetes/topology/" + v0914EscapedObjectID + "?cluster_id=cluster-a"
		before := graph.calls.Load()
		got := v0912DoReq(armed, http.MethodGet, target, "", skeletonTestKey, "")
		if got.Code != want.Code || got.Body.String() != want.Body.String() {
			t.Fatalf("GET %s mismatch:\ngot  %d %s\nwant %d %s", target, got.Code, got.Body.String(), want.Code, want.Body.String())
		}
		if !strings.Contains(got.Body.String(), `"`+v0914ObjectID+`"`) {
			t.Fatalf("GET %s body missing anchor object_id %q: %s", target, v0914ObjectID, got.Body.String())
		}
		if graph.calls.Load() == before {
			t.Fatalf("GET %s ran no graph topology hop", target)
		}
		q := world.lastLiveQuery(t)
		if !q.hasArg(v0914ObjectID) || !q.hasArg("cluster-a") {
			t.Fatalf("GET %s anchor lookup args = %v, want unescaped object_id %q and cluster_id", target, q.args, v0914ObjectID)
		}
	}
}

// TestV0914KubernetesResources_QueryParamBinding proves the list and
// summary routes forward caller filters verbatim into the library's
// bound SQL parameters, that an omitted label adds no label predicate,
// and that /api/v1 answers byte-identically to standalone coreserve.
func TestV0914KubernetesResources_QueryParamBinding(t *testing.T) {
	t.Parallel()

	world := &k8sLiveWorld{}
	core := v0914KubernetesCoreMux(t, world, &k8sLiveGraph{})
	armed := NewServer(skeletonTestKey).
		WithKubernetesCompute(true).WithKubernetesHandler(core).WithKubernetesReady(true).
		Handler(DefaultV0Sunset)

	for _, tc := range []struct {
		name      string
		query     string
		wantArgs  []string
		wantSQL   []string
		forbidSQL []string
	}{
		{
			name:      "list without label",
			query:     kubernetesResourcesPath + "?cluster_id=cluster-a&namespace=default&kind=Deployment&limit=5",
			wantArgs:  []string{"cluster-a", "default", "Deployment"},
			wantSQL:   []string{"cluster_id = ", "namespace = ", "kind = "},
			forbidSQL: []string{"labels @>"},
		},
		{
			name:     "list with label",
			query:    kubernetesResourcesPath + "?cluster_id=cluster-a&label=app%3Dweb&limit=5",
			wantArgs: []string{"cluster-a", `{"app":"web"}`},
			wantSQL:  []string{"labels @> "},
		},
		{
			name:      "summary grouped by kind",
			query:     kubernetesResourcesSummaryPath + "?group_by=kind&namespace=default&limit=10",
			wantArgs:  []string{"default"},
			wantSQL:   []string{"GROUP BY kind", "namespace = "},
			forbidSQL: []string{"labels @>"},
		},
	} {
		want := v0912DoReq(core, http.MethodGet, tc.query, "", skeletonTestKey, "")
		if want.Code != http.StatusOK {
			t.Fatalf("%s: standalone coreserve = %d (%s), want 200", tc.name, want.Code, want.Body.String())
		}
		for _, prefix := range []string{"/api/v0", "/api/v1"} {
			target := prefix + strings.TrimPrefix(tc.query, "/api/v0")
			got := v0912DoReq(armed, http.MethodGet, target, "", skeletonTestKey, "")
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("%s %s mismatch:\ngot  %d %s\nwant %d %s", tc.name, target, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			q := world.lastLiveQuery(t)
			for _, arg := range tc.wantArgs {
				if !q.hasArg(arg) {
					t.Fatalf("%s %s bound args %v missing %q", tc.name, target, q.args, arg)
				}
			}
			for _, frag := range tc.wantSQL {
				if !strings.Contains(q.sql, frag) {
					t.Fatalf("%s %s SQL missing %q:\n%s", tc.name, target, frag, q.sql)
				}
			}
			for _, frag := range tc.forbidSQL {
				if strings.Contains(q.sql, frag) {
					t.Fatalf("%s %s SQL carries %q with no label filter:\n%s", tc.name, target, frag, q.sql)
				}
			}
		}
	}
}

// TestV0914KubernetesLane_GraphOptional pins the PG-only lane shape
// (no graph opt-in): resources and correlations still serve from
// Postgres, while topology and repo_id-scoped reads answer the
// library's own 503 instead of a wrong or empty answer.
func TestV0914KubernetesLane_GraphOptional(t *testing.T) {
	t.Parallel()

	core := v0914KubernetesCoreMux(t, &k8sLiveWorld{}, nil)
	armed := NewServer(skeletonTestKey).
		WithKubernetesCompute(true).WithKubernetesHandler(core).WithKubernetesReady(true).
		Handler(DefaultV0Sunset)

	if rec := v0912DoReq(armed, http.MethodGet, kubernetesResourcesPath+"?limit=5", "", skeletonTestKey, ""); rec.Code != http.StatusOK {
		t.Fatalf("PG-only GET resources = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	if rec := v0912DoReq(armed, http.MethodGet, corrK8sPath+"?cluster_id=cluster-a&limit=10", "", skeletonTestKey, ""); rec.Code != http.StatusOK {
		t.Fatalf("PG-only GET correlations = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	for _, target := range []string{
		"/api/v0/kubernetes/topology/" + v0914EscapedObjectID,
		kubernetesResourcesPath + "?repo_id=repo-web&limit=5",
	} {
		rec := v0912DoReq(armed, http.MethodGet, target, "", skeletonTestKey, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("PG-only GET %s = %d (%s), want library 503", target, rec.Code, rec.Body.String())
		}
	}
}

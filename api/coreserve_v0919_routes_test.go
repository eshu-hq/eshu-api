// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var v0919ReadSpecKeys = []string{
	ownershipResolvePath,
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

		req := authedRequest(http.MethodPost, ownershipResolvePath)
		req.Body = io.NopCloser(strings.NewReader(`{"resources":["repo-a"]}`))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("flag-off POST %s = %d %s, want 503", ownershipResolvePath, rec.Code, rec.Body.String())
		}
		if hits != 0 {
			t.Fatalf("flag-off library hits = %d, want 0", hits)
		}
		if got := tel.snapshot().dispatches["codeowners"][viaNative][outcomeLocal503]; got != 1 {
			t.Errorf("dispatches[codeowners][native][local_503] = %d, want 1", got)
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
				req := authedRequest(http.MethodPost, ownershipResolvePath)
				req.Body = io.NopCloser(strings.NewReader(`{"resources":["repo-a"]}`))
				rec := httptest.NewRecorder()
				srv.Handler(DefaultV0Sunset).ServeHTTP(rec, req)
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("%s = %d %s, want 503", tc.name, rec.Code, rec.Body.String())
				}
				if hits != 0 {
					t.Fatalf("%s library hits = %d, want 0", tc.name, hits)
				}
			})
		}
	})

	t.Run("flag on ready enforces auth and routes v0 slash and v1", func(t *testing.T) {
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

		unauthRec := httptest.NewRecorder()
		handler.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodPost, ownershipResolvePath, strings.NewReader(`{"resources":["repo-a"]}`)))
		if unauthRec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated POST %s = %d, want 401", ownershipResolvePath, unauthRec.Code)
		}

		for _, target := range []string{
			ownershipResolvePath,
			ownershipResolvePath + "/",
			"/api/v1/ownership/resolve",
		} {
			req := authedRequest(http.MethodPost, target)
			req.Body = io.NopCloser(strings.NewReader(`{"resources":["repo-a"]}`))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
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

func TestV0919OwnershipResolveCoreServeParityAndOpenAPI(t *testing.T) {
	t.Parallel()

	graph := newCodeownersFakeGraph()
	pg := newCodeownersFakePG()
	library := codeownersLibraryOver(t, codeownersPGDB(t, pg), graph)
	h := newCodeownersHarness(t, library, true, true)

	// Invalid request (empty resources) reaches the pinned coreserve handler -> 400.
	badReq := authedRequest(http.MethodPost, ownershipResolvePath)
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Body = io.NopCloser(strings.NewReader(`{"resources":[]}`))
	badRec := httptest.NewRecorder()
	h.handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("empty resources POST %s = %d %s, want 400", ownershipResolvePath, badRec.Code, badRec.Body.String())
	}

	// Valid request reaches the pinned coreserve handler -> 200 with structured batch shape.
	req := authedRequest(http.MethodPost, ownershipResolvePath)
	req.Header.Set("Content-Type", "application/json")
	req.Body = io.NopCloser(strings.NewReader(`{"resources":["repo-a"]}`))
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid POST %s = %d %s, want 200", ownershipResolvePath, rec.Code, rec.Body.String())
	}
	var body struct {
		Count           int `json:"count"`
		ResolvedCount   int `json:"resolved_count"`
		AmbiguousCount  int `json:"ambiguous_count"`
		UnresolvedCount int `json:"unresolved_count"`
		Results         []struct {
			Selector       string `json:"selector"`
			Status         string `json:"status"`
			RepositoryID   string `json:"repository_id"`
			EffectiveOwner *struct {
				OwnerRef string `json:"owner_ref"`
				Source   string `json:"source"`
			} `json:"effective_owner"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v (body=%s)", err, rec.Body.String())
	}
	if body.Count != 1 || len(body.Results) != 1 || body.Results[0].Selector != "repo-a" {
		t.Fatalf("unexpected response body: %+v", body)
	}
	if body.ResolvedCount != 1 || body.Results[0].Status != "resolved" || body.Results[0].RepositoryID != "repo-a" {
		t.Fatalf("expected repo-a resolved from catalog/graph, got %+v", body.Results[0])
	}
	if body.Results[0].EffectiveOwner == nil || body.Results[0].EffectiveOwner.OwnerRef != "team-catalog-a" ||
		body.Results[0].EffectiveOwner.Source != "service_catalog" {
		t.Fatalf("effective_owner = %+v, want team-catalog-a (service_catalog)", body.Results[0].EffectiveOwner)
	}

	// Verify OpenAPI exposes POST /api/v0/ownership/resolve and updated #12460 codeowners query params.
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

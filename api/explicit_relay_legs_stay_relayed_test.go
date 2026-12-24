// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// relayLegCase is one re-pointed benchmark leg exercised through the
// shared constructor the benchmark itself uses, so deleting a Bearer
// header breaks this guard instead of silently restoring
// terminated-vs-terminated.
type relayLegCase struct {
	name  string
	build func(bearer string) *http.Request
}

// TestExplicitOffLegsFailClosedLocally pins the fail-closed post-P8
// behavior for every re-pointed benchmark leg: the foreign-bearer
// request built by the benchmark's own constructor answers local 401
// with zero core hits and nil viaNative/viaFallback lanes, while the
// shared-key request answers local 503 with zero core hits, no
// viaFallback row, and one viaNative row. All 22 legs verified green
// below.
func TestExplicitOffLegsFailClosedLocally(t *testing.T) {
	legs := []relayLegCase{
		{name: "code-divergence/post", build: codeDivergenceRelayPost},
		{name: "code-graph/post", build: codeGraphRelayPost},
		{name: "code-search/post", build: codeSearchRelayPost},
		{name: "compare/post", build: compareRelayPost},
		{name: "d3/get", build: d3RelayGet},
		{name: "d3/post", build: d3RelayPost},
		{name: "d4/get", build: d4RelayGet},
		{name: "d4/post", build: d4RelayPost},
		{name: "d7/post", build: d7RelayPost},
		{name: "d8/post", build: d8RelayPost},
		{name: "d8/get", build: d8RelayGet},
		{name: "d9saml/post", build: d9SAMLRelayPost},
		{name: "dead-code/post", build: deadCodeRelayPost},
		{name: "iac/post", build: iacRelayPost},
		{name: "leafb/get", build: leafbRelayGet},
		{name: "leafb/post", build: leafbRelayPost},
		{name: "setup/post", build: setupRelayPost},
		{name: "setup/get", build: setupRelayGet},
		{name: "recovery/post", build: recoveryRelayPost},
		{name: "terminalfailure/post", build: terminalFailureRelayPost},
		{name: "retirement/post", build: retirementRelayPost},
		{name: "retireunclaimed/post", build: retireUnclaimedRelayPost},
	}

	for _, leg := range legs {
		t.Run(leg.name, func(t *testing.T) {
			serve := func(bearer string) (*stubCore, *httptest.ResponseRecorder, map[string]map[string]map[string]uint64) {
				core := &stubCore{status: http.StatusOK, body: `{"data":[],"error":null,"truth":null}`}
				mux := http.NewServeMux()
				mux.Handle("/", core.handler())
				upstream := newLingerServer(t, mux)
				defer upstream.Close()

				tel := NewTelemetry(nil)
				srv := NewServer(skeletonTestKey).WithTelemetry(tel)
				handler := srv.Handler(DefaultV0Sunset)

				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, leg.build(bearer))
				return core, rec, tel.snapshot().dispatches
			}

			core, foreignRec, dispatches := serve("foreign")
			if core.hits != 0 {
				t.Errorf("foreign-bearer leg %q reached core %d times, want 0 (zero core relay)", leg.name, core.hits)
			}
			if foreignRec.Code != http.StatusUnauthorized {
				t.Errorf("foreign-bearer leg %q status = %d, want fail-closed 401", leg.name, foreignRec.Code)
			}
			for family, lanes := range dispatches {
				if lanes[viaNative] != nil || lanes[viaFallback] != nil {
					t.Errorf("family %q filed unexpected lanes %v for foreign bearer", family, lanes)
				}
			}

			sharedCore, sharedRec, sharedDispatches := serve(skeletonTestKey)
			if sharedCore.hits != 0 {
				t.Errorf("shared-key leg %q reached core %d times, want 0 (zero core relay)", leg.name, sharedCore.hits)
			}
			if sharedRec.Code != http.StatusServiceUnavailable {
				t.Errorf("shared-key leg %q status = %d, want fail-closed 503", leg.name, sharedRec.Code)
			}
			foundNative := false
			for family, lanes := range sharedDispatches {
				if lanes[viaFallback] != nil {
					t.Errorf("family %q files a relay lane row for %q, want no relay", family, leg.name)
				}
				if lanes[viaNative] != nil {
					foundNative = true
				}
			}
			if !foundNative {
				t.Errorf("dispatches = %v, want a native lane row for shared-key leg %q", sharedDispatches, leg.name)
			}
		})
	}
}

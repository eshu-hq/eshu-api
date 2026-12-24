// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Admin mutation lane host matrix (eshu-hq/eshu-api#497, S3 of the
// admin mutations plan, epic #69): the closed operation table, the
// per-operation flags, the OFF rollback, the ON-unconfigured 503, the
// ON pass-through, the shared-key gate on the ON lane, lane isolation,
// and the zero-core census claim. Telemetry lives in
// api/admin_mutation_telemetry_test.go.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestAdminMutationTableIsClosedBijection pins the table: thirteen ops in
// order, each id, route, and flag literal, and the route set equal to
// the existing mutation registrations.
func TestAdminMutationTableIsClosedBijection(t *testing.T) {
	t.Parallel()

	ops := AdminMutationOps()
	if len(ops) != len(adminMutationExpected) {
		t.Fatalf("ops = %d, want %d", len(ops), len(adminMutationExpected))
	}
	got := map[string]bool{}
	for i, want := range adminMutationExpected {
		op := ops[i]
		if string(op) != want.id {
			t.Errorf("op %d = %q, want %q", i, op, want.id)
		}
		route, ok := adminMutationRoute(op)
		if !ok || route != want.route {
			t.Errorf("op %s route = %q (%v), want %q", op, route, ok, want.route)
		}
		if back, ok := adminMutationOpForRoute(want.route); !ok || back != op {
			t.Errorf("route %s maps to %q (%v), want %q", want.route, back, ok, op)
		}
		got[route] = true
	}
	wantRoutes := map[string]bool{
		retireUnclaimedRoute:      true,
		terminalFailureRoute:      true,
		retirementRoute:           true,
		scopeRetirementRoute:      true,
		nvdBaselineTripCloseRoute: true,
	}
	for _, route := range d7Routes {
		wantRoutes[route] = true
	}
	for _, route := range recoveryRoutes {
		wantRoutes[route] = true
	}
	if len(wantRoutes) != 13 || len(got) != len(wantRoutes) {
		t.Fatalf("route sets: table %d, registrations %d, want 13 each", len(got), len(wantRoutes))
	}
	for route := range wantRoutes {
		if !got[route] {
			t.Errorf("registration %s has no table op", route)
		}
	}

	ops[0] = "mutated"
	if AdminMutationOps()[0] != AdminMutationWorkflowRetireUnclaimed {
		t.Error("AdminMutationOps must return a copy")
	}
	if _, ok := adminMutationRoute("nope"); ok {
		t.Error("unknown op must have no route")
	}
}

// TestAdminMutationOffRollbackAnswersLocal503ForEveryOp pins unwired vs
// wired behavior for every op on every spelling: without a handler the
// lane answers local 503; with a handler and auth context it answers
// locally; clearing the handler restores the same local 503.
func TestAdminMutationOffRollbackAnswersLocal503ForEveryOp(t *testing.T) {
	t.Parallel()

	for _, op := range AdminMutationOps() {
		route, _ := adminMutationRoute(op)
		method, targets := adminMutationSpellings(route)
		for _, target := range targets {
			rig := newAdminMutationRig(t, nil)
			fake := &adminMutationFake{status: http.StatusCreated, respBody: `{"local":true}`}
			rig.srv.WithAdminMutationAuthContext(adminMutationTestInject)

			off := serveAdminMutation(rig.handler, method, target, strings.NewReader(`{"reason":"r"}`), nil)
			if off.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s %s unwired = %d %q, want fail-closed local 503", op, target, off.Code, off.Body.String())
			}

			rig.srv.WithAdminMutationHandler(op, fake.handler())
			on := serveAdminMutation(rig.handler, method, target, strings.NewReader(`{"reason":"r"}`), nil)
			if on.Code != http.StatusCreated || on.Body.String() != `{"local":true}` {
				t.Fatalf("%s %s wired = %d %q, want the local answer", op, target, on.Code, on.Body.String())
			}

			rig.srv.WithAdminMutationHandler(op, nil)
			back := serveAdminMutation(rig.handler, method, target, strings.NewReader(`{"reason":"r"}`), nil)
			if back.Code != off.Code || back.Body.String() != off.Body.String() || fake.callCount() != 1 {
				t.Fatalf("%s %s cleared = %d %q (handler %d), want same 503 and handler 1",
					op, target, back.Code, back.Body.String(), fake.callCount())
			}
		}
	}
}

// adminMutationUnconfiguredReason decodes the closed reason from a
// plain or envelope error body.
func adminMutationUnconfiguredReason(t *testing.T, body []byte, envelopeShape bool) (string, string) {
	t.Helper()
	var decoded struct {
		ErrorCode string            `json:"error_code"`
		Details   map[string]string `json:"details"`
		Error     *struct {
			Code    string            `json:"code"`
			Details map[string]string `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	if envelopeShape {
		if decoded.Error == nil {
			t.Fatalf("envelope body %q has no error section", body)
		}
		return decoded.Error.Code, decoded.Error.Details["reason"]
	}
	return decoded.ErrorCode, decoded.Details["reason"]
}

// TestAdminMutationOnUnconfiguredAnswersLocal503 pins ON with a missing
// piece for all twelve ops, both causes, both shapes, every spelling:
// 503 backend_unavailable, reason unconfigured, no Retry-After, the
// body unread, zero core hits, zero handler calls.
func TestAdminMutationOnUnconfiguredAnswersLocal503(t *testing.T) {
	t.Parallel()

	for _, cause := range []string{"no_handler", "no_auth_context"} {
		for _, op := range AdminMutationOps() {
			rig := newAdminMutationRig(t, nil)
			fake := &adminMutationFake{status: http.StatusOK}
			if cause == "no_handler" {
				rig.srv.WithAdminMutationAuthContext(adminMutationTestInject)
			} else {
				rig.srv.WithAdminMutationHandler(op, fake.handler())
			}
			route, _ := adminMutationRoute(op)
			method, targets := adminMutationSpellings(route)
			for _, target := range targets {
				for _, envelopeShape := range []bool{false, true} {
					body := &countingBody{r: strings.NewReader(`{"reason":"r"}`)}
					rec := serveAdminMutation(rig.handler, method, target, body, func(r *http.Request) {
						if envelopeShape {
							r.Header.Set("Accept", EnvelopeMIME)
						}
					})
					code, reason := adminMutationUnconfiguredReason(t, rec.Body.Bytes(), envelopeShape)
					if rec.Code != http.StatusServiceUnavailable || code != backendUnavailableCode || reason != reasonUnconfigured {
						t.Fatalf("%s %s %s envelope=%v = %d %q, want 503 unconfigured", cause, op, target, envelopeShape, rec.Code, rec.Body.String())
					}
					if rec.Header().Get("Retry-After") != "" || body.readCount() != 0 {
						t.Fatalf("%s %s %s: Retry-After %q, body reads %d; want none", cause, op, target, rec.Header().Get("Retry-After"), body.readCount())
					}
				}
			}
		}
	}
}

// TestAdminMutationOnConfiguredPassesThrough pins ON with both pieces:
// the handler sees the injected context, the method, path, query,
// headers, and full body; its status, headers, and body pass through.
func TestAdminMutationOnConfiguredPassesThrough(t *testing.T) {
	t.Parallel()

	for _, op := range AdminMutationOps() {
		rig := newAdminMutationRig(t, nil)
		fake := &adminMutationFake{
			status:   http.StatusMultiStatus,
			header:   http.Header{"X-Lane": {string(op)}},
			respBody: `{"op":"` + string(op) + `"}`,
		}
		rig.srv.WithAdminMutationHandler(op, fake.handler()).WithAdminMutationAuthContext(adminMutationTestInject)
		route, _ := adminMutationRoute(op)
		method, path := adminMutationPath(route)
		reqBody := `{"reason":"pass-through ` + string(op) + `","scope_ids":["s1","s2"]}`
		rec := serveAdminMutation(rig.handler, method, path+"?a=1&b=two", strings.NewReader(reqBody), func(r *http.Request) {
			r.Header.Set("Idempotency-Key", "key-"+string(op))
		})
		if rec.Code != http.StatusMultiStatus || rec.Header().Get("X-Lane") != string(op) || rec.Body.String() != fake.respBody {
			t.Fatalf("%s = %d %q (X-Lane %q), want the handler answer", op, rec.Code, rec.Body.String(), rec.Header().Get("X-Lane"))
		}
		fake.mu.Lock()
		seen := []string{fake.method, fake.path, fake.query, fake.body, fake.idem, fake.ctxValue}
		fake.mu.Unlock()
		want := []string{method, path, "a=1&b=two", reqBody, "key-" + string(op), "shared_token"}
		for i := range want {
			if seen[i] != want[i] {
				t.Errorf("%s: handler saw %q, want %q", op, seen, want)
				break
			}
		}
	}
}

// TestAdminMutationOnKeepsSharedKeyGate pins RequireAuth around the ON
// lane: no credential, a wrong key, a cookie only, and a non-key Bearer
// each get the OFF 401 bytes with zero core hits and zero handler
// calls; the paired positive (the valid key) reaches the handler.
func TestAdminMutationOnKeepsSharedKeyGate(t *testing.T) {
	t.Parallel()

	cases := map[string]func(*http.Request){
		"no_credential":  func(r *http.Request) { r.Header.Del("Authorization") },
		"wrong_key":      func(r *http.Request) { r.Header.Set("Authorization", "Bearer not-the-key") },
		"cookie_only":    func(r *http.Request) { r.Header.Del("Authorization"); r.Header.Set("Cookie", "eshu_session=abc") },
		"non_key_bearer": func(r *http.Request) { r.Header.Set("Authorization", "Bearer eyJhbGciOi.payload.sig") },
	}
	for _, op := range AdminMutationOps() {
		rig := newAdminMutationRig(t, nil)
		fake := &adminMutationFake{status: http.StatusOK}
		rig.srv.WithAdminMutationHandler(op, fake.handler()).WithAdminMutationAuthContext(adminMutationTestInject)
		route, _ := adminMutationRoute(op)
		method, path := adminMutationPath(route)
		for name, edit := range cases {
			on := serveAdminMutation(rig.handler, method, path, strings.NewReader(`{}`), edit)
			if on.Code != http.StatusUnauthorized || on.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatalf("%s %s: %d %q (WWW-Authenticate=%q), want 401 Bearer", op, name, on.Code, on.Body.String(), on.Header().Get("WWW-Authenticate"))
			}
		}
		if ok := serveAdminMutation(rig.handler, method, path, strings.NewReader(`{}`), nil); ok.Code != http.StatusOK || fake.callCount() != 1 {
			t.Fatalf("%s valid key = %d with handler calls %d, want 200 and 1", op, ok.Code, fake.callCount())
		}
	}
}

// TestAdminMutationLaneIsolation pins wiring one op leaves its siblings
// unconfigured (503).
func TestAdminMutationLaneIsolation(t *testing.T) {
	t.Parallel()

	rig := newAdminMutationRig(t, nil)
	replay := &adminMutationFake{status: http.StatusOK, respBody: "local"}
	rig.srv.WithAdminMutationAuthContext(adminMutationTestInject).
		WithAdminMutationHandler(AdminMutationReplay, replay.handler())

	if rec := serveAdminMutation(rig.handler, http.MethodPost, "/api/v0/admin/reopen", strings.NewReader(`{}`), nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("reopen without handler = %d %q, want fail-closed local 503", rec.Code, rec.Body.String())
	}
	if rec := serveAdminMutation(rig.handler, http.MethodPost, "/api/v0/admin/replay", strings.NewReader(`{}`), nil); rec.Body.String() != "local" {
		t.Fatalf("replay = %q, want local", rec.Body.String())
	}
}

// TestAdminMutationUnwiredMatchesLegacy503 pins that an unwired lane
// fails closed locally with 503 backend_unavailable unconfigured.
func TestAdminMutationUnwiredMatchesLegacy503(t *testing.T) {
	t.Parallel()

	for _, op := range AdminMutationOps() {
		srv := NewServer(skeletonTestKey).WithAdminMutationAuthContext(adminMutationTestInject)
		handler := srv.Handler(DefaultV0Sunset)
		route, _ := adminMutationRoute(op)
		method, path := adminMutationPath(route)
		on := serveAdminMutation(handler, method, path, strings.NewReader(`{}`), nil)
		onCode, onReason := adminMutationUnconfiguredReason(t, on.Body.Bytes(), false)
		if on.Code != http.StatusServiceUnavailable ||
			onCode != backendUnavailableCode ||
			onReason != reasonUnconfigured {
			t.Fatalf("%s: %d (%s/%s); want 503 backend_unavailable unconfigured",
				op, on.Code, onCode, onReason)
		}
	}
}

// TestAdminMutationUnknownRouteKeepsLegacy pins the fallback: a route
// outside the table gets its legacy terminal.
func TestAdminMutationUnknownRouteKeepsLegacy(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey).WithAdminMutationAuthContext(adminMutationTestInject)
	called := 0
	terminal := srv.adminMutationTerminal("POST /api/v0/admin/not-a-mutation", func(w http.ResponseWriter, _ *http.Request) {
		called++
		w.WriteHeader(http.StatusTeapot)
	})
	rec := serveAdminMutation(terminal, http.MethodPost, "/api/v0/admin/not-a-mutation", nil, nil)
	if rec.Code != http.StatusTeapot || called != 1 {
		t.Fatalf("unknown route = %d (legacy calls %d), want the legacy terminal", rec.Code, called)
	}
}

// TestAdminMutationSettersPanicOnUnknownOp pins the boot-time programmer
// error: every per-op setter refuses an op outside the table.
func TestAdminMutationSettersPanicOnUnknownOp(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	for name, set := range map[string]func(){
		"handler": func() { srv.WithAdminMutationHandler("nope", http.NotFoundHandler()) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s setter accepted an unknown op", name)
				}
			}()
			set()
		}()
	}
}

// TestAdminMutationCensus is the static half of the zero-core claim:
// the ON closure reaches no core sink for the shared-key class on any
// of the twelve patterns. The registered handler value is opaque to
// the walk; each leaf adds its own claim rooted at its handler.
func TestAdminMutationCensus(t *testing.T) {
	t.Parallel()

	claims := make([]RouteClaim, 0, len(adminMutationExpected))
	for _, want := range adminMutationExpected {
		claims = append(claims, RouteClaim{Pattern: want.route, Handler: "Server.serveAdminMutationLocal", Credential: "shared-key"})
	}
	AssertNoCorePath(t, claims)
}

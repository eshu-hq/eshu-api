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

// TestAdminMutationTableIsClosedBijection pins the table: eleven ops in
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
		if flag := AdminMutationComputeEnvVar(op); flag != want.flag {
			t.Errorf("op %s flag = %q, want %q", op, flag, want.flag)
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
	wantRoutes := map[string]bool{retireUnclaimedRoute: true, terminalFailureRoute: true, retirementRoute: true}
	for _, route := range d7Routes {
		wantRoutes[route] = true
	}
	for _, route := range recoveryRoutes {
		wantRoutes[route] = true
	}
	if len(wantRoutes) != 11 || len(got) != len(wantRoutes) {
		t.Fatalf("route sets: table %d, registrations %d, want 11 each", len(got), len(wantRoutes))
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
	if AdminMutationComputeEnvVar("nope") != "" {
		t.Error("unknown op must have no flag")
	}
	if _, ok := adminMutationRoute("nope"); ok {
		t.Error("unknown op must have no route")
	}
	if AdminMutationComputeEnabled("nope", func(string) string { return "true" }) {
		t.Error("unknown op must never be enabled")
	}
}

// TestAdminMutationComputeFlagParses pins the parse rule per op and the
// cross-flag isolation: one op's flag, the delta-union flag, and the
// auth flag never enable another op.
func TestAdminMutationComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	for _, op := range AdminMutationOps() {
		flag := AdminMutationComputeEnvVar(op)
		for value, want := range map[string]bool{
			"": false, "0": false, "false": false, "yes": false, "on": false,
			"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
		} {
			got := AdminMutationComputeEnabled(op, func(key string) string {
				if key == flag {
					return value
				}
				return ""
			})
			if got != want {
				t.Errorf("%s=%q: enabled = %v, want %v", flag, value, got, want)
			}
		}
		for _, other := range AdminMutationOps() {
			if other == op {
				continue
			}
			only := func(key string) string {
				if key == AdminMutationComputeEnvVar(other) {
					return "true"
				}
				return ""
			}
			if AdminMutationComputeEnabled(op, only) {
				t.Errorf("flag of %s enabled %s", other, op)
			}
		}
		foreign := func(key string) string {
			if key == DeltaUnionComputeEnvVar || key == AuthComputeEnvVar {
				return "true"
			}
			return ""
		}
		if AdminMutationComputeEnabled(op, foreign) {
			t.Errorf("delta-union or auth flag enabled %s", op)
		}
	}
	t.Setenv(AdminMutationComputeEnvVar(AdminMutationReplay), "true")
	if !AdminMutationComputeEnabled(AdminMutationReplay, nil) {
		t.Error("nil getenv must read the process environment")
	}
}

// TestAdminMutationOffRollbackRelaysForEveryOp pins OFF for all eleven
// ops on every spelling: the relayed core bytes with a wired handler
// never called; ON answers locally with zero new core hits; OFF again
// returns the first answer.
func TestAdminMutationOffRollbackRelaysForEveryOp(t *testing.T) {
	t.Parallel()

	for _, op := range AdminMutationOps() {
		route, _ := adminMutationRoute(op)
		method, targets := adminMutationSpellings(route)
		for _, target := range targets {
			rig := newAdminMutationRig(t, nil)
			fake := &adminMutationFake{status: http.StatusCreated, respBody: `{"local":true}`}
			rig.srv.WithAdminMutationHandler(op, fake.handler()).WithAdminMutationAuthContext(adminMutationTestInject)

			off := serveAdminMutation(rig.handler, method, target, strings.NewReader(`{"reason":"r"}`), nil)
			if off.Code != http.StatusAccepted || off.Body.String() != rig.core.body || off.Header().Get("X-Core") != "1" {
				t.Fatalf("%s %s OFF = %d %q, want the relayed core answer", op, target, off.Code, off.Body.String())
			}
			if rig.counter.Calls() != 1 || fake.callCount() != 0 {
				t.Fatalf("%s %s OFF: core calls %d, handler calls %d; want 1, 0", op, target, rig.counter.Calls(), fake.callCount())
			}

			rig.srv.WithAdminMutationCompute(op, true)
			on := serveAdminMutation(rig.handler, method, target, strings.NewReader(`{"reason":"r"}`), nil)
			if on.Code != http.StatusCreated || on.Body.String() != `{"local":true}` {
				t.Fatalf("%s %s ON = %d %q, want the local answer", op, target, on.Code, on.Body.String())
			}
			if rig.counter.Calls() != 1 || fake.callCount() != 1 {
				t.Fatalf("%s %s ON: core calls %d, handler calls %d; want 1, 1", op, target, rig.counter.Calls(), fake.callCount())
			}

			rig.srv.WithAdminMutationCompute(op, false)
			back := serveAdminMutation(rig.handler, method, target, strings.NewReader(`{"reason":"r"}`), nil)
			if back.Code != off.Code || back.Body.String() != off.Body.String() || rig.counter.Calls() != 2 || fake.callCount() != 1 {
				t.Errorf("%s %s rollback = %d %q (core %d, handler %d), want the OFF answer", op, target,
					back.Code, back.Body.String(), rig.counter.Calls(), fake.callCount())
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
// piece for all eleven ops, both causes, both shapes, every spelling:
// 503 backend_unavailable, reason unconfigured, no Retry-After, the
// body unread, zero core hits, zero handler calls.
func TestAdminMutationOnUnconfiguredAnswersLocal503(t *testing.T) {
	t.Parallel()

	for _, cause := range []string{"no_handler", "no_auth_context"} {
		for _, op := range AdminMutationOps() {
			rig := newAdminMutationRig(t, nil)
			fake := &adminMutationFake{status: http.StatusOK}
			rig.srv.WithAdminMutationCompute(op, true)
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
			if rig.counter.Calls() != 0 || fake.callCount() != 0 {
				t.Fatalf("%s %s: core calls %d, handler calls %d; want 0, 0", cause, op, rig.counter.Calls(), fake.callCount())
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
		rig.srv.WithAdminMutationCompute(op, true).WithAdminMutationHandler(op, fake.handler()).WithAdminMutationAuthContext(adminMutationTestInject)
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
		if rig.counter.Calls() != 0 {
			t.Errorf("%s: core calls %d, want 0", op, rig.counter.Calls())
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
			rig.srv.WithAdminMutationCompute(op, false)
			off := serveAdminMutation(rig.handler, method, path, strings.NewReader(`{}`), edit)
			rig.srv.WithAdminMutationCompute(op, true)
			on := serveAdminMutation(rig.handler, method, path, strings.NewReader(`{}`), edit)
			if on.Code != http.StatusUnauthorized || on.Code != off.Code || on.Body.String() != off.Body.String() ||
				on.Header().Get("WWW-Authenticate") != off.Header().Get("WWW-Authenticate") {
				t.Fatalf("%s %s: ON %d %q, OFF %d %q; want identical 401s", op, name, on.Code, on.Body.String(), off.Code, off.Body.String())
			}
		}
		if rig.counter.Calls() != 0 || fake.callCount() != 0 {
			t.Fatalf("%s: core calls %d, handler calls %d; want 0, 0", op, rig.counter.Calls(), fake.callCount())
		}
		if ok := serveAdminMutation(rig.handler, method, path, strings.NewReader(`{}`), nil); ok.Code != http.StatusOK || fake.callCount() != 1 {
			t.Fatalf("%s valid key = %d with handler calls %d, want 200 and 1", op, ok.Code, fake.callCount())
		}
	}
}

// TestAdminMutationLaneIsolation pins one op ON leaving its siblings on
// their forward, and the sibling's wired handler unused.
func TestAdminMutationLaneIsolation(t *testing.T) {
	t.Parallel()

	rig := newAdminMutationRig(t, nil)
	replay := &adminMutationFake{status: http.StatusOK, respBody: "local"}
	reopen := &adminMutationFake{status: http.StatusOK, respBody: "never"}
	rig.srv.WithAdminMutationAuthContext(adminMutationTestInject).
		WithAdminMutationCompute(AdminMutationReplay, true).
		WithAdminMutationHandler(AdminMutationReplay, replay.handler()).
		WithAdminMutationHandler(AdminMutationReopen, reopen.handler())

	if rec := serveAdminMutation(rig.handler, http.MethodPost, "/api/v0/admin/reopen", strings.NewReader(`{}`), nil); rec.Body.String() != rig.core.body {
		t.Fatalf("reopen with replay ON = %q, want the core forward", rec.Body.String())
	}
	if rec := serveAdminMutation(rig.handler, http.MethodPost, "/api/v0/admin/replay", strings.NewReader(`{}`), nil); rec.Body.String() != "local" {
		t.Fatalf("replay ON = %q, want local", rec.Body.String())
	}
	if rig.counter.Calls() != 1 || replay.callCount() != 1 || reopen.callCount() != 0 {
		t.Fatalf("core %d, replay %d, reopen %d; want 1, 1, 0", rig.counter.Calls(), replay.callCount(), reopen.callCount())
	}
}

// TestAdminMutationCoreUnsetMatchesLegacy503 pins step (a): with no
// core origin the ON lane answers the legacy 503 bytes and never runs
// the handler.
func TestAdminMutationCoreUnsetMatchesLegacy503(t *testing.T) {
	t.Parallel()

	for _, op := range AdminMutationOps() {
		srv := NewServer("", skeletonTestKey)
		fake := &adminMutationFake{status: http.StatusOK}
		srv.WithAdminMutationHandler(op, fake.handler()).WithAdminMutationAuthContext(adminMutationTestInject)
		handler := srv.Handler(DefaultV0Sunset)
		route, _ := adminMutationRoute(op)
		method, path := adminMutationPath(route)
		off := serveAdminMutation(handler, method, path, strings.NewReader(`{}`), nil)
		srv.WithAdminMutationCompute(op, true)
		on := serveAdminMutation(handler, method, path, strings.NewReader(`{}`), nil)
		if on.Code != http.StatusServiceUnavailable || on.Code != off.Code || on.Body.String() != off.Body.String() || fake.callCount() != 0 {
			t.Fatalf("%s: ON %d %q, OFF %d %q, handler %d; want identical 503s and no call", op, on.Code, on.Body.String(), off.Code, off.Body.String(), fake.callCount())
		}
	}
}

// TestAdminMutationUnknownRouteKeepsLegacy pins the fallback: a route
// outside the table gets its legacy terminal even with every op ON.
func TestAdminMutationUnknownRouteKeepsLegacy(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey).WithAdminMutationAuthContext(adminMutationTestInject)
	for _, op := range AdminMutationOps() {
		srv.WithAdminMutationCompute(op, true)
	}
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

	srv := NewServer("http://core.invalid", skeletonTestKey)
	for name, set := range map[string]func(){
		"compute": func() { srv.WithAdminMutationCompute("nope", true) },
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
// of the eleven patterns. The registered handler value is opaque to
// the walk; each leaf adds its own claim rooted at its handler.
func TestAdminMutationCensus(t *testing.T) {
	t.Parallel()

	claims := make([]RouteClaim, 0, len(adminMutationExpected))
	for _, want := range adminMutationExpected {
		claims = append(claims, RouteClaim{Pattern: want.route, Handler: "Server.serveAdminMutationLocal", Credential: "shared-key"})
	}
	AssertNoCorePath(t, claims)
}

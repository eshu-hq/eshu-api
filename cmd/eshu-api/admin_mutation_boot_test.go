// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/auth"
	queryauth "github.com/eshu-hq/eshu-api/internal/query/auth"
)

// bootInject stands in for core's shared auth context injector.
func bootInject(ctx context.Context) context.Context { return ctx }

// bootLog returns a JSON logger over a buffer.
func bootLog() (*slog.Logger, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	return slog.New(slog.NewJSONHandler(buf, nil)), buf
}

// bootMutationServe sends one shared-key replay POST through srv.
func bootMutationServe(srv *api.Server) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/replay", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// replayOn returns a test recording environment with extra entries.
func replayOn(extra map[string]string) *recordingEnv {
	vars := map[string]string{}
	for k, v := range extra {
		vars[k] = v
	}
	return &recordingEnv{vars: vars}
}

// TestAdminMutationBootOnUnconfigured pins every unconfigured branch:
// no wirer, a nil auth context (wirer never called), a missing list,
// and a nil handler. Each logs one error line naming the op, refuses
// nothing, and leaves the route on the local 503.
func TestAdminMutationBootOnUnconfigured(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		wirer       adminMutationWirer
		auth        func(context.Context) context.Context
		wantMissing string
		wantCalled  bool
	}{
		{name: "no_wirer", auth: bootInject, wantMissing: "operation handler"},
		{
			name: "nil_auth_context", auth: nil, wantMissing: "shared auth context",
			wirer: func(adminMutationBootDeps) (http.Handler, []string, error) {
				return http.NotFoundHandler(), nil, nil
			},
		},
		{
			name: "missing_list", auth: bootInject, wantMissing: "writer pool (ESHU_API_TEST_DSN)", wantCalled: true,
			wirer: func(adminMutationBootDeps) (http.Handler, []string, error) {
				return nil, []string{"writer pool (ESHU_API_TEST_DSN)"}, nil
			},
		},
		{
			name: "nil_handler", auth: bootInject, wantMissing: "operation handler", wantCalled: true,
			wirer: func(adminMutationBootDeps) (http.Handler, []string, error) { return nil, nil, nil },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			called := false
			wirers := map[api.AdminMutationOp]adminMutationWirer{}
			if tc.wirer != nil {
				wirers[api.AdminMutationReplay] = func(deps adminMutationBootDeps) (http.Handler, []string, error) {
					called = true
					return tc.wirer(deps)
				}
			}
			log, buf := bootLog()
			srv := api.NewServer("key")
			env := replayOn(nil)
			if err := applyAdminMutationLanes(srv, env.get, wirers, adminMutationBootDeps{AuthContext: tc.auth}, log); err != nil {
				t.Fatalf("boot error = %v, want nil: a missing piece never refuses the boot", err)
			}
			if called != tc.wantCalled {
				t.Fatalf("wirer called = %v, want %v", called, tc.wantCalled)
			}
			logs := buf.String()
			var replayErrs []string
			for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
				if strings.Contains(line, `"operation":"replay"`) && strings.Contains(line, `"level":"ERROR"`) {
					replayErrs = append(replayErrs, line)
				}
			}
			if len(replayErrs) != 1 || !strings.Contains(replayErrs[0], tc.wantMissing) {
				t.Fatalf("replay error lines = %v, want one error line naming %q", replayErrs, tc.wantMissing)
			}
			if rec := bootMutationServe(srv); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("ON unconfigured = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestAdminMutationBootWirerErrorRefuses pins the invalid-config path:
// a wirer error refuses the boot, names the op and flag, and echoes no
// environment value.
func TestAdminMutationBootWirerErrorRefuses(t *testing.T) {
	t.Parallel()

	env := replayOn(map[string]string{"ESHU_API_TEST_DSN": "postgres://u:hunter2@h/db"})
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationReplay: func(deps adminMutationBootDeps) (http.Handler, []string, error) {
			if deps.Getenv("ESHU_API_TEST_DSN") == "" {
				t.Error("wirer deps.Getenv must default to the boot getenv")
			}
			return nil, nil, errors.New("writer pool config invalid")
		},
	}
	err := applyAdminMutationLanes(api.NewServer("key"), env.get, wirers, adminMutationBootDeps{AuthContext: bootInject}, nil)
	if err == nil {
		t.Fatal("boot error = nil, want a refusal")
	}
	msg := err.Error()
	if !strings.Contains(msg, "replay") ||
		!strings.Contains(msg, "writer pool config invalid") || strings.Contains(msg, "hunter2") {
		t.Fatalf("boot error = %q, want op and cause without env values", msg)
	}
}

// TestAdminMutationBootWiredServesLocally pins the fully wired lane: the
// handler answers with zero core contact and one info line logs it.
func TestAdminMutationBootWiredServesLocally(t *testing.T) {
	t.Parallel()

	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationReplay: func(adminMutationBootDeps) (http.Handler, []string, error) {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusCreated)
				_, _ = io.WriteString(w, "local")
			}), nil, nil
		},
	}
	log, buf := bootLog()
	srv := api.NewServer("key")
	if err := applyAdminMutationLanes(srv, replayOn(nil).get, wirers, adminMutationBootDeps{AuthContext: bootInject, Log: log}, log); err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if !strings.Contains(buf.String(), `"msg":"admin mutation lane wired"`) || !strings.Contains(buf.String(), `"operation":"replay"`) {
		t.Fatalf("logs = %s, want one wired info line for replay", buf.String())
	}
	if rec := bootMutationServe(srv); rec.Code != http.StatusCreated || rec.Body.String() != "local" {
		t.Fatalf("wired replay = %d %q, want the local answer", rec.Code, rec.Body.String())
	}
}

// TestAdminMutationRegisterRefusesBadEntries pins the registry guards:
// an unknown op, a nil wirer, and a duplicate each panic at init.
func TestAdminMutationRegisterRefusesBadEntries(t *testing.T) {
	t.Parallel()

	noop := func(adminMutationBootDeps) (http.Handler, []string, error) { return nil, nil, nil }
	registry := map[api.AdminMutationOp]adminMutationWirer{}
	addAdminMutationWirer(registry, api.AdminMutationSkip, noop)
	if registry[api.AdminMutationSkip] == nil {
		t.Fatal("valid registration was not stored")
	}
	for name, add := range map[string]func(){
		"unknown":   func() { addAdminMutationWirer(registry, "nope", noop) },
		"nil":       func() { addAdminMutationWirer(registry, api.AdminMutationReplay, nil) },
		"duplicate": func() { addAdminMutationWirer(registry, api.AdminMutationSkip, noop) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s registration did not panic", name)
				}
			}()
			add()
		}()
	}
}

// TestAdminMutationRegisterGlobal pins the package registry entry point
// on an op no leaf has registered in this build, without pinning the
// registry as empty.
func TestAdminMutationRegisterGlobal(t *testing.T) {
	// No t.Parallel: it writes the package registry.
	for _, op := range api.AdminMutationOps() {
		if _, taken := adminMutationWirers[op]; taken {
			continue
		}
		registerAdminMutationWirer(op, func(adminMutationBootDeps) (http.Handler, []string, error) { return nil, nil, nil })
		if adminMutationWirers[op] == nil {
			t.Fatalf("global registration of %s was not stored", op)
		}
		delete(adminMutationWirers, op)
		return
	}
	t.Skip("every op has a registered wirer in this build")
}

// TestHandlerAdminMutationFlagOnAnswersUnconfigured503 pins the binary
// wiring: with a lane flag set and no library auth context at this pin,
// the route answers the local unconfigured 503 and core sees nothing.
func TestHandlerAdminMutationFlagOnAnswersUnconfigured503(t *testing.T) {
	t.Setenv("ESHU_API_READ_DSN", "")
	t.Setenv("ESHU_API_READ_DSN", "")

	handler, err := testHandler(t, newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil))))
	if err != nil {
		t.Fatalf("build() error = %v, want nil", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/replay", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("flag-ON replay = %d %q, want the local unconfigured 503", rec.Code, rec.Body.String())
	}
}

// TestAdminMutationBootUnifiedAuthPreparesWithNilAuthContext pins pass-1 parity
// under ESHU_API_UNIFIED_AUTH: when UnifiedAuth is non-nil and legacy
// AuthContext is nil, enabled ops are still passed to Prepare and wired locally.
func TestAdminMutationBootUnifiedAuthPreparesWithNilAuthContext(t *testing.T) {
	t.Parallel()

	var prepared []api.AdminMutationOp
	var wiredCalled atomic.Bool
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationReplay: func(deps adminMutationBootDeps) (http.Handler, []string, error) {
			if deps.UnifiedAuth == nil {
				t.Error("wirer received nil UnifiedAuth")
			}
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				wiredCalled.Store(true)
				w.WriteHeader(http.StatusOK)
			}), nil, nil
		},
	}
	srv := api.NewServer("key").WithUnifiedAuth(true)
	deps := adminMutationBootDeps{
		UnifiedAuth: &unifiedAuthBoot{apiKey: "key"},
		Prepare: func(ops []api.AdminMutationOp) error {
			prepared = append(prepared, ops...)
			return nil
		},
	}
	if err := applyAdminMutationLanes(srv, replayOn(nil).get, wirers, deps, nil); err != nil {
		t.Fatalf("applyAdminMutationLanes error = %v", err)
	}
	if len(prepared) != 1 || prepared[0] != api.AdminMutationReplay {
		t.Fatalf("Prepare called with %v, want [%s]", prepared, api.AdminMutationReplay)
	}
	if rec := bootMutationServe(srv); rec.Code != http.StatusOK || !wiredCalled.Load() {
		t.Fatalf("unified replay mutation = %d (wiredCalled=%v), want 200 and wired", rec.Code, wiredCalled.Load())
	}
}

type adminMutationCountingSessionResolver struct {
	calls atomic.Int32
}

func (r *adminMutationCountingSessionResolver) ResolveBrowserSession(_ context.Context, _, _ string, _ bool, _ time.Time) (queryauth.AuthContext, bool, error) {
	r.calls.Add(1)
	return queryauth.AuthContext{
		Mode:        queryauth.AuthModeBrowserSession,
		TenantID:    "tenant-1",
		WorkspaceID: "ws-1",
		AllScopes:   true,
	}, true, nil
}

// TestAdminMutationUnifiedAuthResolvesOnce pins the single-gate invariant on
// admin mutations under ESHU_API_UNIFIED_AUTH: route-level requireAuthGate
// runs WrapCoreAuth once, so the browser-session resolver is called
// exactly once per request instead of twice.
func TestAdminMutationUnifiedAuthResolvesOnce(t *testing.T) {
	t.Parallel()

	resolver := &adminMutationCountingSessionResolver{}
	unified := &unifiedAuthBoot{
		apiKey:   "key",
		sessions: resolver,
		scoped: auth.ScopedTokenChain{
			EnforcementConfigured: true,
		},
	}
	var handlerSawMode coreserve.AuthMode
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationReplay: func(_ adminMutationBootDeps) (http.Handler, []string, error) {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if authCtx, ok := coreserve.AuthContextFromContext(r.Context()); ok {
					handlerSawMode = authCtx.Mode
				}
				w.WriteHeader(http.StatusOK)
			}), nil, nil
		},
	}
	srv := api.NewServer("key").
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(unified.coreServeDeps())
	if err := applyAdminMutationLanes(srv, replayOn(nil).get, wirers, adminMutationBootDeps{UnifiedAuth: unified}, nil); err != nil {
		t.Fatalf("applyAdminMutationLanes error = %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/replay", strings.NewReader(`{}`))
	req.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "sess-tok"})
	req.Header.Set("X-Eshu-CSRF", "csrf-tok")
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if got := resolver.calls.Load(); got != 1 {
		t.Fatalf("ResolveBrowserSession called %d times, want exactly 1", got)
	}
	if handlerSawMode != coreserve.AuthModeBrowserSession {
		t.Fatalf("handler AuthContext.Mode = %q, want %q", handlerSawMode, coreserve.AuthModeBrowserSession)
	}
}

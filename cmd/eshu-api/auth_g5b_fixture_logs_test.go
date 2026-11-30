// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// g5bLockedBuffer is a log sink safe for the library's concurrent writes.
type g5bLockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *g5bLockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *g5bLockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestFixture_AuthG5bRealLibraryLogsCarryNoSecrets is the real-library
// variant of TestAuthG5bRequestLogNeverCarriesBodyOrSecrets (G5 ruling
// section 7): the dest boots the production way, with the request log,
// the boot log, and the library's own logs in one JSON sink, and every G5b
// route runs against the real identity_write library with secret canaries
// in the body and the query, success and failure legs both. No log line
// carries any canary, any one-time secret the answers showed (invite and
// break-glass codes, setup recovery codes, the session cookie, the CSRF
// token), or the bootstrap or new passwords. Each request logs exactly one
// request line.
func TestFixture_AuthG5bRealLibraryLogsCarryNoSecrets(t *testing.T) {
	core, _ := failingCore(t)
	f := newG5bFixture(t, testDEK(t))
	env := g5bFixtureEnv(t, f)
	canary := recordCanarySpans(t)
	cfg, err := authwrite.LoadConfig(bootEnv(env))
	if err != nil {
		t.Fatalf("authwrite.LoadConfig: %v", err)
	}
	pools, err := authwrite.Open(cfg)
	if err != nil {
		t.Fatalf("authwrite.Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	logs := &g5bLockedBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	srv := api.NewServer(core.URL, g2FixtureKey).WithTelemetry(api.NewTelemetry(log))
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, log)
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g5b == nil {
		t.Fatal("dest boot did not mount the G5b library")
	}
	h := srv.Handler("")
	shared := g4Case{apply: bearer(g2FixtureKey), query: "?code=g5b-canary-query&invite_code=g5b-canary-query"}
	none := g4Case{apply: func(*http.Request) {}, query: shared.query}
	canaries := []string{
		"g5b-canary-query", "g5b-canary-invite-code", "g5b-canary-bg-code", "g5b-canary-accept-pw", "g5b-canary-reset-pw",
		"g5b-canary-reset-rc", "g5b-canary-boot-pw", "g5b-canary-boot-rc", "g5b-canary-wrong-pw", g5bSetupPassword, g5bSetupNewPassword,
		g2FixtureKey, g2CookieValid,
	}
	requests := 0
	run := func(path, body string, c g4Case) *httptest.ResponseRecorder {
		requests++
		return g4Raw(h, g5bCase(path, body, c))
	}
	run("/api/v0/auth/local/bootstrap", `{"tenant_id":"t-g5b","workspace_id":"w-1","login_id":"g5b-canary-boot",`+
		`"password":"g5b-canary-boot-pw","recovery_codes":["g5b-canary-boot-rc"]}`, shared)
	run("/api/v0/auth/local/break-glass", `{"tenant_id":"t-active","workspace_id":"w-1","subject_id":"subject-u1",`+
		`"break_glass_code":"g5b-canary-bg-code","expires_at":"`+g5bFuture+`"}`, shared)
	run("/api/v0/auth/local/invitations", `{"tenant_id":"t-active","workspace_id":"w-1","invite_code":"g5b-canary-invite-code",`+
		`"invitee_handle":"g5b-canary-invitee","role_id":"r-reader","expires_at":"`+g5bFuture+`"}`, shared)
	run("/api/v0/auth/local/invitations/accept", `{"invite_code":"g5b-canary-invite-code","login_id":"g5b-canary-acceptor",`+
		`"password":"g5b-canary-accept-pw"}`, none)
	run("/api/v0/auth/local/invitations/accept", `{"invite_code":"g5b-canary-invite-code","login_id":"g5b-canary-acceptor",`+
		`"password":"g5b-canary-accept-pw"}`, none)
	run("/api/v0/auth/local/users/"+g5bTarget+"/password", `{"password":"g5b-canary-reset-pw"}`,
		g4Case{apply: csrfCookie(g2CookieValid, "csrf-"+g2CookieValid), query: shared.query})
	run("/api/v0/auth/local/users/"+g5bTarget+"/mfa-reset", `{"recovery_codes":["g5b-canary-reset-rc"]}`, shared)
	run("/api/v0/auth/local/users/"+g5bTarget+"/disable", `{}`, shared)
	run("/api/v0/auth/setup/claim", g5bSetupBody("g5b-canary-wrong-pw"), none)
	run("/api/v0/auth/setup/claim", g5bSetupBody(g5bSetupPassword), none)
	run("/api/v0/auth/setup/admin", g5bSetupBody(g5bSetupPassword), none)
	mfa := run("/api/v0/auth/setup/mfa", g5bSetupBody(g5bSetupPassword), none)
	wizard := g5bSetupMFA(t, mfa)
	canaries = append(canaries, wizard.codes...)
	canaries = append(canaries, wizard.csrf, wizard.session.Value, "csrf-"+g2CookieValid)

	out := logs.String()
	if got := strings.Count(out, `"msg":"api request"`); got != requests {
		t.Fatalf("%d api request lines, want %d (one per request)", got, requests)
	}
	for i, canary := range canaries {
		if canary != "" && strings.Contains(out, canary) {
			// Name the canary by index only: it may be a live secret.
			t.Errorf("the logs carry canary #%d (of %d)", i, len(canaries))
		}
	}
	recorded := canary.ended(t, lib.telemetry)
	if len(recorded) == 0 {
		t.Fatal("the recording tracer saw no span; the span leg is not exercising the library")
	}
	traced := g6aSpanText(recorded)
	for i, canary := range canaries {
		if canary != "" && strings.Contains(traced, canary) {
			// Name the canary by index only: it may be a live secret.
			t.Errorf("the spans carry canary #%d (of %d)", i, len(canaries))
		}
	}
}

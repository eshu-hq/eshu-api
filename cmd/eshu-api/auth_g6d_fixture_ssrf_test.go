// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// TestFixture_AuthG6dSSRFGuardDeniesPrivateIdP pins the strict guard end
// to end (eshu-hq/eshu-api#603, ruling decision 1b): with the shipped
// idpegress client and no permissive override, all three probe kinds
// against the private in-process listener are denied before any dial.
// Every test-connection answers 200 ok=false with the library's fixed
// detail (stable across calls, carrying no host, port, or URL bytes),
// every enable is refused with the config left draft, the listener sees
// zero hits on every path, and every refusal appends a denied audit row.
func TestFixture_AuthG6dSSRFGuardDeniesPrivateIdP(t *testing.T) {
	core, calls := failingCore(t)
	idp := newG6dIdP(t, "")
	f := newG6dFixture(t, testDEK(t), idp)
	env := g6dFixtureEnv(t, f)
	restoreOtelGlobal(t)
	cfg, err := authwrite.LoadConfig(bootEnv(env))
	if err != nil {
		t.Fatalf("authwrite.LoadConfig: %v", err)
	}
	pools, err := authwrite.Open(cfg)
	if err != nil {
		t.Fatalf("authwrite.Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	srv := api.NewServer(core.URL, g2FixtureKey)
	lib, err := applyAuthComputeWith(srv, bootEnv(env), g2FixtureKey, pools, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthComputeWith: %v", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.g6d == nil {
		t.Fatal("strict dest boot did not mount the G6d library")
	}
	h := srv.Handler("")
	u, err := url.Parse(idp.srv.URL)
	if err != nil {
		t.Fatalf("parse mock IdP URL: %v", err)
	}
	for _, id := range []string{g6dOIDC, g6dSAMLURL, g6dGitHub} {
		before := idp.discovery.Load() + idp.saml.Load() + idp.github.Load()
		got := g6dProbe(t, h, id)
		if got.OK {
			t.Errorf("%s with the strict guard: ok=true, want a denied probe", id)
		}
		again := g6dProbe(t, h, id)
		if got.Detail == "" || again.Detail != got.Detail {
			t.Errorf("%s fixed detail = %q then %q, want one stable non-empty detail", id, got.Detail, again.Detail)
		}
		for _, leak := range []string{u.Hostname(), u.Port(), "https://", "http://"} {
			if leak != "" && strings.Contains(got.Detail, leak) {
				t.Errorf("%s probe detail %q carries %q: the denial must not quote its target", id, got.Detail, leak)
			}
		}
		ans := g6bDo(t, h, f.owner, g6bCase(g6dEnablePath(id), `{}`, g4Case{apply: g6dAdmin}))
		if ans.status != http.StatusBadRequest {
			t.Errorf("%s enable with the strict guard = %d, want the failed-test 400", id, ans.status)
		}
		if status, _ := g6dConfigState(t, f.owner, id); status != "draft" {
			t.Errorf("%s after the refused enable is %s, want draft", id, status)
		}
		denied := false
		for _, row := range ans.audit {
			if strings.Contains(row, "|denied|") {
				denied = true
			}
		}
		if !denied {
			t.Errorf("%s enable appended no denied audit row: %v", id, ans.audit)
		}
		if got, want := idp.discovery.Load()+idp.saml.Load()+idp.github.Load(), before; got != want {
			t.Errorf("%s: the listener saw %d requests, want none (the guard denies before the dial)", id, got-want)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("strict dest contacted core %d times, want 0", n)
	}
}

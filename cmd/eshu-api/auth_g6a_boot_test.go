// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// Auth-G6a L1 boot (eshu-hq/eshu-api#594): with the compute flag on, the
// G2 chain built, and the admin_write pool configured, the boot builds a
// coreserve NewCoreServeMux whose handlers write the admin_write pool and
// hands it to the G6 seam. Any other state mounts nothing, so the six G6a
// routes answer their legacy lane (flag off) or the G1 local 503 (flag on).

// g6aAdminWriteTestDSN is a dead-port DSN on its own login: the pool opens
// lazily, so the boot never dials it.
const g6aAdminWriteTestDSN = "postgres://g6aaw4q:g6aawpw4q@127.0.0.1:1/g2db?sslmode=disable"

// g6aSecretFragments must never appear in a log line or boot error.
var g6aSecretFragments = []string{"g6aawpw4q", "g6aaw4q"}

// g6aTestPools opens lazy pools for the selected entries.
func g6aTestPools(t *testing.T, session, audit, adminWrite bool) *authwrite.Pools {
	t.Helper()
	vars := map[string]string{}
	if session {
		vars[authwrite.SessionDSNEnv] = g2SessionTestDSN
	}
	if audit {
		vars[authwrite.AuditDSNEnv] = g2AuditTestDSN
	}
	if adminWrite {
		vars[authwrite.AdminWriteDSNEnv] = g6aAdminWriteTestDSN
	}
	cfg, err := authwrite.LoadConfig(bootEnv(vars))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := authwrite.Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	return pools
}

// g6aWarnLines returns the auth-G6a unmounted WARN lines of a JSON log.
func g6aWarnLines(logs string) []string {
	var out []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `"level":"WARN"`) && strings.Contains(line, authG6aUnmountedPrefix) {
			out = append(out, line)
		}
	}
	return out
}

// g6aRequest serves one G6a route (wildcards filled) with an empty JSON
// body through the full chain.
func g6aRequest(h http.Handler, route string, cred func(*http.Request)) *httptest.ResponseRecorder {
	method, path, _ := strings.Cut(route, " ")
	path = strings.NewReplacer("{invite_id}", "inv-boot", "{mapping_ref}", "ref-boot").Replace(path)
	req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Correlation-ID", "corr-boot")
	cred(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func assertNoG6aSecrets(t *testing.T, what, text string) {
	t.Helper()
	assertNoSecrets(t, what, text)
	for _, frag := range g6aSecretFragments {
		if strings.Contains(text, frag) {
			t.Errorf("%s carries %q: %s", what, frag, text)
		}
	}
}

// TestAuthG6aBootMountsTheLibrary pins the mount: with the G2 pools and the
// admin_write pool set, every G6a route answers a credential-less call
// with the library's own 401 (the screaming core would fail the test), the
// boot logs no G6a WARN and auth_g6a_mounted=true, and the wiring line
// names auth-G6a. No other G6 or G7 class mounts.
func TestAuthG6aBootMountsTheLibrary(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g6aTestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g2 == nil || lib.g6a == nil {
		t.Fatal("boot did not mount both the G2 and the G6a library")
	}
	for name, mux := range map[string]http.Handler{"g6b": lib.g6b, "g6c": lib.g6c, "g6d": lib.g6d, "g7a": lib.g7a, "g7b": lib.g7b} {
		if mux != nil {
			t.Errorf("the G6a boot built the %s mux", name)
		}
	}
	if !strings.Contains(logs, `"auth_g6a_mounted":true`) || !slices.Contains(lib.mountedWaves(), "auth-G6a") {
		t.Errorf("boot log %q lacks auth_g6a_mounted=true, or mountedWaves() = %v lacks auth-G6a", logs, lib.mountedWaves())
	}
	if warns := g6aWarnLines(logs); len(warns) != 0 {
		t.Errorf("auth-G6a WARN lines with the admin_write pool set: %v", warns)
	}
	for _, route := range api.AuthG6aRoutes() {
		rec := g6aRequest(srv.Handler(""), route, func(*http.Request) {})
		if !libraryAnswered(rec) {
			t.Errorf("%s [no credential] = %d %q, want the library 401", route, rec.Code, rec.Body.String())
		}
	}
	assertNoG6aSecrets(t, "log", logs)
}

// TestAuthG6aBootWithoutPoolMountsNothing pins the fail-closed states: no
// G6a mux, the G1 local 503 on every G6a route, never the relay, and
// exactly one auth-G6a WARN at boot (none per request) naming every absent
// variable, never a value. The G2 lane is unaffected.
func TestAuthG6aBootWithoutPoolMountsNothing(t *testing.T) {
	cases := []struct {
		name                       string
		key                        string
		session, audit, adminWrite bool
		wantG2                     bool
		absent, present            []string
	}{
		{
			name: "G2 pools only", key: "key", session: true, audit: true, wantG2: true,
			absent: []string{authwrite.AdminWriteDSNEnv}, present: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv, apiKeyEnvVar},
		},
		{
			name: "no pools", key: "key",
			absent: []string{authwrite.AdminWriteDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{apiKeyEnvVar},
		},
		{
			name: "admin_write only", key: "key", adminWrite: true,
			absent: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{authwrite.AdminWriteDSNEnv, apiKeyEnvVar},
		},
		{
			name: "admin_write and session", key: "key", session: true, adminWrite: true,
			absent: []string{authwrite.AuditDSNEnv}, present: []string{authwrite.AdminWriteDSNEnv, authwrite.SessionDSNEnv, apiKeyEnvVar},
		},
		{
			name: "all pools, empty key", session: true, audit: true, adminWrite: true,
			absent: []string{apiKeyEnvVar}, present: []string{authwrite.AdminWriteDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			var pools *authwrite.Pools
			if tc.session || tc.audit || tc.adminWrite {
				pools = g6aTestPools(t, tc.session, tc.audit, tc.adminWrite)
			}
			srv, lib, logs, err := g2ApplyKey(t, core.URL, tc.key, g2BootEnv(t, nil), pools)
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g6a != nil {
				t.Fatal("G6a mux built without its preconditions")
			}
			if got := lib.g2 != nil; got != tc.wantG2 {
				t.Errorf("G2 mounted = %v, want %v", got, tc.wantG2)
			}
			if !strings.Contains(logs.String(), `"auth_g6a_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g6a_mounted=false", logs.String())
			}
			cookie := func(r *http.Request) {
				r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: "g6a-boot-cookie"})
			}
			for _, route := range api.AuthG6aRoutes() {
				for i, cred := range []func(*http.Request){bearer("key"), cookie, func(*http.Request) {}} {
					rec := g6aRequest(srv.Handler(""), route, cred)
					if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
						t.Errorf("%s [credential %d] = %d %q, want the G1 local 503", route, i, rec.Code, rec.Body.String())
					}
				}
			}
			warns := g6aWarnLines(logs.String())
			if len(warns) != 1 {
				t.Fatalf("auth-G6a WARN lines = %d, want exactly one at boot and none per request:\n%s", len(warns), logs.String())
			}
			for _, want := range append(append([]string{"local 503", api.AuthComputeEnvVar}, api.AuthG6aRoutes()...), tc.absent...) {
				if !strings.Contains(warns[0], want) {
					t.Errorf("unmounted WARN %q lacks %q", warns[0], want)
				}
			}
			for _, name := range tc.present {
				if strings.Contains(warns[0], name) {
					t.Errorf("unmounted WARN %q names %s, which is set", warns[0], name)
				}
			}
			assertNoG6aSecrets(t, "log", logs.String())
		})
	}
}

// TestAuthG6aBootRegistersPoolStats pins the admin_write pool gauges and
// its connect-failure rows on GET /metrics beside the G2 pools (three pools
// x nine reasons, all zero), and that the G6a wiring audit decorator shares
// the one audit counter (two rows, not four).
func TestAuthG6aBootRegistersPoolStats(t *testing.T) {
	srv, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g6aTestPools(t, true, true, true))
	if err != nil || lib.g6a == nil {
		t.Fatalf("applyAuthComputeWith() = %v (G6a mounted %v)", err, lib != nil && lib.g6a != nil)
	}
	body := getMetrics(t, srv.Handler(""))
	if !strings.Contains(body, `pool="`+authG6aAdminWritePoolLabel+`"`) {
		t.Errorf("GET /metrics lacks the %s pool", authG6aAdminWritePoolLabel)
	}
	reasons := authwrite.ConnectReasons()
	if got, want := strings.Count(body, otelsdk.ConnectFailuresMetric+"{"), 3*len(reasons); got != want {
		t.Fatalf("%s rows = %d, want %d", otelsdk.ConnectFailuresMetric, got, want)
	}
	for _, r := range reasons {
		if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+authG6aAdminWritePoolLabel+`"`, `reason="`+r+`"`); v != 0 {
			t.Errorf("admin_write %s baseline = %v, want 0", r, v)
		}
	}
	if n := strings.Count(body, authAuditEventsMetric+"{"); n != 2 {
		t.Errorf("%s rows = %d, want 2: the G6a audit decorator shares the G2 counter", authAuditEventsMetric, n)
	}
	assertNoG6aSecrets(t, "metrics", body)
}

// TestAuthG6aAuditAppendSurvivesExpiredRequest pins the G6a wiring's
// GovernanceAudit (G6/G7 ruling section 7): it is the G4 decorator over the
// AUDIT pool (never the admin_write pool), sharing the chain's counter, and
// an append handed an already expired request context still runs on a
// live context bounded by core's 500ms and is counted.
func TestAuthG6aAuditAppendSurvivesExpiredRequest(t *testing.T) {
	_, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g6aTestPools(t, true, true, true))
	if err != nil || lib.chain == nil {
		t.Fatalf("applyAuthComputeWith() = %v (chain %v)", err, lib != nil && lib.chain != nil)
	}
	pools := g6aTestPools(t, true, true, true)
	store, err := authG6aAuditStore(lib, authLibraryInputs{pools: pools, log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("authG6aAuditStore: %v", err)
	}
	shared := lib.chain.audit.(*countingAuditAppender)
	if store.counted.counter != shared.counter {
		t.Fatal("the G6a audit decorator does not share the chain's audit counter")
	}
	inner := &ctxStore{}
	store.store, store.counted.next = inner, inner
	expired, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-expired.Done()
	if err := store.Append(expired, make([]coreserve.GovernanceAuditEvent, 1)); err != nil {
		t.Fatalf("Append on an expired request = %v", err)
	}
	if inner.appends != 1 || inner.ctxErr != nil || !inner.hadCancel || inner.deadline <= 0 || inner.deadline > authG4AuditAppendTimeout {
		t.Fatalf("append ran %d times, ctx err %v, deadline %s, want one append on a live context within %s",
			inner.appends, inner.ctxErr, inner.deadline, authG4AuditAppendTimeout)
	}
	if _, err := authG6aAuditStore(lib, authLibraryInputs{pools: g6aTestPools(t, true, false, true), log: slog.New(slog.DiscardHandler)}); err == nil {
		t.Fatal("authG6aAuditStore without the audit pool = nil error, want a refusal")
	}
}

// TestAuthG6aUnmountedWarnNamesExactlyTheSeamRoutes pins the boot WARN to
// the seam's own route list (api.AuthG6aRoutes): every route appears once,
// and the WARN names no other /api/ route.
func TestAuthG6aUnmountedWarnNamesExactlyTheSeamRoutes(t *testing.T) {
	var buf bytes.Buffer
	warnAuthG6aUnmounted(slog.New(slog.NewTextHandler(&buf, nil)), []string{authwrite.AdminWriteDSNEnv})
	text := buf.String()
	routes := api.AuthG6aRoutes()
	if len(routes) != 6 {
		t.Fatalf("seam routes = %d, want the six G6a routes", len(routes))
	}
	for _, route := range routes {
		if got := strings.Count(text, route+","); got+strings.Count(text, route+" answer") != 1 {
			t.Errorf("WARN names %q %d times, want once", route, got)
		}
	}
	if listed := strings.Count(text, " /api/"); listed != len(routes) {
		t.Errorf("WARN lists %d /api/ entries, want %d", listed, len(routes))
	}
}

// TestBootWiresAuthG6aThroughBuild pins that build() mounts the G6a library
// when the G2 DSNs and the admin_write DSN are in the environment.
func TestBootWiresAuthG6aThroughBuild(t *testing.T) {
	stubAuthPoolOpen(t)
	restoreOtelGlobal(t)
	bootFlag(t, true)
	t.Setenv(localAuthEnvVar, "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	t.Setenv(authwrite.SessionDSNEnv, g2SessionTestDSN)
	t.Setenv(authwrite.AuditDSNEnv, g2AuditTestDSN)
	t.Setenv(authwrite.AdminWriteDSNEnv, g6aAdminWriteTestDSN)
	t.Setenv(oidcBearerAudienceEnv, "")
	b, err := newServer("https://core:8443", "key", slog.New(slog.DiscardHandler)).build()
	if err != nil {
		t.Fatalf("build() = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, slog.New(slog.DiscardHandler)) })
	if b.libraryAuth == nil || b.libraryAuth.g6a == nil {
		t.Fatal("build() did not mount the G6a library with the G2 and admin_write DSNs set")
	}
	if rec := g6aRequest(b.handler, "POST /api/v0/auth/admin/role-assignments", func(*http.Request) {}); !libraryAnswered(rec) {
		t.Fatalf("POST role-assignments through build() = %d %q, want the library 401", rec.Code, rec.Body.String())
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// Auth-G6c L1 boot (eshu-hq/eshu-api#600): with the compute flag on, the G2
// chain built, and the provider_read pool configured, the boot builds a
// coreserve NewCoreServeMux whose handlers read the provider_read pool and
// hands it to the G6 seam. Any other state mounts nothing, so the three
// provider-config reads answer their legacy lane (flag off) or the G1
// local 503 (flag on).

// g6cProviderReadTestDSN is a dead-port DSN on its own login: the pool
// opens lazily, so the boot never dials it.
const g6cProviderReadTestDSN = "postgres://g6cpr3w:g6cprpw3w@127.0.0.1:1/g2db?sslmode=disable"

// g6cSecretFragments must never appear in a log line or boot error.
var g6cSecretFragments = []string{"g6cprpw3w", "g6cpr3w"}

// g6cRoutePaths are the three G6c reads with the wildcard filled.
var g6cRoutePaths = []string{
	"/api/v0/auth/admin/provider-configs",
	"/api/v0/auth/admin/provider-configs/pc-boot",
	"/api/v0/auth/admin/provider-configs/pc-boot/revisions",
}

// g6cTestPools opens lazy pools for the selected entries.
func g6cTestPools(t *testing.T, session, audit, providerRead bool) *authwrite.Pools {
	t.Helper()
	vars := map[string]string{}
	if session {
		vars[authwrite.SessionDSNEnv] = g2SessionTestDSN
	}
	if audit {
		vars[authwrite.AuditDSNEnv] = g2AuditTestDSN
	}
	if providerRead {
		vars[authwrite.ProviderReadDSNEnv] = g6cProviderReadTestDSN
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

// g6cWarnLines returns the auth-G6c unmounted WARN lines of a JSON log.
func g6cWarnLines(logs string) []string {
	var out []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `"level":"WARN"`) && strings.Contains(line, authG6cUnmountedPrefix) {
			out = append(out, line)
		}
	}
	return out
}

func assertNoG6cSecrets(t *testing.T, what, text string) {
	t.Helper()
	assertNoSecrets(t, what, text)
	for _, frag := range g6cSecretFragments {
		if strings.Contains(text, frag) {
			t.Errorf("%s carries %q: %s", what, frag, text)
		}
	}
}

// TestAuthG6cBootMountsTheLibrary pins the mount: with the G2 pools and the
// provider_read pool set, every G6c read and twin gets the library's own
// 401 (the dead-port stores cannot resolve a credential), never the legacy
// gate (the screaming core would fail the test), the boot logs no G6c WARN,
// auth_g6c_mounted=true, and the wiring line names auth-G6c. No other G6 or
// G7 class mounts.
func TestAuthG6cBootMountsTheLibrary(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	srv, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g6cTestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g2 == nil || lib.g6c == nil {
		t.Fatal("boot did not mount both the G2 and the G6c library")
	}
	for name, mux := range map[string]http.Handler{"g6a": lib.g6a, "g6b": lib.g6b, "g6d": lib.g6d, "g7a": lib.g7a, "g7b": lib.g7b} {
		if mux != nil {
			t.Errorf("the G6c boot built the %s mux", name)
		}
	}
	if !strings.Contains(logs, `"auth_g6c_mounted":true`) || !strings.Contains(logs, "auth-G6c routes are mounted") {
		t.Errorf("boot log %q lacks auth_g6c_mounted=true and the mounted wave", logs)
	}
	if warns := g6cWarnLines(logs); len(warns) != 0 {
		t.Errorf("auth-G6c WARN lines with the provider_read pool set: %v", warns)
	}
	for _, path := range g6cRoutePaths {
		for _, spelled := range []string{path, path + "/"} {
			if rec := g2Get(srv, spelled, "key"); !libraryUnavailable(rec) {
				t.Errorf("GET %s [key true] = %d (Retry-After=%q) %q, want the library 503 with Retry-After", spelled, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
			}
			if rec := g2Get(srv, spelled, ""); !libraryAnswered(rec) {
				t.Errorf("GET %s [key false] = %d %q, want the library 401", spelled, rec.Code, rec.Body.String())
			}
		}
	}
	assertNoG6cSecrets(t, "log", logs)
}

// TestAuthG6cBootWithoutPoolMountsNothing pins the fail-closed states: no
// G6c mux, the G1 local 503 on every G6c read and twin for every credential
// class, never the relay, and exactly one auth-G6c WARN at boot (none per
// request) naming the three routes and every absent variable, never a
// value or a present variable. The G2 lane is unaffected.
func TestAuthG6cBootWithoutPoolMountsNothing(t *testing.T) {
	cases := []struct {
		name                         string
		key                          string
		session, audit, providerRead bool
		wantG2                       bool
		absent, present              []string
	}{
		{
			name: "G2 pools only", key: "key", session: true, audit: true, wantG2: true,
			absent: []string{authwrite.ProviderReadDSNEnv}, present: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv, apiKeyEnvVar},
		},
		{
			name: "no pools", key: "key",
			absent: []string{authwrite.ProviderReadDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{apiKeyEnvVar},
		},
		{
			name: "provider_read only", key: "key", providerRead: true,
			absent: []string{authwrite.SessionDSNEnv, authwrite.AuditDSNEnv}, present: []string{authwrite.ProviderReadDSNEnv, apiKeyEnvVar},
		},
		{
			name: "provider_read and session", key: "key", session: true, providerRead: true,
			absent: []string{authwrite.AuditDSNEnv}, present: []string{authwrite.ProviderReadDSNEnv, authwrite.SessionDSNEnv, apiKeyEnvVar},
		},
		{
			name: "all pools, empty key", session: true, audit: true, providerRead: true,
			absent: []string{apiKeyEnvVar}, present: []string{authwrite.ProviderReadDSNEnv, authwrite.SessionDSNEnv, authwrite.AuditDSNEnv},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			var pools *authwrite.Pools
			if tc.session || tc.audit || tc.providerRead {
				pools = g6cTestPools(t, tc.session, tc.audit, tc.providerRead)
			}
			srv, lib, logs, err := g2ApplyKey(t, core.URL, tc.key, g2BootEnv(t, nil), pools)
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v, want a boot", err)
			}
			if lib.g6c != nil {
				t.Fatal("G6c mux built without its preconditions")
			}
			if got := lib.g2 != nil; got != tc.wantG2 {
				t.Errorf("G2 mounted = %v, want %v", got, tc.wantG2)
			}
			if !strings.Contains(logs.String(), `"auth_g6c_mounted":false`) {
				t.Errorf("boot log %q lacks auth_g6c_mounted=false", logs.String())
			}
			for _, path := range g6cRoutePaths {
				for _, spelled := range []string{path, path + "/"} {
					for i, cred := range []func(*http.Request){
						bearer("key"), cookie("__Host-eshu_session", "g6c-boot-cookie"), func(*http.Request) {},
					} {
						req := httptest.NewRequest(http.MethodGet, spelled, nil)
						cred(req)
						rec := httptest.NewRecorder()
						srv.Handler("").ServeHTTP(rec, req)
						if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth compute store is not configured") {
							t.Errorf("GET %s [credential %d] = %d %q, want the G1 local 503", spelled, i, rec.Code, rec.Body.String())
						}
					}
				}
			}
			warns := g6cWarnLines(logs.String())
			if len(warns) != 1 {
				t.Fatalf("auth-G6c WARN lines = %d, want exactly one at boot and none per request:\n%s", len(warns), logs.String())
			}
			for _, want := range append(append([]string{"local 503", api.AuthComputeEnvVar}, api.AuthG6cRoutes()...), tc.absent...) {
				if !strings.Contains(warns[0], want) {
					t.Errorf("unmounted WARN %q lacks %q", warns[0], want)
				}
			}
			for _, name := range tc.present {
				if strings.Contains(warns[0], name) {
					t.Errorf("unmounted WARN %q names %s, which is set", warns[0], name)
				}
			}
			assertNoG6cSecrets(t, "log", logs.String())
		})
	}
}

// TestAuthG6cBootRegistersPoolStats pins the provider_read pool gauges and
// its connect-failure rows on GET /metrics beside the two G2 pools: three
// pools x every reason, all zero before any failure, and the audit counter
// still the single G2 series (the G6c decorator shares it).
func TestAuthG6cBootRegistersPoolStats(t *testing.T) {
	srv, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), g6cTestPools(t, true, true, true))
	if err != nil || lib.g6c == nil {
		t.Fatalf("applyAuthComputeWith() = %v (G6c mounted %v)", err, lib != nil && lib.g6c != nil)
	}
	body := getMetrics(t, srv.Handler(""))
	for _, want := range []string{
		`pool="` + authG2SessionPoolLabel + `"`,
		`pool="` + authG2AuditPoolLabel + `"`,
		`pool="` + authG6cProviderReadPoolLabel + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /metrics lacks %q", want)
		}
	}
	reasons := authwrite.ConnectReasons()
	if got, want := strings.Count(body, otelsdk.ConnectFailuresMetric+"{"), 3*len(reasons); got != want {
		t.Fatalf("%s rows = %d, want %d", otelsdk.ConnectFailuresMetric, got, want)
	}
	for _, r := range reasons {
		if v := metricValue(t, body, otelsdk.ConnectFailuresMetric, `pool="`+authG6cProviderReadPoolLabel+`"`, `reason="`+r+`"`); v != 0 {
			t.Errorf("provider_read %s baseline = %v, want 0", r, v)
		}
	}
	if n := strings.Count(body, authAuditEventsMetric+"{"); n != 2 {
		t.Errorf("%s rows = %d, want 2: the G6c decorator shares the G2 counted appender", authAuditEventsMetric, n)
	}
	if authwrite.ProviderRead.DSNEnv() != authwrite.ProviderReadDSNEnv {
		t.Errorf("ProviderRead.DSNEnv() = %q, want %q", authwrite.ProviderRead.DSNEnv(), authwrite.ProviderReadDSNEnv)
	}
	assertNoG6cSecrets(t, "metrics", body)
}

// TestAuthG6cUnmountedWarnNamesExactlyTheSeamRoutes pins the boot WARN to
// the seam's own route list (api.AuthG6cRoutes): every seam route appears
// once and the WARN lists no other GET entry.
func TestAuthG6cUnmountedWarnNamesExactlyTheSeamRoutes(t *testing.T) {
	var buf bytes.Buffer
	warnAuthG6cUnmounted(slog.New(slog.NewTextHandler(&buf, nil)), []string{authwrite.ProviderReadDSNEnv})
	text := buf.String()
	routes := api.AuthG6cRoutes()
	if len(routes) != 3 {
		t.Fatalf("seam routes = %d, want the three provider-config reads", len(routes))
	}
	// The detail route is a prefix of the revisions route, so count the
	// list entries by their ", "-separated spelling.
	_, list, _ := strings.Cut(text, "required; ")
	list, _, _ = strings.Cut(list, " answer the local 503")
	if got := strings.Split(list, ", "); strings.Join(got, "|") != strings.Join(routes, "|") {
		t.Errorf("WARN route list = %v, want exactly %v", got, routes)
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
)

// Issue #508 boot wiring: with ESHU_API_AUTH_COMPUTE on, the boot
// builds the pinned coreserve library auth wiring over the real
// environment (nil DB, nil instruments) and holds it without mounting
// a route. Flag off, none of its inputs is read.

// testDEK returns a provider-config DEK generated at test time: 32
// random bytes, standard base64. No key material is committed.
func testDEK(t *testing.T) string {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("generate DEK: %v", err)
	}
	return base64.StdEncoding.EncodeToString(key)
}

// envSpy is a getenv over a fixed map that records every key read.
type envSpy struct {
	mu   sync.Mutex
	vars map[string]string
	read map[string]bool
}

func newEnvSpy(vars map[string]string) *envSpy {
	return &envSpy{vars: vars, read: map[string]bool{}}
}

func (e *envSpy) getenv(key string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.read[key] = true
	return e.vars[key]
}

func (e *envSpy) keys() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]string, 0, len(e.read))
	for key := range e.read {
		out = append(out, key)
	}
	return out
}

// applyLibraryAuth runs applyAuthCompute over env with a captured log.
func applyLibraryAuth(t *testing.T, getenv func(string) string) (*libraryAuth, string, error) {
	t.Helper()
	var logs bytes.Buffer
	srv := api.NewServer("key")
	lib, err := applyAuthCompute(srv, getenv, "key", slog.New(slog.NewTextHandler(&logs, nil)))
	return lib, logs.String(), err
}

// TestApplyAuthComputeOffReadsNoLibraryInput pins the dark default:
// flag off reads only the flag itself, never the DEK, cookie, or
// governance keys, logs nothing, and holds no wiring.
func TestApplyAuthComputeOffReadsNoLibraryInput(t *testing.T) {
	spy := newEnvSpy(map[string]string{
		"ESHU_AUTH_SECRET_ENC_KEY": "not-base64",
		"ESHU_AUTH_COOKIE_SECURE":  "bogus",
	})
	lib, logs, err := applyLibraryAuth(t, spy.getenv)
	if err != nil {
		t.Fatalf("applyAuthCompute() flag off = %v, want no error", err)
	}
	if lib != nil {
		t.Fatalf("applyAuthCompute() flag off holder = %+v, want nil", lib)
	}
	if logs != "" {
		t.Fatalf("applyAuthCompute() flag off logged %q, want nothing", logs)
	}
	keys := spy.keys()
	if len(keys) != 1 || keys[0] != api.AuthComputeEnvVar {
		t.Fatalf("flag off read env keys %v, want only %s", keys, api.AuthComputeEnvVar)
	}
}

// TestApplyAuthComputeOnBuildsLibraryWiring pins the flag-ON build: a
// valid DEK yields the held wiring and the governance posture, and one
// info line says no library route is mounted.
func TestApplyAuthComputeOnBuildsLibraryWiring(t *testing.T) {
	spy := newEnvSpy(map[string]string{
		api.AuthComputeEnvVar:      "1",
		"ESHU_AUTH_SECRET_ENC_KEY": testDEK(t),
	})
	lib, logs, err := applyLibraryAuth(t, spy.getenv)
	if err != nil {
		t.Fatalf("applyAuthCompute() flag on with DEK = %v, want no error", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.wiring == nil || lib.wiring.BrowserSessions == nil || lib.wiring.AuthProviders == nil {
		t.Fatalf("applyAuthCompute() flag on holder = %+v, want the library wiring built", lib)
	}
	requireLibraryAuthBootLogLine(t, logs, "level=INFO", "configured")
	read := map[string]bool{}
	for _, key := range spy.keys() {
		read[key] = true
	}
	for _, key := range []string{"ESHU_AUTH_SECRET_ENC_KEY", "ESHU_AUTH_COOKIE_SECURE"} {
		if !read[key] {
			t.Errorf("flag on never read %s, want the library inputs read", key)
		}
	}
}

// TestApplyAuthComputeOnUnsetDEKBuildsDegradedWiring pins the v0.9.7
// (#12273) contract: flag ON with an unset DEK still builds the library
// wiring with a nil keyring and logs a WARN boot line carrying
// auth_keyring=nil_degraded so operators can distinguish degraded boots
// from configured boots.
func TestApplyAuthComputeOnUnsetDEKBuildsDegradedWiring(t *testing.T) {
	lib, logs, err := applyLibraryAuth(t, bootEnv(map[string]string{
		api.AuthComputeEnvVar: "1",
	}))
	if err != nil {
		t.Fatalf("applyAuthCompute() flag on with unset DEK = %v, want degraded startup", err)
	}
	shutdownLibraryAuth(t, lib)
	if lib == nil || lib.wiring == nil || lib.wiring.BrowserSessions == nil || lib.wiring.AuthProviders == nil {
		t.Fatalf("applyAuthCompute() flag on unset DEK holder = %+v, want library wiring built", lib)
	}
	requireLibraryAuthBootLogLine(t, logs, "level=WARN", "nil_degraded")
}

// requireLibraryAuthBootLogLine locates the single boot log record
// containing "library auth wiring built" and asserts both its level
// and auth_keyring attribute on that exact line (preventing unrelated
// wave-unmounted WARN lines from masking a downgraded boot level).
func requireLibraryAuthBootLogLine(t *testing.T, logs, wantLevel, wantKeyring string) {
	t.Helper()
	var matches []string
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, "library auth wiring built") {
			matches = append(matches, line)
		}
	}
	if len(matches) != 1 {
		t.Fatalf("found %d \"library auth wiring built\" log lines, want 1; full logs:\n%s", len(matches), logs)
	}
	line := matches[0]
	wantAttr := "auth_keyring=" + wantKeyring
	if !strings.Contains(line, wantLevel) || !strings.Contains(line, wantAttr) {
		t.Fatalf("boot log line = %q, want %q and %q on that line", line, wantLevel, wantAttr)
	}
}

// TestApplyAuthComputeOnRefusals pins every flag-ON boot refusal: a
// malformed or short DEK, a bad cookie mode, and any provider-login
// configuration (OIDC, GitHub, SAML), which needs the Postgres handle
// this leaf leaves nil. Each error names the compute flag.
func TestApplyAuthComputeOnRefusals(t *testing.T) {
	cases := map[string]struct {
		vars map[string]string
		want string
	}{
		"malformed DEK":   {map[string]string{"ESHU_AUTH_SECRET_ENC_KEY": "not-base64!"}, "configure provider secret keyring"},
		"short DEK":       {map[string]string{"ESHU_AUTH_SECRET_ENC_KEY": base64.StdEncoding.EncodeToString([]byte("16-bytes-only!!!"))}, "configure provider secret keyring"},
		"bad cookie mode": {map[string]string{"ESHU_AUTH_SECRET_ENC_KEY": testDEK(t), "ESHU_AUTH_COOKIE_SECURE": "sometimes"}, "cookie mode"},
		"oidc login":      {map[string]string{"ESHU_AUTH_SECRET_ENC_KEY": testDEK(t), "ESHU_AUTH_OIDC_ENABLED": "true"}, "postgres is required for oidc login"},
		"github login":    {map[string]string{"ESHU_AUTH_SECRET_ENC_KEY": testDEK(t), "ESHU_AUTH_GITHUB_ENABLED": "true"}, "postgres is required for github login"},
		"saml providers":  {map[string]string{"ESHU_AUTH_SECRET_ENC_KEY": testDEK(t), "ESHU_SAML_PROVIDERS_JSON": `[{"id":"saml-1"}]`}, "postgres is required when SAML providers are configured"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tc.vars[api.AuthComputeEnvVar] = "1"
			lib, _, err := applyLibraryAuth(t, bootEnv(tc.vars))
			if err == nil {
				t.Fatalf("applyAuthCompute() = %+v, want a boot refusal", lib)
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), api.AuthComputeEnvVar) {
				t.Fatalf("applyAuthCompute() error = %v, want it to name %q and %s", err, tc.want, api.AuthComputeEnvVar)
			}
		})
	}
}

// TestBootHoldsLibraryAuthWhenOn pins the build-level hand-off: flag on
// with a valid DEK, the boot holds the library wiring; flag off, it
// holds none.
func TestBootHoldsLibraryAuthWhenOn(t *testing.T) {
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_DELTA_UNION_COMPUTE", "")
	t.Setenv(api.BootstrapModeEnvVar, "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	for _, on := range []bool{true, false} {
		flag := ""
		if on {
			flag = "1"
		}
		t.Setenv(api.AuthComputeEnvVar, flag)
		srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
		b, err := srv.build()
		if err != nil {
			t.Fatalf("build() flag %q = %v, want no error", flag, err)
		}
		closePools(b.closers(), poolCloseTimeout, srv.log)
		if got := b.libraryAuth != nil; got != on {
			t.Fatalf("build() flag %q holds library auth = %v, want %v", flag, got, on)
		}
	}
}

// TestBootGovernanceTracksAPIKey pins the governance posture the
// flag-ON boot builds: TokenConfigured is true exactly when the
// deployment configures an API key, and false when it does not. The
// build goes through srv.build(), so both the boot's apiKey hand-off
// and the GovernanceStatusConfigFromEnv argument are covered.
func TestBootGovernanceTracksAPIKey(t *testing.T) {
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_DELTA_UNION_COMPUTE", "")
	t.Setenv(api.BootstrapModeEnvVar, "")
	t.Setenv(api.AuthComputeEnvVar, "1")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	for _, tc := range []struct {
		name   string
		apiKey string
		want   bool
	}{
		{name: "key set", apiKey: "key", want: true},
		{name: "key unset", apiKey: "", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newServer(tc.apiKey, slog.New(slog.NewTextHandler(io.Discard, nil)))
			b, err := srv.build()
			if err != nil {
				t.Fatalf("build() api key %q = %v, want no error", tc.apiKey, err)
			}
			closePools(b.closers(), poolCloseTimeout, srv.log)
			if b.libraryAuth == nil {
				t.Fatalf("build() api key %q holds no library auth, want it built", tc.apiKey)
			}
			if got := b.libraryAuth.governance.TokenConfigured; got != tc.want {
				t.Fatalf("build() api key %q governance TokenConfigured = %v, want %v", tc.apiKey, got, tc.want)
			}
		})
	}
}

// TestBootLibraryAuthRefusalClosesOpenedPool pins the unwind: a flag-ON
// DEK refusal after the admin reader pool opened closes that pool
// exactly once, so a refused boot leaks no pool.
func TestBootLibraryAuthRefusalClosesOpenedPool(t *testing.T) {
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv("ESHU_API_DELTA_UNION_COMPUTE", "")
	t.Setenv(api.AuthComputeEnvVar, "1")
	t.Setenv(api.BootstrapModeEnvVar, "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", "not-base64!")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY_FILE", "")
	pool := &closeCountPool{}
	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv.openAdminRead = func(context.Context, adminread.Config) (*adminread.Store, error) {
		return adminread.NewStoreFromPool(pool), nil
	}
	if b, err := srv.build(); err == nil {
		t.Fatalf("build() = %v, want the malformed-DEK boot refusal", b)
	}
	if got := pool.closes.Load(); got != 1 {
		t.Errorf("admin reader pool closed %d times after the refused boot, want 1", got)
	}
}

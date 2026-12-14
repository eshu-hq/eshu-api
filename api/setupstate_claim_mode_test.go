// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetupStateCompute_ClaimMode pins the core #12776 claim_mode echo on
// the flag-ON setup-state 200: sealed once the seal read reports setup
// done, setup_token while setup is open with ESHU_SETUP_TOKEN[_FILE]
// configured, and generated_credential while open without one. This is
// the same derivation as core SetupHandler.handleState, so the console
// renders the same wizard step from either binary.
func TestSetupStateCompute_ClaimMode(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		needed bool
		token  bool
		want   string
	}{
		{"open generated", true, false, "generated_credential"},
		{"open token", true, true, "setup_token"},
		{"sealed without token", false, false, "sealed"},
		{"sealed with token", false, true, "sealed"},
	} {
		srv := NewServer(skeletonTestKey)
		srv.WithAuthCompute(true).WithAuthProviderStore(seededSetupStateStore(tc.needed)).
			WithBootstrapMode("generated").WithSetupTokenConfigured(tc.token)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil)
		rec := httptest.NewRecorder()
		srv.Handler(DefaultV0Sunset).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", tc.name, rec.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: decode %q: %v", tc.name, rec.Body.String(), err)
		}
		if len(body) != 3 {
			t.Fatalf("%s: body keys = %v, want exactly needs_setup, bootstrap_mode, claim_mode", tc.name, body)
		}
		if body["needs_setup"] != tc.needed || body["bootstrap_mode"] != "generated" || body["claim_mode"] != tc.want {
			t.Fatalf("%s: body = %v, want needs_setup=%v bootstrap_mode=generated claim_mode=%s", tc.name, body, tc.needed, tc.want)
		}
	}
}

// TestSetupTokenConfiguredFromEnv pins the loader against core
// LoadSetupTokenVerifier: the file variable wins, neither variable means
// no token, and a blank, short, empty-file, or unreadable token refuses
// the boot (core refuses the same boot) without echoing the value.
func TestSetupTokenConfiguredFromEnv(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	good := strings.Repeat("s", 32)
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	goodFile := write("good", "  "+good+"\n")
	shortFile := write("short", strings.Repeat("s", 31))
	emptyFile := write("empty", " \n")

	for _, tc := range []struct {
		name    string
		env     map[string]string
		want    bool
		wantErr bool
	}{
		{"unset", nil, false, false},
		{"token", map[string]string{SetupTokenEnvVar: good}, true, false},
		{"token trimmed", map[string]string{SetupTokenEnvVar: " " + good + " "}, true, false},
		{"token blank", map[string]string{SetupTokenEnvVar: "   "}, false, true},
		{"token short", map[string]string{SetupTokenEnvVar: strings.Repeat("s", 31)}, false, true},
		{"file", map[string]string{SetupTokenFileEnvVar: goodFile}, true, false},
		{"file wins over bad token", map[string]string{SetupTokenFileEnvVar: goodFile, SetupTokenEnvVar: "x"}, true, false},
		{"file short", map[string]string{SetupTokenFileEnvVar: shortFile}, false, true},
		{"file empty", map[string]string{SetupTokenFileEnvVar: emptyFile}, false, true},
		{"file missing", map[string]string{SetupTokenFileEnvVar: filepath.Join(dir, "absent")}, false, true},
		{"file path blank falls to token", map[string]string{SetupTokenFileEnvVar: "  ", SetupTokenEnvVar: good}, true, false},
	} {
		got, err := SetupTokenConfiguredFromEnv(func(k string) string { return tc.env[k] })
		if (err != nil) != tc.wantErr {
			t.Fatalf("%s: err = %v, want error %v", tc.name, err, tc.wantErr)
		}
		if err != nil && strings.Contains(err.Error(), strings.Repeat("s", 31)) {
			t.Fatalf("%s: error %q echoes the token value", tc.name, err)
		}
		if got != tc.want {
			t.Fatalf("%s: configured = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// #857: core #12774 adds ESHU_AUTH_SAML_ENABLED, parsed with
// strconv.ParseBool (core internal/core/auth/adapters_saml.go
// newCoreSAMLHandler): an unparsable value fails startup, false
// disables SAML even with ESHU_SAML_PROVIDERS_JSON set, true activates
// SAML with no env providers (DB-backed providers only), and unset
// leaves ESHU_SAML_PROVIDERS_JSON alone in charge.

// TestAuthG7aSAMLLive pins the satellite's reading of the two SAML
// activation variables against core's three-state rule.
func TestAuthG7aSAMLLive(t *testing.T) {
	t.Parallel()

	const providers = `[{"provider_config_id":"p"}]`
	cases := []struct {
		name    string
		enabled string
		json    string
		want    bool
		wantErr bool
	}{
		{name: "both unset", want: false},
		{name: "json only", json: providers, want: true},
		{name: "blank json only", json: "   ", want: false},
		{name: "enabled true, no json", enabled: "true", want: true},
		{name: "enabled TRUE trimmed", enabled: " TRUE ", want: true},
		{name: "enabled 1", enabled: "1", want: true},
		{name: "enabled false overrides json", enabled: "false", json: providers, want: false},
		{name: "enabled 0 overrides json", enabled: "0", json: providers, want: false},
		{name: "blank enabled defers to json", enabled: "  ", json: providers, want: true},
		{name: "unparsable enabled", enabled: "banana", json: providers, wantErr: true},
	}
	for _, tc := range cases {
		env := map[string]string{authSAMLEnabledEnv: tc.enabled, authSAMLProvidersEnv: tc.json}
		got, err := authG7aSAMLLive(func(key string) string { return env[key] })
		if tc.wantErr {
			if err == nil || !strings.Contains(err.Error(), authSAMLEnabledEnv) || strings.Contains(err.Error(), tc.enabled) {
				t.Errorf("%s: err = %v, want a refusal naming %s and never the value", tc.name, err, authSAMLEnabledEnv)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: authG7aSAMLLive = (%v, %v), want (%v, nil)", tc.name, got, err, tc.want)
		}
	}
}

// TestAuthG7aBootSAMLEnabledGates pins the boot legs for
// ESHU_AUTH_SAML_ENABLED: true with no provider JSON mounts G7a and
// reports auth_g7a_saml_env=true; true without the saml_login pool
// refuses at the DB-nil probe; true with G7a otherwise unmounted fails
// fast naming the variable; false with the provider JSON set and no
// saml_login pool boots (SAML is off, so the JSON is not a
// misconfiguration); and an unparsable value refuses the boot.
func TestAuthG7aBootSAMLEnabledGates(t *testing.T) {
	enabled := map[string]string{authSAMLEnabledEnv: "true"}

	_, lib, logs, err := g2Apply(t, g2BootEnv(t, enabled), g7aTestPools(t, true, true, true))
	if err != nil || lib == nil || lib.g7a == nil {
		t.Fatalf("SAML enabled with the saml_login pool: boot = %v (G7a mounted %v), want a mount", err, lib != nil && lib.g7a != nil)
	}
	if !strings.Contains(logs, `"auth_g7a_saml_env":true`) {
		t.Errorf("boot log lacks auth_g7a_saml_env=true: %s", logs)
	}

	if _, _, _, err := g2Apply(t, g2BootEnv(t, enabled), g7aTestPools(t, true, true, false)); err == nil ||
		!strings.Contains(err.Error(), "postgres is required when SAML providers are configured") {
		t.Fatalf("SAML enabled without the saml_login pool: boot err = %v, want the probe refusal", err)
	}

	_, lib, _, err = g2Apply(t, g2BootEnv(t, enabled), g7aTestPools(t, false, true, true))
	if err == nil || lib != nil {
		t.Fatalf("SAML enabled with G7a unmounted: boot = (%v, holder %v), want the fail-fast refusal", err, lib != nil)
	}
	for _, want := range []string{api.AuthComputeEnvVar, authSAMLEnabledEnv, authwrite.SessionDSNEnv} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("fail-fast err %q lacks %q", err.Error(), want)
		}
	}

	disabled := g7aBootSAMLEnv()
	disabled[authSAMLEnabledEnv] = "false"
	if _, lib, _, err := g2Apply(t, g2BootEnv(t, disabled), g7aTestPools(t, true, true, false)); err != nil || lib == nil || lib.g7a != nil {
		t.Fatalf("SAML disabled with provider JSON and no saml_login pool: boot = %v (holder %v), want a boot with G7a unmounted", err, lib != nil)
	}

	// An unparsable value refuses the boot on every path, the DB-nil
	// probe and G2 wiring included, naming the variable and never echoing
	// the value (core's own parse error would quote it).
	bad := map[string]string{authSAMLEnabledEnv: "banana"}
	for _, leg := range []struct {
		name                      string
		session, audit, samlLogin bool
	}{
		{"every pool", true, true, true},
		{"no saml_login pool (the probe parses it)", true, true, false},
		{"no G2 pools", false, false, false},
	} {
		_, lib, logs, err := g2Apply(t, g2BootEnv(t, bad), g7aTestPools(t, leg.session, leg.audit, leg.samlLogin))
		if err == nil || lib != nil {
			t.Fatalf("unparsable SAML enabled, %s: boot = (%v, holder %v), want a refusal", leg.name, err, lib != nil)
		}
		if !strings.Contains(err.Error(), authSAMLEnabledEnv) {
			t.Errorf("unparsable SAML enabled, %s: err %q does not name %s", leg.name, err.Error(), authSAMLEnabledEnv)
		}
		if strings.Contains(err.Error(), "banana") || strings.Contains(logs, "banana") {
			t.Errorf("unparsable SAML enabled, %s: the refusal or boot log echoes the raw value", leg.name)
		}
	}
}

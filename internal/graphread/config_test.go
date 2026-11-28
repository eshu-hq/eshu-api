// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"fmt"
	"strings"
	"testing"
)

const testSecret = "s3cr3t-graph-pw"

// envMap returns a getenv over a fixed map.
func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// validEnv is a complete opt-in environment.
func validEnv() map[string]string {
	return map[string]string{
		EnvURI:      "bolt://graph.internal:7687",
		EnvUsername: "eshu_reader",
		EnvPassword: testSecret,
		EnvDatabase: "eshu",
	}
}

// TestLoadConfig_UnsetIsDisabled pins that no opt-in is not an error:
// the lane stays unconfigured.
func TestLoadConfig_UnsetIsDisabled(t *testing.T) {
	t.Parallel()

	cfg, enabled, err := LoadConfig(envMap(nil), "neo4j")
	if err != nil || enabled {
		t.Fatalf("LoadConfig(empty) = (%v, %v, %v), want disabled and no error", cfg, enabled, err)
	}
}

// TestLoadConfig_LegacyEnvNeverConsents pins control (e): the legacy
// NEO4J_* variables and ESHU_GRAPH_BACKEND are never consent.
func TestLoadConfig_LegacyEnvNeverConsents(t *testing.T) {
	t.Parallel()

	legacy := map[string]string{
		"NEO4J_URI":          "bolt://legacy:7687",
		"NEO4J_USERNAME":     "neo4j",
		"NEO4J_PASSWORD":     testSecret,
		"NEO4J_DATABASE":     "neo4j",
		"ESHU_GRAPH_BACKEND": "neo4j",
	}
	cfg, enabled, err := LoadConfig(envMap(legacy), "neo4j")
	if err != nil || enabled {
		t.Fatalf("legacy env = (%v, %v, %v), want disabled and no error", cfg, enabled, err)
	}
}

// TestLoadConfig_Valid pins the happy path and the default pool.
func TestLoadConfig_Valid(t *testing.T) {
	t.Parallel()

	cfg, enabled, err := LoadConfig(envMap(validEnv()), "neo4j")
	if err != nil || !enabled {
		t.Fatalf("LoadConfig = (%v, %v, %v), want enabled", cfg, enabled, err)
	}
	if cfg.PoolSize != DefaultMaxConns || cfg.ConcurrencyCap != DefaultMaxConns {
		t.Fatalf("pool/cap = %d/%d, want both %d", cfg.PoolSize, cfg.ConcurrencyCap, DefaultMaxConns)
	}
	if cfg.Database != "eshu" || cfg.Username != "eshu_reader" || cfg.URI != "bolt://graph.internal:7687" {
		t.Fatalf("cfg = %+v", cfg)
	}
}

// TestLoadConfig_MaxConnsLoweringAccepted pins that the operator may
// lower the pool, and that pool and cap move together.
func TestLoadConfig_MaxConnsLoweringAccepted(t *testing.T) {
	t.Parallel()

	env := validEnv()
	env[EnvMaxConns] = " 2 "
	cfg, enabled, err := LoadConfig(envMap(env), "neo4j")
	if err != nil || !enabled {
		t.Fatalf("LoadConfig = (%v, %v, %v)", cfg, enabled, err)
	}
	if cfg.PoolSize != 2 || cfg.ConcurrencyCap != 2 {
		t.Fatalf("pool/cap = %d/%d, want 2/2", cfg.PoolSize, cfg.ConcurrencyCap)
	}
}

// TestLoadConfig_FailClosedCases pins every refusal, and that no refusal
// text ever carries the password.
func TestLoadConfig_FailClosedCases(t *testing.T) {
	t.Parallel()

	mutate := func(f func(map[string]string)) map[string]string {
		env := validEnv()
		f(env)
		return env
	}
	cases := []struct {
		name    string
		env     map[string]string
		backend string
	}{
		{"backend empty", validEnv(), ""},
		{"backend nornicdb", validEnv(), "nornicdb"},
		{"backend case differs", validEnv(), "Neo4j"},
		{"database missing", mutate(func(m map[string]string) { delete(m, EnvDatabase) }), "neo4j"},
		{"database blank", mutate(func(m map[string]string) { m[EnvDatabase] = "  " }), "neo4j"},
		{"database system", mutate(func(m map[string]string) { m[EnvDatabase] = "system" }), "neo4j"},
		{"database SYSTEM padded", mutate(func(m map[string]string) { m[EnvDatabase] = " System " }), "neo4j"},
		{"username missing", mutate(func(m map[string]string) { delete(m, EnvUsername) }), "neo4j"},
		{"password missing", mutate(func(m map[string]string) { delete(m, EnvPassword) }), "neo4j"},
		{"uri missing but others set", mutate(func(m map[string]string) { delete(m, EnvURI) }), "neo4j"},
		{"uri has userinfo", mutate(func(m map[string]string) { m[EnvURI] = "bolt://u:" + testSecret + "@h:7687" }), "neo4j"},
		{"uri wrong scheme", mutate(func(m map[string]string) { m[EnvURI] = "http://h:7474" }), "neo4j"},
		{"uri no host", mutate(func(m map[string]string) { m[EnvURI] = "bolt://" }), "neo4j"},
		{"uri unparsable", mutate(func(m map[string]string) { m[EnvURI] = "bolt://h:77%zz" }), "neo4j"},
		{"max conns not int", mutate(func(m map[string]string) { m[EnvMaxConns] = "four" }), "neo4j"},
		{"max conns zero", mutate(func(m map[string]string) { m[EnvMaxConns] = "0" }), "neo4j"},
		{"max conns negative", mutate(func(m map[string]string) { m[EnvMaxConns] = "-1" }), "neo4j"},
		{"max conns oversized", mutate(func(m map[string]string) { m[EnvMaxConns] = "5" }), "neo4j"},
		{"max conns driver default", mutate(func(m map[string]string) { m[EnvMaxConns] = "100" }), "neo4j"},
		{"only password set", map[string]string{EnvPassword: testSecret}, "neo4j"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, enabled, err := LoadConfig(envMap(tc.env), tc.backend)
			if err == nil || enabled {
				t.Fatalf("LoadConfig = (%v, %v, %v), want a refusal", cfg, enabled, err)
			}
			if strings.Contains(err.Error(), testSecret) {
				t.Fatalf("refusal leaks the password: %v", err)
			}
		})
	}
}

// TestLoadConfig_BackendCheckedOnlyWhenOptedIn pins control (f): the
// backend gate fires on opt-in, never on an unset lane.
func TestLoadConfig_BackendCheckedOnlyWhenOptedIn(t *testing.T) {
	t.Parallel()

	if _, enabled, err := LoadConfig(envMap(nil), "nornicdb"); err != nil || enabled {
		t.Fatalf("unset lane with nornicdb backend = (%v, %v), want disabled, no error", enabled, err)
	}
	_, _, err := LoadConfig(envMap(validEnv()), "nornicdb")
	if err == nil || !strings.Contains(err.Error(), "neo4j") {
		t.Fatalf("opt-in with nornicdb = %v, want a refusal naming the neo4j requirement", err)
	}
}

// TestConfig_ValidateRejectsPoolCapMismatch pins that pool size must
// equal the concurrency cap even for a hand-built Config.
func TestConfig_ValidateRejectsPoolCapMismatch(t *testing.T) {
	t.Parallel()

	cfg, _, err := LoadConfig(envMap(validEnv()), "neo4j")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	cfg.ConcurrencyCap = cfg.PoolSize - 1
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate with cap != pool = nil, want a refusal")
	}
	cfg.ConcurrencyCap = cfg.PoolSize
	cfg.Database = "system"
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate with database system = nil, want a refusal")
	}
}

// TestConfig_NeverPrintsPassword pins that every fmt verb redacts.
func TestConfig_NeverPrintsPassword(t *testing.T) {
	t.Parallel()

	cfg, _, err := LoadConfig(envMap(validEnv()), "neo4j")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		if out := fmt.Sprintf(verb, cfg); strings.Contains(out, testSecret) {
			t.Fatalf("Sprintf(%s) leaks the password: %s", verb, out)
		}
		if out := fmt.Sprintf(verb, &cfg); strings.Contains(out, testSecret) {
			t.Fatalf("Sprintf(%s) of pointer leaks the password: %s", verb, out)
		}
	}
}

// TestLoadConfig_NilGetenvFallsBackToProcessEnv pins the adminread
// precedent for a nil getenv; the process env carries no opt-in here.
func TestLoadConfig_NilGetenvFallsBackToProcessEnv(t *testing.T) {
	t.Setenv(EnvURI, "")
	t.Setenv(EnvUsername, "")
	t.Setenv(EnvPassword, "")
	t.Setenv(EnvDatabase, "")
	t.Setenv(EnvMaxConns, "")
	if _, enabled, err := LoadConfig(nil, "neo4j"); err != nil || enabled {
		t.Fatalf("LoadConfig(nil) = (%v, %v), want disabled", enabled, err)
	}
}

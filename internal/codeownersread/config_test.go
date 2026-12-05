// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeownersread

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

const secretDSN = "postgres://sentuser:sentsecret@senthost:5432/sentdb?sslmode=disable"

func envOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func requireNoSentinel(t *testing.T, where, got string) {
	t.Helper()
	for _, s := range []string{"sentuser", "sentsecret", "senthost", "sentdb"} {
		if strings.Contains(got, s) {
			t.Errorf("%s leaked %q in %q", where, s, got)
		}
	}
}

func TestLoadConfigAbsent(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(nil))
	if err != nil {
		t.Fatalf("LoadConfig(empty): %v", err)
	}
	if cfg.Configured() || cfg.MaxConns() != 0 {
		t.Errorf("absent config = %+v, want unconfigured with 0 max_conns", cfg)
	}
}

func TestLoadConfigDefaultsAndOverride(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN}))
	if err != nil {
		t.Fatalf("LoadConfig(default): %v", err)
	}
	if !cfg.Configured() || cfg.MaxConns() != DefaultMaxConns {
		t.Errorf("default config = %+v, want configured with max_conns=%d", cfg, DefaultMaxConns)
	}
	cfg, err = LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "5"}))
	if err != nil {
		t.Fatalf("LoadConfig(override): %v", err)
	}
	if cfg.MaxConns() != 5 {
		t.Errorf("override max_conns = %d, want 5", cfg.MaxConns())
	}
}

func TestLoadConfigRejectsInvalidInputsWithoutLeaking(t *testing.T) {
	t.Parallel()
	for name, vars := range map[string]map[string]string{
		"max without dsn": {MaxConnsEnv: "4"},
		"unparseable dsn": {DSNEnv: "postgres://sentuser:sentsecret@senthost:notaport/sentdb"},
		"below floor":     {DSNEnv: secretDSN, MaxConnsEnv: "1"},
		"zero":            {DSNEnv: secretDSN, MaxConnsEnv: "0"},
		"above server":    {DSNEnv: secretDSN, MaxConnsEnv: "1001"},
		"non-integer":     {DSNEnv: secretDSN, MaxConnsEnv: "sentsecret"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := LoadConfig(envOf(vars))
			if err == nil {
				t.Fatalf("%s: want error, got nil", name)
			}
			requireNoSentinel(t, name, err.Error())
		})
	}
}

func TestConfigRenderingsOmitSecrets(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "4"}))
	if err != nil {
		t.Fatal(err)
	}
	requireNoSentinel(t, "String", cfg.String())
	requireNoSentinel(t, "%v", fmt.Sprintf("%v", cfg))
	requireNoSentinel(t, "%#v", fmt.Sprintf("%#v", cfg))
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	requireNoSentinel(t, "JSON", string(raw))
	if !strings.Contains(string(raw), `"configured":true`) || !strings.Contains(string(raw), `"max_conns":4`) {
		t.Errorf("JSON = %s, want configured=true and max_conns=4", raw)
	}
	var buf strings.Builder
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("cfg", "c", cfg)
	requireNoSentinel(t, "slog", buf.String())
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workitemread

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

const secretDSN = "postgres://reader_user:supersecret@db.internal:5432/eshu_prod?sslmode=require"

func envOf(vals map[string]string) func(string) string {
	return func(k string) string { return vals[k] }
}

func TestLoadConfig_Absent(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(nil))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Configured() {
		t.Fatal("Configured() = true, want false")
	}
	if cfg.MaxConns() != 0 {
		t.Fatalf("MaxConns() = %d, want 0", cfg.MaxConns())
	}
}

func TestLoadConfig_DefaultsAndValidCeiling(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.Configured() {
		t.Fatal("Configured() = false, want true")
	}
	if cfg.MaxConns() != DefaultMaxConns {
		t.Fatalf("MaxConns() = %d, want %d", cfg.MaxConns(), DefaultMaxConns)
	}

	cfg2, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "5"}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg2.MaxConns() != 5 {
		t.Fatalf("MaxConns() = %d, want 5", cfg2.MaxConns())
	}
}

func TestLoadConfig_ErrorsAndRedaction(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"max conns without dsn", map[string]string{MaxConnsEnv: "2"}},
		{"unparseable dsn", map[string]string{DSNEnv: "postgres://user:pass@[invalid:port/db"}},
		{"below min", map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "1"}},
		{"non-numeric max conns", map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "two"}},
		{"above primary ceiling", map[string]string{DSNEnv: secretDSN, MaxConnsEnv: fmt.Sprintf("%d", poolbudget.PrimaryServerMaxConnections+1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := LoadConfig(envOf(tc.env))
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			for _, secret := range []string{"supersecret", "pass", "reader_user", "db.internal"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error %q leaked secret fragment %q", err.Error(), secret)
				}
			}
		})
	}
}

func TestConfig_RedactsSecretsEverywhere(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "3"}))
	if err != nil {
		t.Fatal(err)
	}
	rawJSON, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	renderings := []string{
		cfg.String(),
		fmt.Sprintf("%v", cfg),
		fmt.Sprintf("%+v", cfg),
		fmt.Sprintf("%#v", cfg),
		string(rawJSON),
		slog.AnyValue(cfg).String(),
	}
	for _, out := range renderings {
		for _, fragment := range []string{"reader_user", "supersecret", "db.internal", "eshu_prod"} {
			if strings.Contains(out, fragment) {
				t.Fatalf("rendering %q leaked credential fragment %q", out, fragment)
			}
		}
	}
}

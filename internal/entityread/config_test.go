// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entityread

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

const secretDSN = "postgres://entityreader:s3cr3t-password@pg-primary.internal:5432/eshu"

func envOf(vals map[string]string) func(string) string {
	return func(k string) string { return vals[k] }
}

func TestConstantsMatchPoolBudget(t *testing.T) {
	t.Parallel()
	if got := DefaultMaxConns; got != 2 || poolbudget.EntityReadConns != 2 {
		t.Fatalf("DefaultMaxConns = %d (poolbudget=%d), want 2", DefaultMaxConns, poolbudget.EntityReadConns)
	}
	if MinMaxConns != 2 {
		t.Fatalf("MinMaxConns = %d, want 2", MinMaxConns)
	}
	if DSNEnv != "ESHU_API_ENTITY_READ_DSN" || MaxConnsEnv != "ESHU_API_ENTITY_READ_MAX_CONNS" {
		t.Fatalf("env names = (%q, %q)", DSNEnv, MaxConnsEnv)
	}
	if PoolName != "entity_read" || ReaderRole != "eshu_api_entity_read" || ReadSpanName != "entity read" {
		t.Fatalf("labels = (%q, %q, %q)", PoolName, ReaderRole, ReadSpanName)
	}
}

func TestLoadConfigStates(t *testing.T) {
	t.Parallel()
	absent, err := LoadConfig(envOf(nil))
	if err != nil {
		t.Fatalf("empty env returned error: %v", err)
	}
	if absent.Configured() || absent.MaxConns() != 0 {
		t.Fatalf("absent config = %+v, want unconfigured/0", absent)
	}

	def, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN}))
	if err != nil {
		t.Fatalf("valid DSN: %v", err)
	}
	if !def.Configured() || def.MaxConns() != DefaultMaxConns {
		t.Fatalf("default config = %+v, want configured/%d", def, DefaultMaxConns)
	}

	custom, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "5"}))
	if err != nil {
		t.Fatalf("custom max conns: %v", err)
	}
	if custom.MaxConns() != 5 {
		t.Fatalf("MaxConns = %d, want 5", custom.MaxConns())
	}
}

func TestLoadConfigNilGetenvReadsProcessEnv(t *testing.T) {
	t.Setenv(DSNEnv, "")
	t.Setenv(MaxConnsEnv, "")
	cfg, err := LoadConfig(nil)
	if err != nil || cfg.Configured() {
		t.Fatalf("LoadConfig(nil) = (%v, %v), want empty nil", cfg, err)
	}
}

func TestLoadConfigRefusesInvalidInputsWithoutLeakingDSN(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		env  map[string]string
		leak string
	}{
		{"max_conns without dsn", map[string]string{MaxConnsEnv: "4"}, "4"},
		{"unparseable dsn", map[string]string{DSNEnv: "://s3cr3t-password@bad"}, "s3cr3t-password"},
		{"max_conns below floor", map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "1"}, ""},
		{"max_conns non-int", map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "abc"}, "abc"},
		{"max_conns above primary max", map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "1001"}, "1001"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := LoadConfig(envOf(tc.env))
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if tc.leak != "" && strings.Contains(err.Error(), tc.leak) {
				t.Fatalf("error %q leaked %q", err.Error(), tc.leak)
			}
		})
	}
}

func TestConfigRedactsCredentialsEverywhere(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "3"}))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	renderings := []string{
		cfg.String(),
		cfg.GoString(),
		fmt.Sprintf("%v", cfg),
		fmt.Sprintf("%+v", cfg),
		fmt.Sprintf("%#v", cfg),
		string(raw),
		cfg.LogValue().String(),
		slog.Any("cfg", cfg).String(),
	}
	for _, out := range renderings {
		for _, secret := range []string{"entityreader", "s3cr3t-password", "pg-primary.internal"} {
			if strings.Contains(out, secret) {
				t.Fatalf("rendering %q leaked %q", out, secret)
			}
		}
	}
}

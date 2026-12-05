// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"fmt"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

const dsnTmpl = "postgres://user_%s:pw_%s@127.0.0.1:5432/db_%s?sslmode=disable"

func dsnFor(tag string) string { return fmt.Sprintf(dsnTmpl, tag, tag, tag) }

func TestLoadConfigEmptyEnabledReadsNothing(t *testing.T) {
	calls := 0
	cfg, err := LoadConfig(func(string) string { calls++; return "x" }, nil)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if calls != 0 {
		t.Fatalf("getenv called %d times for an empty enabled list", calls)
	}
	if len(cfg.Configured()) != 0 || len(cfg.Missing()) != 0 || cfg.PerReplicaConns() != 0 {
		t.Fatalf("cfg = %v, want empty", cfg)
	}
}

func TestLoadConfigReadsOnlyEnabled(t *testing.T) {
	var read []string
	env := map[string]string{Replay.DSNEnv(): dsnFor("a"), Skip.DSNEnv(): "not a dsn at all"}
	cfg, err := LoadConfig(func(k string) string { read = append(read, k); return env[k] }, []Operation{Replay})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	for _, k := range read {
		if !strings.Contains(k, "REPLAY") {
			t.Fatalf("read env %q for a non-enabled operation", k)
		}
	}
	if got := cfg.Configured(); len(got) != 1 || got[0] != Replay {
		t.Fatalf("Configured = %v", got)
	}
}

func TestLoadConfigNilGetenvReadsProcessEnvironment(t *testing.T) {
	t.Setenv(Reindex.DSNEnv(), dsnFor("proc"))
	t.Setenv(Reindex.MaxConnsEnv(), "4")
	cfg, err := LoadConfig(nil, []Operation{Reindex})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.MaxConns(Reindex) != 4 {
		t.Fatalf("MaxConns = %d, want 4", cfg.MaxConns(Reindex))
	}
}

func TestLoadConfigMissingDSNIsListedNotRefused(t *testing.T) {
	env := map[string]string{Replay.DSNEnv(): dsnFor("a"), Skip.DSNEnv(): "  "}
	cfg, err := LoadConfig(envMap(env), []Operation{Skip, Replay})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Missing(); len(got) != 1 || got[0] != Skip {
		t.Fatalf("Missing = %v, want [skip]", got)
	}
	cfg.Missing()[0] = "mutated"
	if cfg.Missing()[0] != Skip {
		t.Fatal("Missing must return a copy")
	}
}

func TestLoadConfigDefaultsAndStableOrder(t *testing.T) {
	env := map[string]string{
		Skip.DSNEnv(): dsnFor("s"), Replay.DSNEnv(): dsnFor("r"), Replay.MaxConnsEnv(): " 5 ",
	}
	cfg, err := LoadConfig(envMap(env), []Operation{Skip, Replay})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Configured(); got[0] != Replay || got[1] != Skip {
		t.Fatalf("Configured = %v, want stable order replay, skip", got)
	}
	if cfg.MaxConns(Replay) != 5 || cfg.MaxConns(Skip) != DefaultMaxConns || cfg.MaxConns(Reopen) != 0 {
		t.Fatalf("MaxConns replay=%d skip=%d reopen=%d", cfg.MaxConns(Replay), cfg.MaxConns(Skip), cfg.MaxConns(Reopen))
	}
	if cfg.PerReplicaConns() != 5+DefaultMaxConns {
		t.Fatalf("PerReplicaConns = %d", cfg.PerReplicaConns())
	}
}

func TestLoadConfigRefusals(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		enabled []Operation
		wantEnv string // env name the error must mention, if any
	}{
		{"unknown operation", nil, []Operation{"nope"}, ""},
		{"duplicate operation", nil, []Operation{Replay, Replay}, ""},
		{"max conns without dsn", map[string]string{Replay.MaxConnsEnv(): "3"}, []Operation{Replay}, Replay.MaxConnsEnv()},
		{"max conns not integer", map[string]string{Replay.DSNEnv(): dsnFor("a"), Replay.MaxConnsEnv(): "lots"}, []Operation{Replay}, Replay.MaxConnsEnv()},
		{"max conns below floor", map[string]string{Replay.DSNEnv(): dsnFor("a"), Replay.MaxConnsEnv(): "1"}, []Operation{Replay}, Replay.MaxConnsEnv()},
		{"max conns zero", map[string]string{Replay.DSNEnv(): dsnFor("a"), Replay.MaxConnsEnv(): "0"}, []Operation{Replay}, Replay.MaxConnsEnv()},
		{"max conns negative", map[string]string{Replay.DSNEnv(): dsnFor("a"), Replay.MaxConnsEnv(): "-3"}, []Operation{Replay}, Replay.MaxConnsEnv()},
		{"unparseable dsn", map[string]string{Replay.DSNEnv(): "postgres://u:p@h:notaport/db"}, []Operation{Replay}, Replay.DSNEnv()},
		{"same login", map[string]string{Replay.DSNEnv(): dsnFor("same"), Skip.DSNEnv(): dsnFor("same")}, []Operation{Replay, Skip}, ""},
		{"same login different db", map[string]string{
			Replay.DSNEnv(): "postgres://shared:p1@h1/db1", Skip.DSNEnv(): "postgres://shared:p2@h2/db2",
		}, []Operation{Replay, Skip}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadConfig(envMap(tc.env), tc.enabled)
			if err == nil {
				t.Fatal("want an error")
			}
			if tc.wantEnv != "" && !strings.Contains(err.Error(), tc.wantEnv) {
				t.Fatalf("error %q must name %s", err, tc.wantEnv)
			}
		})
	}
}

// TestLoginIdentityIncludesRole proves the role runtime parameter separates
// two logins that share a user.
func TestLoginIdentityIncludesRole(t *testing.T) {
	env := map[string]string{
		Replay.DSNEnv(): "postgres://shared:p@h/db?role=role_a",
		Skip.DSNEnv():   "postgres://shared:p@h/db?role=role_b",
	}
	if _, err := LoadConfig(envMap(env), []Operation{Replay, Skip}); err != nil {
		t.Fatalf("distinct roles must pass: %v", err)
	}
	env[Skip.DSNEnv()] = "postgres://shared:p@h/db?role=role_a"
	if _, err := LoadConfig(envMap(env), []Operation{Replay, Skip}); err == nil {
		t.Fatal("same user and role must refuse")
	}
}

// TestLoadConfigBudgetEdges drives the live primary line through the
// loader: a per-replica sum at PrimaryPerReplicaShare (124) passes,
// share + 1 (125) refuses.
func TestLoadConfigBudgetEdges(t *testing.T) {
	build := func(total int) (map[string]string, []Operation) {
		env := map[string]string{}
		var enabled []Operation
		left := total
		for _, op := range Operations() {
			if left <= 0 {
				break
			}
			n := min(left, 20)
			if left-n == 1 { // never leave a remainder below the floor
				n = left - MinMaxConns
			}
			env[op.DSNEnv()] = dsnFor(string(op))
			env[op.MaxConnsEnv()] = fmt.Sprint(n)
			enabled = append(enabled, op)
			left -= n
		}
		return env, enabled
	}
	share := poolbudget.PrimaryPerReplicaShare()
	env, enabled := build(share)
	if _, err := LoadConfig(envMap(env), enabled); err != nil {
		t.Fatalf("%d must pass: %v", share, err)
	}
	env, enabled = build(share + 1)
	if _, err := LoadConfig(envMap(env), enabled); err == nil {
		t.Fatalf("%d must refuse", share+1)
	}
}

func TestLoadConfigAllOperationsAtDefault(t *testing.T) {
	env := map[string]string{}
	for _, op := range Operations() {
		env[op.DSNEnv()] = dsnFor(string(op))
	}
	cfg, err := LoadConfig(envMap(env), Operations())
	if err != nil {
		t.Fatalf("all at default must fit: %v", err)
	}
	if got := poolbudget.PrimaryLine(cfg.PerReplicaConns()).Total(); got != 796 {
		t.Fatalf("total = %d, want 796", got)
	}
}

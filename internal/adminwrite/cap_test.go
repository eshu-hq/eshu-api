// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// TestMaxConnsAboveServerCapRefuses pins the #518 cap for every operation:
// a MAX_CONNS above the primary's max_connections refuses at load, names
// only the variable, and never echoes the value or the DSN.
func TestMaxConnsAboveServerCapRefuses(t *testing.T) {
	over := poolbudget.PrimaryServerMaxConnections + 1
	values := []string{
		fmt.Sprint(over),
		fmt.Sprint(math.MaxInt),
		fmt.Sprint(math.MaxInt - 1),
		"99999999999999999999999", // beyond int range: Atoi fails
	}
	for _, op := range Operations() {
		for _, v := range values {
			t.Run(string(op)+"/"+v, func(t *testing.T) {
				env := map[string]string{op.DSNEnv(): dsnFor("secret"), op.MaxConnsEnv(): v}
				_, ok, err := loadOperation(envMap(env), op)
				if err == nil || ok {
					t.Fatalf("loadOperation(%s=%s) = ok %v err %v, want a refusal", op.MaxConnsEnv(), v, ok, err)
				}
				if !strings.Contains(err.Error(), op.MaxConnsEnv()) {
					t.Fatalf("error %q must name %s", err, op.MaxConnsEnv())
				}
				for _, leak := range []string{v, "secret", "127.0.0.1"} {
					if strings.Contains(err.Error(), leak) {
						t.Fatalf("error %q leaks %q", err, leak)
					}
				}
				if _, err := LoadConfig(envMap(env), []Operation{op}); err == nil {
					t.Fatal("LoadConfig must refuse too")
				}
			})
		}
	}
}

// TestMaxConnsAtServerCapParsesButBudgetRefuses pins the edge: the cap
// itself parses per operation, and the joint budget is what refuses it.
// The largest value the live line admits is PrimaryPerReplicaShare (124).
func TestMaxConnsAtServerCapParsesButBudgetRefuses(t *testing.T) {
	capN := poolbudget.PrimaryServerMaxConnections
	env := map[string]string{Replay.DSNEnv(): dsnFor("a"), Replay.MaxConnsEnv(): fmt.Sprint(capN)}
	oc, ok, err := loadOperation(envMap(env), Replay)
	if err != nil || !ok || oc.maxConns != capN {
		t.Fatalf("loadOperation at cap = %+v ok %v err %v, want maxConns %d", oc, ok, err, capN)
	}
	_, err = LoadConfig(envMap(env), []Operation{Replay})
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("LoadConfig at cap err = %v, want a budget refusal", err)
	}
	share := poolbudget.PrimaryPerReplicaShare()
	env[Replay.MaxConnsEnv()] = fmt.Sprint(share)
	if _, err := LoadConfig(envMap(env), []Operation{Replay}); err != nil {
		t.Fatalf("%d fits the live line: %v", share, err)
	}
	env[Replay.MaxConnsEnv()] = fmt.Sprint(share + 1)
	if _, err := LoadConfig(envMap(env), []Operation{Replay}); err == nil {
		t.Fatalf("%d must refuse on the budget", share+1)
	}
}

// TestPerReplicaConnsNeverWraps builds configs directly (as if the cap
// were bypassed) so the sum itself is proven overflow-safe: two terms
// that wrap a naive int sum must stay positive and fail the budget.
func TestPerReplicaConnsNeverWraps(t *testing.T) {
	cases := map[string][]int{
		"two MaxInt":      {math.MaxInt, math.MaxInt},
		"near MaxInt x11": {math.MaxInt - 1, math.MaxInt - 1, math.MaxInt - 1, math.MaxInt - 1, math.MaxInt - 1, math.MaxInt - 1, math.MaxInt - 1, math.MaxInt - 1, math.MaxInt - 1, math.MaxInt - 1, math.MaxInt - 1},
		"half plus half":  {math.MaxInt/2 + 1, math.MaxInt/2 + 1},
		"one MaxInt":      {math.MaxInt},
	}
	for name, terms := range cases {
		t.Run(name, func(t *testing.T) {
			var cfg Config
			for _, n := range terms {
				cfg.ops = append(cfg.ops, opConfig{op: Replay, maxConns: n})
			}
			got := cfg.PerReplicaConns()
			if got <= 0 {
				t.Fatalf("PerReplicaConns = %d, wrapped negative", got)
			}
			if err := poolbudget.PrimaryLine(got).Validate(); err == nil {
				t.Fatalf("PrimaryLine(%d) must refuse", got)
			}
		})
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

func drainEnv(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

// TestLoadDrainConfigDefaults pins the unset environment: a 60 s
// Shutdown budget, a 5 s readiness delay, and the 5 s settle and pool
// close bounds.
func TestLoadDrainConfigDefaults(t *testing.T) {
	t.Parallel()

	cfg, err := loadDrainConfig(drainEnv(nil))
	if err != nil {
		t.Fatalf("loadDrainConfig(unset) = %v, want defaults", err)
	}
	want := drainConfig{budget: 60 * time.Second, readinessDelay: 5 * time.Second, settle: 5 * time.Second, poolClose: 5 * time.Second}
	if cfg != want {
		t.Errorf("loadDrainConfig(unset) = %+v, want %+v", cfg, want)
	}
}

// TestLoadDrainConfigAcceptsValid pins the accepted shapes: a budget at
// the floor or above, and a 0s readiness delay.
func TestLoadDrainConfigAcceptsValid(t *testing.T) {
	t.Parallel()

	cfg, err := loadDrainConfig(drainEnv(map[string]string{
		drainBudgetEnvVar:         " 57s ",
		drainReadinessDelayEnvVar: "0s",
	}))
	if err != nil {
		t.Fatalf("loadDrainConfig(57s, 0s) = %v, want accepted", err)
	}
	if cfg.budget != 57*time.Second || cfg.readinessDelay != 0 {
		t.Errorf("loadDrainConfig(57s, 0s) = %+v, want budget 57s and delay 0s", cfg)
	}
	cfg, err = loadDrainConfig(drainEnv(map[string]string{drainBudgetEnvVar: "2m", drainReadinessDelayEnvVar: "10s"}))
	if err != nil || cfg.budget != 2*time.Minute || cfg.readinessDelay != 10*time.Second {
		t.Errorf("loadDrainConfig(2m, 10s) = %+v, %v, want budget 2m and delay 10s", cfg, err)
	}
	// Long admin-mutation drain budgets (>= 360s) must be accepted cleanly.
	for _, raw := range []string{"390s", "420s"} {
		want, _ := time.ParseDuration(raw)
		cfg, err = loadDrainConfig(drainEnv(map[string]string{drainBudgetEnvVar: raw}))
		if err != nil || cfg.budget != want {
			t.Errorf("loadDrainConfig(%q) = %+v, %v; want budget %s", raw, cfg, err, want)
		}
	}
	// Both ceilings are inclusive.
	cfg, err = loadDrainConfig(drainEnv(map[string]string{drainBudgetEnvVar: "10m", drainReadinessDelayEnvVar: "60s"}))
	if err != nil || cfg.budget != 10*time.Minute || cfg.readinessDelay != time.Minute {
		t.Errorf("loadDrainConfig(10m, 60s) = %+v, %v, want budget 10m and delay 60s (at the ceilings)", cfg, err)
	}
}

// TestLoadDrainConfigRefusesBoot pins every refusal: each names the
// variable, and the below-floor refusal names the 57s floor.
func TestLoadDrainConfigRefusesBoot(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		vars map[string]string
		want []string
	}{
		{"unparsable budget", map[string]string{drainBudgetEnvVar: "soon"}, []string{drainBudgetEnvVar, "not a Go duration"}},
		{"negative budget", map[string]string{drainBudgetEnvVar: "-60s"}, []string{drainBudgetEnvVar, "negative"}},
		{"below-floor budget", map[string]string{drainBudgetEnvVar: "10s"}, []string{drainBudgetEnvVar, "57s floor"}},
		{"just below floor", map[string]string{drainBudgetEnvVar: "56.999s"}, []string{drainBudgetEnvVar, "57s floor"}},
		{"unparsable delay", map[string]string{drainReadinessDelayEnvVar: "five"}, []string{drainReadinessDelayEnvVar, "not a Go duration"}},
		{"negative delay", map[string]string{drainReadinessDelayEnvVar: "-1s"}, []string{drainReadinessDelayEnvVar, "negative"}},
		{"budget above ceiling", map[string]string{drainBudgetEnvVar: "10m1s"}, []string{drainBudgetEnvVar, "10m0s ceiling"}},
		{"budget far above ceiling", map[string]string{drainBudgetEnvVar: "24h"}, []string{drainBudgetEnvVar, "10m0s ceiling"}},
		{"delay above ceiling", map[string]string{drainReadinessDelayEnvVar: "60.001s"}, []string{drainReadinessDelayEnvVar, "1m0s ceiling"}},
		{"delay far above ceiling", map[string]string{drainReadinessDelayEnvVar: "1h"}, []string{drainReadinessDelayEnvVar, "1m0s ceiling"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := loadDrainConfig(drainEnv(tc.vars))
			if err == nil {
				t.Fatalf("loadDrainConfig(%v) = nil, want a boot refusal", tc.vars)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("loadDrainConfig(%v) error %q, want it to name %q", tc.vars, err, w)
				}
			}
		})
	}
}

// TestLoadDrainConfigFloorPinnedToTimeouts ties the floor and the
// default budget to the server and handler bounds, so raising a
// timeout without raising the drain budget fails here.
func TestLoadDrainConfigFloorPinnedToTimeouts(t *testing.T) {
	t.Parallel()

	if minDrainBudget != serverReadTimeout+serverWriteTimeout+2*time.Second {
		t.Errorf("minDrainBudget = %s, want read + write + 2s finalize", minDrainBudget)
	}
	if minDrainBudget != 57*time.Second {
		t.Errorf("minDrainBudget = %s, want the documented 57s", minDrainBudget)
	}
	if defaultDrainBudget < minDrainBudget {
		t.Errorf("defaultDrainBudget %s is below the floor %s", defaultDrainBudget, minDrainBudget)
	}
	// Pinned to api.dispatchTimeout (30s; paired with the retired 256*1024 byte budget).
	const dispatchTimeoutBound = 30 * time.Second
	if minDrainBudget <= dispatchTimeoutBound {
		t.Errorf("minDrainBudget %s must exceed the dispatchTimeout bound %s", minDrainBudget, dispatchTimeoutBound)
	}
	if minDrainBudget <= api.DeltaUnionRequestBudget {
		t.Errorf("minDrainBudget %s must exceed the delta-union budget %s", minDrainBudget, api.DeltaUnionRequestBudget)
	}
	if minLongAdminMutationDrainBudget != 387*time.Second {
		t.Errorf("minLongAdminMutationDrainBudget = %s, want 387s (10s read + 375s write + 2s finalize)", minLongAdminMutationDrainBudget)
	}
}

// TestLoadDrainConfigEnforcesLongAdminMutationFloor pins that configuring
// the writer DSN of any of the three 360s admin-mutation lanes (#327, #328,
// #333) enforces the derived 387s drain floor at boot (refusing the 60s
// default and 386s, accepting 387s+).
func TestLoadDrainConfigEnforcesLongAdminMutationFloor(t *testing.T) {
	t.Parallel()

	longDSNs := []string{
		"ESHU_API_ADMIN_WRITE_RECOVER_GENERATIONS_DSN",
		"ESHU_API_ADMIN_WRITE_REFINALIZE_DSN",
		"ESHU_API_ADMIN_WRITE_REPOSITORY_RETIREMENTS_DSN",
	}
	for _, dsn := range longDSNs {
		t.Run(dsn+"/refuses_default_60s", func(t *testing.T) {
			t.Parallel()
			_, err := loadDrainConfig(drainEnv(map[string]string{dsn: "postgres://u:pw@127.0.0.1:1/eshu"}))
			if err == nil || !strings.Contains(err.Error(), drainBudgetEnvVar) || !strings.Contains(err.Error(), "6m27s") {
				t.Fatalf("loadDrainConfig(%s set, default 60s) = %v, want refusal naming 6m27s floor", dsn, err)
			}
		})
		t.Run(dsn+"/refuses_386s", func(t *testing.T) {
			t.Parallel()
			_, err := loadDrainConfig(drainEnv(map[string]string{dsn: "postgres://u:pw@127.0.0.1:1/eshu", drainBudgetEnvVar: "386s"}))
			if err == nil || !strings.Contains(err.Error(), drainBudgetEnvVar) {
				t.Fatalf("loadDrainConfig(%s set, 386s) = %v, want refusal", dsn, err)
			}
		})
		t.Run(dsn+"/accepts_387s_and_390s", func(t *testing.T) {
			t.Parallel()
			for _, raw := range []string{"387s", "390s"} {
				cfg, err := loadDrainConfig(drainEnv(map[string]string{dsn: "postgres://u:pw@127.0.0.1:1/eshu", drainBudgetEnvVar: raw}))
				if err != nil {
					t.Fatalf("loadDrainConfig(%s set, %s) error = %v", dsn, raw, err)
				}
				if cfg.budget < minLongAdminMutationDrainBudget {
					t.Fatalf("budget = %s, want >= %s", cfg.budget, minLongAdminMutationDrainBudget)
				}
			}
		})
	}

	// Non-long admin mutations keep the standard 60s default.
	const replayDSN = "ESHU_API_ADMIN_WRITE_REPLAY_DSN"
	if cfg, err := loadDrainConfig(drainEnv(map[string]string{replayDSN: "postgres://u:pw@127.0.0.1:1/eshu"})); err != nil || cfg.budget != defaultDrainBudget {
		t.Fatalf("loadDrainConfig(%s set) = (%+v, %v), want 60s default", replayDSN, cfg, err)
	}
}

// TestRunRefusesBadDrainBudgetBeforeServing pins the boot refusal end
// to end: a below-floor budget fails run before any pool opens or the
// serving line is logged, and the error names the variable and floor.
func TestRunRefusesBadDrainBudgetBeforeServing(t *testing.T) {
	// Not parallel: t.Setenv pins the drain environment.
	t.Setenv(drainBudgetEnvVar, "10s")
	t.Setenv(drainReadinessDelayEnvVar, "")
	logs := &syncBuffer{}
	err := run([]string{"--addr", "127.0.0.1:0"}, slog.New(slog.NewJSONHandler(logs, nil)))
	if err == nil || !strings.Contains(err.Error(), drainBudgetEnvVar) || !strings.Contains(err.Error(), "57s") {
		t.Fatalf("run() with a 10s budget = %v, want a refusal naming %s and the 57s floor", err, drainBudgetEnvVar)
	}
	if recs := logs.records(t); len(recs) != 0 {
		t.Errorf("refused boot logged %v, want nothing (no serving line)", recs)
	}
}

// TestDrainNilLoggerIsSafe keeps a nil logger safe on both the drainer
// and the pool-close path, including the timeout line.
func TestDrainNilLoggerIsSafe(t *testing.T) {
	t.Parallel()

	if d := newDrainer(":0", http.NotFoundHandler(), nil, nil, drainConfig{}, nil); d.log == nil {
		t.Fatal("newDrainer(nil logger) left log nil")
	}
	block := make(chan struct{})
	defer close(block)
	closePools([]poolCloser{{name: "admin_read", close: func(context.Context) { <-block }}}, time.Millisecond, nil)
}

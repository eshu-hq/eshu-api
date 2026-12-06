// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

// Drain environment. Both take a Go duration (time.ParseDuration).
const (
	// drainBudgetEnvVar bounds http.Server.Shutdown: the time in-flight
	// requests get to finish after the listener closes.
	drainBudgetEnvVar = "ESHU_API_DRAIN_BUDGET"
	// drainReadinessDelayEnvVar is how long the process keeps serving
	// after /readyz turns not-ready and before the listener closes.
	drainReadinessDelayEnvVar = "ESHU_API_DRAIN_READINESS_DELAY"
)

// Drain bounds (eshu-hq/eshu-api#499).
//
// Kubernetes removes the pod from its endpoints at the same time the
// kubelet sends SIGTERM, so for a short while proxies still route new
// requests here. defaultReadinessDelay keeps serving through that
// window with /readyz already not-ready. The image is distroless, so
// an exec-sleep preStop is not available to cover it.
//
// minDrainBudget is derived, not chosen: a request that has been fully
// read (serverReadTimeout bounds the whole read, headers and body) and
// is within its write bound
// (serverWriteTimeout) can still be answered, and a committed ledger
// mutation then runs its detached finalize (ledgerFinalizeBudget, the
// 2 s bound core finalize uses). A budget at or above the floor can
// only force-close a handler that has already overrun every existing
// bound. A lane that adds a handler budget above serverWriteTimeout
// must raise this floor in the same change.
//
// When long-running admin mutation lanes (#327 recover-generations,
// #328 refinalize, #333 repository-retirements — 360 s write budget +
// 15 s headroom) are enabled, loadDrainConfig enforces the derived
// minLongAdminMutationDrainBudget floor (read 10 s + write 375 s +
// finalize 2 s = 387 s) at boot so SIGTERM cannot force-close an
// in-flight long mutation (set ESHU_API_DRAIN_BUDGET >= 390s and pod
// terminationGracePeriodSeconds >= 420s).
//
// maxDrainBudget and maxReadinessDelay are sanity ceilings, not tuning
// points: a value above them is almost always a unit slip (60m for
// 60s) that would keep a terminating pod serving, or holding its
// grace period, far past any orchestrator's patience, so the boot
// refuses it instead.
//
// forcedSettleTimeout is how long handlers get to return after the
// forced close cancels their contexts, so a committed mutation can run
// its finalize. poolCloseTimeout bounds closing every backing pool:
// pgxpool.Close blocks while a connection is still checked out.
const (
	defaultDrainBudget              = 60 * time.Second
	defaultReadinessDelay           = 5 * time.Second
	ledgerFinalizeBudget            = 2 * time.Second
	minDrainBudget                  = serverReadTimeout + serverWriteTimeout + ledgerFinalizeBudget
	minLongAdminMutationDrainBudget = serverReadTimeout + api.AdminMutationLongWriteDeadline + ledgerFinalizeBudget
	maxDrainBudget                  = 10 * time.Minute
	maxReadinessDelay               = 60 * time.Second
	forcedSettleTimeout             = 5 * time.Second
	poolCloseTimeout                = 5 * time.Second
)

// drainConfig is the validated drain plan for one process. settle and
// poolClose are fields, not constants at the call site, so tests can
// shorten them; the binary always takes the constants above.
type drainConfig struct {
	budget         time.Duration
	readinessDelay time.Duration
	settle         time.Duration
	poolClose      time.Duration
}

// loadDrainConfig reads the drain environment once at boot. Unset
// variables take the defaults. An unparsable or negative value, a
// budget below minDrainBudget or above maxDrainBudget, or a readiness
// delay above maxReadinessDelay refuses the boot and names the
// variable. A 0s readiness delay is accepted (for a chart that sleeps
// in a native preStop instead).
func loadDrainConfig(getenv func(string) string) (drainConfig, error) {
	cfg := drainConfig{
		budget:         defaultDrainBudget,
		readinessDelay: defaultReadinessDelay,
		settle:         forcedSettleTimeout,
		poolClose:      poolCloseTimeout,
	}
	budget, err := durationFromEnv(getenv, drainBudgetEnvVar, defaultDrainBudget)
	if err != nil {
		return drainConfig{}, err
	}
	if api.AdminMutationLongWriteEnabled(getenv) {
		if budget < minLongAdminMutationDrainBudget {
			return drainConfig{}, fmt.Errorf("eshu-api: %s=%s is below the %s floor required for long admin mutations (read %s + write %s + finalize %s)",
				drainBudgetEnvVar, budget, minLongAdminMutationDrainBudget, serverReadTimeout, api.AdminMutationLongWriteDeadline, ledgerFinalizeBudget)
		}
	} else if budget < minDrainBudget {
		return drainConfig{}, fmt.Errorf("eshu-api: %s=%s is below the %s floor (read %s + write %s + finalize %s)",
			drainBudgetEnvVar, budget, minDrainBudget, serverReadTimeout, serverWriteTimeout, ledgerFinalizeBudget)
	}
	if budget > maxDrainBudget {
		return drainConfig{}, fmt.Errorf("eshu-api: %s=%s is above the %s ceiling", drainBudgetEnvVar, budget, maxDrainBudget)
	}
	delay, err := durationFromEnv(getenv, drainReadinessDelayEnvVar, defaultReadinessDelay)
	if err != nil {
		return drainConfig{}, err
	}
	if delay > maxReadinessDelay {
		return drainConfig{}, fmt.Errorf("eshu-api: %s=%s is above the %s ceiling", drainReadinessDelayEnvVar, delay, maxReadinessDelay)
	}
	cfg.budget, cfg.readinessDelay = budget, delay
	return cfg, nil
}

// durationFromEnv parses one non-negative duration variable. The raw
// value is not echoed back on a parse failure.
func durationFromEnv(getenv func(string) string, name string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("eshu-api: %s is not a Go duration (for example 60s)", name)
	}
	if d < 0 {
		return 0, fmt.Errorf("eshu-api: %s must not be negative", name)
	}
	return d, nil
}

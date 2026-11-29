// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package terminalfailure

import (
	"math"
	"time"
)

// DefaultReconcileInterval mirrors core schedule.DefaultReconcileInterval
// (go/internal/coordinator/schedule/derivation.go): the interval Cutoff
// uses for an instance with no positive scan interval.
const DefaultReconcileInterval = 30 * time.Second

// terminalFailureWindowCycles is how many scan intervals a terminal
// failure keeps counting without a later completed item for its scope
// (core workflow_terminal_failure_status.go).
const terminalFailureWindowCycles = 3

// defaultCoordinatorRecentFailureWindow is the window floor (core
// workflow_status.go).
const defaultCoordinatorRecentFailureWindow = 30 * time.Minute

// Cutoff returns the oldest updated_at a terminal failure may carry and
// still count: asOf minus GREATEST(3 x scanInterval, 30 minutes). A
// non-positive interval uses DefaultReconcileInterval, which the floor
// covers, and a triple that would overflow saturates. The body equals
// core terminalFailureCutoff with one substitution
// (TestCutoffMatchesUpstream).
func Cutoff(asOf time.Time, scanInterval time.Duration) time.Time {
	if scanInterval <= 0 {
		scanInterval = DefaultReconcileInterval
	}
	window := time.Duration(math.MaxInt64)
	if scanInterval <= window/terminalFailureWindowCycles {
		window = terminalFailureWindowCycles * scanInterval
	}
	window = max(window, defaultCoordinatorRecentFailureWindow)
	return asOf.UTC().Add(-window)
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import "testing"

func TestPrimaryBudgetInputs(t *testing.T) {
	b := PrimaryBudget(7)
	if b.ServerMaxConnections != 100 || b.CoreAPIBudget != 40 || b.Headroom != 10 ||
		b.MaxReplicas != 1 || b.SurgeReplicas != 1 || b.PerReplicaMaxConns != 7 {
		t.Fatalf("PrimaryBudget(7) = %+v", b)
	}
}

// TestPrimaryBudgetEdges pins the arithmetic: 25 per replica passes at
// exactly 100, 26 refuses at 102.
func TestPrimaryBudgetEdges(t *testing.T) {
	if err := PrimaryBudget(25).Validate(); err != nil {
		t.Fatalf("25 must pass: %v", err)
	}
	if err := PrimaryBudget(26).Validate(); err == nil {
		t.Fatal("26 must refuse")
	}
}

// TestDefaultAllOperationsTotal pins the worked example: all 11 operations
// at the default is 22 x 2 + 40 + 10 = 94 <= 100.
func TestDefaultAllOperationsTotal(t *testing.T) {
	perReplica := len(Operations()) * DefaultMaxConns
	b := PrimaryBudget(perReplica)
	if got := b.Total(); got != 94 {
		t.Fatalf("default-all total = %d, want 94", got)
	}
	if err := b.Validate(); err != nil {
		t.Fatalf("default-all must fit: %v", err)
	}
	if MinMaxConns != 2 || DefaultMaxConns != 2 {
		t.Fatalf("floor/default = %d/%d, want 2/2", MinMaxConns, DefaultMaxConns)
	}
}

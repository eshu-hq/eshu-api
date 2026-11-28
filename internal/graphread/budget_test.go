// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"strings"
	"testing"
)

// TestBudget_OpsQAArithmetic pins the documented ops-qa arithmetic:
// pool 4 x (1 replica + 1 surge) = 8.
func TestBudget_OpsQAArithmetic(t *testing.T) {
	t.Parallel()

	b := ReaderBudget(DefaultMaxConns)
	if got := b.Total(); got != 8 {
		t.Fatalf("Total() = %d, want 8 (4 x (1+1))", got)
	}
	if DefaultMaxConns != 4 || BudgetMaxReplicas != 1 || BudgetSurgeReplicas != 1 || FleetConnCeiling != 8 {
		t.Fatalf("constants drifted: pool=%d replicas=%d surge=%d ceiling=%d",
			DefaultMaxConns, BudgetMaxReplicas, BudgetSurgeReplicas, FleetConnCeiling)
	}
	if err := b.Validate(); err != nil {
		t.Fatalf("default budget Validate() = %v, want nil", err)
	}
	if !strings.Contains(b.Formula(), "PoolSize") {
		t.Fatalf("Formula() = %q, want the arithmetic text", b.Formula())
	}
}

// TestBudget_RefusesOversizedAndMalformed pins the fail-closed matrix.
func TestBudget_RefusesOversizedAndMalformed(t *testing.T) {
	t.Parallel()

	for _, pool := range []int{1, 2, 3, 4} {
		if err := ReaderBudget(pool).Validate(); err != nil {
			t.Fatalf("pool %d refused: %v", pool, err)
		}
	}
	for _, pool := range []int{5, 100, 0, -1} {
		if err := ReaderBudget(pool).Validate(); err == nil {
			t.Fatalf("pool %d accepted, want refusal", pool)
		}
	}
	b := ReaderBudget(4)
	b.ConcurrencyCap = 3
	if err := b.Validate(); err == nil {
		t.Fatal("cap != pool accepted")
	}
	for name, mutate := range map[string]func(*Budget){
		"negative replicas":  func(b *Budget) { b.MaxReplicas = -1 },
		"negative surge":     func(b *Budget) { b.SurgeReplicas = -1 },
		"zero ceiling":       func(b *Budget) { b.FleetCeiling = 0 },
		"surge shrinks math": func(b *Budget) { b.MaxReplicas, b.SurgeReplicas = 5, -4 },
	} {
		bad := ReaderBudget(4)
		mutate(&bad)
		if err := bad.Validate(); err == nil {
			t.Fatalf("%s accepted, want refusal", name)
		}
	}
}

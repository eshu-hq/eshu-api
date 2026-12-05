// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"testing"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// TestDefaultAllOperationsTotal pins the worked example on the live
// primary line: all 11 operations at the default is 22 x 2 + 692 + 60 =
// 796 <= 1000.
func TestDefaultAllOperationsTotal(t *testing.T) {
	perReplica := len(Operations()) * DefaultMaxConns
	b := poolbudget.PrimaryLine(perReplica)
	if got := b.Total(); got != 796 {
		t.Fatalf("default-all total = %d, want 796", got)
	}
	if err := b.Validate(); err != nil {
		t.Fatalf("default-all must fit: %v", err)
	}
	if MinMaxConns != 2 || DefaultMaxConns != 2 {
		t.Fatalf("floor/default = %d/%d, want 2/2", MinMaxConns, DefaultMaxConns)
	}
}

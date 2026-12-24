// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package poolbudget

import "testing"

// TestCohesiveDemand pins the #889 target: 12 + 6 + 4 = 22 per
// replica, 24 with the optional audit pool, both <= 24 and both
// validating on the primary line.
func TestCohesiveDemand(t *testing.T) {
	t.Parallel()
	if ReadDefaultMaxConns != 12 || AuthWriteDefaultMaxConns != 6 ||
		AdminWriteDefaultMaxConns != 4 || AuditWriteDefaultMaxConns != 2 {
		t.Fatalf("cohesive defaults = %d/%d/%d/%d, want 12/6/4/2",
			ReadDefaultMaxConns, AuthWriteDefaultMaxConns, AdminWriteDefaultMaxConns, AuditWriteDefaultMaxConns)
	}
	if got := PrimaryDefaultDemand(); got != 22 {
		t.Fatalf("PrimaryDefaultDemand() = %d, want 22", got)
	}
	if got := PrimaryDefaultDemandWithAudit(); got != 24 {
		t.Fatalf("PrimaryDefaultDemandWithAudit() = %d, want 24", got)
	}
	for _, demand := range []int{PrimaryDefaultDemand(), PrimaryDefaultDemandWithAudit()} {
		if demand > 24 {
			t.Fatalf("cohesive demand %d exceeds 24 per replica", demand)
		}
		if err := PrimaryLine(demand).Validate(); err != nil {
			t.Fatalf("cohesive demand %d must validate: %v", demand, err)
		}
	}
	if got := PrimaryLine(PrimaryDefaultDemand()).Total(); got != 796 {
		t.Fatalf("PrimaryLine(22).Total() = %d, want 796 (22*2+692+60)", got)
	}
	if got := PrimaryLine(PrimaryDefaultDemandWithAudit()).Total(); got != 800 {
		t.Fatalf("PrimaryLine(24).Total() = %d, want 800 (24*2+692+60)", got)
	}
	if spare := PrimaryPerReplicaShare() - PrimaryDefaultDemandWithAudit(); spare != 100 {
		t.Fatalf("share left after cohesive demand with audit = %d, want 100", spare)
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

const refinalizeRoute = "/api/v0/admin/refinalize"

func TestMountRefinalizeRejectsNilMux(t *testing.T) {
	t.Parallel()
	if err := adminmut.MountRefinalize(nil, adminmut.Deps{}); err == nil {
		t.Fatal("MountRefinalize(nil, ...) returned nil error")
	}
}

// TestMountRefinalizeGuardAndNilStore: core's refinalize validates
// scope_ids before it checks the recovery port, so the body names one.
func TestMountRefinalizeGuardAndNilStore(t *testing.T) {
	t.Parallel()
	requireGuardAndNilStore(t, adminmut.MountRefinalize, refinalizeRoute, `{"scope_ids":["s"]}`, nilRecoveryDetail)
}

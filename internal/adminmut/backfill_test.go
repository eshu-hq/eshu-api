// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

const backfillRoute = "/api/v0/admin/backfill"

func TestMountBackfillRejectsNilMux(t *testing.T) {
	t.Parallel()
	if err := adminmut.MountBackfill(nil, adminmut.Deps{}); err == nil {
		t.Fatal("MountBackfill(nil, ...) returned nil error")
	}
}

func TestMountBackfillGuardAndNilStore(t *testing.T) {
	t.Parallel()
	requireGuardAndNilStore(t, adminmut.MountBackfill, backfillRoute, `{"scope_id":"s"}`, nilStoreDetail)
}

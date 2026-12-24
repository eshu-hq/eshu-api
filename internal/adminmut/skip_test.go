// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

const skipRoute = "/api/v0/admin/skip"

func TestMountSkipRejectsNilMux(t *testing.T) {
	t.Parallel()
	if err := adminmut.MountSkip(nil, adminmut.Deps{}); err == nil {
		t.Fatal("MountSkip(nil, ...) returned nil error")
	}
}

func TestMountSkipGuardAndNilStore(t *testing.T) {
	t.Parallel()
	requireGuardAndNilStore(t, adminmut.MountSkip, skipRoute, `{"repository_id":"r"}`, nilStoreDetail)
}

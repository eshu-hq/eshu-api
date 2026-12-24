// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

const deadLetterRoute = "/api/v0/admin/dead-letter"

func TestMountDeadLetterRejectsNilMux(t *testing.T) {
	t.Parallel()
	if err := adminmut.MountDeadLetter(nil, adminmut.Deps{}); err == nil {
		t.Fatal("MountDeadLetter(nil, ...) returned nil error")
	}
}

func TestMountDeadLetterGuardAndNilStore(t *testing.T) {
	t.Parallel()
	requireGuardAndNilStore(t, adminmut.MountDeadLetter, deadLetterRoute, `{"scope_id":"s"}`, nilStoreDetail)
}

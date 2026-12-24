// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"errors"
	"reflect"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// TestDeltaUnionReadDefaultCap pins the census-recorded defaults.
func TestDeltaUnionReadDefaultCap(t *testing.T) {
	t.Parallel()

	if DefaultDeltaUnionFactRowCap != 300000 {
		t.Errorf("DefaultDeltaUnionFactRowCap = %d, want 300000", DefaultDeltaUnionFactRowCap)
	}
	if got := (&Store{}).factRowCap(); got != DefaultDeltaUnionFactRowCap {
		t.Errorf("default fact-row cap = %d, want %d", got, DefaultDeltaUnionFactRowCap)
	}
	if DefaultDeltaUnionScopeCap != 2000 {
		t.Errorf("DefaultDeltaUnionScopeCap = %d, want 2000", DefaultDeltaUnionScopeCap)
	}
	if got := (&Store{}).scopeCap(); got != DefaultDeltaUnionScopeCap {
		t.Errorf("default scope cap = %d, want %d", got, DefaultDeltaUnionScopeCap)
	}
}

// TestDeltaUnionReadScopeCap pins the fail-closed scope bound (core
// #12300): the generations query asks for cap+1 rows and one row past
// the cap aborts with a scopes AtLeast cap error and no snapshot, so a
// wide active set never silently truncates.
func TestDeltaUnionReadScopeCap(t *testing.T) {
	t.Parallel()

	pool := &deltaFakePool{
		actives: [][]any{
			{"s1", "g1", false, ""},
			{"s2", "g2", false, ""},
			{"s3", "g3", false, ""},
		},
	}
	store := NewStoreFromPool(pool)
	store.deltaUnionScopeCap = 2
	_, err := store.ReadDeltaUnionActive(context.Background(), []string{"s1", "s2", "s3"})
	var capErr *apilibadmin.DeltaUnionCapError
	if !errors.As(err, &capErr) {
		t.Fatalf("err = %v, want *DeltaUnionCapError", err)
	}
	if capErr.Count != 3 || capErr.Limit != 2 || capErr.Unit != DeltaUnionScopeCapUnit || !capErr.AtLeast {
		t.Errorf("cap error = %+v, want {3 2 %q AtLeast}", capErr, DeltaUnionScopeCapUnit)
	}
	want := "delta union completeness covers at least 3 scopes, past the 2 cap: narrow the scope filter"
	if capErr.Error() != want {
		t.Errorf("cap text = %q, want %q", capErr.Error(), want)
	}
	assertDeltaStep(t, err, DeltaUnionStepActiveGenerations, "")
	if got := pool.calls[1].args; !reflect.DeepEqual(got, []any{false, []string{"s1", "s2", "s3"}, 3}) {
		t.Errorf("active args = %#v, want cap+1 LIMIT argument", got)
	}
	if got := pool.statements(); len(got) != 2 {
		t.Errorf("statements = %q, want only the probe and the generations read", got)
	}
}

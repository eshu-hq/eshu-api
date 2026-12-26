// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authread

import (
	"context"
	"errors"
	"testing"
)

// TestStore_CloseNilSafe covers the shutdown-only Close legs: nil store
// and store with a nil pool must not panic.
func TestStore_CloseNilSafe(t *testing.T) {
	t.Parallel()

	var nilStore *Store
	nilStore.Close()
	(&Store{}).Close()
	NewStoreFromPool(&fakeAuthPool{}).Close()
}

// TestStore_ScanAndRowsErrFailClosed covers the mid-scan failure legs: a
// Scan error and a terminal rows.Err() both fail the listing with no
// span, proving partial reads never surface as success.
func TestStore_ScanAndRowsErrFailClosed(t *testing.T) {
	t.Parallel()

	scanFail := NewStoreFromPool(&fakeAuthPool{
		rows: &fakeAuthRows{ids: []string{"a"}, kinds: []string{"oidc"}, scanErr: errors.New("fake scan boom")},
	})
	if _, err := scanFail.ListLoginProviders(context.Background(), "tenant_a"); err == nil {
		t.Fatal("ListLoginProviders on scan failure = nil, want an error")
	}
	rowsFail := NewStoreFromPool(&fakeAuthPool{
		rows: &fakeAuthRows{ids: []string{"a"}, kinds: []string{"oidc"}, rowsErr: errors.New("fake rows boom")},
	})
	if _, err := rowsFail.ListLoginProviders(context.Background(), "tenant_a"); err == nil {
		t.Fatal("ListLoginProviders on rows error = nil, want an error")
	}
}

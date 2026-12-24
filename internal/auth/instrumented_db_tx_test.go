// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package auth

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	authstore "github.com/eshu-hq/eshu-api/internal/pgstore/auth"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/telemetry"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

// TestInstrumentedDBSupportsTransactionsForIdentitySubjectStore is the
// regression test for the #890 Wave 2 auth-g4/g5a/g5b/g6a failure where
// auth.InstrumentedDB wrapped pgutil.SQLDB in *pgutil.InstrumentedDB without
// implementing db.Beginner, causing IdentitySubjectStore transactional writes
// to fail with ErrLocalIdentityTransactionRequired.
func TestInstrumentedDBSupportsTransactionsForIdentitySubjectStore(t *testing.T) {
	t.Parallel()

	mp := sdkmetric.NewMeterProvider()
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })
	inst, err := telemetry.NewInstruments(mp.Meter("test"))
	if err != nil {
		t.Fatalf("NewInstruments: %v", err)
	}

	rawDB, err := sql.Open("authfail", "")
	if err != nil {
		t.Fatalf("sql.Open(authfail): %v", err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })

	wrapped := InstrumentedDB(rawDB, inst, "identity_subjects")
	if _, ok := wrapped.(db.Beginner); !ok {
		t.Fatalf("InstrumentedDB(%T) does not implement db.Beginner", wrapped)
	}
	if _, ok := wrapped.(db.ReadOnlyRepeatableReadBeginner); !ok {
		t.Fatalf("InstrumentedDB(%T) does not implement db.ReadOnlyRepeatableReadBeginner", wrapped)
	}

	// Prove IdentitySubjectStore reaches Begin() instead of failing with
	// ErrLocalIdentityTransactionRequired.
	store := authstore.NewIdentitySubjectStore(wrapped)
	err = store.RotateLocalIdentityAPIToken(context.Background(), authstore.LocalIdentityAPITokenRotate{
		OldTokenID:      "tok-old",
		NewTokenID:      "tok-new",
		NewTokenHash:    "sha256:new",
		TenantID:        "t-1",
		WorkspaceID:     "w-1",
		RotatedAt:       time.Now().UTC(),
		NewTokenExpires: time.Now().UTC().Add(time.Hour),
	})
	if err == nil {
		t.Fatal("RotateLocalIdentityAPIToken() error = nil on failing connector, want begin error")
	}
	if errors.Is(err, authstore.ErrLocalIdentityTransactionRequired) {
		t.Fatalf("RotateLocalIdentityAPIToken() failed with ErrLocalIdentityTransactionRequired: %v", err)
	}
}

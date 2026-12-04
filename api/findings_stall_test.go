// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// The budget over the real library: findingsStallingLibrary (which
// writes nothing) is not how the pinned coreserve mux behaves on a
// stalled PostgreSQL leg. The library writes its own fixed 500 when the
// request context ends, so the seam's retryable 503 does not apply and
// the bytes stay the library's.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// secretsIAMStallConnector blocks every query until the context ends.
type secretsIAMStallConnector struct{ *secretsIAMFakeDB }

func (c secretsIAMStallConnector) Connect(context.Context) (driver.Conn, error) {
	return secretsIAMStallConn{secretsIAMFakeConn{d: c.secretsIAMFakeDB}}, nil
}

type secretsIAMStallConn struct{ secretsIAMFakeConn }

func (secretsIAMStallConn) QueryContext(ctx context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestFindingsStalledPostgresAnswersTheLibrary500 pins what a stalled
// store really answers: the library's fixed 500 without Retry-After.
func TestFindingsStalledPostgresAnswersTheLibrary500(t *testing.T) {
	t.Parallel()

	db := sql.OpenDB(secretsIAMStallConnector{&secretsIAMFakeDB{}})
	t.Cleanup(func() { _ = db.Close() })
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithFindingsLibrary(secretsIAMMux(t, db)).WithFindingsDBReady(true)
	srv.findingsBudget = 50 * time.Millisecond
	rec := httptest.NewRecorder()
	srv.serveFindingsLocalAs(rec, authedRequest(http.MethodGet, secretsIAMFlippedPaths[1]+"?scope_id=S&limit=10"), true, true, false)
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("stall = %d Retry-After %q, want the library 500 without Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), "secrets/IAM posture gap query failed") {
		t.Fatalf("stall body = %q, want the library's fixed message", rec.Body.String())
	}
}

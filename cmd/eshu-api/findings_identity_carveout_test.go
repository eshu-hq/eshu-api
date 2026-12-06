// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// The findings lane's one auth difference from core, characterised
// (contracts/d4-native-next.md, contracts/w8a-termination.md, and
// contracts/iac-read-admission.md): core
// builds its auth chain over its database, so the chain resolves the
// Bearer against the identity tables before the shared-key compare. The
// lane builds its chain with no database. With the identity store
// failing, the core-shaped chain refuses a shared-key call and the
// lane answers it.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5/pgconn"
)

// failingIdentityDB is a connector whose every connect answers err.
type failingIdentityDB struct{ err error }

func (f failingIdentityDB) Connect(context.Context) (driver.Conn, error) { return nil, f.err }
func (f failingIdentityDB) Driver() driver.Driver                        { return refuseDriver{} }

// TestFindingsLaneSkipsTheIdentityStoreCoreConsults pins both halves of
// the carve-out over the pinned library, per identity-store failure.
func TestFindingsLaneSkipsTheIdentityStoreCoreConsults(t *testing.T) {
	t.Parallel()

	const key = "carveout-shared-key"
	getenv := func(string) string { return "" }
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	// The lane's chain, as the boot builds it.
	local, err := buildSupplyChainChain(getenv, key, log)
	if err != nil || local == nil {
		t.Fatalf("buildSupplyChainChain = %v, %v", local, err)
	}
	if local.Resolver != nil {
		t.Fatalf("the findings lane chain has a resolver %T, want none", local.Resolver)
	}

	data := sql.OpenDB(&emptyRowsDB{})
	t.Cleanup(func() { _ = data.Close() })

	// A real refused connection through the pgx stdlib pool core-api
	// uses, and the two failure shapes core's resolver calls an outage.
	refused, err := sql.Open("pgx", "postgres://nobody@127.0.0.1:1/none?sslmode=disable")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	tooMany := sql.OpenDB(failingIdentityDB{err: &pgconn.PgError{Code: "53300", Message: "too many connections"}})
	badConn := sql.OpenDB(failingIdentityDB{err: driver.ErrBadConn})
	t.Cleanup(func() {
		_ = refused.Close()
		_ = tooMany.Close()
		_ = badConn.Close()
	})

	const outage = "identity store temporarily unavailable"
	for name, tc := range map[string]struct {
		identity   *sql.DB
		coreStatus int
		coreOutage bool
	}{
		"refused connection": {refused, http.StatusServiceUnavailable, true},
		"SQLSTATE class 53":  {tooMany, http.StatusServiceUnavailable, true},
		"bad connection":     {badConn, http.StatusServiceUnavailable, true},
	} {
		core, err := coreserve.BuildScopedTokenAuth(t.Context(), coreserve.ScopedTokenDeps{
			Getenv: getenv, DB: tc.identity, Logger: log, APIKey: key,
		})
		if err != nil || core.Resolver == nil {
			t.Fatalf("%s: core-shaped chain = %v, %v, want a resolver", name, core.Resolver, err)
		}
		for _, call := range []struct{ method, target, body string }{
			{http.MethodGet, "/api/v0/documentation/findings?scope_id=s1", ""},
			{http.MethodGet, "/api/v0/secrets-iam/posture-gaps?scope_id=S&limit=10", ""},
			{http.MethodPost, "/api/v0/iac/management-status", `{"account_id":"123456789012","arn":"arn:aws:s3:::bucket-a","limit":10}`},
			{http.MethodPost, "/api/v0/terraform/config-state-drift/findings", `{"scope_id":"state_snapshot:s3:hash-1","limit":10}`},
		} {
			target := call.method + " " + call.target
			serve := func(chain *coreserve.ScopedTokenAuth) *httptest.ResponseRecorder {
				mux, err := buildFindingsMuxForFlag(chain, getenv, key, data, nil, nil, log, "flag")
				if err != nil {
					t.Fatalf("buildFindingsMuxForFlag: %v", err)
				}
				req := httptest.NewRequest(call.method, call.target, strings.NewReader(call.body))
				req.Header.Set("Authorization", "Bearer "+key)
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				return rec
			}
			got := serve(&core)
			if got.Code != tc.coreStatus || strings.Contains(got.Body.String(), outage) != tc.coreOutage {
				t.Errorf("%s %s: core-shaped chain = %d %q, want %d (outage text %v)",
					name, target, got.Code, got.Body.String(), tc.coreStatus, tc.coreOutage)
			}
			if tc.coreOutage && got.Header().Get("Retry-After") == "" {
				t.Errorf("%s %s: core-shaped chain 503 missing Retry-After header", name, target)
			}
			if got := serve(local); got.Code != http.StatusOK {
				t.Errorf("%s %s: lane chain = %d %q, want 200", name, target, got.Code, got.Body.String())
			}
		}
	}
}

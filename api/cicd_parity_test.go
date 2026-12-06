// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

type cicdEmptyPGConnector struct{}

func (c cicdEmptyPGConnector) Connect(context.Context) (driver.Conn, error) {
	return cicdEmptyPGConn{}, nil
}
func (c cicdEmptyPGConnector) Driver() driver.Driver { return cicdEmptyPGDriver{} }

type cicdEmptyPGDriver struct{}

func (cicdEmptyPGDriver) Open(string) (driver.Conn, error) { return cicdEmptyPGConn{}, nil }

type cicdEmptyPGConn struct{}

func (cicdEmptyPGConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("no prepare") }
func (cicdEmptyPGConn) Close() error                        { return nil }
func (cicdEmptyPGConn) Begin() (driver.Tx, error)           { return cicdEmptyPGTx{}, nil }
func (cicdEmptyPGConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return cicdEmptyPGTx{}, nil
}
func (cicdEmptyPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (cicdEmptyPGConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "SELECT EXISTS") {
		return &cicdSingleBoolRows{val: false}, nil
	}
	if strings.Contains(query, "SELECT COUNT(*)") {
		return &cicdSingleIntRows{val: 0}, nil
	}
	return &cicdEmptyRows{}, nil
}

type cicdEmptyPGTx struct{}

func (cicdEmptyPGTx) Commit() error   { return nil }
func (cicdEmptyPGTx) Rollback() error { return nil }

type cicdEmptyRows struct{}

func (cicdEmptyRows) Columns() []string           { return []string{"col"} }
func (cicdEmptyRows) Close() error                { return nil }
func (cicdEmptyRows) Next(_ []driver.Value) error { return io.EOF }

type cicdSingleBoolRows struct {
	val  bool
	done bool
}

func (cicdSingleBoolRows) Columns() []string { return []string{"exists"} }
func (cicdSingleBoolRows) Close() error      { return nil }
func (r *cicdSingleBoolRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = r.val
	return nil
}

type cicdSingleIntRows struct {
	val  int64
	done bool
}

func (cicdSingleIntRows) Columns() []string { return []string{"total"} }
func (cicdSingleIntRows) Close() error      { return nil }
func (r *cicdSingleIntRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = r.val
	return nil
}

func newCICDParityLibrary(t *testing.T) http.Handler {
	t.Helper()
	db := sql.OpenDB(cicdEmptyPGConnector{})
	t.Cleanup(func() { _ = db.Close() })
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// TestCICDDifferentialParity proves byte-identical parity across all
// three CI/CD routes (#199, #200, #201) against BOTH:
//  1. flag-OFF core relay to the same pinned coreserve mux
//  2. direct standalone coreserve mux
//
// covering 200, 400 validation errors, 404 unknown repository / trailing
// slash, /api/v1 aliases, and Accept: application/eshu.envelope+json.
func TestCICDDifferentialParity(t *testing.T) {
	t.Parallel()
	library := newCICDParityLibrary(t)
	upstream := newLingerServer(t, library)
	t.Cleanup(upstream.Close)

	onHandler := NewServer(upstream.URL, skeletonTestKey).
		WithCICDCompute(true).
		WithCICDLibrary(library).
		WithCICDDBReady(true).
		Handler(DefaultV0Sunset)
	offHandler := NewServer(upstream.URL, skeletonTestKey).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		target     string
		accept     string
		wantStatus int
	}{
		{"list 200 plain", "/api/v0/ci-cd/run-correlations?scope_id=scope-cicd-1&limit=10", "", http.StatusOK},
		{"list 200 envelope", "/api/v0/ci-cd/run-correlations?scope_id=scope-cicd-1&limit=10", EnvelopeMIME, http.StatusOK},
		{"list 400 bad limit", "/api/v0/ci-cd/run-correlations?scope_id=scope-cicd-1&limit=0", EnvelopeMIME, http.StatusBadRequest},
		{"list 400 missing anchor", "/api/v0/ci-cd/run-correlations?limit=10", EnvelopeMIME, http.StatusBadRequest},
		{"list 404 unknown repo", "/api/v0/ci-cd/run-correlations?repository_id=missing&limit=10", "", http.StatusNotFound},
		{"list v1 alias", "/api/v1/ci-cd/run-correlations?scope_id=scope-cicd-1&limit=10", EnvelopeMIME, http.StatusOK},
		{"list trailing slash 404", "/api/v0/ci-cd/run-correlations/?scope_id=scope-cicd-1&limit=10", "", http.StatusNotFound},
		{"count 200 plain", "/api/v0/ci-cd/run-correlations/count", "", http.StatusOK},
		{"count 200 envelope", "/api/v0/ci-cd/run-correlations/count?environment=prod&provider=github_actions", EnvelopeMIME, http.StatusOK},
		{"count 400 bad outcome", "/api/v0/ci-cd/run-correlations/count?outcome=bogus", EnvelopeMIME, http.StatusBadRequest},
		{"count v1 alias", "/api/v1/ci-cd/run-correlations/count", "", http.StatusOK},
		{"count trailing slash 404", "/api/v0/ci-cd/run-correlations/count/", "", http.StatusNotFound},
		{"inventory 200 plain", "/api/v0/ci-cd/run-correlations/inventory", "", http.StatusOK},
		{"inventory 200 envelope", "/api/v0/ci-cd/run-correlations/inventory?group_by=provider&limit=5", EnvelopeMIME, http.StatusOK},
		{"inventory 400 bad group_by", "/api/v0/ci-cd/run-correlations/inventory?group_by=bogus", EnvelopeMIME, http.StatusBadRequest},
		{"inventory 400 bad limit", "/api/v0/ci-cd/run-correlations/inventory?limit=0", EnvelopeMIME, http.StatusBadRequest},
		{"inventory v1 alias", "/api/v1/ci-cd/run-correlations/inventory", EnvelopeMIME, http.StatusOK},
		{"inventory trailing slash 404", "/api/v0/ci-cd/run-correlations/inventory/", "", http.StatusNotFound},
	}

	serve := func(h http.Handler, target, accept string) *httptest.ResponseRecorder {
		req := authedRequest(http.MethodGet, target)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOn := serve(onHandler, tc.target, tc.accept)
			gotOff := serve(offHandler, tc.target, tc.accept)
			if gotOn.Code != tc.wantStatus {
				t.Fatalf("ON status = %d, want %d; body=%s", gotOn.Code, tc.wantStatus, gotOn.Body.String())
			}
			if gotOn.Code != gotOff.Code || gotOn.Body.String() != gotOff.Body.String() {
				t.Fatalf("ON vs OFF mismatch:\nON (%d):  %s\nOFF (%d): %s", gotOn.Code, gotOn.Body.String(), gotOff.Code, gotOff.Body.String())
			}
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			gotDirect := serve(library, directTarget, tc.accept)
			if gotOn.Code != gotDirect.Code || gotOn.Body.String() != gotDirect.Body.String() {
				t.Fatalf("ON vs direct mismatch:\nON (%d):     %s\ndirect (%d): %s", gotOn.Code, gotOn.Body.String(), gotDirect.Code, gotDirect.Body.String())
			}
		})
	}
}

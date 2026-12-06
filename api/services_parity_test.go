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

type servicesFakeGraph struct{}

func (servicesFakeGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	// Service candidate/workload lookup for payments; everything else returns empty (404).
	name, _ := params["service_name"].(string)
	wid, _ := params["workload_id"].(string)
	repoID, _ := params["repo_id"].(string)
	switch {
	case strings.Contains(cypher, "EXPOSES_ENDPOINT") && repoID == "repo-pay":
		if strings.Contains(cypher, "count(endpoint)") {
			return []map[string]any{{"endpoint_count": int64(1)}}, nil
		}
		return []map[string]any{{
			"endpoint_id":     "ep-1",
			"path":            "/v1/charges",
			"methods":         []any{"post"},
			"operation_ids":   []any{"createCharge"},
			"source_kinds":    []any{"openapi"},
			"source_paths":    []any{"openapi.yaml"},
			"spec_versions":   []any{"3.0.3"},
			"api_versions":    []any{"v1"},
			"evidence_source": "openapi",
			"workload_id":     "workload:repo-pay:payments",
			"workload_name":   "payments",
		}}, nil
	case strings.Contains(cypher, "DEFINES") && (wid == "workload:repo-pay:payments" || repoID == "repo-pay"):
		return []map[string]any{{
			"repo_id":   "repo-pay",
			"repo_name": "payments-repo",
			"id":        "workload:repo-pay:payments",
		}}, nil
	case strings.Contains(cypher, "MATCH (w:Workload)") && (name == "payments" || wid == "workload:repo-pay:payments"):
		return []map[string]any{{
			"id":          "workload:repo-pay:payments",
			"name":        "payments",
			"kind":        "service",
			"repo_id":     "repo-pay",
			"repo_name":   "payments-repo",
			"environment": "prod",
		}}, nil
	case strings.Contains(cypher, "MATCH (r:Repository)") && strings.Contains(cypher, "r.id IN $repo_ids"):
		return []map[string]any{{"repo_id": "repo-pay", "repo_name": "payments-repo"}}, nil
	default:
		return nil, nil
	}
}

func (g servicesFakeGraph) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	rows, err := g.Run(ctx, cypher, params)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

type servicesEmptyPGConnector struct{}

func (c servicesEmptyPGConnector) Connect(context.Context) (driver.Conn, error) {
	return servicesEmptyPGConn{}, nil
}
func (c servicesEmptyPGConnector) Driver() driver.Driver { return servicesEmptyPGDriver{} }

type servicesEmptyPGDriver struct{}

func (servicesEmptyPGDriver) Open(string) (driver.Conn, error) { return servicesEmptyPGConn{}, nil }

type servicesEmptyPGConn struct{}

func (servicesEmptyPGConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("no prepare") }
func (servicesEmptyPGConn) Close() error                        { return nil }
func (servicesEmptyPGConn) Begin() (driver.Tx, error)           { return servicesEmptyPGTx{}, nil }
func (servicesEmptyPGConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return servicesEmptyPGTx{}, nil
}
func (servicesEmptyPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (servicesEmptyPGConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "SELECT EXISTS") {
		return &servicesSingleBoolRows{val: false}, nil
	}
	return &servicesEmptyRows{}, nil
}

type servicesEmptyPGTx struct{}

func (servicesEmptyPGTx) Commit() error   { return nil }
func (servicesEmptyPGTx) Rollback() error { return nil }

type servicesEmptyRows struct{}

func (servicesEmptyRows) Columns() []string           { return []string{"col"} }
func (servicesEmptyRows) Close() error                { return nil }
func (servicesEmptyRows) Next(_ []driver.Value) error { return io.EOF }

type servicesSingleBoolRows struct {
	val  bool
	done bool
}

func (servicesSingleBoolRows) Columns() []string { return []string{"exists"} }
func (servicesSingleBoolRows) Close() error      { return nil }
func (r *servicesSingleBoolRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = r.val
	return nil
}

func newServicesParityLibrary(t *testing.T) http.Handler {
	t.Helper()
	db := sql.OpenDB(servicesEmptyPGConnector{})
	t.Cleanup(func() { _ = db.Close() })
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     servicesFakeGraph{},
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// TestServicesDifferentialParity proves byte-identical parity across all
// four Wave 1 services routes (#277, #278, #279, #281) against BOTH:
//  1. flag-OFF core relay to the same pinned coreserve mux
//  2. direct standalone coreserve mux
//
// covering 200, 400 invalid args, 404 unknown service, trailing-slash
// 404, /api/v1 aliases, and Accept: application/eshu.envelope+json.
func TestServicesDifferentialParity(t *testing.T) {
	t.Parallel()
	library := newServicesParityLibrary(t)
	upstream := newLingerServer(t, library)
	t.Cleanup(upstream.Close)

	onHandler := NewServer(upstream.URL, skeletonTestKey).
		WithServicesCompute(true).
		WithServicesLibrary(library).
		WithServicesGraphReady(true).
		WithServicesDBReady(true).
		Handler(DefaultV0Sunset)
	offHandler := NewServer(upstream.URL, skeletonTestKey).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		target     string
		accept     string
		wantStatus int
	}{
		{"endpoints 200 plain", "/api/v0/services/payments/api-surface/endpoints", "", http.StatusOK},
		{"endpoints 200 envelope", "/api/v0/services/payments/api-surface/endpoints", EnvelopeMIME, http.StatusOK},
		{"endpoints 400 bad limit", "/api/v0/services/payments/api-surface/endpoints?limit=0", EnvelopeMIME, http.StatusBadRequest},
		{"endpoints 404 unknown", "/api/v0/services/missing/api-surface/endpoints", "", http.StatusNotFound},
		{"endpoints v1 alias", "/api/v1/services/payments/api-surface/endpoints", EnvelopeMIME, http.StatusOK},
		{"context 200 plain", "/api/v0/services/payments/context", "", http.StatusOK},
		{"context 200 envelope", "/api/v0/services/payments/context", EnvelopeMIME, http.StatusOK},
		{"context 400 bad limit", "/api/v0/services/payments/context?downstream_read_limit=-1", EnvelopeMIME, http.StatusBadRequest},
		{"context 404 unknown", "/api/v0/services/missing/context", "", http.StatusNotFound},
		{"context v1 alias", "/api/v1/services/payments/context", "", http.StatusOK},
		{"downstream-consumers 200 plain", "/api/v0/services/payments/downstream-consumers", "", http.StatusOK},
		{"downstream-consumers 200 envelope", "/api/v0/services/payments/downstream-consumers", EnvelopeMIME, http.StatusOK},
		{"downstream-consumers 400 bad cursor", "/api/v0/services/payments/downstream-consumers?after_repository=only", EnvelopeMIME, http.StatusBadRequest},
		{"downstream-consumers 404 unknown", "/api/v0/services/missing/downstream-consumers", "", http.StatusNotFound},
		{"downstream-consumers v1 alias", "/api/v1/services/payments/downstream-consumers", EnvelopeMIME, http.StatusOK},
		{"story 200 plain", "/api/v0/services/payments/story", "", http.StatusOK},
		{"story 200 envelope", "/api/v0/services/payments/story", EnvelopeMIME, http.StatusOK},
		{"story 400 bad detail", "/api/v0/services/payments/story?evidence_detail=bogus", EnvelopeMIME, http.StatusBadRequest},
		{"story 404 unknown", "/api/v0/services/missing/story", "", http.StatusNotFound},
		{"story v1 alias", "/api/v1/services/payments/story", EnvelopeMIME, http.StatusOK},
		{"trailing slash 404", "/api/v0/services/payments/context/", "", http.StatusNotFound},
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

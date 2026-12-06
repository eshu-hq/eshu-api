// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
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
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
	"github.com/eshu-hq/eshu-api/internal/replatformingread"
)

type replatformingFakeConnector struct{}

func (replatformingFakeConnector) Connect(context.Context) (driver.Conn, error) {
	return replatformingFakeConn{}, nil
}

func (replatformingFakeConnector) Driver() driver.Driver { return replatformingFakeDriver{} }

type replatformingFakeDriver struct{}

func (replatformingFakeDriver) Open(string) (driver.Conn, error) { return replatformingFakeConn{}, nil }

type replatformingFakeConn struct{}

func (replatformingFakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (replatformingFakeConn) Close() error              { return nil }
func (replatformingFakeConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }
func (replatformingFakeConn) CheckNamedValue(*driver.NamedValue) error {
	return nil
}

func replatformingIsEmptyScopeArgs(args []driver.NamedValue) bool {
	for _, a := range args {
		if s, ok := a.Value.(string); ok && strings.Contains(s, "999999999999") {
			return true
		}
	}
	return false
}

func (replatformingFakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "FROM ingestion_scopes AS scope") {
		return &replatformingRows{
			cols: []string{"scope_id", "account_id", "region", "service", "finding_count"},
			rows: [][]driver.Value{
				{"aws:123456789012:us-east-1:s3", "123456789012", "us-east-1", "s3", int64(2)},
				{"aws:123456789012:us-west-2:ec2", "123456789012", "us-west-2", "ec2", int64(0)},
			},
		}, nil
	}
	empty := replatformingIsEmptyScopeArgs(args)
	if strings.Contains(query, "COUNT(*)") {
		count := int64(2)
		if empty {
			count = 0
		}
		return &replatformingRows{
			cols: []string{"count"},
			rows: [][]driver.Value{{count}},
		}, nil
	}
	var rows [][]driver.Value
	if !empty {
		obs := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
		rows = [][]driver.Value{
			{
				"fact-repl-1",
				"aws:123456789012:us-east-1:s3",
				"gen-east-1",
				"aws",
				obs,
				[]byte(`{"arn":"arn:aws:s3:::orders-bucket","candidate_kind":"s3_bucket","finding_kind":"unmanaged_cloud_resource","management_status":"cloud_only","confidence":0.95,"service_candidates":["orders"],"environment_candidates":["prod"],"recommended_action":"import"}`),
			},
			{
				"fact-repl-2",
				"aws:123456789012:us-east-1:s3",
				"gen-east-1",
				"aws",
				obs.Add(-time.Minute),
				[]byte(`{"arn":"arn:aws:s3:::shared-bucket","candidate_kind":"s3_bucket","finding_kind":"ambiguous_cloud_resource","management_status":"ambiguous","confidence":0.5,"service_candidates":["billing","checkout"],"environment_candidates":["prod"],"warning_flags":["security_sensitive_resource"],"recommended_action":"review"}`),
			},
		}
	}
	return &replatformingRows{
		cols: []string{"fact_id", "scope_id", "generation_id", "source_system", "observed_at", "payload"},
		rows: rows,
	}, nil
}

type replatformingRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *replatformingRows) Columns() []string { return r.cols }
func (r *replatformingRows) Close() error      { return nil }
func (r *replatformingRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func newReplatformingParityLibrary(t testing.TB) http.Handler {
	t.Helper()
	db := sql.OpenDB(codeflowread.WrapConnectorWithName(replatformingFakeConnector{}, replatformingread.ReadSpanName))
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

// TestReplatformingDifferentialParity proves byte-identical parity
// across all four W8a replatforming routes (#256, #435, #436, #437)
// against BOTH:
//  1. flag-OFF core relay to the same pinned PG-only coreserve mux
//  2. direct standalone PG-only coreserve mux
//
// covering 200, empty scope 200, 400 validation errors, trailing-slash
// 404, /api/v1 aliases, and Accept: application/eshu.envelope+json.
func TestReplatformingDifferentialParity(t *testing.T) {
	t.Parallel()
	library := newReplatformingParityLibrary(t)
	upstream := newLingerServer(t, library)
	t.Cleanup(upstream.Close)

	onHandler := NewServer(upstream.URL, skeletonTestKey).
		WithReplatformingCompute(true).
		WithReplatformingLibrary(library).
		WithReplatformingDBReady(true).
		Handler(DefaultV0Sunset)
	offHandler := NewServer(upstream.URL, skeletonTestKey).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		method     string
		target     string
		body       string
		accept     string
		wantStatus int
	}{
		{"selectors 200 plain", http.MethodGet, "/api/v0/replatforming/selectors?limit=50", "", "", http.StatusOK},
		{"selectors 200 envelope", http.MethodGet, "/api/v0/replatforming/selectors?limit=50", "", EnvelopeMIME, http.StatusOK},
		{"selectors 400 bad limit", http.MethodGet, "/api/v0/replatforming/selectors?limit=0", "", EnvelopeMIME, http.StatusBadRequest},
		{"selectors v1 alias", http.MethodGet, "/api/v1/replatforming/selectors?limit=25", "", EnvelopeMIME, http.StatusOK},
		{"selectors trailing slash 404", http.MethodGet, "/api/v0/replatforming/selectors/", "", "", http.StatusNotFound},

		{"ownership-packets 200 plain", http.MethodPost, "/api/v0/replatforming/ownership-packets", `{"account_id":"123456789012","limit":50}`, "", http.StatusOK},
		{"ownership-packets 200 envelope", http.MethodPost, "/api/v0/replatforming/ownership-packets", `{"account_id":"123456789012","limit":50}`, EnvelopeMIME, http.StatusOK},
		{"ownership-packets empty 200", http.MethodPost, "/api/v0/replatforming/ownership-packets", `{"account_id":"999999999999","limit":10}`, EnvelopeMIME, http.StatusOK},
		{"ownership-packets 400 missing scope", http.MethodPost, "/api/v0/replatforming/ownership-packets", `{}`, EnvelopeMIME, http.StatusBadRequest},
		{"ownership-packets v1 alias", http.MethodPost, "/api/v1/replatforming/ownership-packets", `{"account_id":"123456789012","limit":50}`, "", http.StatusOK},
		{"ownership-packets trailing slash 404", http.MethodPost, "/api/v0/replatforming/ownership-packets/", `{"account_id":"123456789012"}`, "", http.StatusNotFound},

		{"plans 200 plain", http.MethodPost, "/api/v0/replatforming/plans", `{"scope_kind":"account","account_id":"123456789012","limit":50}`, "", http.StatusOK},
		{"plans 200 envelope", http.MethodPost, "/api/v0/replatforming/plans", `{"scope_kind":"region","scope_id":"aws:123456789012:us-east-1:s3","region":"us-east-1","limit":50}`, EnvelopeMIME, http.StatusOK},
		{"plans 400 missing scope_kind", http.MethodPost, "/api/v0/replatforming/plans", `{"account_id":"123456789012"}`, EnvelopeMIME, http.StatusBadRequest},
		{"plans 400 bad scope_kind", http.MethodPost, "/api/v0/replatforming/plans", `{"scope_kind":"bogus","account_id":"123456789012"}`, EnvelopeMIME, http.StatusBadRequest},
		{"plans v1 alias", http.MethodPost, "/api/v1/replatforming/plans", `{"scope_kind":"account","account_id":"123456789012","limit":50}`, EnvelopeMIME, http.StatusOK},
		{"plans trailing slash 404", http.MethodPost, "/api/v0/replatforming/plans/", `{"scope_kind":"account","account_id":"123456789012"}`, "", http.StatusNotFound},

		{"rollups 200 plain", http.MethodPost, "/api/v0/replatforming/rollups", `{"account_id":"123456789012","limit":50}`, "", http.StatusOK},
		{"rollups 200 envelope", http.MethodPost, "/api/v0/replatforming/rollups", `{"account_id":"123456789012","limit":50}`, EnvelopeMIME, http.StatusOK},
		{"rollups empty 200", http.MethodPost, "/api/v0/replatforming/rollups", `{"account_id":"999999999999","limit":10}`, "", http.StatusOK},
		{"rollups 400 bad region", http.MethodPost, "/api/v0/replatforming/rollups", `{"account_id":"123456789012","region":"US_EAST"}`, EnvelopeMIME, http.StatusBadRequest},
		{"rollups v1 alias", http.MethodPost, "/api/v1/replatforming/rollups", `{"account_id":"123456789012","limit":50}`, EnvelopeMIME, http.StatusOK},
		{"rollups trailing slash 404", http.MethodPost, "/api/v0/replatforming/rollups/", `{"account_id":"123456789012"}`, "", http.StatusNotFound},
	}

	serve := func(h http.Handler, method, target, body, accept string) *httptest.ResponseRecorder {
		var rBody io.Reader
		if body != "" {
			rBody = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, target, rBody)
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOn := serve(onHandler, tc.method, tc.target, tc.body, tc.accept)
			gotOff := serve(offHandler, tc.method, tc.target, tc.body, tc.accept)
			if gotOn.Code != tc.wantStatus {
				t.Fatalf("ON status = %d, want %d; body=%s", gotOn.Code, tc.wantStatus, gotOn.Body.String())
			}
			if gotOn.Code != gotOff.Code || gotOn.Body.String() != gotOff.Body.String() {
				t.Fatalf("ON vs OFF mismatch:\nON (%d):  %s\nOFF (%d): %s", gotOn.Code, gotOn.Body.String(), gotOff.Code, gotOff.Body.String())
			}
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			gotDirect := serve(library, tc.method, directTarget, tc.body, tc.accept)
			if gotOn.Code != gotDirect.Code || gotOn.Body.String() != gotDirect.Body.String() {
				t.Fatalf("ON vs direct mismatch:\nON (%d):     %s\ndirect (%d): %s", gotOn.Code, gotOn.Body.String(), gotDirect.Code, gotDirect.Body.String())
			}
		})
	}
}

func TestReplatformingLocalTelemetryOutcomes(t *testing.T) {
	t.Parallel()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	run := func(name string, lib http.Handler, dbReady bool, budget time.Duration, wantStatus int, wantOutcome string) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var logs bytes.Buffer
			tel := NewTelemetry(slog.New(slog.NewTextHandler(&logs, nil)))
			srv := NewServer(upstream.URL, skeletonTestKey).
				WithTelemetry(tel).
				WithReplatformingCompute(true).
				WithReplatformingLibrary(lib).
				WithReplatformingDBReady(dbReady)
			if budget > 0 {
				srv.WithReplatformingRequestBudget(budget)
			}
			rec := httptest.NewRecorder()
			srv.Handler(DefaultV0Sunset).ServeHTTP(rec, authedRequest(http.MethodGet, replatformingSelectorsPath))
			if rec.Code != wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, wantStatus, rec.Body.String())
			}
			snap := tel.snapshot()
			if got := snap.dispatches["iac"][viaNative][wantOutcome]; got != 1 {
				t.Errorf("dispatches[iac][native][%s] = %d, want 1 (all=%v)", wantOutcome, got, snap.dispatches["iac"])
			}
			if got := snap.coreLatencies["iac"][viaNative].sum; got != 0 {
				t.Errorf("coreLatencies[iac][native].sum = %v, want 0", got)
			}
			out := logs.String()
			for _, want := range []string{"via=native", "outcome=" + wantOutcome, "core_latency_ms=0"} {
				if !strings.Contains(out, want) {
					t.Errorf("log missing %q:\n%s", want, out)
				}
			}
		})
	}

	okLib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"selectors":[]}`)
	})
	slowLib := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	run("local_ok", okLib, true, 0, http.StatusOK, outcomeLocalOK)
	run("local_503", okLib, false, 0, http.StatusServiceUnavailable, outcomeLocal503)
	run("local_retryable_503", slowLib, true, 15*time.Millisecond, http.StatusServiceUnavailable, outcomeLocalRetryable)
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

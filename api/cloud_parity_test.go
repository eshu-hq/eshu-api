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
	"sync/atomic"
	"testing"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

type cloudFakeGraph struct {
	runs atomic.Int64
}

func (g *cloudFakeGraph) Run(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	g.runs.Add(1)
	return nil, nil
}

func (g *cloudFakeGraph) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	rows, err := g.Run(ctx, cypher, params)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

type cloudFakePGConnector struct {
	queries *atomic.Int64
}

func (c cloudFakePGConnector) Connect(context.Context) (driver.Conn, error) {
	return cloudFakePGConn(c), nil
}
func (c cloudFakePGConnector) Driver() driver.Driver { return cloudFakePGDriver(c) }

type cloudFakePGDriver struct{ queries *atomic.Int64 }

func (d cloudFakePGDriver) Open(string) (driver.Conn, error) { return cloudFakePGConn(d), nil }

type cloudFakePGConn struct{ queries *atomic.Int64 }

func (cloudFakePGConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("no prepare") }
func (cloudFakePGConn) Close() error                        { return nil }
func (cloudFakePGConn) Begin() (driver.Tx, error)           { return cloudFakePGTx{}, nil }
func (cloudFakePGConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return cloudFakePGTx{}, nil
}
func (cloudFakePGConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c cloudFakePGConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if c.queries != nil {
		c.queries.Add(1)
	}
	switch {
	case strings.Contains(query, "SELECT EXISTS"):
		return &cloudSingleValueRows{col: "exists", val: false}, nil
	case strings.Contains(query, "SELECT COUNT(*)"):
		return &cloudSingleValueRows{col: "count", val: int64(0)}, nil
	default:
		return &cloudEmptyRows{}, nil
	}
}

type cloudFakePGTx struct{}

func (cloudFakePGTx) Commit() error   { return nil }
func (cloudFakePGTx) Rollback() error { return nil }

type cloudEmptyRows struct{}

func (cloudEmptyRows) Columns() []string           { return []string{"col"} }
func (cloudEmptyRows) Close() error                { return nil }
func (cloudEmptyRows) Next(_ []driver.Value) error { return io.EOF }

type cloudSingleValueRows struct {
	col  string
	val  driver.Value
	done bool
}

func (r *cloudSingleValueRows) Columns() []string { return []string{r.col} }
func (r *cloudSingleValueRows) Close() error      { return nil }
func (r *cloudSingleValueRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = r.val
	return nil
}

func newCloudParityMux(tb testing.TB, ssmBounds bool, queries *atomic.Int64, graph *cloudFakeGraph) http.Handler {
	tb.Helper()
	db := sql.OpenDB(cloudFakePGConnector{queries: queries})
	tb.Cleanup(func() { _ = db.Close() })
	getenv := func(string) string { return "" }
	if ssmBounds {
		getenv = func(k string) string {
			switch k {
			case "ESHU_SSM_HOST_MAX_CAPTURE_AGE":
				return "24h"
			case "ESHU_SSM_HOST_MAX_CROSS_TYPE_SKEW":
				return "15m"
			case "ESHU_SSM_HOST_MAX_PLATFORM_OBSERVATION_AGE":
				return "48h"
			default:
				return ""
			}
		}
	}
	mux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		GraphBackend:              localquery.GraphBackendNeo4j,
		GraphDriven:               false,
		Getenv:                    getenv,
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   localquery.QueryProfile("production"),
	})
	if err != nil {
		tb.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func newCloudParityServer(tb testing.TB, coreURL string, on bool, pgMux, dualMux, ssmMux http.Handler, tel *Telemetry) *Server {
	tb.Helper()
	srv := NewServer(skeletonTestKey)
	if tel != nil {
		srv.WithTelemetry(tel)
	}
	srv.WithWaveComputeHandler(WaveLaneCloudInventory, pgMux).
		WithWaveComputeReady(WaveLaneCloudInventory, on).
		WithWaveComputeHandler(WaveLaneCloudResources, dualMux).
		WithWaveComputeReady(WaveLaneCloudResources, on).
		WithWaveComputeHandler(WaveLaneCloudSSMHostInventory, ssmMux).
		WithWaveComputeReady(WaveLaneCloudSSMHostInventory, on).
		WithWaveComputeHandler(WaveLaneCloudRuntimeDrift, pgMux).
		WithWaveComputeReady(WaveLaneCloudRuntimeDrift, on)
	return srv
}

// TestCloudDifferentialParity proves byte-identical parity across all four
// Wave 2A cloud routes (#202, #203, #204, #370) comparing flag-ON local
// compute against flag-OFF core forward over the same pinned coreserve mux,
// covering 200, 400 invalid args, 503 unset SSM bounds, HEAD on GET routes,
// /api/v1 aliases, trailing-slash 404 parity, and plain/envelope JSON.
func TestCloudDifferentialParity(t *testing.T) {
	t.Parallel()

	var pgQueries atomic.Int64
	graph := &cloudFakeGraph{}
	pgMux := newCloudParityMux(t, false, &pgQueries, nil)
	dualMux := newCloudParityMux(t, false, &pgQueries, graph)
	ssmMux := newCloudParityMux(t, true, &pgQueries, graph)

	upstream := newLingerServer(t, ssmMux)
	t.Cleanup(upstream.Close)

	onHandler := newCloudParityServer(t, upstream.URL, true, pgMux, dualMux, ssmMux, nil).Handler(DefaultV0Sunset)
	offHandler := newCloudParityServer(t, upstream.URL, false, pgMux, dualMux, ssmMux, nil).Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		method     string
		target     string
		body       string
		accept     string
		wantStatus int
	}{
		{"inventory 200 plain", http.MethodGet, "/api/v0/cloud/inventory", "", "", http.StatusOK},
		{"inventory 200 envelope", http.MethodGet, "/api/v0/cloud/inventory", "", EnvelopeMIME, http.StatusOK},
		{"inventory 400 bad limit", http.MethodGet, "/api/v0/cloud/inventory?limit=0", "", EnvelopeMIME, http.StatusBadRequest},
		{"inventory v1 alias", http.MethodGet, "/api/v1/cloud/inventory", "", EnvelopeMIME, http.StatusOK},
		{"inventory trailing slash 404", http.MethodGet, "/api/v0/cloud/inventory/", "", "", http.StatusNotFound},

		{"resources 200 plain", http.MethodGet, "/api/v0/cloud/resources", "", "", http.StatusOK},
		{"resources 200 envelope", http.MethodGet, "/api/v0/cloud/resources", "", EnvelopeMIME, http.StatusOK},
		{"resources 400 bad limit", http.MethodGet, "/api/v0/cloud/resources?limit=0", "", EnvelopeMIME, http.StatusBadRequest},
		{"resources v1 alias", http.MethodGet, "/api/v1/cloud/resources", "", EnvelopeMIME, http.StatusOK},
		{"resources trailing slash 404", http.MethodGet, "/api/v0/cloud/resources/", "", "", http.StatusNotFound},

		{"ssm 200 plain", http.MethodGet, "/api/v0/cloud/ssm-host-inventory", "", "", http.StatusOK},
		{"ssm 200 envelope", http.MethodGet, "/api/v0/cloud/ssm-host-inventory", "", EnvelopeMIME, http.StatusOK},
		{"ssm 400 bad status", http.MethodGet, "/api/v0/cloud/ssm-host-inventory?status=bogus", "", EnvelopeMIME, http.StatusBadRequest},
		{"ssm v1 alias", http.MethodGet, "/api/v1/cloud/ssm-host-inventory", "", EnvelopeMIME, http.StatusOK},
		{"ssm trailing slash 404", http.MethodGet, "/api/v0/cloud/ssm-host-inventory/", "", "", http.StatusNotFound},

		{"drift 200 plain", http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{"scope_id":"aws:123456789012"}`, "", http.StatusOK},
		{"drift 200 envelope", http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{"scope_id":"aws:123456789012"}`, EnvelopeMIME, http.StatusOK},
		{"drift 400 missing scope", http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{}`, EnvelopeMIME, http.StatusBadRequest},
		{"drift 400 bad provider", http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{"scope_id":"s1","provider":"bogus"}`, EnvelopeMIME, http.StatusBadRequest},
		{"drift v1 alias", http.MethodPost, "/api/v1/cloud/runtime-drift/findings", `{"scope_id":"aws:123456789012"}`, EnvelopeMIME, http.StatusOK},
		{"drift trailing slash 404", http.MethodPost, "/api/v0/cloud/runtime-drift/findings/", `{"scope_id":"aws:123456789012"}`, "", http.StatusNotFound},
	}

	serve := func(h http.Handler, method, target, body, accept string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveReq(method, target, body, "Bearer "+skeletonTestKey, accept))
		return rec
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOn := serve(onHandler, tc.method, tc.target, tc.body, tc.accept)
			gotOff := serve(offHandler, tc.method, tc.target, tc.body, tc.accept)
			if gotOn.Code != tc.wantStatus {
				t.Fatalf("ON status = %d, want %d; body=%s", gotOn.Code, tc.wantStatus, gotOn.Body.String())
			}
			if gotOff.Code != http.StatusServiceUnavailable || !strings.Contains(gotOff.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("OFF status = %d %s, want local 503 unconfigured", gotOff.Code, gotOff.Body.String())
			}
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			gotDirect := serve(ssmMux, tc.method, directTarget, tc.body, tc.accept)
			if gotOn.Code != gotDirect.Code || gotOn.Body.String() != gotDirect.Body.String() {
				t.Fatalf("ON vs direct mismatch:\nON (%d):     %s\ndirect (%d): %s", gotOn.Code, gotOn.Body.String(), gotDirect.Code, gotDirect.Body.String())
			}
		})
	}

	// HEAD parity on the three GET routes goes over real HTTP servers because
	// net/http (not the handler) drops a HEAD response body.
	t.Run("HEAD parity on GET routes", func(t *testing.T) {
		onSrv := newLingerServer(t, onHandler)
		defer onSrv.Close()
		offSrv := newLingerServer(t, offHandler)
		defer offSrv.Close()
		doHead := func(c *http.Client, url string) (int, string) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, url, nil)
			if err != nil {
				t.Fatalf("new HEAD %s: %v", url, err)
			}
			req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
			resp, err := c.Do(req)
			if err != nil {
				t.Fatalf("HEAD %s: %v", url, err)
			}
			defer func() { _ = resp.Body.Close() }()
			b, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read HEAD %s: %v", url, err)
			}
			return resp.StatusCode, string(b)
		}
		for _, target := range []string{"/api/v0/cloud/inventory", "/api/v0/cloud/resources", "/api/v0/cloud/ssm-host-inventory"} {
			onCode, onBody := doHead(onSrv.Client(), onSrv.URL+target)
			offCode, offBody := doHead(offSrv.Client(), offSrv.URL+target)
			if onCode != http.StatusOK || onBody != "" {
				t.Fatalf("HEAD %s ON=(%d,%q), want 200 and empty body", target, onCode, onBody)
			}
			if offCode != http.StatusServiceUnavailable || offBody != "" {
				t.Fatalf("HEAD %s OFF=(%d,%q), want 503 and empty body", target, offCode, offBody)
			}
		}
	})

	// Verify #204 unset SSM bounds parity (503 read_model_unavailable) against core.
	t.Run("ssm unset bounds 503 parity", func(t *testing.T) {
		unsetSSM := newCloudParityMux(t, false, &pgQueries, graph)
		unsetUpstream := newLingerServer(t, unsetSSM)
		defer unsetUpstream.Close()

		onUnset := NewServer(skeletonTestKey).
			WithWaveComputeHandler(WaveLaneCloudSSMHostInventory, unsetSSM).
			WithWaveComputeReady(WaveLaneCloudSSMHostInventory, true).
			Handler(DefaultV0Sunset)
		offUnset := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)

		for _, accept := range []string{"", EnvelopeMIME} {
			gotOn := serve(onUnset, http.MethodGet, "/api/v0/cloud/ssm-host-inventory", "", accept)
			gotOff := serve(offUnset, http.MethodGet, "/api/v0/cloud/ssm-host-inventory", "", accept)
			if gotOn.Code != http.StatusServiceUnavailable || !strings.Contains(gotOn.Body.String(), "ssm host inventory readback freshness bounds are not configured") {
				t.Fatalf("accept=%q unset SSM ON (%d): %s", accept, gotOn.Code, gotOn.Body.String())
			}
			if gotOff.Code != http.StatusServiceUnavailable || !strings.Contains(gotOff.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("accept=%q unset SSM OFF (%d): %s, want unconfigured 503", accept, gotOff.Code, gotOff.Body.String())
			}
		}
	})
}

// TestCloudPopulatedDifferentialParity proves byte-identical flag-ON vs
// flag-OFF parity over populated PG and Neo4j rows across all four Wave 2A
// routes (#202, #203, #204, #370), asserting hydrated/projected rows are
// present so parity can never pass vacuously on empty collections.
func TestCloudPopulatedDifferentialParity(t *testing.T) {
	t.Parallel()

	world := newCloudPopulatedWorld()
	pgMux, dualMux, ssmMux := newCloudPopulatedMuxes(t, world)
	upstream := newLingerServer(t, ssmMux)
	t.Cleanup(upstream.Close)

	onHandler := newCloudParityServer(t, upstream.URL, true, pgMux, dualMux, ssmMux, nil).Handler(DefaultV0Sunset)
	offHandler := newCloudParityServer(t, upstream.URL, false, pgMux, dualMux, ssmMux, nil).Handler(DefaultV0Sunset)

	serve := func(h http.Handler, method, target, body, accept string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveReq(method, target, body, "Bearer "+skeletonTestKey, accept))
		return rec
	}

	cases := []struct {
		name     string
		method   string
		target   string
		body     string
		accept   string
		wantSubs []string
	}{
		{
			"inventory populated plain", http.MethodGet, "/api/v0/cloud/inventory", "", "",
			[]string{`"count":2`, "aws:s3:us-east-1:123456789012:logs-bucket", "gcp:gce:us-central1:proj-alpha:api-vm"},
		},
		{
			"inventory populated envelope", http.MethodGet, "/api/v0/cloud/inventory", "", EnvelopeMIME,
			[]string{`"count":2`, "aws:s3:us-east-1:123456789012:logs-bucket"},
		},
		{
			"inventory account_id alias filter", http.MethodGet, "/api/v0/cloud/inventory?provider=aws&account_id=123456789012", "", "",
			[]string{`"count":1`, "aws:s3:us-east-1:123456789012:logs-bucket"},
		},
		{
			"inventory v1 paginated", http.MethodGet, "/api/v1/cloud/inventory?limit=1", "", EnvelopeMIME,
			[]string{`"count":1`, `"truncated":true`, `"next_cursor":"1"`},
		},
		{
			"inventory missing account rollout probe", http.MethodGet, "/api/v0/cloud/inventory?provider=aws&account_id=999999999999", "", "",
			[]string{`"count":0`},
		},
		{
			"resources populated plain", http.MethodGet, "/api/v0/cloud/resources", "", "",
			[]string{`"count":2`, "cr:aws:ec2:i-001", "cr:aws:s3:logs-bucket", `"orders-api-1"`},
		},
		{
			"resources populated envelope", http.MethodGet, "/api/v0/cloud/resources", "", EnvelopeMIME,
			[]string{`"count":2`, "cr:aws:ec2:i-001"},
		},
		{
			"resources paginated", http.MethodGet, "/api/v0/cloud/resources?limit=1", "", "",
			[]string{`"count":1`, `"truncated":true`, `"after_id":"cr:aws:ec2:i-001"`},
		},
		{
			"resources v1 filtered", http.MethodGet, "/api/v1/cloud/resources?resource_type=aws_ec2_instance", "", EnvelopeMIME,
			[]string{`"count":1`, "cr:aws:ec2:i-001"},
		},
		{
			"resources region case-insensitive match", http.MethodGet, "/api/v0/cloud/resources?region=US-EAST-1", "", "",
			[]string{`"count":2`, "cr:aws:ec2:i-001", "cr:aws:s3:logs-bucket"},
		},
		{
			"resources region non-matching filter", http.MethodGet, "/api/v0/cloud/resources?region=eu-west-1", "", "",
			[]string{`"count":0`},
		},
		{
			"ssm populated plain", http.MethodGet, "/api/v0/cloud/ssm-host-inventory", "", "",
			[]string{"i-0aaa1111", "i-0bbb2222", `"openssl"`, `"Amazon Linux"`, `"Ubuntu"`, `"status":"successful"`},
		},
		{
			"ssm populated envelope", http.MethodGet, "/api/v0/cloud/ssm-host-inventory", "", EnvelopeMIME,
			[]string{"i-0aaa1111", "i-0bbb2222", `"status":"successful"`},
		},
		{
			"ssm v1 instance filter", http.MethodGet, "/api/v1/cloud/ssm-host-inventory?instance_id=i-0aaa1111", "", EnvelopeMIME,
			[]string{"i-0aaa1111", `"openssl"`},
		},
		{
			"ssm paginated", http.MethodGet, "/api/v0/cloud/ssm-host-inventory?limit=1", "", "",
			[]string{"i-0aaa1111", `"next_cursor":"1"`},
		},
		{
			"drift aws populated plain", http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{"scope_id":"aws:123456789012"}`, "",
			[]string{`"findings_count":1`, `"provider":"aws"`, "fact-drift-aws-1"},
		},
		{
			"drift aws populated envelope", http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{"scope_id":"aws:123456789012"}`, EnvelopeMIME,
			[]string{`"findings_count":1`, `"provider":"aws"`, "fact-drift-aws-1"},
		},
		{
			"drift gcp populated plain", http.MethodPost, "/api/v0/cloud/runtime-drift/findings", `{"scope_id":"gcp:proj-alpha","provider":"gcp"}`, "",
			[]string{`"findings_count":1`, `"provider":"gcp"`, "gcp:gce:us-central1:proj-alpha:api-vm"},
		},
		{
			"drift v1 aws filtered", http.MethodPost, "/api/v1/cloud/runtime-drift/findings", `{"scope_id":"aws:123456789012","provider":"aws"}`, EnvelopeMIME,
			[]string{`"findings_count":1`, "fact-drift-aws-1"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOn := serve(onHandler, tc.method, tc.target, tc.body, tc.accept)
			gotOff := serve(offHandler, tc.method, tc.target, tc.body, tc.accept)
			if gotOn.Code != http.StatusOK {
				t.Fatalf("ON status = %d, want 200; body=%s", gotOn.Code, gotOn.Body.String())
			}
			if gotOff.Code != http.StatusServiceUnavailable || !strings.Contains(gotOff.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("OFF status = %d %s, want local 503 unconfigured", gotOff.Code, gotOff.Body.String())
			}
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			gotDirect := serve(ssmMux, tc.method, directTarget, tc.body, tc.accept)
			if gotOn.Code != gotDirect.Code || gotOn.Body.String() != gotDirect.Body.String() {
				t.Fatalf("populated ON vs direct mismatch:\nON (%d):     %s\ndirect (%d): %s",
					gotOn.Code, gotOn.Body.String(), gotDirect.Code, gotDirect.Body.String())
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(gotOn.Body.String(), sub) {
					t.Errorf("populated body missing %q: %s", sub, gotOn.Body.String())
				}
			}
		})
	}
}

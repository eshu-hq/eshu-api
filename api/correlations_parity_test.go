// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	corrK8sPath = "/api/v0/kubernetes/correlations"
	corrObsPath = "/api/v0/observability/coverage/correlations"
)

type corrParityFact struct {
	id      string
	kind    string
	scopeID string
	payload map[string]any
}

type corrScriptedWorld struct {
	facts []corrParityFact
	err   error
	reads atomic.Int64
}

func newCorrScriptedWorld() *corrScriptedWorld {
	return &corrScriptedWorld{
		facts: []corrParityFact{
			{
				id: "k8s-001", kind: "reducer_kubernetes_correlation", scopeID: "scope-1",
				payload: map[string]any{
					"cluster_id": "cluster-a", "workload_object_id": "wl-1", "namespace": "payments",
					"workload_name": "payments-api", "image_ref": "ghcr.io/eshu/payments:v1",
					"source_digest": "sha256:111", "outcome": "exact", "drift_kind": "none",
					"provenance_only": false, "evidence_fact_ids": []string{"ev-1"},
				},
			},
			{
				id: "k8s-002", kind: "reducer_kubernetes_correlation", scopeID: "scope-1",
				payload: map[string]any{
					"cluster_id": "cluster-a", "workload_object_id": "wl-2", "namespace": "billing",
					"workload_name": "billing-worker", "image_ref": "ghcr.io/eshu/billing:v2",
					"source_digest": "sha256:222", "outcome": "derived", "drift_kind": "tag_drift",
					"provenance_only": true, "evidence_fact_ids": []string{"ev-2"},
				},
			},
			{
				id: "obs-001", kind: "reducer_observability_coverage_correlation", scopeID: "scope-1",
				payload: map[string]any{
					"provider": "aws_cloudwatch", "coverage_signal": "alarm",
					"observability_object_ref": "alarm:pay-5xx", "target_uid": "arn:svc/pay",
					"target_service_ref": "svc:pay", "outcome": "exact", "coverage_status": "covered",
					"source_class": "cloudwatch_alarm", "source_classes": []string{"cloudwatch_alarm", "slo"},
					"resource_class": "ecs_service", "provenance_only": false,
				},
			},
			{
				id: "obs-002", kind: "reducer_observability_coverage_correlation", scopeID: "scope-1",
				payload: map[string]any{
					"provider": "aws_cloudwatch", "coverage_signal": "dashboard",
					"observability_object_ref": "dash:bill", "target_uid": "arn:svc/bill",
					"target_service_ref": "svc:bill", "outcome": "unresolved", "coverage_status": "gap",
					"source_class": "cloudwatch_dashboard", "source_classes": []string{"cloudwatch_dashboard"},
					"resource_class": "ecs_service", "provenance_only": true,
				},
			},
		},
	}
}

type corrDriver struct{ w *corrScriptedWorld }

func (d corrDriver) Open(string) (driver.Conn, error)             { return corrConn(d), nil }
func (d corrDriver) Connect(context.Context) (driver.Conn, error) { return corrConn(d), nil }
func (d corrDriver) Driver() driver.Driver                        { return d }

type corrConn struct{ w *corrScriptedWorld }

func (corrConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (corrConn) Close() error                             { return nil }
func (corrConn) Begin() (driver.Tx, error)                { return nil, errors.New("no tx") }
func (corrConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func waveCorrArgStr(args []driver.NamedValue, i int) string {
	if i >= len(args) {
		return ""
	}
	s, _ := args[i].Value.(string)
	return s
}

func waveCorrArgInt(args []driver.NamedValue, i int) int {
	if i >= len(args) {
		return 0
	}
	if n, ok := args[i].Value.(int64); ok {
		return int(n)
	}
	return 0
}

func (c corrConn) QueryContext(_ context.Context, _ string, args []driver.NamedValue) (driver.Rows, error) {
	c.w.reads.Add(1)
	if c.w.err != nil {
		return nil, c.w.err
	}
	kind := waveCorrArgStr(args, 0)
	scopeID := waveCorrArgStr(args, 1)
	var out [][]driver.Value
	switch kind {
	case "reducer_kubernetes_correlation":
		after, limit := waveCorrArgStr(args, 9), waveCorrArgInt(args, 10)
		for _, f := range c.w.facts {
			if f.kind != kind || (scopeID != "" && f.scopeID != scopeID) || (after != "" && f.id <= after) {
				continue
			}
			if !corrMatches(f.payload, map[string]string{
				"cluster_id": waveCorrArgStr(args, 2), "workload_object_id": waveCorrArgStr(args, 3),
				"namespace": waveCorrArgStr(args, 4), "image_ref": waveCorrArgStr(args, 5),
				"source_digest": waveCorrArgStr(args, 6), "outcome": waveCorrArgStr(args, 7),
				"drift_kind": waveCorrArgStr(args, 8),
			}) {
				continue
			}
			raw, _ := json.Marshal(f.payload)
			out = append(out, []driver.Value{f.id, raw})
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	case "reducer_observability_coverage_correlation":
		after, limit := waveCorrArgStr(args, 11), waveCorrArgInt(args, 12)
		sourceClass := waveCorrArgStr(args, 9)
		for _, f := range c.w.facts {
			if f.kind != kind || (scopeID != "" && f.scopeID != scopeID) || (after != "" && f.id <= after) {
				continue
			}
			if !corrMatches(f.payload, map[string]string{
				"provider": waveCorrArgStr(args, 2), "coverage_signal": waveCorrArgStr(args, 3),
				"observability_object_ref": waveCorrArgStr(args, 4), "target_uid": waveCorrArgStr(args, 5),
				"target_service_ref": waveCorrArgStr(args, 6), "outcome": waveCorrArgStr(args, 7),
				"coverage_status": waveCorrArgStr(args, 8), "resource_class": waveCorrArgStr(args, 10),
			}) {
				continue
			}
			if sourceClass != "" && !corrMatchesSourceClass(f.payload, sourceClass) {
				continue
			}
			raw, _ := json.Marshal(f.payload)
			out = append(out, []driver.Value{f.id, raw})
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return &corrRows{rows: out}, nil
}

func corrMatches(payload map[string]any, filters map[string]string) bool {
	for k, want := range filters {
		if want == "" {
			continue
		}
		if got, _ := payload[k].(string); got != want {
			return false
		}
	}
	return true
}

func corrMatchesSourceClass(payload map[string]any, want string) bool {
	if got, _ := payload["source_class"].(string); got == want {
		return true
	}
	if list, ok := payload["source_classes"].([]string); ok {
		for _, item := range list {
			if item == want {
				return true
			}
		}
	}
	return false
}

type corrRows struct {
	rows [][]driver.Value
	next int
}

func (*corrRows) Columns() []string { return []string{"fact_id", "payload"} }
func (*corrRows) Close() error      { return nil }
func (r *corrRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}

func corrLibraryMux(tb testing.TB, w *corrScriptedWorld) http.Handler {
	tb.Helper()
	db := sql.OpenDB(corrDriver{w: w})
	tb.Cleanup(func() { _ = db.Close() })
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
		Getenv:                    func(string) string { return "" },
	})
	if err != nil {
		tb.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func corrServe(h http.Handler, target, auth, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCorrelationsParityAndStoreErrors(t *testing.T) {
	t.Parallel()
	w := newCorrScriptedWorld()
	lib := corrLibraryMux(t, w)
	core, coreHits := newTripwireCore(t, http.StatusAccepted, `{"relayed":true}`)

	srv := NewServer(core.URL, skeletonTestKey).
		WithKubernetesCompute(true).WithKubernetesHandler(lib).WithKubernetesReady(true).
		WithObservabilityCompute(true).WithObservabilityHandler(lib).WithObservabilityReady(true)
	counter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	cases := []struct {
		name      string
		target    string
		refTarget string
		accept    string
		status    int
		wants     []string
	}{
		{"k8s all", corrK8sPath + "?cluster_id=cluster-a&limit=10", corrK8sPath + "?cluster_id=cluster-a&limit=10", "", 200, []string{`"count":2`, `"k8s-001"`, `"k8s-002"`}},
		{"k8s envelope", corrK8sPath + "?cluster_id=cluster-a&limit=10", corrK8sPath + "?cluster_id=cluster-a&limit=10", EnvelopeMIME, 200, []string{`"data"`, `"truth"`}},
		{"k8s filter", corrK8sPath + "?cluster_id=cluster-a&namespace=billing&limit=10", corrK8sPath + "?cluster_id=cluster-a&namespace=billing&limit=10", "", 200, []string{`"count":1`, `"k8s-002"`}},
		{"k8s page 1", corrK8sPath + "?cluster_id=cluster-a&limit=1", corrK8sPath + "?cluster_id=cluster-a&limit=1", "", 200, []string{`"truncated":true`, `"after_correlation_id":"k8s-001"`}},
		{"k8s page 2", corrK8sPath + "?cluster_id=cluster-a&limit=1&after_correlation_id=k8s-001", corrK8sPath + "?cluster_id=cluster-a&limit=1&after_correlation_id=k8s-001", "", 200, []string{`"truncated":false`, `"k8s-002"`}},
		{"k8s empty", corrK8sPath + "?cluster_id=unknown&limit=10", corrK8sPath + "?cluster_id=unknown&limit=10", "", 200, []string{`"count":0`, `"correlations":[]`}},
		{"k8s v1 alias", "/api/v1/kubernetes/correlations?cluster_id=cluster-a&limit=10", corrK8sPath + "?cluster_id=cluster-a&limit=10", "", 200, []string{`"count":2`}},
		{"k8s missing anchor 400", corrK8sPath + "?limit=10", corrK8sPath + "?limit=10", "", 400, []string{"is required"}},
		{"k8s missing limit 400", corrK8sPath + "?cluster_id=cluster-a", corrK8sPath + "?cluster_id=cluster-a", "", 400, []string{"limit is required"}},
		{"k8s over limit 400", corrK8sPath + "?cluster_id=cluster-a&limit=201", corrK8sPath + "?cluster_id=cluster-a&limit=201", "", 400, []string{"between 1 and 200"}},
		{"obs all", corrObsPath + "?provider=aws_cloudwatch&limit=10", corrObsPath + "?provider=aws_cloudwatch&limit=10", "", 200, []string{`"count":2`, `"obs-001"`, `"obs-002"`}},
		{"obs envelope", corrObsPath + "?provider=aws_cloudwatch&limit=10", corrObsPath + "?provider=aws_cloudwatch&limit=10", EnvelopeMIME, 200, []string{`"data"`, `"truth"`}},
		{"obs source_class array", corrObsPath + "?provider=aws_cloudwatch&source_class=slo&limit=10", corrObsPath + "?provider=aws_cloudwatch&source_class=slo&limit=10", "", 200, []string{`"count":1`, `"obs-001"`}},
		{"obs page 1", corrObsPath + "?provider=aws_cloudwatch&limit=1", corrObsPath + "?provider=aws_cloudwatch&limit=1", "", 200, []string{`"truncated":true`, `"after_correlation_id":"obs-001"`}},
		{"obs page 2", corrObsPath + "?provider=aws_cloudwatch&limit=1&after_correlation_id=obs-001", corrObsPath + "?provider=aws_cloudwatch&limit=1&after_correlation_id=obs-001", "", 200, []string{`"truncated":false`, `"obs-002"`}},
		{"obs empty", corrObsPath + "?provider=unknown&limit=10", corrObsPath + "?provider=unknown&limit=10", "", 200, []string{`"count":0`, `"correlations":[]`}},
		{"obs v1 alias", "/api/v1/observability/coverage/correlations?provider=aws_cloudwatch&limit=10", corrObsPath + "?provider=aws_cloudwatch&limit=10", "", 200, []string{`"count":2`}},
		{"obs missing anchor 400", corrObsPath + "?limit=10", corrObsPath + "?limit=10", "", 400, []string{"is required"}},
		{"obs missing limit 400", corrObsPath + "?provider=aws_cloudwatch", corrObsPath + "?provider=aws_cloudwatch", "", 400, []string{"limit is required"}},
	}

	for _, tc := range cases {
		got := corrServe(h, tc.target, "Bearer "+skeletonTestKey, tc.accept)
		want := corrServe(lib, tc.refTarget, "Bearer "+skeletonTestKey, tc.accept)
		if got.Code != tc.status || got.Code != want.Code {
			t.Fatalf("%s: status got=%d want=%d (expected %d) body=%s", tc.name, got.Code, want.Code, tc.status, got.Body.String())
		}
		if got.Body.String() != want.Body.String() {
			t.Fatalf("%s: body mismatch\ngot:  %s\nwant: %s", tc.name, got.Body.String(), want.Body.String())
		}
		for _, sub := range tc.wants {
			if !strings.Contains(got.Body.String(), sub) {
				t.Errorf("%s: missing %q in %s", tc.name, sub, got.Body.String())
			}
		}
	}

	// Store error returns fixed 500 without leaking backend marker.
	errWorld := newCorrScriptedWorld()
	errWorld.err = errors.New("corr-backend-secret-marker")
	errLib := corrLibraryMux(t, errWorld)
	errSrv := NewServer(core.URL, skeletonTestKey).
		WithKubernetesCompute(true).WithKubernetesHandler(errLib).
		WithObservabilityCompute(true).WithObservabilityHandler(errLib)
	errH := errSrv.Handler(DefaultV0Sunset)
	for _, target := range []string{corrK8sPath + "?cluster_id=cluster-a&limit=5", corrObsPath + "?provider=aws_cloudwatch&limit=5"} {
		got := corrServe(errH, target, "Bearer "+skeletonTestKey, "")
		want := corrServe(errLib, target, "Bearer "+skeletonTestKey, "")
		if got.Code != http.StatusInternalServerError || got.Body.String() != want.Body.String() || strings.Contains(got.Body.String(), "corr-backend-secret-marker") {
			t.Fatalf("store error %s: got=%d %q want=%d %q", target, got.Code, got.Body.String(), want.Code, want.Body.String())
		}
	}

	counter.AssertZero(t, "correlations parity")
	if coreHits.Load() != 0 {
		t.Fatalf("coreHits = %d, want 0", coreHits.Load())
	}
}

func TestCorrelationsDenialShapesAndZeroCoreTripwire(t *testing.T) {
	// Not parallel: swaps http.DefaultTransport as a zero-egress tripwire.
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	w := newCorrScriptedWorld()
	lib := corrLibraryMux(t, w)
	core, coreHits := newTripwireCore(t, http.StatusAccepted, `{"relayed":true}`)

	srv := NewServer(core.URL, skeletonTestKey).
		WithKubernetesCompute(true).WithKubernetesHandler(lib).WithKubernetesReady(true).
		WithObservabilityCompute(true).WithObservabilityHandler(lib).WithObservabilityReady(true)
	counter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	for _, tc := range []struct {
		lane  WaveComputeLane
		path  string
		query string
	}{
		{WaveLaneKubernetes, corrK8sPath, "?cluster_id=cluster-a&limit=10"},
		{WaveLaneObservability, corrObsPath, "?provider=aws_cloudwatch&limit=10"},
	} {
		// Happy path hits local store, zero core/default-transport calls.
		okRec := corrServe(h, tc.path+tc.query, "Bearer "+skeletonTestKey, "")
		if okRec.Code != http.StatusOK {
			t.Fatalf("%s local 200 = %d %s", tc.lane, okRec.Code, okRec.Body.String())
		}
		// 400 invalid params.
		badRec := corrServe(h, tc.path+"?limit=10", "Bearer "+skeletonTestKey, "")
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("%s missing anchor = %d, want 400", tc.lane, badRec.Code)
		}
		// 401 keyless and junk cookie.
		for _, auth := range []string{""} {
			uRec := corrServe(h, tc.path+tc.query, auth, "")
			if uRec.Code != http.StatusUnauthorized {
				t.Fatalf("%s keyless = %d, want 401", tc.lane, uRec.Code)
			}
		}
		junkReq := httptest.NewRequest(http.MethodGet, tc.path+tc.query, nil)
		junkReq.Header.Set("Cookie", "junk=1")
		junkRec := httptest.NewRecorder()
		h.ServeHTTP(junkRec, junkReq)
		if junkRec.Code != http.StatusUnauthorized {
			t.Fatalf("%s junk cookie = %d, want 401", tc.lane, junkRec.Code)
		}
		// 403 family authorizer deny.
		denyRec := httptest.NewRecorder()
		srv.serveWaveComputeLocalAs(denyRec, httptest.NewRequest(http.MethodGet, tc.path+tc.query, nil), false, mustWaveComputeLaneIndex(tc.lane), authorizeW8bNarrowSharedKey, w8bNarrowFamilyDenyMessage)
		if denyRec.Code != http.StatusForbidden || !strings.Contains(denyRec.Body.String(), w8bNarrowFamilyDenyMessage) {
			t.Fatalf("%s 403 = %d %s", tc.lane, denyRec.Code, denyRec.Body.String())
		}
		// 503 unready fails closed locally.
		srv.WithWaveComputeReady(tc.lane, false)
		u503 := corrServe(h, tc.path+tc.query, "Bearer "+skeletonTestKey, "")
		if u503.Code != http.StatusServiceUnavailable || !strings.Contains(u503.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("%s unready 503 = %d %s", tc.lane, u503.Code, u503.Body.String())
		}
		srv.WithWaveComputeReady(tc.lane, true)
		// 503 budget timeout.
		slowSrv := NewServer(core.URL, skeletonTestKey).
			WithWaveCompute(tc.lane, true).
			WithWaveComputeRequestBudget(tc.lane, 15*time.Millisecond).
			WithWaveComputeHandler(tc.lane, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
		tRec := corrServe(slowSrv.Handler(DefaultV0Sunset), tc.path+tc.query, "Bearer "+skeletonTestKey, "")
		if tRec.Code != http.StatusServiceUnavailable || tRec.Header().Get("Retry-After") != "1" || !strings.Contains(tRec.Body.String(), `"reason":"timeout"`) {
			t.Fatalf("%s timeout 503 = %d Retry-After=%q %s", tc.lane, tRec.Code, tRec.Header().Get("Retry-After"), tRec.Body.String())
		}
	}

	counter.AssertZero(t, "correlations denials and local serves")
	if coreHits.Load() != 0 {
		t.Fatalf("coreHits = %d, want 0", coreHits.Load())
	}
	if tripwire.calls.Load() != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", tripwire.calls.Load())
	}
	if w.reads.Load() < 2 {
		t.Fatalf("local store reads = %d, want >= 2", w.reads.Load())
	}
}

func BenchmarkKubernetesCorrelationsLocal(b *testing.B) {
	w := newCorrScriptedWorld()
	lib := corrLibraryMux(b, w)
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithKubernetesCompute(true).WithKubernetesHandler(lib).WithKubernetesReady(true)
	h := srv.Handler(DefaultV0Sunset)
	target := corrK8sPath + "?cluster_id=cluster-a&limit=10"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rec := corrServe(h, target, "Bearer "+skeletonTestKey, "")
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

func BenchmarkObservabilityCorrelationsLocal(b *testing.B) {
	w := newCorrScriptedWorld()
	lib := corrLibraryMux(b, w)
	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithObservabilityCompute(true).WithObservabilityHandler(lib).WithObservabilityReady(true)
	h := srv.Handler(DefaultV0Sunset)
	target := corrObsPath + "?provider=aws_cloudwatch&limit=10"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rec := corrServe(h, target, "Bearer "+skeletonTestKey, "")
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

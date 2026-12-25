// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package infra

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestGetRepositoryDeployedInfrastructureEnforcesScopedGrants(t *testing.T) {
	t.Parallel()

	t.Run("empty grant fails closed with zero backend reads", func(t *testing.T) {
		t.Parallel()
		graph := newDefaultDeployedInfraGraph()
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-payments/deployed-infrastructure", nil)
		req = req.WithContext(auth.ContextWithAuthContext(req.Context(), auth.AuthContext{
			Mode:                 auth.AuthModeScoped,
			AllowedRepositoryIDs: []string{},
		}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404; body=%s", w.Code, w.Body.String())
		}
		if got := graph.callCount(); got != 0 {
			t.Fatalf("backend calls = %d, want 0 for empty grant", got)
		}
	})

	t.Run("ungranted repo returns 404", func(t *testing.T) {
		t.Parallel()
		graph := newDefaultDeployedInfraGraph()
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-payments/deployed-infrastructure", nil)
		req = req.WithContext(auth.ContextWithAuthContext(req.Context(), auth.AuthContext{
			Mode:                 auth.AuthModeScoped,
			AllowedRepositoryIDs: []string{"repo-other"},
		}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404; body=%s", w.Code, w.Body.String())
		}
	})

	t.Run("cross-tenant shared image consumer excluded for scoped caller", func(t *testing.T) {
		t.Parallel()
		graph := newDefaultDeployedInfraGraph()
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-payments/deployed-infrastructure", nil)
		req = req.WithContext(auth.ContextWithAuthContext(req.Context(), auth.AuthContext{
			Mode:                 auth.AuthModeScoped,
			AllowedRepositoryIDs: []string{"repo-payments"},
		}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "cr-secret") || strings.Contains(w.Body.String(), "repo-secret") {
			t.Fatalf("leaked cross-tenant node/repo to scoped caller: %s", w.Body.String())
		}
	})
}

func TestGetRepositoryDeployedInfrastructureUnsupportedProfileReturns501(t *testing.T) {
	t.Parallel()

	graph := newDefaultDeployedInfraGraph()
	h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalLightweight}
	mux := http.NewServeMux()
	h.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-payments/deployed-infrastructure", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501; body=%s", w.Code, w.Body.String())
	}
	if got := graph.callCount(); got != 0 {
		t.Fatalf("backend calls = %d, want 0 when capability unsupported", got)
	}
}

func TestGetRepositoryDeployedInfrastructureRecordsTelemetry(t *testing.T) {
	spanRecorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spanRecorder))
	prevTP := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(prevTP)

	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	prevMP := otel.GetMeterProvider()
	otel.SetMeterProvider(mp)
	defer otel.SetMeterProvider(prevMP)

	resetTelemetryInstrumentsForTest()

	h := &Handler{
		Neo4j:   newDefaultDeployedInfraGraph(),
		Profile: querycontract.ProfileLocalAuthoritative,
	}
	mux := http.NewServeMux()
	h.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-payments/deployed-infrastructure", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	reqBad := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-payments/deployed-infrastructure?limit=999", nil)
	wBad := httptest.NewRecorder()
	mux.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("bad status = %d, want 400", wBad.Code)
	}

	ended := spanRecorder.Ended()
	if len(ended) == 0 || ended[0].Name() != telemetry.SpanQueryRepositoryDeployedInfrastructure {
		t.Fatalf("ended spans = %v, want %q", ended, telemetry.SpanQueryRepositoryDeployedInfrastructure)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect metrics: %v", err)
	}
	var seenDuration, seenError bool
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			switch m.Name {
			case metricDurationName:
				seenDuration = true
			case metricErrorsName:
				seenError = true
			}
		}
	}
	if !seenDuration {
		t.Fatalf("missing metric %q", metricDurationName)
	}
	if !seenError {
		t.Fatalf("missing metric %q", metricErrorsName)
	}
}

func TestCypherEnforcesPositiveGrantOwnershipAndCanonicalProperties(t *testing.T) {
	t.Parallel()

	// P0-1: Never allow NULL/empty owning_repo_id or repo_id without positive grant ownership.
	arm1, arm2, _ := strings.Cut(RepoImageDeployedInfraCypher, "UNION")
	if strings.Contains(arm1, "WHERE $scoped = false OR c.owning_repo_id IS NULL") {
		t.Fatalf("RepoImageDeployedInfraCypher arm 1 fails open on NULL/empty c.owning_repo_id:\n%s", arm1)
	}
	if !strings.Contains(arm1, "c.owning_repo_id IN $granted_repo_ids") || !strings.Contains(arm1, "EXISTS {") {
		t.Fatalf("RepoImageDeployedInfraCypher arm 1 must require positive grant ownership:\n%s", arm1)
	}
	if strings.Contains(arm2, "(wi.repo_id IS NULL OR wi.repo_id = '' OR wi.repo_id IN $granted_repo_ids)\n    AND NOT EXISTS") {
		t.Fatalf("RepoImageDeployedInfraCypher arm 2 fails open on NULL/empty wi.repo_id without positive ownership:\n%s", arm2)
	}
	if !strings.Contains(arm2, "wi.repo_id IN $granted_repo_ids") || !strings.Contains(arm2, "DEPLOYMENT_SOURCE") {
		t.Fatalf("RepoImageDeployedInfraCypher arm 2 must require positive grant ownership:\n%s", arm2)
	}
	if strings.Contains(RepoDNSRecordsCypher, "WHERE $scoped = false OR d.owning_repo_id IS NULL") {
		t.Fatalf("RepoDNSRecordsCypher fails open on NULL/empty d.owning_repo_id across IN_ZONE:\n%s", RepoDNSRecordsCypher)
	}

	if !strings.Contains(RepoDNSRecordsCypher, "type(rel) = 'IN_ZONE' AND d.owning_repo_id IN $granted_repo_ids") {
		t.Fatalf("RepoDNSRecordsCypher must require positive d.owning_repo_id grant on IN_ZONE:\n%s", RepoDNSRecordsCypher)
	}

	// P1-3: WorkloadInstance nodes are keyed on wi.id (no wi.uid property).
	for _, stmt := range []string{RepoImageDeployedInfraCypher, RepoWorkloadDeployedInfraCypher} {
		if !strings.Contains(stmt, "coalesce(wi.id, wi.uid, '') AS instance_uid") {
			t.Fatalf("expected coalesce(wi.id, wi.uid, '') AS instance_uid in:\n%s", stmt)
		}
	}

	// P1-5: Reconcile unwritten canonical properties on CloudResource and TerraformStateResource.
	if strings.Contains(RepoIaCDeployedInfraCypher, "s.region") || strings.Contains(RepoIaCDeployedInfraCypher, "s.environment") {
		t.Fatalf("RepoIaCDeployedInfraCypher queries non-existent TerraformStateResource region/environment:\n%s", RepoIaCDeployedInfraCypher)
	}
	for _, stmt := range []string{RepoIaCDeployedInfraCypher, RepoDirectCloudResourcesCypher, RepoImageDeployedInfraCypher, RepoWorkloadDeployedInfraCypher} {
		if !strings.Contains(stmt, "coalesce(c.provider, c.source_system, '') AS cloud_provider") {
			t.Fatalf("expected coalesce(c.provider, c.source_system, '') AS cloud_provider in:\n%s", stmt)
		}
		if strings.Contains(stmt, "c.environment") || strings.Contains(stmt, "c.terraform_state_address") {
			t.Fatalf("cypher queries non-existent canonical CloudResource property in:\n%s", stmt)
		}
	}
}

func TestGetRepositoryDeployedInfrastructureFailClosedINZoneAndSharedImage(t *testing.T) {
	t.Parallel()

	g := &fakeGraphReader{
		singleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
			if strings.Contains(cypher, "MATCH (r:Repository {id: $repo_id})") && params["repo_id"] == "repo-a" {
				return map[string]any{"id": "repo-a", "name": "service-a"}, nil
			}
			return nil, nil
		},
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "MATCHES_STATE"):
				return []map[string]any{
					{
						"hop_type":       "iac_state_apply",
						"state_uid":      "state-zone-a",
						"state_address":  "aws_route53_zone.shared",
						"state_type":     "aws_route53_zone",
						"state_provider": "aws",
						"cloud_uid":      "cr-zone-shared",
						"cloud_name":     "shared.example.com",
						"cloud_type":     "aws_route53_zone",
						"cloud_provider": "aws",
					},
				}, nil
			case strings.Contains(cypher, "DNSRecord"):
				return []map[string]any{
					{
						"hop_type":         "dns_in_zone",
						"linked_cloud_uid": "cr-zone-shared",
						"dns_uid":          "dns-untagged-b",
						"dns_name":         "secret-b.shared.example.com",
						"dns_normalized":   "secret-b.shared.example.com",
						"dns_record_type":  "A",
						"dns_provider":     "aws",
						"dns_owner_repo":   "",
					},
					{
						"hop_type":         "dns_in_zone",
						"linked_cloud_uid": "cr-zone-shared",
						"dns_uid":          "dns-owned-b",
						"dns_name":         "owned-b.shared.example.com",
						"dns_normalized":   "owned-b.shared.example.com",
						"dns_record_type":  "A",
						"dns_provider":     "aws",
						"dns_owner_repo":   "repo-b",
					},
					{
						"hop_type":         "dns_in_zone",
						"linked_cloud_uid": "cr-zone-shared",
						"dns_uid":          "dns-owned-a",
						"dns_name":         "owned-a.shared.example.com",
						"dns_normalized":   "owned-a.shared.example.com",
						"dns_record_type":  "A",
						"dns_provider":     "aws",
						"dns_owner_repo":   "repo-a",
					},
				}, nil
			}
			return nil, nil
		},
	}

	h := &Handler{Neo4j: g, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	h.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-a/deployed-infrastructure", nil)
	req = req.WithContext(auth.ContextWithAuthContext(req.Context(), auth.AuthContext{
		Mode:                 auth.AuthModeScoped,
		AllowedRepositoryIDs: []string{"repo-a"},
	}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, secret := range []string{"dns-untagged-b", "secret-b.shared.example.com", "dns-owned-b", "owned-b.shared.example.com", "repo-b"} {
		if strings.Contains(body, secret) {
			t.Fatalf("scoped IN_ZONE leaked cross-tenant DNS record %q: %s", secret, body)
		}
	}
	if !strings.Contains(body, "dns-owned-a") {
		t.Fatalf("expected positively owned dns-owned-a to remain visible: %s", body)
	}
}

func TestGetRepositoryDeployedInfrastructureMultiInstanceAndMultiEnv(t *testing.T) {
	t.Parallel()

	g := &fakeGraphReader{
		singleFn: func(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
			if strings.Contains(cypher, "MATCH (r:Repository {id: $repo_id})") {
				return map[string]any{"id": params["repo_id"], "name": "org/payments-api"}, nil
			}
			return nil, nil
		},
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "-[:DEFINES]->(w:Workload)") {
				return []map[string]any{
					{
						"hop_type":         "workload_instance_use",
						"workload_id":      "workload:payments-api",
						"workload_name":    "payments-api",
						"instance_uid":     "wi-prod",
						"instance_name":    "payments-api-prod",
						"instance_env":     "prod",
						"instance_repo_id": "repo-a",
						"cloud_uid":        "cr-shared-db",
						"cloud_name":       "payments-db",
						"cloud_type":       "aws_db_instance",
						"cloud_provider":   "aws",
					},
					{
						"hop_type":         "workload_instance_use",
						"workload_id":      "workload:payments-api",
						"workload_name":    "payments-api",
						"instance_uid":     "wi-staging",
						"instance_name":    "payments-api-staging",
						"instance_env":     "staging",
						"instance_repo_id": "repo-a",
						"cloud_uid":        "cr-shared-db",
						"cloud_name":       "payments-db",
						"cloud_type":       "aws_db_instance",
						"cloud_provider":   "aws",
					},
				}, nil
			}
			return nil, nil
		},
	}

	h := &Handler{Neo4j: g, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	h.Mount(mux)

	for _, envFilter := range []string{"prod", "staging"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-a/deployed-infrastructure?environment="+envFilter, nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("env=%s status=%d, want 200; body=%s", envFilter, w.Code, w.Body.String())
		}
		var env map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &env)
		items := querycontract.MapSliceValue(querycontract.MapValue(env, "data"), "items")
		if len(items) != 1 {
			t.Fatalf("env=%s len(items) = %d, want 1 (multi-env CloudResource must match all observed envs)", envFilter, len(items))
		}
		paths := querycontract.MapSliceValue(items[0], "paths")
		if len(paths) != 2 {
			t.Fatalf("env=%s len(paths) = %d, want 2 distinct WorkloadInstance paths (wi-prod and wi-staging)", envFilter, len(paths))
		}
	}
}

func TestBuildStorySummaryEscapesRepoID(t *testing.T) {
	t.Parallel()

	g := &fakeGraphReader{
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "CloudResource {owning_repo_id: $repo_id}") {
				return []map[string]any{
					{
						"hop_type":         "cloud_resource_owner",
						"cloud_uid":        "cr-1",
						"cloud_name":       "bucket-1",
						"cloud_type":       "aws_s3_bucket",
						"cloud_provider":   "aws",
						"cloud_owner_repo": "org/payments-api",
					},
				}, nil
			}
			return nil, nil
		},
	}

	summary, err := BuildStorySummary(
		context.Background(),
		g,
		RepoRef{ID: "org/payments-api", Name: "payments-api"},
		querycontract.RepositoryAccessFilter{AllScopes: true},
	)
	if err != nil {
		t.Fatalf("BuildStorySummary() error = %v", err)
	}
	want := "/api/v0/repositories/org%2Fpayments-api/deployed-infrastructure"
	if got := querycontract.StringVal(summary, "drilldown_path"); got != want {
		t.Fatalf("drilldown_path = %q, want %q", got, want)
	}
}

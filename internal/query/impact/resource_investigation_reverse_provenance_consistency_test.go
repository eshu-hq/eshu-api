// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/impact/reverse"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

// Cross-endpoint consistency for eshu-hq/eshu#13595 item 2: on the same RDS
// ARN, POST /api/v0/impact/resource-investigation returned 0 paths with
// provisioning unresolved while POST /api/v0/impact/trace-resource-to-code
// returned the exact APPLIED_AS -> TRACKS_STATE -> CONTAINS provenance path.
// Both surfaces must resolve the identical provisioning repository from
// identical graph truth. The shared fixture below carries the exact
// reverse-provenance row trace-resource-to-code reads; resource-investigation
// must surface it too when its bounded variable-depth traversal finds nothing.

const rdsProvenanceTestARN = "arn:aws:rds:us-east-1:123456789012:db:orders"

func rdsProvenanceTestGraph() *graph.FakeGraphReader {
	provisioningRow := map[string]any{
		"role": "provisioning", "resolution_path": "applied_as_tracks_state",
		"repo_id": "repo-tf-orders", "repo_name": "tf-orders",
		"cloud_uid": rdsProvenanceTestARN, "state_uid": "tfstate:orders",
		"state_address": "aws_db_instance.orders", "tf_resource_name": "",
		"tf_file_path": "backend.tf", "backend_uid": "backend:orders",
		"image_uid": "", "image_digest": "", "image_ref": "",
		"instance_id": "", "instance_name": "", "instance_env": "",
		"instance_repo_id": "", "workload_id": "", "workload_name": "",
		"rel_type": "APPLIED_AS", "rel_reason": "tracks_state",
	}
	return &graph.FakeGraphReader{
		RunFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "target_cloud_uid") {
				return []map[string]any{provisioningRow}, nil
			}
			if strings.Contains(cypher, "(n:CloudResource)") {
				return []map[string]any{{
					"id": rdsProvenanceTestARN, "uid": rdsProvenanceTestARN,
					"name": "orders", "labels": []any{"CloudResource"},
					"resource_type": "aws_db_instance", "provider": "aws",
					"environment": "prod", "arn": rdsProvenanceTestARN,
				}}, nil
			}
			return nil, nil
		},
	}
}

// The trace-resource-to-code half of the contract: the exact reverse
// provenance read must resolve the Terraform repository for this ARN.
func TestTraceProvenanceResolvesRDSProvisioningRepo(t *testing.T) {
	t.Parallel()

	prov, err := reverse.LoadReverseProvenance(
		context.Background(),
		rdsProvenanceTestGraph(),
		querycontract.RepositoryAccessFilter{AllScopes: true},
		[]string{rdsProvenanceTestARN},
		nil, "", nil, 25,
	)
	if err != nil {
		t.Fatalf("LoadReverseProvenance error = %v", err)
	}
	if got := querycontract.StringVal(prov.ProvisioningRepo, "status"); got != "exact" {
		t.Fatalf("provisioning status = %q, want exact", got)
	}
	if got := querycontract.StringVal(prov.ProvisioningRepo, "repo_id"); got != "repo-tf-orders" {
		t.Fatalf("provisioning repo_id = %q, want repo-tf-orders", got)
	}
	if len(prov.DerivedPaths) == 0 {
		t.Fatal("expected at least one derived provenance path")
	}
}

// The resource-investigation half: the same graph truth must yield the same
// repository path and a resolved provisioning repo instead of 0 paths and
// repository_provenance_path_missing.
func TestResourceInvestigationResolvesRDSProvenancePath(t *testing.T) {
	t.Parallel()

	handler := &Handler{Neo4j: rdsProvenanceTestGraph(), Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/impact/resource-investigation",
		bytes.NewBufferString(`{"resource_id":"`+rdsProvenanceTestARN+`","max_depth":3}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	data := testutil.DecodeImpactEnvelopeData(t, w)
	paths, ok := data["provisioning_paths"].([]any)
	if !ok {
		t.Fatalf("provisioning_paths missing: %s", w.Body.String())
	}
	if len(paths) != 1 {
		t.Fatalf("provisioning path count = %d, want 1", len(paths))
	}
	first, ok := paths[0].(map[string]any)
	if !ok {
		t.Fatalf("provisioning path shape = %#v", paths[0])
	}
	if got := first["repo_id"]; got != "repo-tf-orders" {
		t.Errorf("path repo_id = %#v, want repo-tf-orders", got)
	}
	hops, ok := first["hops"].([]any)
	if !ok || len(hops) != 3 {
		t.Fatalf("path hops = %#v, want the 3-hop APPLIED_AS -> TRACKS_STATE -> CONTAINS chain", first["hops"])
	}
	for i, want := range []string{"APPLIED_AS", "TRACKS_STATE", "CONTAINS"} {
		hop, ok := hops[i].(map[string]any)
		if !ok || hop["type"] != want {
			t.Errorf("hop %d type = %#v, want %q", i, hops[i], want)
		}
	}
	prov, ok := data["provisioning_repo"].(map[string]any)
	if !ok {
		t.Fatalf("provisioning_repo missing: %s", w.Body.String())
	}
	if got := prov["status"]; got != "exact" {
		t.Errorf("provisioning status = %#v, want exact", got)
	}
	if got := prov["repo_id"]; got != "repo-tf-orders" {
		t.Errorf("provisioning repo_id = %#v, want repo-tf-orders", got)
	}
	for _, marker := range []string{"repository_provenance_path_missing"} {
		for _, missing := range data["missing_evidence"].([]any) {
			if missing == marker {
				t.Errorf("missing_evidence still contains %q", marker)
			}
		}
	}
}

func TestResourceInvestigationReverseProvenanceErrorPropagates(t *testing.T) {
	t.Parallel()

	reader := &graph.FakeGraphReader{
		RunFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "target_cloud_uid") {
				return nil, errors.New("neo4j reverse provenance timeout")
			}
			if strings.Contains(cypher, "(n:CloudResource)") {
				return []map[string]any{{
					"id": rdsProvenanceTestARN, "uid": rdsProvenanceTestARN,
					"name": "orders", "labels": []any{"CloudResource"},
					"resource_type": "aws_db_instance", "provider": "aws",
					"environment": "prod", "arn": rdsProvenanceTestARN,
				}}, nil
			}
			return nil, nil
		},
	}
	handler := &Handler{Neo4j: reader, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/impact/resource-investigation",
		bytes.NewBufferString(`{"resource_id":"`+rdsProvenanceTestARN+`","max_depth":3}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusInternalServerError; got != want {
		t.Fatalf("status = %d, want %d when reverse provenance fails (body=%s)", got, want, w.Body.String())
	}
}

// TestResourceInvestigationIgnoresConsumingWorkloadReversePaths proves a
// consuming_workload reverse row (USES -> INSTANCE_OF -> DEFINES) is never
// merged into provisioning_paths or misclassified as build_repo (review P1).
func TestResourceInvestigationIgnoresConsumingWorkloadReversePaths(t *testing.T) {
	t.Parallel()

	consumerRow := map[string]any{
		"role": "consuming_workload", "resolution_path": "uses_workload_defines",
		"repo_id": "repo-consumer-app", "repo_name": "consumer-app",
		"cloud_uid": rdsProvenanceTestARN, "state_uid": "",
		"state_address": "", "tf_resource_name": "",
		"tf_file_path": "", "backend_uid": "",
		"image_uid": "", "image_digest": "", "image_ref": "",
		"instance_id": "wi:consumer-prod", "instance_name": "consumer-prod", "instance_env": "prod",
		"instance_repo_id": "repo-consumer-app", "workload_id": "w:consumer", "workload_name": "consumer",
		"rel_type": "USES", "rel_reason": "runtime",
	}
	reader := &graph.FakeGraphReader{
		RunFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "target_cloud_uid") {
				return []map[string]any{consumerRow}, nil
			}
			if strings.Contains(cypher, "(n:CloudResource)") {
				return []map[string]any{{
					"id": rdsProvenanceTestARN, "uid": rdsProvenanceTestARN,
					"name": "orders", "labels": []any{"CloudResource"},
					"resource_type": "aws_db_instance", "provider": "aws",
					"environment": "prod", "arn": rdsProvenanceTestARN,
				}}, nil
			}
			return nil, nil
		},
	}
	handler := &Handler{Neo4j: reader, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v0/impact/resource-investigation",
		bytes.NewBufferString(`{"resource_id":"`+rdsProvenanceTestARN+`","max_depth":3}`),
	)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	data := testutil.DecodeImpactEnvelopeData(t, w)
	if paths, _ := data["provisioning_paths"].([]any); len(paths) != 0 {
		t.Fatalf("provisioning_paths = %#v, want empty when only consuming_workload exists", paths)
	}
	if buildRepo, ok := data["build_repo"].(map[string]any); ok {
		if got := querycontract.StringVal(buildRepo, "status"); got == "exact" {
			t.Fatalf("build_repo = %#v, must not fabricate exact build_repo from consuming_workload", buildRepo)
		}
	}
}

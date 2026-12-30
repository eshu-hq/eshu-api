// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

func rdsCloudGraph(reverseRows, outgoingRows []map[string]any, reverseErr error) *graph.FakeGraphReader {
	return &graph.FakeGraphReader{
		RunFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "target_cloud_uid") {
				return reverseRows, reverseErr
			}
			if strings.Contains(cypher, "(n:CloudResource)") {
				return []map[string]any{{
					"id": rdsProvenanceTestARN, "uid": rdsProvenanceTestARN,
					"name": "orders", "labels": []any{"CloudResource"},
					"resource_type": "aws_db_instance", "provider": "aws",
					"environment": "prod", "arn": rdsProvenanceTestARN,
				}}, nil
			}
			if len(outgoingRows) > 0 && strings.Contains(cypher, ")-[rels*1..") {
				return outgoingRows, nil
			}
			return nil, nil
		},
	}
}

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
	return rdsCloudGraph([]map[string]any{provisioningRow}, nil, nil)
}

func postRDSResourceInvestigation(t *testing.T, reader *graph.FakeGraphReader, body string) *httptest.ResponseRecorder {
	t.Helper()
	handler := &Handler{Neo4j: reader, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/v0/impact/resource-investigation", bytes.NewBufferString(body))
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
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

	w := postRDSResourceInvestigation(t, rdsProvenanceTestGraph(), `{"resource_id":"`+rdsProvenanceTestARN+`","max_depth":3}`)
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
	for _, missing := range data["missing_evidence"].([]any) {
		if missing == "repository_provenance_path_missing" {
			t.Errorf("missing_evidence still contains %q", missing)
		}
	}
}

func TestResourceInvestigationReverseProvenanceErrorPropagates(t *testing.T) {
	t.Parallel()

	reader := rdsCloudGraph(nil, nil, errors.New("neo4j reverse provenance timeout"))
	w := postRDSResourceInvestigation(t, reader, `{"resource_id":"`+rdsProvenanceTestARN+`","max_depth":3}`)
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
		"cloud_uid":   rdsProvenanceTestARN,
		"instance_id": "wi:consumer-prod", "instance_name": "consumer-prod", "instance_env": "prod",
		"instance_repo_id": "repo-consumer-app", "workload_id": "w:consumer", "workload_name": "consumer",
		"rel_type": "USES", "rel_reason": "runtime",
	}
	w := postRDSResourceInvestigation(t, rdsCloudGraph([]map[string]any{consumerRow}, nil, nil), `{"resource_id":"`+rdsProvenanceTestARN+`","max_depth":3}`)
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

// TestResourceInvestigationClassifiesOwningRepoReversePathAsProvisioning proves
// the OWNING_REPO reverse provenance arm resolves under provisioning_repo and
// never misclassifies into build_repo.
func TestResourceInvestigationClassifiesOwningRepoReversePathAsProvisioning(t *testing.T) {
	t.Parallel()

	owningRow := map[string]any{
		"role": "provisioning", "resolution_path": "owning_repo_id",
		"repo_id": "repo-tf-owner", "repo_name": "tf-owner",
		"cloud_uid": rdsProvenanceTestARN,
		"rel_type":  "OWNING_REPO", "rel_reason": "owning_repo_id",
	}
	w := postRDSResourceInvestigation(t, rdsCloudGraph([]map[string]any{owningRow}, nil, nil), `{"resource_id":"`+rdsProvenanceTestARN+`","max_depth":3}`)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	data := testutil.DecodeImpactEnvelopeData(t, w)
	prov, _ := data["provisioning_repo"].(map[string]any)
	if got := querycontract.StringVal(prov, "status"); got != "exact" || querycontract.StringVal(prov, "repo_id") != "repo-tf-owner" {
		t.Fatalf("provisioning_repo = %#v, want exact repo-tf-owner", prov)
	}
	if buildRepo, ok := data["build_repo"].(map[string]any); ok {
		if got := querycontract.StringVal(buildRepo, "status"); got != "unresolved" {
			t.Fatalf("build_repo = %#v, want unresolved for OWNING_REPO path", buildRepo)
		}
	}
}

// TestResourceInvestigationMonorepoBuildsAndProvisionsCloudResource proves a
// monorepo that both builds (depth 2) and provisions (depth 3) a CloudResource
// surfaces BOTH paths and resolves BOTH build_repo and provisioning_repo even
// when outgoing already contains the build path and reverse.DerivedPaths keeps
// only the shorter build path.
func TestResourceInvestigationMonorepoBuildsAndProvisionsCloudResource(t *testing.T) {
	t.Parallel()

	reverseRows := []map[string]any{
		{
			"role": "build", "resolution_path": "runs_image_built_from",
			"repo_id": "repo-mono", "repo_name": "mono",
			"cloud_uid": rdsProvenanceTestARN, "image_uid": "img:1",
			"rel_type": "RUNS_IMAGE", "rel_reason": "built_from",
		},
		{
			"role": "provisioning", "resolution_path": "applied_as_matches_state",
			"repo_id": "repo-mono", "repo_name": "mono",
			"cloud_uid": rdsProvenanceTestARN, "state_uid": "tfstate:mono",
			"state_address": "aws_db_instance.orders",
			"rel_type":      "APPLIED_AS", "rel_reason": "matches_state",
		},
	}
	outgoingRows := []map[string]any{{
		"repo_id":   "repo-mono",
		"repo_name": "mono",
		"depth":     2,
		"rels": []any{
			map[string]any{"type": "RUNS_IMAGE", "reason": "container_image"},
			map[string]any{"type": "BUILT_FROM", "reason": "source_repository"},
		},
	}}
	w := postRDSResourceInvestigation(t, rdsCloudGraph(reverseRows, outgoingRows, nil), `{"resource_id":"`+rdsProvenanceTestARN+`","max_depth":3}`)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	data := testutil.DecodeImpactEnvelopeData(t, w)
	paths, _ := data["provisioning_paths"].([]any)
	if len(paths) != 2 {
		t.Fatalf("provisioning_paths count = %d, want 2 (build + provisioning for repo-mono): %#v", len(paths), paths)
	}
	prov, _ := data["provisioning_repo"].(map[string]any)
	if got := querycontract.StringVal(prov, "status"); got != "exact" || querycontract.StringVal(prov, "repo_id") != "repo-mono" {
		t.Fatalf("provisioning_repo = %#v, want exact repo-mono", prov)
	}
	build, _ := data["build_repo"].(map[string]any)
	if got := querycontract.StringVal(build, "status"); got != "exact" || querycontract.StringVal(build, "repo_id") != "repo-mono" {
		t.Fatalf("build_repo = %#v, want exact repo-mono", build)
	}
}

// TestResourceInvestigationReverseFallbackNotTruncatedByConsumingWorkloads
// proves >limit consuming_workload rows in reverse provenance do not falsely
// mark provisioning_paths truncated or emit a bogus next_offset.
func TestResourceInvestigationReverseFallbackNotTruncatedByConsumingWorkloads(t *testing.T) {
	t.Parallel()

	rows := []map[string]any{
		{
			"role": "provisioning", "resolution_path": "applied_as_tracks_state",
			"repo_id": "repo-tf-orders", "repo_name": "tf-orders",
			"cloud_uid": rdsProvenanceTestARN, "state_uid": "tfstate:orders",
			"rel_type": "APPLIED_AS", "rel_reason": "tracks_state",
		},
	}
	for _, id := range []string{"wi:1", "wi:2", "wi:3", "wi:4"} {
		rows = append(rows, map[string]any{
			"role": "consuming_workload", "resolution_path": "uses_workload_instance",
			"repo_id": "repo-app-" + id, "repo_name": "app-" + id,
			"cloud_uid": rdsProvenanceTestARN, "instance_id": id,
			"workload_id": "wl:" + id, "workload_name": "svc-" + id,
			"rel_type": "USES", "rel_reason": "runtime",
		})
	}
	w := postRDSResourceInvestigation(t, rdsCloudGraph(rows, nil, nil), `{"resource_id":"`+rdsProvenanceTestARN+`","max_depth":3,"limit":2}`)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	data := testutil.DecodeImpactEnvelopeData(t, w)
	if truncated, _ := data["truncated"].(bool); truncated {
		t.Fatalf("truncated = true, want false when only consuming_workload rows exceeded limit (body=%s)", w.Body.String())
	}
	if nextOffset := data["next_offset"]; nextOffset != nil {
		t.Fatalf("next_offset = %#v, want nil when provisioning arm is not truncated", nextOffset)
	}
}

func TestResourceInvestigationReverseFallbackWithholdsContinuationAtCeiling(t *testing.T) {
	t.Parallel()

	rows := make([]map[string]any, 0, reverse.ProvenanceFetchCeiling+1)
	for i := 0; i <= reverse.ProvenanceFetchCeiling; i++ {
		rows = append(rows, map[string]any{
			"role": "provisioning", "resolution_path": "applied_as_tracks_state",
			"repo_id": fmt.Sprintf("repo-tf-%03d", i), "repo_name": fmt.Sprintf("tf-%03d", i),
			"cloud_uid": rdsProvenanceTestARN, "state_uid": fmt.Sprintf("tfstate:%03d", i),
			"rel_type": "APPLIED_AS", "rel_reason": "tracks_state",
		})
	}
	w := postRDSResourceInvestigation(t, rdsCloudGraph(rows, nil, nil), `{"resource_id":"`+rdsProvenanceTestARN+`","max_depth":3,"limit":10,"offset":195}`)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	data := testutil.DecodeImpactEnvelopeData(t, w)
	if nextOffset := data["next_offset"]; nextOffset != nil {
		t.Fatalf("next_offset = %#v, want nil at reverse.ProvenanceFetchCeiling", nextOffset)
	}
}

func TestResourceInvestigationUncappedReverseFallbackPreservesContinuationPast200(t *testing.T) {
	t.Parallel()

	workloadRows := make([]map[string]any, 0, reverse.ProvenanceFetchCeiling+1)
	for i := 0; i <= reverse.ProvenanceFetchCeiling; i++ {
		workloadRows = append(workloadRows, map[string]any{
			"instance_id":     fmt.Sprintf("wi:%03d", i),
			"instance_name":   fmt.Sprintf("svc-%03d", i),
			"environment":     "prod",
			"workload_id_raw": fmt.Sprintf("wl:%03d", i),
			"rel_type":        "USES",
			"rel_reason":      "runtime",
		})
	}
	reader := &graph.FakeGraphReader{
		RunFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "target_cloud_uid") {
				return nil, nil
			}
			if strings.Contains(cypher, "(n:CloudResource)") {
				return []map[string]any{{
					"id": rdsProvenanceTestARN, "uid": rdsProvenanceTestARN,
					"name": "orders", "labels": []any{"CloudResource"},
					"resource_type": "aws_db_instance", "provider": "aws",
					"environment": "prod", "arn": rdsProvenanceTestARN,
				}}, nil
			}
			if strings.Contains(cypher, "[rel:USES]->") {
				return workloadRows, nil
			}
			return nil, nil
		},
	}

	w := postRDSResourceInvestigation(t, reader, `{"resource_id":"`+rdsProvenanceTestARN+`","max_depth":3,"limit":10,"offset":190}`)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d body=%s", got, want, w.Body.String())
	}
	data := testutil.DecodeImpactEnvelopeData(t, w)
	if nextOffset, _ := data["next_offset"].(float64); int(nextOffset) != 200 {
		t.Fatalf("next_offset = %#v, want 200 when reverse provenance did not truncate (body=%s)", data["next_offset"], w.Body.String())
	}
}

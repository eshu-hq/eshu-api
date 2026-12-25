// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package reverse

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/impact/deployment"
	"github.com/eshu-hq/eshu-api/internal/query/impact/ownership"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestResolveTraceStartAnchorScopedFilteringBeforeAmbiguity(t *testing.T) {
	t.Parallel()

	accessA := querycontract.RepositoryAccessFilter{
		AllowedRepositoryIDs: []string{"repo-a"},
		Allowed:              map[string]struct{}{"repo-a": {}},
	}

	g := &fakeReverseGraph{
		runFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "MATCH (img:ContainerImage {uid: u})"):
				return []map[string]any{
					{"uid": "img:a1", "repo_id": "repo-a"},
					{"uid": "img:a2", "repo_id": "repo-a"},
					{"uid": "img:foreign", "repo_id": "repo-b"},
				}, nil
			case strings.Contains(cypher, "MATCH (n:CloudResource)<-[:USES]-(wi:WorkloadInstance)"):
				return []map[string]any{
					{"uid": "cr:a1", "repo_id": "repo-a"},
					{"uid": "cr:a2", "repo_id": "repo-a"},
					{"uid": "cr:foreign", "repo_id": "repo-b"},
				}, nil
			case strings.Contains(cypher, "MATCH (n:TerraformStateResource)<-[:MATCHES_STATE]-(t:TerraformResource)"):
				return []map[string]any{
					{"uid": "tsr:a1", "repo_id": "repo-a"},
					{"uid": "tsr:foreign", "repo_id": "repo-b"},
				}, nil
			default:
				return nil, nil
			}
		},
	}
	checker := ownership.Checker{Graph: g, Route: ownership.RouteTraceResourceToCode}

	t.Run("one_granted_plus_one_ungranted_cloud_resource_resolves_without_409", func(t *testing.T) {
		t.Parallel()
		start, ambiguous, err := ResolveTraceStartAnchor(
			context.Background(), g, checker, accessA, "shared-bucket",
			func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
				return []deployment.ResolvedImpactAnchor{
					{ID: "cr:foreign", UID: "cr:foreign", Name: "shared-bucket", Label: "CloudResource", Labels: []string{"CloudResource"}},
					{ID: "cr:a1", UID: "cr:a1", Name: "shared-bucket", Label: "CloudResource", Labels: []string{"CloudResource"}},
				}, nil
			},
		)
		if err != nil || len(ambiguous) != 0 {
			t.Fatalf("got start=%+v ambiguous=%#v err=%v; want single granted cr:a1", start, ambiguous, err)
		}
		if start == nil || start.UID != "cr:a1" {
			t.Fatalf("start = %+v, want cr:a1", start)
		}
	})

	t.Run("one_granted_plus_one_ungranted_container_image_resolves_without_409", func(t *testing.T) {
		t.Parallel()
		start, ambiguous, err := ResolveTraceStartAnchor(
			context.Background(), g, checker, accessA, "sha256:dup",
			func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
				return []deployment.ResolvedImpactAnchor{
					{ID: "img:foreign", UID: "img:foreign", Name: "sha256:dup", Label: "ContainerImage", Labels: []string{"ContainerImage"}},
					{ID: "img:a1", UID: "img:a1", Name: "sha256:dup", Label: "ContainerImage", Labels: []string{"ContainerImage"}},
				}, nil
			},
		)
		if err != nil || len(ambiguous) != 0 {
			t.Fatalf("got start=%+v ambiguous=%#v err=%v; want single granted img:a1", start, ambiguous, err)
		}
		if start == nil || start.UID != "img:a1" {
			t.Fatalf("start = %+v, want img:a1", start)
		}
	})

	t.Run("two_granted_plus_one_ungranted_returns_only_granted_candidates", func(t *testing.T) {
		t.Parallel()
		start, ambiguous, err := ResolveTraceStartAnchor(
			context.Background(), g, checker, accessA, "sha256:dup",
			func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
				return []deployment.ResolvedImpactAnchor{
					{ID: "img:foreign", UID: "img:foreign", Name: "sha256:dup", Label: "ContainerImage", Labels: []string{"ContainerImage"}},
					{ID: "img:a1", UID: "img:a1", Name: "sha256:dup", Label: "ContainerImage", Labels: []string{"ContainerImage"}},
					{ID: "img:a2", UID: "img:a2", Name: "sha256:dup", Label: "ContainerImage", Labels: []string{"ContainerImage"}},
				}, nil
			},
		)
		if err != nil || start != nil {
			t.Fatalf("got start=%+v err=%v, want nil start on 2 granted images", start, err)
		}
		if len(ambiguous) != 2 {
			t.Fatalf("len(ambiguous) = %d, want 2 granted images only: %#v", len(ambiguous), ambiguous)
		}
		for _, cand := range ambiguous {
			if querycontract.StringVal(cand, "uid") == "img:foreign" {
				t.Fatalf("scoped ambiguity leaked ungranted candidate: %#v", ambiguous)
			}
		}
	})

	t.Run("one_granted_plus_one_ungranted_terraform_state_resource_resolves", func(t *testing.T) {
		t.Parallel()
		start, ambiguous, err := ResolveTraceStartAnchor(
			context.Background(), g, checker, accessA, "aws_s3_bucket.shared",
			func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
				return []deployment.ResolvedImpactAnchor{
					{ID: "tsr:foreign", UID: "tsr:foreign", Name: "aws_s3_bucket.shared", Label: "TerraformStateResource", Labels: []string{"TerraformStateResource"}},
					{ID: "tsr:a1", UID: "tsr:a1", Name: "aws_s3_bucket.shared", Label: "TerraformStateResource", Labels: []string{"TerraformStateResource"}},
				}, nil
			},
		)
		if err != nil || len(ambiguous) != 0 || start == nil || start.UID != "tsr:a1" {
			t.Fatalf("got start=%+v ambiguous=%#v err=%v, want tsr:a1", start, ambiguous, err)
		}
	})

	t.Run("zero_granted_candidates_renders_as_not_found", func(t *testing.T) {
		t.Parallel()
		start, ambiguous, err := ResolveTraceStartAnchor(
			context.Background(), g, checker, accessA, "only-foreign",
			func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
				return []deployment.ResolvedImpactAnchor{
					{ID: "cr:foreign", UID: "cr:foreign", Name: "only-foreign", Label: "CloudResource", Labels: []string{"CloudResource"}},
					{ID: "img:foreign", UID: "img:foreign", Name: "only-foreign", Label: "ContainerImage", Labels: []string{"ContainerImage"}},
				}, nil
			},
		)
		if err != nil || start != nil || len(ambiguous) != 0 {
			t.Fatalf("got (%+v, %#v, %v), want (nil, nil, nil)", start, ambiguous, err)
		}
	})

	t.Run("container_image_candidates_with_repo_id", func(t *testing.T) {
		t.Parallel()

		t.Run("granted_repo_id_admitted_without_graph_owner_query", func(t *testing.T) {
			t.Parallel()
			ownerQueries := 0
			noOwnerGraph := &fakeReverseGraph{
				runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
					if strings.Contains(cypher, "MATCH (img:ContainerImage {uid: u})") {
						ownerQueries++
					}
					return nil, nil
				},
			}
			localChecker := ownership.Checker{Graph: noOwnerGraph, Route: ownership.RouteTraceResourceToCode}
			start, ambiguous, err := ResolveTraceStartAnchor(
				context.Background(), noOwnerGraph, localChecker, accessA, "sha256:repo-owned",
				func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
					return []deployment.ResolvedImpactAnchor{
						{ID: "img:repo-a", UID: "img:repo-a", Name: "sha256:repo-owned", Label: "ContainerImage", Labels: []string{"ContainerImage"}, RepoID: "repo-a"},
					}, nil
				},
			)
			if err != nil || len(ambiguous) != 0 {
				t.Fatalf("got start=%+v ambiguous=%#v err=%v; want single granted img:repo-a", start, ambiguous, err)
			}
			if start == nil || start.UID != "img:repo-a" {
				t.Fatalf("start = %+v, want img:repo-a", start)
			}
			if ownerQueries != 0 {
				t.Fatalf("ContainerImageOwnerCypher queries = %d, want 0 when candidate carries RepoID", ownerQueries)
			}
		})

		t.Run("ungranted_repo_id_denied_without_ambiguity_or_leak", func(t *testing.T) {
			t.Parallel()
			ownerQueries := 0
			noOwnerGraph := &fakeReverseGraph{
				runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
					if strings.Contains(cypher, "MATCH (img:ContainerImage {uid: u})") {
						ownerQueries++
					}
					return []map[string]any{
						{"uid": "img:repo-foreign", "repo_id": "repo-a"},
					}, nil
				},
			}
			localChecker := ownership.Checker{Graph: noOwnerGraph, Route: ownership.RouteTraceResourceToCode}

			start, ambiguous, err := ResolveTraceStartAnchor(
				context.Background(), noOwnerGraph, localChecker, accessA, "sha256:foreign-only",
				func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
					return []deployment.ResolvedImpactAnchor{
						{ID: "img:repo-foreign", UID: "img:repo-foreign", Name: "sha256:foreign-only", Label: "ContainerImage", Labels: []string{"ContainerImage"}, RepoID: "repo-b"},
					}, nil
				},
			)
			if err != nil || start != nil || len(ambiguous) != 0 {
				t.Fatalf("alone ungranted got (%+v, %#v, %v), want (nil, nil, nil)", start, ambiguous, err)
			}

			start, ambiguous, err = ResolveTraceStartAnchor(
				context.Background(), noOwnerGraph, localChecker, accessA, "sha256:dup-repo-id",
				func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
					return []deployment.ResolvedImpactAnchor{
						{ID: "img:repo-foreign", UID: "img:repo-foreign", Name: "sha256:dup-repo-id", Label: "ContainerImage", Labels: []string{"ContainerImage"}, RepoID: "repo-b"},
						{ID: "img:repo-a", UID: "img:repo-a", Name: "sha256:dup-repo-id", Label: "ContainerImage", Labels: []string{"ContainerImage"}, RepoID: "repo-a"},
					}, nil
				},
			)
			if err != nil || len(ambiguous) != 0 || start == nil || start.UID != "img:repo-a" {
				t.Fatalf("paired got start=%+v ambiguous=%#v err=%v; want single granted img:repo-a", start, ambiguous, err)
			}
			if ownerQueries != 0 {
				t.Fatalf("ContainerImageOwnerCypher queries = %d, want 0 when all ContainerImage candidates carry RepoID", ownerQueries)
			}
		})

		t.Run("mixed_repo_id_and_graph_owner_candidates_match_admit_deny_outcomes", func(t *testing.T) {
			t.Parallel()
			var queriedUIDs []string
			mixedGraph := &fakeReverseGraph{
				runFn: func(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
					if strings.Contains(cypher, "MATCH (img:ContainerImage {uid: u})") {
						if uids, ok := params["uids"].([]string); ok {
							queriedUIDs = append(queriedUIDs, uids...)
						}
						return []map[string]any{
							{"uid": "img:graph-a", "repo_id": "repo-a"},
							{"uid": "img:graph-foreign", "repo_id": "repo-b"},
						}, nil
					}
					return nil, nil
				},
			}
			localChecker := ownership.Checker{Graph: mixedGraph, Route: ownership.RouteTraceResourceToCode}

			start, ambiguous, err := ResolveTraceStartAnchor(
				context.Background(), mixedGraph, localChecker, accessA, "sha256:mixed",
				func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
					return []deployment.ResolvedImpactAnchor{
						{ID: "img:repo-foreign", UID: "img:repo-foreign", Name: "sha256:mixed", Label: "ContainerImage", Labels: []string{"ContainerImage"}, RepoID: "repo-b"},
						{ID: "img:repo-a", UID: "img:repo-a", Name: "sha256:mixed", Label: "ContainerImage", Labels: []string{"ContainerImage"}, RepoID: "repo-a"},
						{ID: "img:graph-foreign", UID: "img:graph-foreign", Name: "sha256:mixed", Label: "ContainerImage", Labels: []string{"ContainerImage"}},
						{ID: "img:graph-a", UID: "img:graph-a", Name: "sha256:mixed", Label: "ContainerImage", Labels: []string{"ContainerImage"}},
					}, nil
				},
			)
			if err != nil || start != nil {
				t.Fatalf("mixed ambiguous got start=%+v err=%v, want nil start on 2 granted images", start, err)
			}
			if len(ambiguous) != 2 {
				t.Fatalf("len(ambiguous) = %d, want 2 granted images only: %#v", len(ambiguous), ambiguous)
			}
			gotUIDs := map[string]bool{}
			for _, cand := range ambiguous {
				gotUIDs[querycontract.StringVal(cand, "uid")] = true
			}
			if !gotUIDs["img:repo-a"] || !gotUIDs["img:graph-a"] || gotUIDs["img:repo-foreign"] || gotUIDs["img:graph-foreign"] {
				t.Fatalf("ambiguous UIDs = %v, want only img:repo-a and img:graph-a", gotUIDs)
			}
			if len(queriedUIDs) != 2 || queriedUIDs[0] != "img:graph-foreign" || queriedUIDs[1] != "img:graph-a" {
				t.Fatalf("ContainerImageOwnerCypher queried uids = %v, want only RepoID-less [img:graph-foreign img:graph-a]", queriedUIDs)
			}

			start, ambiguous, err = ResolveTraceStartAnchor(
				context.Background(), mixedGraph, localChecker, accessA, "sha256:mixed-single-repo",
				func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
					return []deployment.ResolvedImpactAnchor{
						{ID: "img:repo-a", UID: "img:repo-a", Name: "sha256:mixed-single-repo", Label: "ContainerImage", Labels: []string{"ContainerImage"}, RepoID: "repo-a"},
						{ID: "img:graph-foreign", UID: "img:graph-foreign", Name: "sha256:mixed-single-repo", Label: "ContainerImage", Labels: []string{"ContainerImage"}},
					}, nil
				},
			)
			if err != nil || len(ambiguous) != 0 || start == nil || start.UID != "img:repo-a" {
				t.Fatalf("mixed single repo-id got start=%+v ambiguous=%#v err=%v, want img:repo-a", start, ambiguous, err)
			}

			start, ambiguous, err = ResolveTraceStartAnchor(
				context.Background(), mixedGraph, localChecker, accessA, "sha256:mixed-single-graph",
				func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
					return []deployment.ResolvedImpactAnchor{
						{ID: "img:repo-foreign", UID: "img:repo-foreign", Name: "sha256:mixed-single-graph", Label: "ContainerImage", Labels: []string{"ContainerImage"}, RepoID: "repo-b"},
						{ID: "img:graph-a", UID: "img:graph-a", Name: "sha256:mixed-single-graph", Label: "ContainerImage", Labels: []string{"ContainerImage"}},
					}, nil
				},
			)
			if err != nil || len(ambiguous) != 0 || start == nil || start.UID != "img:graph-a" {
				t.Fatalf("mixed single graph got start=%+v ambiguous=%#v err=%v, want img:graph-a", start, ambiguous, err)
			}
		})
	})
}

func TestResolveTraceStartAnchorCapsCandidatesAndWrapsTimeout(t *testing.T) {
	t.Parallel()

	t.Run("caps_ambiguous_candidates_at_limit", func(t *testing.T) {
		t.Parallel()
		many := make([]deployment.ResolvedImpactAnchor, 0, deployment.ImpactAnchorCandidateLimit+10)
		for i := range deployment.ImpactAnchorCandidateLimit + 10 {
			many = append(many, deployment.ResolvedImpactAnchor{
				ID:     fmt.Sprintf("cr:%03d", i),
				UID:    fmt.Sprintf("cr:%03d", i),
				Name:   "shared",
				Label:  "CloudResource",
				Labels: []string{"CloudResource"},
			})
		}
		start, ambiguous, err := ResolveTraceStartAnchor(
			context.Background(), &fakeReverseGraph{}, ownership.Checker{},
			querycontract.RepositoryAccessFilter{AllScopes: true},
			"shared",
			func(context.Context) ([]deployment.ResolvedImpactAnchor, error) { return many, nil },
		)
		if err != nil || start != nil {
			t.Fatalf("got start=%+v err=%v, want nil start", start, err)
		}
		if len(ambiguous) != deployment.ImpactAnchorCandidateLimit {
			t.Fatalf("len(ambiguous) = %d, want capped %d", len(ambiguous), deployment.ImpactAnchorCandidateLimit)
		}
	})

	t.Run("maps_local_anchor_timeout_to_graph_read_deadline", func(t *testing.T) {
		t.Parallel()
		_, _, err := ResolveTraceStartAnchor(
			context.Background(), &fakeReverseGraph{}, ownership.Checker{},
			querycontract.RepositoryAccessFilter{AllScopes: true},
			"slow-selector",
			func(context.Context) ([]deployment.ResolvedImpactAnchor, error) {
				return nil, context.DeadlineExceeded
			},
		)
		if !errors.Is(err, querycontract.ErrGraphReadDeadline) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want wrapped ErrGraphReadDeadline and context.DeadlineExceeded", err)
		}
	})
}

func TestAttachReverseTraceProvenancePrefersTerraformStateUID(t *testing.T) {
	t.Parallel()
	var seenStateUIDs []string
	g := &fakeReverseGraph{runFn: func(_ context.Context, _ string, params map[string]any) ([]map[string]any, error) {
		if raw, ok := params["state_uids"].([]string); ok {
			seenStateUIDs = append([]string(nil), raw...)
		}
		return []map[string]any{{"role": "provisioning", "resolution_path": "matches_state", "repo_id": "repo-iac", "state_uid": "tsr:canonical-uid"}}, nil
	}}
	resp := map[string]any{"paths": []map[string]any{}, "count": 0}
	start := &deployment.ResolvedImpactAnchor{ID: "legacy-tsr-id", UID: "tsr:canonical-uid", Label: "TerraformStateResource", Labels: []string{"TerraformStateResource"}}
	var paths []map[string]any
	if err := AttachReverseTraceProvenance(context.Background(), g, ownership.Checker{}, querycontract.RepositoryAccessFilter{AllScopes: true}, start, 10, resp, &paths); err != nil {
		t.Fatalf("AttachReverseTraceProvenance() err = %v", err)
	}
	if len(seenStateUIDs) != 1 || seenStateUIDs[0] != start.UID {
		t.Fatalf("state_uids = %v, want [%q]", seenStateUIDs, start.UID)
	}
}

func BenchmarkResolveTraceStartAnchorBroadSelector(b *testing.B) {
	candidates := make([]deployment.ResolvedImpactAnchor, 0, deployment.ImpactAnchorCandidateLimit)
	for i := range deployment.ImpactAnchorCandidateLimit {
		id := fmt.Sprintf("aws:ecr:us-east-1:111:repo-%02d", i)
		candidates = append(candidates, deployment.ResolvedImpactAnchor{ID: id, UID: id, Name: "payments", Label: "CloudResource", Labels: []string{"CloudResource"}})
	}
	access := querycontract.RepositoryAccessFilter{AllScopes: true}
	graph := &fakeReverseGraph{}
	checker := ownership.Checker{}
	resolve := func(context.Context) ([]deployment.ResolvedImpactAnchor, error) { return candidates, nil }

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		start, ambiguous, err := ResolveTraceStartAnchor(context.Background(), graph, checker, access, "payments", resolve)
		if err != nil || start != nil || len(ambiguous) != deployment.ImpactAnchorCandidateLimit {
			b.Fatalf("unexpected result: start=%v len(ambiguous)=%d err=%v", start, len(ambiguous), err)
		}
	}
}

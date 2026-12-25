// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ownership

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

func TestResolveEC2ParentOwnershipBridgePrecedenceAmbiguityAndScopedIsolation(t *testing.T) {
	t.Parallel()

	g := &fakeOwnershipGraph{
		anchorRows: []map[string]any{
			{"matched_selector": "i-lt-only", "node_label": "CloudResource", "uid": "cr:ec2:lt-only", "resource_type": "aws_ec2_instance", "name": "asg-web", "resource_id": "i-lt-only"},
			{"matched_selector": "i-direct-wins", "node_label": "CloudResource", "uid": "cr:ec2:direct-wins", "resource_type": "aws_ec2_instance", "name": "direct-box", "resource_id": "i-direct-wins", "owning_repo_id": "repository:r_direct"},
			{"matched_selector": "i-derived-beats-parent", "node_label": "CloudResource", "uid": "cr:ec2:derived-beats-parent", "resource_type": "aws_ec2_instance", "name": "derived-box", "resource_id": "i-derived-beats-parent"},
			{"matched_selector": "i-parent-tier-order", "node_label": "CloudResource", "uid": "cr:ec2:parent-tier-order", "resource_type": "aws_ec2_instance", "name": "tier-box", "resource_id": "i-parent-tier-order"},
			{"matched_selector": "i-converged", "node_label": "CloudResource", "uid": "cr:ec2:converged", "resource_type": "aws_ec2_instance", "name": "asg-web-2", "resource_id": "i-converged"},
			{"matched_selector": "i-conflict", "node_label": "CloudResource", "uid": "cr:ec2:conflict", "resource_type": "aws_ec2_instance", "name": "asg-conflict", "resource_id": "i-conflict"},
			{"matched_selector": "i-unowned", "node_label": "CloudResource", "uid": "cr:ec2:unowned", "resource_type": "aws_ec2_instance", "name": "i-unowned", "resource_id": "i-unowned"},
		},
		provRows: []map[string]any{
			// 1. Positive: ASG-launched EC2 resolved via Launch Template terraform_state_backend.
			{"resource_uid": "cr:ec2:lt-only", "resource_label": "CloudResource", "tier_rank": tierDerivedParentStateBackend, "match_basis": MatchBasisEC2LaunchTemplateOwner, "confidence": ConfidenceDerived, "repository_id": "repository:r_web", "repo_slug": "acme/infra-web", "evidence_kinds": []any{"ec2_instance_uses_launch_template", MatchBasisTerraformStateBackend}},
			// 2. Direct exact owning_repo_id on EC2 strictly beats parent Launch Template ownership.
			{"resource_uid": "cr:ec2:direct-wins", "resource_label": "CloudResource", "tier_rank": tierDerivedParentStateMatch, "match_basis": MatchBasisEC2LaunchTemplateOwner, "confidence": ConfidenceDerived, "repository_id": "repository:r_web", "repo_slug": "acme/infra-web"},
			// 3. Direct DERIVED_OWNED_BY on EC2 strictly beats parent Launch Template ownership.
			{"resource_uid": "cr:ec2:derived-beats-parent", "resource_label": "CloudResource", "tier_rank": tierDerived, "match_basis": MatchBasisDerivedOwnedBy, "confidence": ConfidenceDerived, "repository_id": "repository:r_direct", "repo_slug": "acme/direct"},
			{"resource_uid": "cr:ec2:derived-beats-parent", "resource_label": "CloudResource", "tier_rank": tierDerivedParentStateMatch, "match_basis": MatchBasisEC2LaunchTemplateOwner, "confidence": ConfidenceDerived, "repository_id": "repository:r_web", "repo_slug": "acme/infra-web"},
			// 4. Parent state_match (65) strictly beats parent state_backend (66) and parent owning_repo_id (67).
			{"resource_uid": "cr:ec2:parent-tier-order", "resource_label": "CloudResource", "tier_rank": tierDerivedParentStateMatch, "match_basis": MatchBasisEC2LaunchTemplateOwner, "confidence": ConfidenceDerived, "repository_id": "repository:r_match", "repo_slug": "acme/infra-match"},
			{"resource_uid": "cr:ec2:parent-tier-order", "resource_label": "CloudResource", "tier_rank": tierDerivedParentStateBackend, "match_basis": MatchBasisEC2AutoScalingGroupOwner, "confidence": ConfidenceDerived, "repository_id": "repository:r_backend", "repo_slug": "acme/infra-backend"},
			{"resource_uid": "cr:ec2:parent-tier-order", "resource_label": "CloudResource", "tier_rank": tierDerivedParentOwningRepoID, "match_basis": MatchBasisEC2AutoScalingGroupOwner, "confidence": ConfidenceDerived, "repository_id": "repository:r_prop", "repo_slug": "acme/infra-prop"},
			// 5. Convergence: both ASG and Launch Template point to the same repo -> single winner with merged evidence_kinds.
			{"resource_uid": "cr:ec2:converged", "resource_label": "CloudResource", "tier_rank": tierDerivedParentStateMatch, "match_basis": MatchBasisEC2LaunchTemplateOwner, "confidence": ConfidenceDerived, "repository_id": "repository:r_web", "repo_slug": "acme/infra-web", "evidence_kinds": []any{"ec2_instance_uses_launch_template", MatchBasisTerraformStateMatch}},
			{"resource_uid": "cr:ec2:converged", "resource_label": "CloudResource", "tier_rank": tierDerivedParentStateMatch, "match_basis": MatchBasisEC2AutoScalingGroupOwner, "confidence": ConfidenceDerived, "repository_id": "repository:r_web", "repo_slug": "acme/infra-web", "evidence_kinds": []any{"autoscaling_group_contains_instance", MatchBasisTerraformStateMatch}},
			// 6. Ambiguous (fail-closed): ASG and Launch Template disagree at the same parent tier.
			{"resource_uid": "cr:ec2:conflict", "resource_label": "CloudResource", "tier_rank": tierDerivedParentStateMatch, "match_basis": MatchBasisEC2LaunchTemplateOwner, "confidence": ConfidenceDerived, "repository_id": "repository:r_web", "repo_slug": "acme/infra-web"},
			{"resource_uid": "cr:ec2:conflict", "resource_label": "CloudResource", "tier_rank": tierDerivedParentStateMatch, "match_basis": MatchBasisEC2AutoScalingGroupOwner, "confidence": ConfidenceDerived, "repository_id": "repository:r_other", "repo_slug": "acme/infra-other"},
		},
		hydrateRows: []map[string]any{
			{"repository_id": "repository:r_web", "repository_name": "infra-web", "repo_slug": "acme/infra-web", "pattern": "*", "source_path": ".github/CODEOWNERS", "order_index": 0, "owner_ref": "@acme/web-team"},
			{"repository_id": "repository:r_direct", "repository_name": "direct", "repo_slug": "acme/direct", "pattern": "*", "source_path": ".github/CODEOWNERS", "order_index": 0, "owner_ref": "@acme/direct-team"},
			{"repository_id": "repository:r_match", "repository_name": "infra-match", "repo_slug": "acme/infra-match", "pattern": "*", "source_path": ".github/CODEOWNERS", "order_index": 0, "owner_ref": "@acme/match-team"},
		},
	}

	h := &Handler{Neo4j: g}
	rec := invokeResolve(t, h, `{"resources":["i-lt-only","i-direct-wins","i-derived-beats-parent","i-parent-tier-order","i-converged","i-conflict","i-unowned"]}`, nil, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var resp ResolveResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Results) != 7 {
		t.Fatalf("len(results) = %d, want 7", len(resp.Results))
	}

	// 1. Positive LT inheritance + display_name surfaced as resource.name + CODEOWNERS hydrated.
	r0 := resp.Results[0]
	if r0.Status != StatusResolved || r0.MatchBasis != MatchBasisEC2LaunchTemplateOwner || r0.Confidence != ConfidenceDerived || r0.RepositoryID != "repository:r_web" || r0.RepoSlug != "acme/infra-web" {
		t.Fatalf("i-lt-only = %+v", r0)
	}
	if r0.Resource == nil || r0.Resource.Name != "asg-web" || r0.Resource.ResourceID != "i-lt-only" {
		t.Fatalf("i-lt-only resource = %+v, want name=asg-web", r0.Resource)
	}
	if !slices.Equal(r0.DefaultCodeowners, []string{"@acme/web-team"}) {
		t.Fatalf("i-lt-only codeowners = %v, want [@acme/web-team]", r0.DefaultCodeowners)
	}

	// 2. Direct exact beats parent.
	r1 := resp.Results[1]
	if r1.Status != StatusResolved || r1.MatchBasis != MatchBasisOwningRepoID || r1.Confidence != ConfidenceExact || r1.RepositoryID != "repository:r_direct" {
		t.Fatalf("i-direct-wins = %+v", r1)
	}

	// 3. Direct DERIVED_OWNED_BY beats parent.
	r2 := resp.Results[2]
	if r2.Status != StatusResolved || r2.MatchBasis != MatchBasisDerivedOwnedBy || r2.Confidence != ConfidenceDerived || r2.RepositoryID != "repository:r_direct" {
		t.Fatalf("i-derived-beats-parent = %+v", r2)
	}

	// 4. Parent state_match beats parent state_backend and owning_repo_id.
	r3 := resp.Results[3]
	if r3.Status != StatusResolved || r3.RepositoryID != "repository:r_match" || r3.Confidence != ConfidenceDerived {
		t.Fatalf("i-parent-tier-order = %+v", r3)
	}

	// 5. Converged ASG + LT to same repo merges evidence_kinds into single winner.
	r4 := resp.Results[4]
	if r4.Status != StatusResolved || r4.RepositoryID != "repository:r_web" || r4.Confidence != ConfidenceDerived {
		t.Fatalf("i-converged = %+v", r4)
	}
	wantKinds := []string{"autoscaling_group_contains_instance", "ec2_instance_uses_launch_template", MatchBasisTerraformStateMatch}
	if !slices.Equal(r4.EvidenceKinds, wantKinds) {
		t.Fatalf("i-converged evidence_kinds = %v, want %v", r4.EvidenceKinds, wantKinds)
	}

	// 6. Conflicting parent owners fail closed as ambiguous.
	r5 := resp.Results[5]
	if r5.Status != StatusAmbiguous || r5.Reason != ReasonAmbiguousRepositoryOwnership || r5.Confidence != ConfidenceDerived || len(r5.Candidates) != 2 {
		t.Fatalf("i-conflict = %+v", r5)
	}

	// 7. Unowned EC2 instance stays unresolved with no_repository_owner.
	r6 := resp.Results[6]
	if r6.Status != StatusUnresolved || r6.Reason != ReasonNoRepositoryOwner {
		t.Fatalf("i-unowned = %+v", r6)
	}

	// Scoped caller without grant to r_web sees not_found and nil resource (zero existence oracle).
	scopedRec := invokeResolve(t, h, `{"resources":["i-lt-only"]}`, scopedAuthContext([]string{"repository:r_direct"}), false)
	if scopedRec.Code != http.StatusOK {
		t.Fatalf("scoped status = %d, want 200", scopedRec.Code)
	}
	var scopedResp ResolveResponse
	if err := json.Unmarshal(scopedRec.Body.Bytes(), &scopedResp); err != nil {
		t.Fatalf("scoped unmarshal: %v", err)
	}
	if scopedResp.Results[0].Status != StatusUnresolved || scopedResp.Results[0].Reason != ReasonNotFound || scopedResp.Results[0].Resource != nil {
		t.Fatalf("scoped i-lt-only = %+v, want unresolved not_found with nil resource", scopedResp.Results[0])
	}
}

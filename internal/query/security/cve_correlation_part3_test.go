// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	supplychain "github.com/eshu-hq/eshu-api/internal/query/supply/chain"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
)

func TestCVECorrelationBridgeSemanticsAndNotAffectedExclusion(t *testing.T) {
	t.Parallel()

	cloudDigest := "sha256:abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	cloudGraphForDigest := func(digest string) *fakeCVEGraph {
		return &fakeCVEGraph{
			handler: func(cypher string, _ map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "f.finding_type IN $finding_types"):
					return []map[string]any{
						{
							"uid":            "csf:ecr-bridge",
							"provider":       "aws",
							"source_service": "inspector2",
							"account_id":     "111122223333",
							"region":         "us-east-1",
							"finding_id":     "f-ecr-bridge",
							"dedup_key":      "dk-ecr-bridge",
							"finding_type":   "PACKAGE_VULNERABILITY/CVE-2024-3094",
							"severity_label": "CRITICAL",
							"severity_rank":  int64(5),
							"record_state":   "ACTIVE",
						},
					}, nil
				case strings.Contains(cypher, "MATCH (f:CloudSecurityFinding {uid: target_finding_uid})-[:AFFECTS]->(r:CloudResource)"):
					return []map[string]any{
						{
							"finding_uid":   "csf:ecr-bridge",
							"uid":           "aws:ecr:image:1",
							"arn":           "arn:aws:ecr:us-east-1:111122223333:repository/app/" + digest,
							"resource_id":   digest,
							"resource_type": "aws_ecr_image",
						},
					}, nil
				default:
					return nil, nil
				}
			},
		}
	}

	t.Run("unrelated_repo_image_sharing_cloud_digest_emits_no_direct_bridge", func(t *testing.T) {
		t.Parallel()
		h := &Handler{
			Neo4j: cloudGraphForDigest(cloudDigest),
			ImpactFindings: &fakeImpactStore{
				rows: []impact.FindingRow{
					{
						FindingID:     "finding-repo-a",
						CVEID:         "CVE-2024-3094",
						RepositoryID:  "repo-affected",
						SubjectDigest: "sha256:9999999999999999999999999999999999999999999999999999999999999999",
						Status:        "affected_exact",
					},
				},
			},
			ContainerImageIdentities: &fakeContainerStore{
				rows: []supplychain.ContainerImageIdentityRow{
					{
						IdentityID:          "img-unrelated",
						Digest:              cloudDigest,
						SourceRepositoryIDs: []string{"repo-unrelated"},
					},
				},
			},
			SBOMAttachments: &fakeSBOMStore{},
			Profile:         querycontract.ProfileLocalAuthoritative,
		}
		mux := http.NewServeMux()
		h.Mount(mux)
		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/cve/CVE-2024-3094/correlation", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var env struct {
			Data CVECorrelationResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !hasBridgeCode(env.Data.MissingBridges, "no_direct_code_to_cloud_artifact_bridge") {
			t.Fatalf("expected no_direct_code_to_cloud_artifact_bridge when image belongs to unrelated repo, got %+v", env.Data.MissingBridges)
		}
	})

	t.Run("git_repo_finding_without_subject_digest_bridges_via_container_source_repo", func(t *testing.T) {
		t.Parallel()
		h := &Handler{
			Neo4j: cloudGraphForDigest(cloudDigest),
			ImpactFindings: &fakeImpactStore{
				rows: []impact.FindingRow{
					{
						FindingID:    "finding-git-1",
						CVEID:        "CVE-2024-3094",
						RepositoryID: "repo-affected",
						Status:       "affected_exact",
					},
				},
			},
			ContainerImageIdentities: &fakeContainerStore{
				rows: []supplychain.ContainerImageIdentityRow{
					{
						IdentityID:          "img-verified",
						Digest:              cloudDigest,
						SourceRepositoryIDs: []string{"repo-affected"},
					},
				},
			},
			SBOMAttachments: &fakeSBOMStore{},
			Profile:         querycontract.ProfileLocalAuthoritative,
		}
		mux := http.NewServeMux()
		h.Mount(mux)
		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/cve/CVE-2024-3094/correlation", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var env struct {
			Data CVECorrelationResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if hasBridgeCode(env.Data.MissingBridges, "no_direct_code_to_cloud_artifact_bridge") {
			t.Fatalf("git-repo finding bridged via ContainerImageIdentity.SourceRepositoryIDs should not emit no_direct_code_to_cloud_artifact_bridge: %+v", env.Data.MissingBridges)
		}
	})

	t.Run("uppercase_subject_digest_matches_lowercase_cloud_digest", func(t *testing.T) {
		t.Parallel()
		upperDigest := strings.ToUpper(cloudDigest)
		h := &Handler{
			Neo4j: cloudGraphForDigest(cloudDigest),
			ImpactFindings: &fakeImpactStore{
				rows: []impact.FindingRow{
					{
						FindingID:     "finding-upper-1",
						CVEID:         "CVE-2024-3094",
						RepositoryID:  "repo-affected",
						SubjectDigest: upperDigest,
						Status:        "affected_exact",
					},
				},
			},
			ContainerImageIdentities: &fakeContainerStore{},
			SBOMAttachments:          &fakeSBOMStore{},
			Profile:                  querycontract.ProfileLocalAuthoritative,
		}
		mux := http.NewServeMux()
		h.Mount(mux)
		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/cve/CVE-2024-3094/correlation", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var env struct {
			Data CVECorrelationResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if hasBridgeCode(env.Data.MissingBridges, "no_direct_code_to_cloud_artifact_bridge") {
			t.Fatalf("uppercase SubjectDigest matching lowercase cloud digest should bridge: %+v", env.Data.MissingBridges)
		}
	})

	t.Run("not_affected_known_fixed_excluded_from_counts_and_correlation", func(t *testing.T) {
		t.Parallel()
		h := &Handler{
			Neo4j: cloudGraphForDigest(cloudDigest),
			ImpactFindings: &fakeImpactStore{
				rows: []impact.FindingRow{
					{
						FindingID:     "finding-fixed-1",
						CVEID:         "CVE-2024-3094",
						RepositoryID:  "repo-fixed",
						SubjectDigest: cloudDigest,
						Status:        "not_affected_known_fixed",
					},
				},
			},
			ContainerImageIdentities: &fakeContainerStore{},
			SBOMAttachments:          &fakeSBOMStore{},
			Profile:                  querycontract.ProfileLocalAuthoritative,
		}
		mux := http.NewServeMux()
		h.Mount(mux)
		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/cve/CVE-2024-3094/correlation", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var env struct {
			Data CVECorrelationResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if env.Data.Summary.CodeReposCount != 0 {
			t.Fatalf("CodeReposCount = %d, want 0 for not_affected_known_fixed", env.Data.Summary.CodeReposCount)
		}
		if env.Data.Summary.CorrelatesCodeAndCloud {
			t.Fatalf("CorrelatesCodeAndCloud = true, want false for not_affected_known_fixed")
		}
	})

	t.Run("mixed_cloud_digest_and_repo_only_code_finding_fetches_both_images_and_sboms", func(t *testing.T) {
		t.Parallel()
		cont := &fakeContainerStore{
			handler: func(filter supplychain.ContainerImageIdentityFilter) ([]supplychain.ContainerImageIdentityRow, error) {
				if slices.Contains(filter.Digests, cloudDigest) {
					return []supplychain.ContainerImageIdentityRow{{IdentityID: "img-digest", Digest: cloudDigest}}, nil
				}
				if slices.Contains(filter.SourceRepositoryIDs, "repo-only") {
					return []supplychain.ContainerImageIdentityRow{{IdentityID: "img-repo", Digest: "sha256:1111111111111111111111111111111111111111111111111111111111111111", SourceRepositoryIDs: []string{"repo-only"}}}, nil
				}
				return nil, nil
			},
		}
		sbom := &fakeSBOMStore{
			handler: func(filter supplychain.SBOMAttestationAttachmentFilter) (supplychain.SBOMAttestationAttachmentPage, error) {
				if slices.Contains(filter.SubjectDigests, cloudDigest) {
					return supplychain.SBOMAttestationAttachmentPage{
						Attachments: []supplychain.SBOMAttestationAttachmentRow{{AttachmentID: "att-digest", SubjectDigest: cloudDigest}},
					}, nil
				}
				if slices.Contains(filter.RepositoryIDs, "repo-only") {
					return supplychain.SBOMAttestationAttachmentPage{
						Attachments: []supplychain.SBOMAttestationAttachmentRow{{AttachmentID: "att-repo", SubjectDigest: "sha256:1111111111111111111111111111111111111111111111111111111111111111"}},
					}, nil
				}
				return supplychain.SBOMAttestationAttachmentPage{}, nil
			},
		}
		h := &Handler{
			Neo4j: cloudGraphForDigest(cloudDigest),
			ImpactFindings: &fakeImpactStore{
				rows: []impact.FindingRow{
					{
						FindingID:    "finding-repo-only",
						CVEID:        "CVE-2024-3094",
						RepositoryID: "repo-only",
						Status:       "affected_exact",
					},
				},
			},
			ContainerImageIdentities: cont,
			SBOMAttachments:          sbom,
			Profile:                  querycontract.ProfileLocalAuthoritative,
		}
		mux := http.NewServeMux()
		h.Mount(mux)
		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/cve/CVE-2024-3094/correlation", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var env struct {
			Data CVECorrelationResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if env.Data.Summary.ContainerImagesCount != 2 {
			t.Fatalf("ContainerImagesCount = %d, want 2 (digest + repo lookup)", env.Data.Summary.ContainerImagesCount)
		}
		if env.Data.Summary.SBOMAttachmentsCount != 2 {
			t.Fatalf("SBOMAttachmentsCount = %d, want 2 (digest + repo lookup)", env.Data.Summary.SBOMAttachmentsCount)
		}
	})
}

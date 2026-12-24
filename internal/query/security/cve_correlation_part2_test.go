// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	supplychain "github.com/eshu-hq/eshu-api/internal/query/supply/chain"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/advisory"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestCorrelateCVECodeOnlyCloudOnlyAndOverlapping(t *testing.T) {
	t.Parallel()

	t.Run("code_only_with_repo_hydration_and_missing_cloud_bridge", func(t *testing.T) {
		t.Parallel()
		h := &Handler{
			Neo4j: &fakeCVEGraph{},
			Content: &fakeRepoNameContentStore{
				entries: []querycontract.RepositoryCatalogEntry{
					{ID: "repo-1", Name: "payments-api", RepoSlug: "acme/payments-api"},
				},
			},
			AdvisoryEvidence: &fakeAdvisoryStore{
				rows: []advisory.EvidenceRow{
					{
						CanonicalID: "CVE-2024-3094",
						CVEIDs:      []string{"CVE-2024-3094"},
						GHSAIDs:     []string{"GHSA-1111-2222-3333"},
						Sources:     []advisory.SourceEvidence{{Source: "nvd", SeverityLabel: "CRITICAL", CVSSScore: 10.0}},
						EPSS:        []advisory.EPSSObservation{{Source: "first", Probability: "0.91", Percentile: "0.99", ScoreDate: "2026-12-01"}},
						KEV:         []advisory.KEVObservation{{DateAdded: "2024-03-29"}},
					},
				},
			},
			ImpactFindings: &fakeImpactStore{
				rows: []impact.FindingRow{
					{
						FindingID:       "finding-1",
						CVEID:           "CVE-2024-3094",
						RepositoryID:    "repo-1",
						PackageID:       "pkg:npm/xz-utils",
						PackageName:     "xz-utils",
						Ecosystem:       "npm",
						ObservedVersion: "5.6.0",
						FixedVersion:    "5.6.2",
						Status:          "affected_exact",
						PriorityBucket:  "critical",
						KnownExploited:  true,
					},
				},
			},
			SecurityAlerts: &fakeAlertStore{
				rows: []supplychain.SecurityAlertReconciliationRow{
					{
						ReconciliationID:     "rec-1",
						ReconciliationStatus: "matched",
						ProviderAlert: supplychain.ProviderSecurityAlertRow{
							Provider:        "github_dependabot",
							ProviderAlertID: "42",
							ProviderState:   "open",
							RepositoryID:    "repo-1",
							PackageName:     "xz-utils",
							Severity:        "critical",
						},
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
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data CVECorrelationResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if env.Data.Vulnerability == nil || !env.Data.Vulnerability.KnownExploited || env.Data.Vulnerability.CVSSScore != 10.0 {
			t.Fatalf("vulnerability = %+v", env.Data.Vulnerability)
		}
		if len(env.Data.CodeImpact) != 1 || env.Data.CodeImpact[0].RepositoryName != "acme/payments-api" {
			t.Fatalf("code_impact = %+v", env.Data.CodeImpact)
		}
		if env.Data.Summary.CodeReposCount != 1 || env.Data.Summary.AlertsCount != 1 || env.Data.Summary.CloudFindingsCount != 0 || env.Data.Summary.CorrelatesCodeAndCloud {
			t.Fatalf("summary = %+v", env.Data.Summary)
		}
		if !hasBridgeCode(env.Data.MissingBridges, "no_cloud_findings") || !hasBridgeCode(env.Data.MissingBridges, "no_oci_source_label") {
			t.Fatalf("missing_bridges = %+v", env.Data.MissingBridges)
		}
	})

	t.Run("cloud_only_inspector2_package_vulnerability_and_toxic_host", func(t *testing.T) {
		t.Parallel()
		fg := &fakeCVEGraph{
			handler: func(cypher string, params map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "f.finding_type IN $finding_types"):
					return []map[string]any{
						{
							"uid":            "csf:1",
							"provider":       "aws",
							"source_service": "inspector2",
							"account_id":     "111122223333",
							"region":         "us-east-1",
							"finding_id":     "arn:aws:inspector2:us-east-1:111122223333:finding/f1",
							"dedup_key":      "dk1",
							"finding_type":   "PACKAGE_VULNERABILITY/CVE-2024-3094",
							"severity_label": "CRITICAL",
							"severity_rank":  int64(5),
							"record_state":   "ACTIVE",
							"title":          "CVE-2024-3094 - xz-utils",
						},
					}, nil
				case strings.Contains(cypher, "MATCH (f:CloudSecurityFinding {uid: target_finding_uid})-[:AFFECTS]->(r:CloudResource)"):
					return []map[string]any{
						{
							"finding_uid":   "csf:1",
							"uid":           "aws:ec2:i-0123456789abcdef0",
							"arn":           "arn:aws:ec2:us-east-1:111122223333:instance/i-0123456789abcdef0",
							"resource_id":   "i-0123456789abcdef0",
							"resource_type": "aws_ec2_instance",
						},
					}, nil
				case strings.Contains(cypher, "ToxicCombinationFinding"):
					return []map[string]any{
						{
							"uid":          "tcf:1",
							"rule_id":      "public_ec2_admin_iam",
							"title":        "Internet-exposed EC2 with broad IAM",
							"severity":     "critical",
							"risk_score":   int64(95),
							"factor_count": int64(3),
							"host_uid":     "aws:ec2:i-0123456789abcdef0",
							"host_arn":     "arn:aws:ec2:us-east-1:111122223333:instance/i-0123456789abcdef0",
							"account_id":   "111122223333",
							"region":       "us-east-1",
						},
					}, nil
				default:
					return nil, nil
				}
			},
		}
		h := &Handler{
			Neo4j:          fg,
			ImpactFindings: &fakeImpactStore{},
			Profile:        querycontract.ProfileLocalAuthoritative,
		}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/cve/CVE-2024-3094/correlation", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data CVECorrelationResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if env.Data.Summary.CloudFindingsCount != 1 || env.Data.Summary.ToxicHostsCount != 1 || len(env.Data.Summary.CloudAccounts) != 1 {
			t.Fatalf("summary = %+v", env.Data.Summary)
		}
		if !hasBridgeCode(env.Data.MissingBridges, "no_code_findings") {
			t.Fatalf("expected no_code_findings in missing_bridges: %+v", env.Data.MissingBridges)
		}
		// Verify Inspector2 finding_type anchor param was constructed properly.
		matchedFindingQuery := false
		for _, call := range fg.calls {
			if strings.Contains(call.cypher, "f.finding_type IN $finding_types") {
				matchedFindingQuery = true
				types, _ := call.params["finding_types"].([]string)
				if len(types) != 2 || types[0] != "PACKAGE_VULNERABILITY/CVE-2024-3094" || types[1] != "CVE-2024-3094" {
					t.Fatalf("finding_types = %v", call.params["finding_types"])
				}
			}
		}
		if !matchedFindingQuery {
			t.Fatalf("expected cloud findings query using finding_type IN $finding_types")
		}
	})

	t.Run("overlapping_code_and_cloud_with_and_without_oci_sbom_bridge", func(t *testing.T) {
		t.Parallel()
		digest := "sha256:abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
		fg := &fakeCVEGraph{
			handler: func(cypher string, _ map[string]any) ([]map[string]any, error) {
				if strings.Contains(cypher, "f.finding_type IN $finding_types") {
					return []map[string]any{
						{
							"uid":            "csf:ecr1",
							"provider":       "aws",
							"source_service": "inspector2",
							"account_id":     "111122223333",
							"region":         "us-east-1",
							"finding_id":     "f-ecr-1",
							"dedup_key":      "dk-ecr-1",
							"finding_type":   "PACKAGE_VULNERABILITY/CVE-2024-3094",
							"severity_label": "CRITICAL",
							"severity_rank":  int64(5),
							"record_state":   "ACTIVE",
						},
					}, nil
				}
				return nil, nil
			},
		}
		// Case A: WITH verified OCI image + SBOM attachment.
		hWithBridge := &Handler{
			Neo4j: fg,
			ImpactFindings: &fakeImpactStore{
				rows: []impact.FindingRow{
					{
						FindingID:     "finding-img-1",
						CVEID:         "CVE-2024-3094",
						RepositoryID:  "repo-1",
						SubjectDigest: digest,
						PackageName:   "openssl",
						Status:        "affected_exact",
					},
				},
			},
			ContainerImageIdentities: &fakeContainerStore{
				rows: []supplychain.ContainerImageIdentityRow{
					{
						IdentityID:               "img-1",
						Digest:                   digest,
						ImageRef:                 "111122223333.dkr.ecr.us-east-1.amazonaws.com/app@" + digest,
						SourceRepositoryIDs:      []string{"repo-1"},
						SourceRevisionProvenance: "oci_config_source_label",
					},
				},
			},
			SBOMAttachments: &fakeSBOMStore{
				page: supplychain.SBOMAttestationAttachmentPage{
					Attachments: []supplychain.SBOMAttestationAttachmentRow{
						{
							AttachmentID:     "att-1",
							SubjectDigest:    digest,
							DocumentID:       "sbom-doc-1",
							AttachmentStatus: "attached",
							Format:           "spdx",
						},
					},
				},
			},
			Profile: querycontract.ProfileLocalAuthoritative,
		}
		mux := http.NewServeMux()
		hWithBridge.Mount(mux)
		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/cve/CVE-2024-3094/correlation", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("with bridge status = %d, want 200", rec.Code)
		}
		var envA struct {
			Data CVECorrelationResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &envA); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !envA.Data.Summary.CorrelatesCodeAndCloud || envA.Data.Summary.ContainerImagesCount != 1 || envA.Data.Summary.SBOMAttachmentsCount != 1 {
			t.Fatalf("summary = %+v", envA.Data.Summary)
		}
		if hasBridgeCode(envA.Data.MissingBridges, "no_oci_source_label") || hasBridgeCode(envA.Data.MissingBridges, "no_sbom_attachment") {
			t.Fatalf("unexpected missing OCI/SBOM bridge when present: %+v", envA.Data.MissingBridges)
		}

		// Case B: Ambiguous / unbridged overlap (both code and cloud match CVE, no OCI/SBOM link).
		hNoBridge := &Handler{
			Neo4j:                    fg,
			ImpactFindings:           hWithBridge.ImpactFindings,
			ContainerImageIdentities: &fakeContainerStore{},
			SBOMAttachments:          &fakeSBOMStore{},
			Profile:                  querycontract.ProfileLocalAuthoritative,
		}
		muxB := http.NewServeMux()
		hNoBridge.Mount(muxB)
		reqB := httptest.NewRequest(http.MethodGet, "/api/v0/security/cve/CVE-2024-3094/correlation", nil)
		reqB.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		recB := httptest.NewRecorder()
		muxB.ServeHTTP(recB, reqB)
		var envB struct {
			Data CVECorrelationResponse `json:"data"`
		}
		if err := json.Unmarshal(recB.Body.Bytes(), &envB); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !envB.Data.Summary.CorrelatesCodeAndCloud {
			t.Fatalf("expected correlates_code_and_cloud=true")
		}
		for _, wantCode := range []string{"no_oci_source_label", "no_sbom_attachment", "no_k8s_workload_link", "no_direct_code_to_cloud_artifact_bridge"} {
			if !hasBridgeCode(envB.Data.MissingBridges, wantCode) {
				t.Fatalf("missing expected bridge %q in %+v", wantCode, envB.Data.MissingBridges)
			}
		}
	})
}

func TestCVECorrelationScopedTokenIsolationAndSpan(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	origTracer := queryHandlerTracer
	queryHandlerTracer = tp.Tracer("test")
	t.Cleanup(func() {
		queryHandlerTracer = origTracer
		_ = tp.Shutdown(context.Background())
	})

	fg := &fakeCVEGraph{}
	imp := &fakeImpactStore{
		rows: []impact.FindingRow{
			{
				FindingID:    "finding-scoped-1",
				CVEID:        "CVE-2024-3094",
				RepositoryID: "repo-allowed",
				Status:       "affected_exact",
			},
		},
	}
	al := &fakeAlertStore{}
	cont := &fakeContainerStore{}
	sbom := &fakeSBOMStore{}
	h := &Handler{
		Neo4j:                    fg,
		ImpactFindings:           imp,
		SecurityAlerts:           al,
		ContainerImageIdentities: cont,
		SBOMAttachments:          sbom,
		Profile:                  querycontract.ProfileLocalAuthoritative,
	}
	mux := http.NewServeMux()
	h.Mount(mux)

	scopedCtx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
		Mode:                 auth.AuthModeScoped,
		AllowedRepositoryIDs: []string{"repo-allowed"},
		AllowedScopeIDs:      []string{"scope:aws:111122223333"},
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v0/security/cve/CVE-2024-3094/correlation", nil).WithContext(scopedCtx)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if len(imp.lastFilter.AllowedRepositoryIDs) != 1 || imp.lastFilter.AllowedRepositoryIDs[0] != "repo-allowed" {
		t.Fatalf("impact filter AllowedRepositoryIDs = %v", imp.lastFilter.AllowedRepositoryIDs)
	}
	if len(al.lastFilter.AllowedSourceRepositoryIDs) == 0 {
		t.Fatalf("alert filter AllowedSourceRepositoryIDs empty for scoped caller")
	}
	if len(cont.filters) == 0 || len(cont.filters[0].AllowedSourceRepositoryIDs) == 0 {
		t.Fatalf("container filter missing AllowedSourceRepositoryIDs for scoped caller: %+v", cont.filters)
	}
	if len(sbom.filters) == 0 || len(sbom.filters[0].AllowedSourceRepositoryIDs) == 0 {
		t.Fatalf("sbom filter missing AllowedSourceRepositoryIDs for scoped caller: %+v", sbom.filters)
	}
	if len(fg.calls) == 0 || !strings.Contains(fg.calls[0].cypher, "f.scope_id IN $allowed_scope_ids") {
		t.Fatalf("graph call missing scoped predicate: %+v", fg.calls)
	}
	if !strings.Contains(fg.calls[0].cypher, "CALL {") || !strings.Contains(fg.calls[0].cypher, "UNION") {
		t.Fatalf("expected CALL { ... UNION ... } index-seek union in CVE cloud query, got:\n%s", fg.calls[0].cypher)
	}
	foundSpan := false
	for _, s := range recorder.Ended() {
		if s.Name() == telemetry.SpanQuerySecurityCVECorrelation {
			foundSpan = true
			break
		}
	}
	if !foundSpan {
		t.Fatalf("expected span %q", telemetry.SpanQuerySecurityCVECorrelation)
	}
}

func TestCVECorrelationSupportsUnavailableReturns503RetryAfter(t *testing.T) {
	t.Parallel()

	h := &Handler{
		Neo4j:          &fakeCVEGraph{},
		ImpactFindings: &fakeImpactStore{err: impact.ErrFindingSupportsUnavailable},
		Profile:        querycontract.ProfileLocalAuthoritative,
	}
	mux := http.NewServeMux()
	h.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/security/cve/CVE-2024-3094/correlation", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") != "30" {
		t.Fatalf("Retry-After = %q, want 30", rec.Header().Get("Retry-After"))
	}
}

func hasBridgeCode(bridges []MissingBridge, code string) bool {
	for _, b := range bridges {
		if b.Code == code {
			return true
		}
	}
	return false
}

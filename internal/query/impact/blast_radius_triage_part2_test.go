// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/impact/host"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestHostBlastRadiusScopedAdmissionParityAnchorAndPushdown(t *testing.T) {
	t.Parallel()

	t.Run("aws-scope token admitted via ToxicCombinationFinding without synthetic CloudResource.scope_id", func(t *testing.T) {
		t.Parallel()
		graph := &fakeHostGraph{
			fn: func(_ int, cypher string, params map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "imds_v2_required"):
					return []map[string]any{{
						"uid": "host-aws-only", "arn": "arn:aws:ec2:us-east-1:111:instance/i-aws",
						"resource_id": "i-aws", "resource_type": "aws_ec2_instance",
					}}, nil
				case strings.Contains(cypher, "n.uid IN $uids"):
					return nil, nil
				case strings.Contains(cypher, "WHERE f.host_uid = $uid AND f.scope_id IN $granted_scope_ids"):
					return []map[string]any{{"uid": "tcf:aws-1"}}, nil
				case strings.Contains(cypher, "ToxicCombinationFinding") && strings.Contains(cypher, "WHERE f.host_uid = $uid"):
					return []map[string]any{{
						"uid": "tcf:aws-1", "rule_id": "internet_exposed_imds_v1_admin", "title": "Public IMDSv1",
						"severity": "critical", "risk_score": int64(95), "factor_count": int64(3),
						"scope_id": "scope-aws-1",
					}}, nil
				default:
					return nil, nil
				}
			},
		}
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		awsCtx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
			Mode:            auth.AuthModeScoped,
			AllowedScopeIDs: []string{"scope-aws-1"},
		})
		rec := postHostBlastRadius(t, mux, `{"uid":"host-aws-only"}`, awsCtx)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data host.Response `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !env.Data.Found || len(env.Data.HostPostureAndCVEs.ToxicCombinations) != 1 {
			t.Fatalf("expected AWS-scope token admitted via ToxicCombinationFinding probe, got found=%v findings=%+v", env.Data.Found, env.Data.HostPostureAndCVEs.ToxicCombinations)
		}
	})

	t.Run("repo-only token denied foreign ToxicCombinationFinding and marks withheld_sections", func(t *testing.T) {
		t.Parallel()
		graph := &fakeHostGraph{
			fn: func(_ int, cypher string, params map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "imds_v2_required"):
					return []map[string]any{{
						"uid": "host-repo-owned", "resource_id": "i-repo", "resource_type": "aws_ec2_instance",
					}}, nil
				case strings.Contains(cypher, "n.uid IN $uids"):
					return []map[string]any{{"uid": "host-repo-owned", "repo_id": "repo-owned"}}, nil
				case strings.Contains(cypher, "ToxicCombinationFinding") && strings.Contains(cypher, "WHERE f.host_uid = $uid"):
					return []map[string]any{{
						"uid": "tcf:foreign", "rule_id": "rule-x", "title": "Foreign secret",
						"severity": "critical", "risk_score": int64(99), "factor_count": int64(3),
						"scope_id": "scope-foreign-2",
					}}, nil
				default:
					return nil, nil
				}
			},
		}
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		repoCtx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
			Mode:                 auth.AuthModeScoped,
			AllowedRepositoryIDs: []string{"repo-owned"},
		})
		rec := postHostBlastRadius(t, mux, `{"uid":"host-repo-owned"}`, repoCtx)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data host.Response `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !env.Data.Found {
			t.Fatalf("expected repo-owned host to be found")
		}
		if len(env.Data.HostPostureAndCVEs.ToxicCombinations) != 0 {
			t.Fatalf("repo-only token leaked foreign ToxicCombinationFinding: %+v", env.Data.HostPostureAndCVEs.ToxicCombinations)
		}
		if !slices.Contains(env.Data.WithheldSections, "toxic_combinations") {
			t.Fatalf("expected toxic_combinations in withheld_sections, got %v", env.Data.WithheldSections)
		}
	})

	t.Run("non-EC2 entry point anchors toxic findings strictly on f.host_uid and returns zero", func(t *testing.T) {
		t.Parallel()
		graph := &fakeHostGraph{
			fn: func(_ int, cypher string, params map[string]any) ([]map[string]any, error) {
				if strings.Contains(cypher, "INVOLVES_RESOURCE") {
					t.Fatalf("toxic query must anchor on f.host_uid = $uid, never traverse INVOLVES_RESOURCE: %s", cypher)
				}
				switch {
				case strings.Contains(cypher, "imds_v2_required"):
					return []map[string]any{{
						"uid": "alb-1", "resource_id": "alb-1", "resource_type": "aws_elbv2_load_balancer",
					}}, nil
				default:
					return nil, nil
				}
			},
		}
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		rec := postHostBlastRadius(t, mux, `{"uid":"alb-1"}`, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data host.Response `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(env.Data.HostPostureAndCVEs.ToxicCombinations) != 0 {
			t.Fatalf("non-EC2 entry point must return 0 downstream host findings, got %+v", env.Data.HostPostureAndCVEs.ToxicCombinations)
		}
	})

	t.Run("scoped Cypher pushdown and pre-auth over-fetch mark truth.Truncated without dropping owned rows", func(t *testing.T) {
		t.Parallel()
		graph := &fakeHostGraph{
			fn: func(_ int, cypher string, params map[string]any) ([]map[string]any, error) {
				switch {
				case strings.Contains(cypher, "imds_v2_required"):
					return []map[string]any{{
						"uid": "host-b", "name": "shared", "labels": []any{"CloudResource"},
					}, {
						"uid": "host-a", "name": "shared", "labels": []any{"CloudResource"}, "indirect_exposure_scope_id": "scope-a",
					}}, nil
				case strings.Contains(cypher, "WorkloadInstance)-[:USES]->"):
					if !strings.Contains(cypher, "$grant_ids") {
						t.Fatalf("scoped workload ownership query must push $grant_ids filter before LIMIT: %s", cypher)
					}
					return []map[string]any{
						{"instance_id": "wi-a", "repo_id": "repo-a", "def_repo_id": "repo-a"},
					}, nil
				case strings.Contains(cypher, "CAN_REACH_LATERALLY"):
					// Leading unowned peer before owned peer when limit=1: over-fetch must rescue db-owned.
					return []map[string]any{
						{"peer_uid": "db-0-foreign", "peer_labels": []any{"CloudResource"}},
						{"peer_uid": "db-1-owned", "peer_labels": []any{"CloudResource"}},
						{"peer_uid": "db-2-owned", "peer_labels": []any{"CloudResource"}},
					}, nil
				case strings.Contains(cypher, "n.uid IN $uids"):
					return []map[string]any{
						{"uid": "host-a", "repo_id": "repo-a"},
						{"uid": "db-1-owned", "repo_id": "repo-a"},
						{"uid": "db-2-owned", "repo_id": "repo-a"},
					}, nil
				default:
					return nil, nil
				}
			},
		}
		h := &Handler{Neo4j: graph, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		ctx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
			Mode:                 auth.AuthModeScoped,
			AllowedScopeIDs:      []string{"scope-a"},
			AllowedRepositoryIDs: []string{"repo-a"},
		})
		rec := postHostBlastRadius(t, mux, `{"hostname":"shared","limit":1}`, ctx)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data  host.Response                `json:"data"`
			Truth *querycontract.TruthEnvelope `json:"truth"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !env.Data.Found || env.Data.Host == nil || env.Data.Host.UID != "host-a" {
			t.Fatalf("expected owned candidate host-a over-fetched past unowned host-b, got %+v", env.Data.Host)
		}
		if len(env.Data.VPCLateralReachability.LateralPeers) != 1 || env.Data.VPCLateralReachability.LateralPeers[0].Peer.UID != "db-1-owned" {
			t.Fatalf("expected owned lateral peer db-1-owned at limit=1, got %+v", env.Data.VPCLateralReachability.LateralPeers)
		}
		if env.Truth == nil || !env.Truth.Truncated {
			t.Fatalf("expected truth.Truncated=true when second owned lateral peer was sliced off, got %+v", env.Truth)
		}
	})
}

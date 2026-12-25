// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestSecurityGroupsPostureFiltersAndAttachments(t *testing.T) {
	t.Parallel()

	fg := &fakeCVEGraph{
		handler: func(cypher string, params map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "MATCH (sg:CloudResource {resource_type: 'aws_ec2_security_group'})"):
				return []map[string]any{
					{"uid": "sg:open", "arn": "arn:aws:ec2:us-east-1:111111111111:security-group/sg-open", "resource_id": "sg-open", "name": "open-db-ssh", "account_id": "111111111111", "region": "us-east-1"},
					{"uid": "sg:unused", "arn": "arn:aws:ec2:us-east-1:111111111111:security-group/sg-unused", "resource_id": "sg-unused", "name": "orphan-sg", "account_id": "111111111111", "region": "us-east-1"},
				}, nil
			case strings.Contains(cypher, "ALLOWS_INGRESS|ALLOWS_EGRESS"):
				return []map[string]any{
					{
						"sg_uid": "sg:open", "rel_type": "ALLOWS_INGRESS", "rule_uid": "rule:ssh",
						"direction": "ingress", "ip_protocol": "tcp", "from_port": int64(22), "to_port": int64(22),
						"source_kind": "cidr", "rule_is_internet": true, "cidr": "0.0.0.0/0", "cidr_is_internet": true,
					},
					{
						"sg_uid": "sg:open", "rel_type": "ALLOWS_INGRESS", "rule_uid": "rule:pg",
						"direction": "ingress", "ip_protocol": "tcp", "from_port": int64(5432), "to_port": int64(5432),
						"source_kind": "cidr", "rule_is_internet": true, "cidr": "0.0.0.0/0", "cidr_is_internet": true,
					},
					{
						"sg_uid": "sg:open", "rel_type": "ALLOWS_EGRESS", "rule_uid": "rule:egress",
						"direction": "egress", "ip_protocol": "-1", "source_kind": "cidr",
						"rule_is_internet": true, "cidr": "0.0.0.0/0", "cidr_is_internet": true,
					},
				}, nil
			case strings.Contains(cypher, "AWS_ec2_network_interface_uses_security_group"):
				return []map[string]any{
					{"sg_uid": "sg:open", "eni_uid": "eni:1", "eni_id": "eni-001"},
				}, nil
			case strings.Contains(cypher, "AWS_ec2_network_interface_attached_to_resource"):
				return []map[string]any{
					{"eni_uid": "eni:1", "resource_uid": "ec2:1", "resource_id": "i-001", "resource_type": "aws_ec2_instance", "resource_name": "app-1"},
				}, nil
			case strings.Contains(cypher, "aws_organizations_account"):
				return []map[string]any{
					{"account_id": "111111111111", "account_name": "acme-prod"},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	h := &Handler{Neo4j: fg, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	h.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/security/network/security-groups?risk=ssh", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data SecurityGroupsResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(env.Data.SecurityGroups) != 1 || env.Data.SecurityGroups[0].ResourceID != "sg-open" {
		t.Fatalf("ssh-filtered groups = %+v", env.Data.SecurityGroups)
	}
	sg := env.Data.SecurityGroups[0]
	if sg.AccountName != "acme-prod" || sg.AttachedENICount != 1 || len(sg.IngressRules) != 2 || len(sg.EgressRules) != 1 {
		t.Fatalf("sg detail mismatch: %+v", sg)
	}
	for _, wantFlag := range []string{"db_ports", "public_all_egress", "public_non_web", "ssh"} {
		if !strings.Contains(strings.Join(sg.RiskFlags, ","), wantFlag) {
			t.Fatalf("missing risk flag %q in %+v", wantFlag, sg.RiskFlags)
		}
	}

	// Filter risk=unused returns only sg-unused.
	reqUnused := httptest.NewRequest(http.MethodGet, "/api/v0/security/network/security-groups?risk=unused&include_rules=false", nil)
	reqUnused.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	recUnused := httptest.NewRecorder()
	mux.ServeHTTP(recUnused, reqUnused)
	if recUnused.Code != http.StatusOK {
		t.Fatalf("unused status = %d, want 200", recUnused.Code)
	}
	var envUnused struct {
		Data SecurityGroupsResponse `json:"data"`
	}
	if err := json.Unmarshal(recUnused.Body.Bytes(), &envUnused); err != nil {
		t.Fatalf("unmarshal unused: %v", err)
	}
	if len(envUnused.Data.SecurityGroups) != 1 || envUnused.Data.SecurityGroups[0].ResourceID != "sg-unused" || envUnused.Data.SecurityGroups[0].IngressRules != nil {
		t.Fatalf("unused result unexpected: %+v", envUnused.Data.SecurityGroups)
	}

	// Invalid risk -> 400.
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, httptest.NewRequest(http.MethodGet, "/api/v0/security/network/security-groups?risk=unknown", nil))
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("bad risk status = %d, want 400", recBad.Code)
	}
}

func TestCloudflareEdgePostureAndDownstreamToxicHosts(t *testing.T) {
	t.Parallel()

	fg := &fakeCVEGraph{
		handler: func(cypher string, params map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "AS total_dns_records"):
				return []map[string]any{
					{
						"total_dns_records":   int64(2),
						"proxied_records":     int64(1),
						"origin_bypass_risks": int64(1),
						"protected_records":   int64(0),
					},
				}, nil
			case strings.Contains(cypher, "resource_type: 'cloudflare_dns_record'"):
				return []map[string]any{
					{
						"uid":                  "cf:dns:1",
						"resource_id":          "dns-1",
						"name":                 "api.example.com",
						"account_id":           "cf-acct-1",
						"state":                "active",
						"proxied":              true,
						"origin_bypass_state":  "bypass_risk",
						"origin_bypass_risk":   true,
						"origin_bypass_reason": "origin_security_group_open_to_internet_without_edge_secret_header",
						"matched_origin_uid":   "aws:111111111111:us-east-1:aws_alb:alb-1",
					},
				}, nil
			case strings.Contains(cypher, "r.resource_type = $resource_type"):
				switch params["resource_type"] {
				case "cloudflare_zone":
					return []map[string]any{
						{"uid": "cf:zone:1", "resource_id": "z-1", "resource_type": "cloudflare_zone", "name": "example.com", "account_id": "cf-acct-1", "state": "active"},
					}, nil
				case "cloudflare_waf_ruleset":
					return []map[string]any{
						{"uid": "cf:waf:1", "resource_id": "waf-1", "resource_type": "cloudflare_waf_ruleset", "name": "managed-waf", "account_id": "cf-acct-1", "state": "active"},
					}, nil
				case "cloudflare_access_app":
					return []map[string]any{
						{"uid": "cf:app:1", "resource_id": "app-1", "resource_type": "cloudflare_access_app", "name": "admin-portal", "account_id": "cf-acct-1", "state": "active"},
					}, nil
				}
				return nil, nil
			case strings.Contains(cypher, "EXPOSED_VIA"):
				return []map[string]any{
					{"origin_uid": "aws:111111111111:us-east-1:aws_alb:alb-1", "host_uid": "host:toxic-1"},
					{"origin_uid": "aws:111111111111:us-east-1:aws_alb:alb-1", "host_uid": "host:clean-2"},
				}, nil
			case strings.Contains(cypher, "ToxicCombinationFinding"):
				return []map[string]any{
					{"host_uid": "host:toxic-1"},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	h := &Handler{Neo4j: fg, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	h.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/security/edge/cloudflare?proxied=true&origin_bypass_risk=true", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data CloudflareEdgeResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(env.Data.DNSRecords) != 1 || env.Data.DNSRecords[0].DownstreamToxicHostCount != 1 || !env.Data.DNSRecords[0].OriginBypassRisk {
		t.Fatalf("dns_records mismatch: %+v", env.Data.DNSRecords)
	}
	if env.Data.Summary.ZonesCount != 1 || env.Data.Summary.WAFRulesetsCount != 1 || env.Data.Summary.AccessAppsCount != 1 || env.Data.Summary.DownstreamToxicHost != 1 {
		t.Fatalf("summary mismatch: %+v", env.Data.Summary)
	}

	// Invalid state -> 400.
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, httptest.NewRequest(http.MethodGet, "/api/v0/security/edge/cloudflare?origin_bypass_state=invalid", nil))
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("bad origin_bypass_state status = %d, want 400", recBad.Code)
	}
}

func TestSecurityPaginationContinuationAndMetadata(t *testing.T) {
	t.Parallel()

	t.Run("findings summary limit offset next_offset and pagination", func(t *testing.T) {
		t.Parallel()
		var gotOffset, gotMaxGroups any
		fg := &fakeCVEGraph{
			handler: func(cypher string, params map[string]any) ([]map[string]any, error) {
				if strings.Contains(cypher, "total_groups") {
					return []map[string]any{{"total_findings": int64(30), "total_groups": int64(5)}}, nil
				}
				if !strings.Contains(cypher, "RETURN group_key AS key") {
					return nil, nil
				}
				gotOffset = params["offset"]
				gotMaxGroups = params["max_groups"]
				return []map[string]any{
					{"key": "acct-2", "count": int64(10), "high_count": int64(10)},
					{"key": "acct-3", "count": int64(8), "medium_count": int64(8)},
					{"key": "acct-4", "count": int64(6), "low_count": int64(6)},
				}, nil
			},
		}
		h := &Handler{Neo4j: fg, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/findings/summary?group_by=account_id&limit=2&offset=1", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		if gotOffset != 1 || gotMaxGroups != 3 {
			t.Fatalf("params offset=%v max_groups=%v, want 1 and 3", gotOffset, gotMaxGroups)
		}
		var env struct {
			Data SecurityFindingsSummaryResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if env.Data.Count != 2 || env.Data.Limit != 2 || env.Data.Offset != 1 || !env.Data.Truncated {
			t.Fatalf("summary page = %+v", env.Data)
		}
		if env.Data.NextOffset == nil || *env.Data.NextOffset != 3 {
			t.Fatalf("next_offset = %v, want 3", env.Data.NextOffset)
		}
		if env.Data.Pagination.Mode != "offset" || env.Data.Pagination.TotalCount != 5 || !env.Data.Pagination.HasMore {
			t.Fatalf("pagination = %+v", env.Data.Pagination)
		}
	})

	t.Run("remediation top-actions offset next_offset and global rank", func(t *testing.T) {
		t.Parallel()
		fg := &fakeCVEGraph{
			handler: func(cypher string, _ map[string]any) ([]map[string]any, error) {
				if strings.Contains(cypher, "CloudSecurityFinding") {
					return []map[string]any{
						{"uid": "f1", "finding_type": "t1", "severity_label": "CRITICAL", "severity_rank": int64(5), "account_id": "a1"},
						{"uid": "f2", "finding_type": "t2", "severity_label": "HIGH", "severity_rank": int64(4), "account_id": "a1"},
						{"uid": "f3", "finding_type": "t3", "severity_label": "MEDIUM", "severity_rank": int64(3), "account_id": "a1"},
					}, nil
				}
				return nil, nil
			},
		}
		h := &Handler{Neo4j: fg, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/remediation/top-actions?limit=1&offset=1", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data TopRemediationActionsResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if env.Data.Count != 1 || env.Data.Offset != 1 || env.Data.Actions[0].Rank != 2 || env.Data.NextOffset == nil || *env.Data.NextOffset != 2 {
			t.Fatalf("top-actions page = %+v", env.Data)
		}
		if !env.Data.Pagination.HasMore || env.Data.Pagination.TotalCount != 3 {
			t.Fatalf("top-actions pagination = %+v", env.Data.Pagination)
		}
	})

	t.Run("cloudflare section pagination pages sibling lists cleanly", func(t *testing.T) {
		t.Parallel()
		fg := &fakeCVEGraph{
			handler: func(cypher string, params map[string]any) ([]map[string]any, error) {
				if strings.Contains(cypher, "count(r) AS total_dns_records") {
					return []map[string]any{{"total_dns_records": int64(0)}}, nil
				}
				if params["resource_type"] == "cloudflare_access_app" {
					return []map[string]any{
						{"uid": "cf:app-2", "resource_id": "app-2", "resource_type": "cloudflare_access_app", "name": "App 2"},
						{"uid": "cf:app-3", "resource_id": "app-3", "resource_type": "cloudflare_access_app", "name": "App 3"},
					}, nil
				}
				return nil, nil
			},
		}
		h := &Handler{Neo4j: fg, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/edge/cloudflare?section=access_apps&limit=1&offset=1", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data CloudflareEdgeResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(env.Data.AccessApps) != 1 || env.Data.Count != 1 || env.Data.Offset != 1 || env.Data.NextOffset == nil || *env.Data.NextOffset != 2 {
			t.Fatalf("cloudflare section=access_apps page = %+v", env.Data)
		}
		if !env.Data.Pagination.HasMore || env.Data.Pagination.NextArgs["section"] != "access_apps" {
			t.Fatalf("cloudflare pagination = %+v", env.Data.Pagination)
		}
	})

	t.Run("cloudflare section=zones omits unrequested section_pagination entries instead of fabricating false exact totals", func(t *testing.T) {
		t.Parallel()
		fg := &fakeCVEGraph{
			handler: func(cypher string, params map[string]any) ([]map[string]any, error) {
				if strings.Contains(cypher, "count(r) AS total_dns_records") {
					return []map[string]any{{"total_dns_records": int64(42), "proxied_records": int64(30), "origin_bypass_risks": int64(5)}}, nil
				}
				if strings.Contains(cypher, "resource_type: 'cloudflare_dns_record'") {
					t.Fatalf("section=zones must not run DNS records list query")
				}
				switch params["resource_type"] {
				case "cloudflare_zone":
					return []map[string]any{
						{"uid": "cf:zone-2", "resource_id": "z-2", "resource_type": "cloudflare_zone", "name": "two.example.com"},
						{"uid": "cf:zone-3", "resource_id": "z-3", "resource_type": "cloudflare_zone", "name": "three.example.com"},
					}, nil
				case "cloudflare_waf_ruleset", "cloudflare_access_app":
					t.Fatalf("section=zones must not query unrequested inventory type %v", params["resource_type"])
				}
				return nil, nil
			},
		}
		h := &Handler{Neo4j: fg, Profile: querycontract.ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		h.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/security/edge/cloudflare?section=zones&limit=1&offset=1", nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data CloudflareEdgeResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(env.Data.Zones) != 1 || env.Data.Count != 1 || env.Data.Offset != 1 || env.Data.NextOffset == nil || *env.Data.NextOffset != 2 {
			t.Fatalf("section=zones page = %+v", env.Data)
		}
		if env.Data.Summary.TotalDNSRecords != 42 {
			t.Fatalf("summary.total_dns_records = %d, want 42", env.Data.Summary.TotalDNSRecords)
		}
		if len(env.Data.SectionPagination) != 1 {
			t.Fatalf("section_pagination = %+v, want ONLY requested section 'zones' (no false exact 0 totals or mismatched dns_records pagination)", env.Data.SectionPagination)
		}
		zp, ok := env.Data.SectionPagination["zones"]
		if !ok || !zp.Truncated || !zp.Pagination.HasMore || zp.Pagination.NextArgs["section"] != "zones" {
			t.Fatalf("zones section_pagination = %+v", zp)
		}
		for _, skipped := range []string{"dns_records", "waf_rulesets", "access_apps"} {
			if _, exists := env.Data.SectionPagination[skipped]; exists {
				t.Fatalf("unrequested section %q must be omitted from section_pagination", skipped)
			}
		}
	})
}

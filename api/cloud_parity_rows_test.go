// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql/driver"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

type cloudInventoryFactRow struct {
	factID       string
	factKind     string
	scopeID      string
	generationID string
	sourceSystem string
	observedAt   string
	tombstone    bool
	payload      map[string]any
}

type cloudOwnerRow struct {
	uid           string
	resourceType  string
	collectorKind string
	region        string
	accountID     string
	scopeID       string
	generationID  string
	tombstone     bool
}

type cloudGraphResourceRow struct {
	uid          string
	id           string
	resourceType string
	name         string
	provider     string
	region       string
	accountID    string
	arn          string
	serviceName  string
	state        string
}

type cloudSSMFactRow struct {
	factID       string
	factKind     string
	scopeID      string
	generationID string
	tombstone    bool
	payload      map[string]any
}

type cloudDriftFactRow struct {
	factKind     string
	factID       string
	scopeID      string
	generationID string
	sourceSystem string
	observedAt   time.Time
	tombstone    bool
	payload      map[string]any
}

type cloudPopulatedWorld struct {
	mu             sync.Mutex
	scopes         map[string]string
	activeGens     map[string]bool
	inventoryFacts []cloudInventoryFactRow
	ownerRows      []cloudOwnerRow
	graphResources []cloudGraphResourceRow
	ssmFacts       []cloudSSMFactRow
	ssmApps        []map[string]any
	ssmPlats       []map[string]any
	driftFacts     []cloudDriftFactRow
	stmts          []string
	noRecord       bool
}

func newCloudPopulatedWorld() *cloudPopulatedWorld {
	recent := time.Now().UTC().Add(-1 * time.Hour).Truncate(time.Second).Format(time.RFC3339)
	obsAt := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	return &cloudPopulatedWorld{
		scopes: map[string]string{
			"aws:123456789012": "gen-aws-1",
			"gcp:proj-alpha":   "gen-gcp-1",
		},
		activeGens: map[string]bool{
			"aws:123456789012\x00gen-aws-1": true,
			"gcp:proj-alpha\x00gen-gcp-1":   true,
		},
		inventoryFacts: []cloudInventoryFactRow{
			{
				factID: "fact-inv-1", factKind: "reducer_cloud_resource_identity",
				scopeID: "aws:123456789012", generationID: "gen-aws-1",
				sourceSystem: "awscloud", observedAt: "2026-12-05T12:00:00Z",
				payload: map[string]any{
					"cloud_resource_uid":    "aws:s3:us-east-1:123456789012:logs-bucket",
					"provider":              "aws",
					"account_id":            "123456789012",
					"resource_type":         "aws_s3_bucket",
					"management_origin":     "declared",
					"scope_id":              "aws:123456789012",
					"has_declared_evidence": true,
					"has_applied_evidence":  true,
					"has_observed_evidence": true,
					"attributes":            map[string]any{"region": "us-east-1"},
				},
			},
			{
				factID: "fact-inv-2", factKind: "reducer_cloud_resource_identity",
				scopeID: "gcp:proj-alpha", generationID: "gen-gcp-1",
				sourceSystem: "gcpcloud", observedAt: "2026-12-05T12:05:00Z",
				payload: map[string]any{
					"cloud_resource_uid":    "gcp:gce:us-central1:proj-alpha:api-vm",
					"provider":              "gcp",
					"account_id":            "proj-alpha",
					"resource_type":         "gcp_compute_instance",
					"management_origin":     "observed",
					"scope_id":              "gcp:proj-alpha",
					"has_declared_evidence": false,
					"has_applied_evidence":  false,
					"has_observed_evidence": true,
					"attributes":            map[string]any{"zone": "us-central1-a"},
				},
			},
			{
				factID: "fact-inv-stale", factKind: "reducer_cloud_resource_identity",
				scopeID: "aws:123456789012", generationID: "gen-aws-old",
				sourceSystem: "awscloud", observedAt: "2026-12-01T00:00:00Z",
				payload: map[string]any{
					"cloud_resource_uid": "aws:s3:stale",
					"provider":           "aws",
					"account_id":         "123456789012",
					"resource_type":      "aws_s3_bucket",
					"management_origin":  "observed",
				},
			},
		},
		ownerRows: []cloudOwnerRow{
			{uid: "cr:aws:ec2:i-001", resourceType: "aws_ec2_instance", collectorKind: "aws", region: "us-east-1", accountID: "123456789012", scopeID: "aws:123456789012", generationID: "gen-aws-1"},
			{uid: "cr:aws:s3:logs-bucket", resourceType: "aws_s3_bucket", collectorKind: "aws", region: "us-east-1", accountID: "123456789012", scopeID: "aws:123456789012", generationID: "gen-aws-1"},
			{uid: "cr:aws:stale:old", resourceType: "aws_s3_bucket", collectorKind: "aws", region: "us-east-1", accountID: "123456789012", scopeID: "aws:123456789012", generationID: "gen-aws-old", tombstone: true},
		},
		graphResources: []cloudGraphResourceRow{
			{
				uid: "cr:aws:ec2:i-001", id: "cr:aws:ec2:i-001", resourceType: "aws_ec2_instance",
				name: "orders-api-1", provider: "aws", region: "us-east-1", accountID: "123456789012",
				arn: "arn:aws:ec2:us-east-1:123456789012:instance/i-001", serviceName: "orders", state: "running",
			},
			{
				uid: "cr:aws:s3:logs-bucket", id: "cr:aws:s3:logs-bucket", resourceType: "aws_s3_bucket",
				name: "logs-bucket", provider: "aws", region: "us-east-1", accountID: "123456789012",
				arn: "arn:aws:s3:::logs-bucket", serviceName: "audit", state: "active",
			},
		},
		ssmFacts: []cloudSSMFactRow{
			{
				factID: "fact-ssm-app-1", factKind: "aws_ssm_host_application",
				scopeID: "aws:123456789012", generationID: "gen-aws-1",
				payload: map[string]any{
					"partition": "aws", "account_id": "123456789012", "region": "us-east-1", "instance_id": "i-0aaa1111",
					"resource_type": "AWS::EC2::Instance", "source_type": "AWS:Application", "schema_version": "1.0",
					"capture_time": recent, "name": "openssl", "version": "3.0.15",
					"release": "1.amzn2023", "epoch": "1", "package_id": "openssl-3.0.15-1.amzn2023.x86_64", "architecture": "x86_64",
				},
			},
			{
				factID: "fact-ssm-plat-1", factKind: "aws_ssm_host_platform",
				scopeID: "aws:123456789012", generationID: "gen-aws-1",
				payload: map[string]any{
					"partition": "aws", "account_id": "123456789012", "region": "us-east-1", "instance_id": "i-0aaa1111",
					"resource_type": "AWS::EC2::Instance", "source_type": "ssm_inventory",
					"capture_time": recent, "observation_time": recent,
					"platform_type": "Linux", "platform_name": "Amazon Linux", "platform_version": "2023",
				},
			},
			{
				factID: "fact-ssm-plat-2", factKind: "aws_ssm_host_platform",
				scopeID: "aws:123456789012", generationID: "gen-aws-1",
				payload: map[string]any{
					"partition": "aws", "account_id": "123456789012", "region": "us-east-1", "instance_id": "i-0bbb2222",
					"resource_type": "AWS::EC2::Instance", "source_type": "describe_instance_information",
					"observation_time": recent,
					"platform_type":    "Linux", "platform_name": "Ubuntu", "platform_version": "24.04",
				},
			},
		},
		ssmApps: []map[string]any{{
			"uid": "ssm-app:i-0aaa1111:openssl", "partition": "aws", "account_id": "123456789012",
			"region": "us-east-1", "instance_id": "i-0aaa1111", "scope_id": "aws:123456789012",
			"generation_id": "gen-aws-1", "name": "openssl", "version": "3.0.15",
			"release": "1.amzn2023", "epoch": "1", "package_id": "openssl-3.0.15-1.amzn2023.x86_64",
			"architecture": "x86_64", "capture_time": recent,
		}},
		ssmPlats: []map[string]any{
			{
				"uid": "ssm-plat:i-0aaa1111:ssm_inventory", "partition": "aws", "account_id": "123456789012",
				"region": "us-east-1", "instance_id": "i-0aaa1111", "scope_id": "aws:123456789012",
				"generation_id": "gen-aws-1", "source_type": "ssm_inventory",
				"platform_type": "Linux", "platform_name": "Amazon Linux", "platform_version": "2023",
				"capture_time": recent, "observation_time": recent,
			},
			{
				"uid": "ssm-plat:i-0bbb2222:dii", "partition": "aws", "account_id": "123456789012",
				"region": "us-east-1", "instance_id": "i-0bbb2222", "scope_id": "aws:123456789012",
				"generation_id": "gen-aws-1", "source_type": "describe_instance_information",
				"platform_type": "Linux", "platform_name": "Ubuntu", "platform_version": "24.04",
				"observation_time": recent,
			},
		},
		driftFacts: []cloudDriftFactRow{
			{
				factKind: "reducer_aws_cloud_runtime_drift_finding", factID: "fact-drift-aws-1",
				scopeID: "aws:123456789012", generationID: "gen-aws-1",
				sourceSystem: "reducer/aws-runtime-drift", observedAt: obsAt,
				payload: map[string]any{
					"canonical_id": "canon-aws-1", "candidate_id": "cand-aws-1", "candidate_kind": "aws_ec2_instance",
					"arn": "arn:aws:ec2:us-east-1:123456789012:instance/i-001", "finding_kind": "unmanaged",
					"management_status": "observed_only", "confidence": 0.9,
					"matched_terraform_state_address": "", "missing_evidence": []string{"terraform_state"},
					"warning_flags": []string{}, "recommended_action": "review unmanaged instance", "evidence": []any{},
				},
			},
			{
				factKind: "reducer_multi_cloud_runtime_drift_finding", factID: "fact-drift-gcp-1",
				scopeID: "gcp:proj-alpha", generationID: "gen-gcp-1",
				sourceSystem: "reducer/multi-cloud-runtime-drift", observedAt: obsAt.Add(5 * time.Minute),
				payload: map[string]any{
					"canonical_id": "canon-gcp-1", "candidate_id": "cand-gcp-1", "candidate_kind": "gcp_compute_instance",
					"provider": "gcp", "cloud_resource_uid": "gcp:gce:us-central1:proj-alpha:api-vm",
					"raw_identity": "//compute.googleapis.com/projects/proj-alpha/zones/us-central1-a/instances/api-vm",
					"finding_kind": "unmanaged", "management_status": "observed_only", "confidence": 0.85,
					"matched_terraform_state_address": "", "missing_evidence": []string{"terraform_state"},
					"warning_flags": []string{}, "recommended_action": "review gcp instance", "evidence": []any{},
				},
			},
		},
	}
}

func (w *cloudPopulatedWorld) isActive(scopeID, genID string, tombstone bool) bool {
	return !tombstone && w.scopes[scopeID] == genID && w.activeGens[scopeID+"\x00"+genID]
}

func (w *cloudPopulatedWorld) statements() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.stmts...)
}

func newCloudPopulatedMuxes(tb testing.TB, world *cloudPopulatedWorld) (pgMux, dualMux, ssmMux http.Handler) {
	tb.Helper()
	cfg, err := pgpools.LoadConfig(func(k string) string {
		if k == pgpools.ReadDSNEnv {
			return "postgres://cloud:secret@127.0.0.1:5432/eshu?sslmode=disable"
		}
		return ""
	})
	if err != nil {
		tb.Fatalf("pgpools.LoadConfig: %v", err)
	}
	pools, err := pgpools.Open(cfg, pgpools.OpenOptions{
		Connector:    func(driver.Connector) driver.Connector { return world },
		ReadSpanName: "cloud read",
	})
	if err != nil {
		tb.Fatalf("pgpools.Open: %v", err)
	}
	db, ok := pools.DB(pgpools.Read)
	if !ok {
		tb.Fatal("pgpools: read pool not configured")
	}
	tb.Cleanup(func() { _ = pools.Close() })

	src, err := graphread.NewSource(world, graphread.Config{
		URI: "bolt://127.0.0.1:7687", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		tb.Fatalf("graphread.NewSource: %v", err)
	}
	tb.Cleanup(func() { _ = src.Close(context.Background()) })
	graphQuery := src.QueryRunner().WithSpanName("cloud graph read")

	build := func(g localquery.GraphQuery, ssmBounds bool) http.Handler {
		getenv := func(string) string { return "" }
		if ssmBounds {
			getenv = func(k string) string {
				switch k {
				case "ESHU_SSM_HOST_MAX_CAPTURE_AGE":
					return "24h"
				case "ESHU_SSM_HOST_MAX_CROSS_TYPE_SKEW":
					return "15m"
				case "ESHU_SSM_HOST_MAX_PLATFORM_OBSERVATION_AGE":
					return "48h"
				default:
					return ""
				}
			}
		}
		m, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
			DB: db, Graph: g, GraphBackend: localquery.GraphBackendNeo4j, GraphDriven: false,
			Getenv: getenv, APIKey: skeletonTestKey, AuthEnforcementConfigured: true,
			Governance: localquery.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
			Logger:     slog.New(slog.DiscardHandler), Profile: localquery.QueryProfile("production"),
		})
		if err != nil {
			tb.Fatalf("NewCoreServeMux: %v", err)
		}
		return m
	}
	return build(nil, false), build(graphQuery, false), build(graphQuery, true)
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/cicdread"
	"github.com/eshu-hq/eshu-api/internal/codecontentread"
	"github.com/eshu-hq/eshu-api/internal/codeflowread"
	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/compareread"
	"github.com/eshu-hq/eshu-api/internal/contentread"
	"github.com/eshu-hq/eshu-api/internal/correlationsread"
	"github.com/eshu-hq/eshu-api/internal/deltaunionread"
	"github.com/eshu-hq/eshu-api/internal/entityread"
	"github.com/eshu-hq/eshu-api/internal/failureread"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/freshnessread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/incidentread"
	"github.com/eshu-hq/eshu-api/internal/manifestread"
	"github.com/eshu-hq/eshu-api/internal/packageregistryread"
	"github.com/eshu-hq/eshu-api/internal/replatformingread"
	"github.com/eshu-hq/eshu-api/internal/repositoriesread"
	"github.com/eshu-hq/eshu-api/internal/searchread"
	"github.com/eshu-hq/eshu-api/internal/servicecatalogread"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
	"github.com/eshu-hq/eshu-api/internal/supplywrite"
	"github.com/eshu-hq/eshu-api/internal/workitemread"
)

// bootOpenOrderLane is one primary-line reader lane in build() open
// order: the flag that turns it on, its pool DSN and ceiling
// variables, and the term name its joint budget check renders.
type bootOpenOrderLane struct {
	term, flag, dsn, maxConns, role string
	// extra is the lane's other required configuration.
	extra map[string]string
}

// bootOpenOrderGraph points the graph-backed lanes (delta-union, code
// stores) at an unreachable Bolt endpoint: the code stores need graph
// configuration to reach their pool, and a failed connectivity check
// degrades the lane rather than refusing the boot.
var bootOpenOrderGraph = map[string]string{
	"ESHU_NEO4J_URI":      "bolt://127.0.0.1:1",
	"ESHU_NEO4J_USERNAME": "neo4j",
	"ESHU_NEO4J_PASSWORD": "unused",
}

// bootOpenOrderLanes lists the primary-line lanes in the order build()
// opens them. Each lane's joint check sums only the terms of the lanes
// that open before it, so the order is the budget contract.
var bootOpenOrderLanes = []bootOpenOrderLane{
	{"auth", api.AuthComputeEnvVar, authwrite.SessionDSNEnv, authwrite.SessionMaxConnsEnv, "auth_session", nil},
	{"adminwrite", api.AdminMutationComputeEnvVar(api.AdminMutationWorkflowRetireUnclaimed), "ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_DSN", "ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_MAX_CONNS", "retire_role", nil},
	{"delta-union reader", api.DeltaUnionComputeEnvVar, deltaunionread.DSNEnv, deltaunionread.MaxConnsEnv, "delta_union_read", bootOpenOrderGraph},
	{"collector-failure reader", api.CollectorFailuresQueryComputeEnvVar, failureread.DSNEnv, failureread.MaxConnsEnv, "collector_read", nil},
	{"supply-chain reader", api.SupplyChainComputeEnvVar, supplyread.DSNEnv, supplyread.MaxConnsEnv, "supply_read", nil},
	{"supply-chain suppression writer", api.SupplyChainSuppressionComputeEnvVar, supplywrite.DSNEnv, supplywrite.MaxConnsEnv, "suppression_write", nil},
	{"code-flow reader", api.CodeFlowCfgSummaryComputeEnvVar, codeflowread.DSNEnv, codeflowread.MaxConnsEnv, "code_flow_read", nil},
	{"code-content reader", api.CodeCypherComputeEnvVar, codecontentread.DSNEnv, codecontentread.MaxConnsEnv, "code_content_read", bootOpenOrderGraph},
	{"status reader", api.StatusComputeEnvVar, statusread.DSNEnv, statusread.MaxConnsEnv, "status_read", nil},
	{"impact reader", api.ImpactComputeEnvVar, impactread.DSNEnv, impactread.MaxConnsEnv, "impact_read", nil},
	{"repositories reader", api.RepositoriesComputeEnvVar, repositoriesread.DSNEnv, repositoriesread.MaxConnsEnv, "repositories_read", nil},
	{"findings reader", api.SecretsIAMComputeEnvVar, findingsread.DSNEnv, findingsread.MaxConnsEnv, "findings_read", nil},
	{"package registry reader", api.PackageRegistryComputeEnvVar, packageregistryread.DSNEnv, packageregistryread.MaxConnsEnv, "package_registry_read", nil},
	{"content reader", api.ContentFilesReadComputeEnvVar, contentread.DSNEnv, contentread.MaxConnsEnv, "content_read", nil},
	{"search reader", api.SemanticSearchComputeEnvVar, searchread.DSNEnv, searchread.MaxConnsEnv, "search_read", nil},
	{"work-item evidence reader", api.WorkItemEvidenceComputeEnvVar, workitemread.DSNEnv, workitemread.MaxConnsEnv, "work_items_read", nil},
	{"service-catalog reader", api.ServiceCatalogComputeEnvVar, servicecatalogread.DSNEnv, servicecatalogread.MaxConnsEnv, "service_catalog_read", nil},
	{"manifest reader", api.ManifestComputeEnvVar, manifestread.DSNEnv, manifestread.MaxConnsEnv, "manifest_read", nil},
	{"correlations reader", api.KubernetesComputeEnvVar, correlationsread.DSNEnv, correlationsread.MaxConnsEnv, "correlations_read", nil},
	{"incident reader", api.IncidentComputeEnvVar, incidentread.DSNEnv, incidentread.MaxConnsEnv, "incident_read", nil},
	{"codeowners reader", api.CodeownersComputeEnvVar, codeownersread.DSNEnv, codeownersread.MaxConnsEnv, "codeowners_read", bootOpenOrderGraph},
	{"compare reader", api.CompareComputeEnvVar, compareread.DSNEnv, compareread.MaxConnsEnv, "compare_read", bootOpenOrderGraph},
	{"services reader", api.ServicesComputeEnvVar, servicesread.DSNEnv, servicesread.MaxConnsEnv, "services_read", bootOpenOrderGraph},
	{"replatforming reader", api.ReplatformingComputeEnvVar, replatformingread.DSNEnv, replatformingread.MaxConnsEnv, "replatforming_read", nil},
	{"cicd reader", api.CICDComputeEnvVar, cicdread.DSNEnv, cicdread.MaxConnsEnv, "cicd_read", nil},
	{"freshness reader", api.FreshnessComputeEnvVar, freshnessread.DSNEnv, freshnessread.MaxConnsEnv, "freshness_read", nil},
	{"entity reader", api.EntitiesComputeEnvVar, entityread.DSNEnv, entityread.MaxConnsEnv, "entity_read", bootOpenOrderGraph},
}

// TestBootOpenOrderPinsPrimaryLineChecks drives build() with two
// adjacent primary-line lanes ON at 63 connections each over unreachable
// DSNs: 126 overflows the 124 share only in the later lane's joint
// check, which sums the earlier lane's opened pool. A schema probe or
// graph check against an unreachable endpoint is a missing piece, not
// a refusal, so the overflow is the only refusal. Swapping the two
// openers in build() moves the later lane ahead, where neither check
// sees the other's pool, and the boot serves 126 connections over the
// share. The chain runs from auth through the entity reader (including
// auth before adminwrite and adminwrite before delta-union, because
// openAuthPools passes adminWritePerReplica=0 and only the later
// lane's check sums the earlier pool; eshu-hq/eshu-api#726).
func TestBootOpenOrderPinsPrimaryLineChecks(t *testing.T) {
	for i := 1; i < len(bootOpenOrderLanes); i++ {
		earlier, later := bootOpenOrderLanes[i-1], bootOpenOrderLanes[i]
		t.Run(earlier.term+" before "+later.term, func(t *testing.T) {
			for _, lane := range []bootOpenOrderLane{earlier, later} {
				t.Setenv(lane.flag, "1")
				t.Setenv(lane.dsn, strings.Replace(unreachableDSN, "%s", lane.role, 1))
				t.Setenv(lane.maxConns, "63")
				if lane.flag == api.AuthComputeEnvVar {
					t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
				}
				for k, v := range lane.extra {
					t.Setenv(k, v)
				}
			}
			srv := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
			b, err := srv.build()
			if err == nil {
				closePools(b.closers(), poolCloseTimeout, nil)
				t.Fatalf("build() served %s 63 + %s 63 over the share; want the later lane's check to refuse", earlier.term, later.term)
			}
			want := earlier.term + " 63 + " + later.term + " 63"
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("build() error = %v, want the %s check naming %q", err, later.term, want)
			}
		})
	}
}

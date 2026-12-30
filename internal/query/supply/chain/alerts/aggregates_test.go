// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package alerts

import (
	"fmt"
	"strings"
	"testing"

	supplychain "github.com/eshu-hq/eshu-api/internal/query/supply/chain"
)

func TestSecurityAlertReconciliationAggregateQueriesUseCurrentProviderAlertRows(t *testing.T) {
	t.Parallel()

	for name, query := range map[string]string{
		"rollup":    aggregateRollupQuery,
		"inventory": inventoryQueryTemplate,
	} {
		query := query
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, want := range []string{
				"active_generations AS MATERIALIZED (",
				"scope.active_generation_id AS generation_id",
				"scope.scope_kind = 'security_alert'",
				"generation.status = 'active'",
				"JOIN LATERAL (",
				"FROM security_alert_reconciliations_current AS fact",
				"fact.scope_id = active.scope_id",
				"fact.generation_id = active.generation_id",
				"OFFSET 0\n  ) AS fact ON TRUE",
				"ROW_NUMBER() OVER (",
				"PARTITION BY",
				"security_alert_current_rank",
				"COALESCE(NULLIF(fact.provider_alert_id, ''),",
				"COALESCE(NULLIF(fact.provider_repository_id, ''),",
				"COALESCE(fact.cve_ids, '{}'::text[])",
				"COALESCE(fact.ghsa_ids, '{}'::text[])",
				"COALESCE(fact.payload->>'provider', '') AS provider",
				"COALESCE(fact.payload->>'repository_id', '') AS repository_id",
				"COALESCE(cardinality($1::text[]), 0) = 0",
				"fact.repository_id = ANY($1::text[])",
				"fact.provider_repository_id = ANY($1::text[])",
				"fact.payload_scope_id = ANY($1::text[])",
				"AND ($2 = '' OR fact.provider = $2)",
				"AND ($3 = '' OR fact.package_id = $3)",
				"AND ($4 = '' OR $4 = ANY(fact.cve_ids))",
				"AND ($5 = '' OR $5 = ANY(fact.ghsa_ids))",
				"WHERE NOT EXISTS (",
				"FROM security_alert_reconciliations_current AS current_row",
				"WHERE current_row.scope_id = active.scope_id",
				"AND current_row.generation_id = active.generation_id",
				"COALESCE(cardinality($8::text[]), 0) = 0",
			} {
				if !strings.Contains(query, want) {
					t.Fatalf("%s aggregate query missing %q:\n%s", name, want, query)
				}
			}
			unionIdx := strings.Index(query, "UNION ALL")
			if unionIdx < 0 {
				t.Fatalf("%s aggregate query missing UNION ALL between read-model and fallback branches:\n%s", name, query)
			}
			for _, branchOnePred := range []string{
				"AND ($2 = '' OR fact.provider = $2)",
				"AND ($3 = '' OR fact.package_id = $3)",
				"AND ($4 = '' OR $4 = ANY(fact.cve_ids))",
				"AND ($5 = '' OR $5 = ANY(fact.ghsa_ids))",
			} {
				idx := strings.Index(query, branchOnePred)
				if idx < 0 || idx > unionIdx {
					t.Fatalf("%s aggregate query branch-1 predicate %q must precede UNION ALL:\n%s", name, branchOnePred, query)
				}
			}
			// Active scopes/generations must resolve BEFORE any fact_records
			// scan (#928): the old shape materialized every historical
			// generation's candidate facts, payload included, ahead of the
			// active-generation join and timed out at 30s.
			activeIdx := strings.Index(query, "active_generations AS MATERIALIZED")
			factScanIdx := strings.Index(query, "FROM fact_records AS fact")
			if activeIdx < 0 || factScanIdx < 0 || activeIdx > factScanIdx {
				t.Fatalf("%s aggregate query must resolve active_generations before scanning fact_records:\n%s", name, query)
			}
			if strings.Contains(query, "candidate_facts AS MATERIALIZED") {
				t.Fatalf("%s aggregate query must not materialize unfiltered historical candidate_facts (#928):\n%s", name, query)
			}
			// Only the extracted minimal fields may leave the per-generation
			// probe: the full payload blob must never be carried as a bare
			// column into the ranking window or read back downstream.
			if strings.Contains(query, "fact.payload,") || strings.Contains(query, "fact.payload\n") ||
				strings.Contains(query, "current_fact.payload") {
				t.Fatalf("%s aggregate query must not carry the full fact payload past the probe (#928):\n%s", name, query)
			}
			currentRank := strings.Index(query, "security_alert_current_rank = 1")
			if currentRank < 0 {
				t.Fatalf("%s aggregate query missing current-rank filter:\n%s", name, query)
			}
			for _, filter := range []string{
				"current_fact.provider_state = $6",
				"current_fact.reconciliation_status = $7",
			} {
				filterIndex := strings.Index(query, filter)
				if filterIndex < currentRank {
					t.Fatalf("%s aggregate filter %q must apply after current-rank selection:\n%s", name, filter, query)
				}
			}
		})
	}
	if !strings.Contains(aggregateRollupQuery, "GROUP BY GROUPING SETS") {
		t.Fatalf("rollup aggregate query must compute total and buckets in one GROUPING SETS pass:\n%s", aggregateRollupQuery)
	}
}

// TestSecurityAlertReconciliationInventoryQueriesResolveActiveGenerationsFirst
// pins the #928 active-first shape for every inventory group-by dimension,
// formatted exactly as SecurityAlertReconciliationInventory formats it.
func TestSecurityAlertReconciliationInventoryQueriesResolveActiveGenerationsFirst(t *testing.T) {
	t.Parallel()

	for _, dimension := range []supplychain.SecurityAlertReconciliationInventoryDimension{
		supplychain.SecurityAlertReconciliationInventoryByStatus,
		supplychain.SecurityAlertReconciliationInventoryByProvider,
		supplychain.SecurityAlertReconciliationInventoryByProviderState,
		supplychain.SecurityAlertReconciliationInventoryByRepository,
		supplychain.SecurityAlertReconciliationInventoryByPackage,
	} {
		expr, err := inventoryGroupExpression(dimension)
		if err != nil {
			t.Fatalf("dimension %q: %v", dimension, err)
		}
		if strings.Contains(expr, "payload") {
			t.Fatalf("dimension %q group expression must read the extracted current_fact columns, not payload: %q", dimension, expr)
		}
		query := fmt.Sprintf(inventoryQueryTemplate, expr)
		activeIdx := strings.Index(query, "active_generations AS MATERIALIZED")
		factScanIdx := strings.Index(query, "FROM fact_records AS fact")
		if activeIdx < 0 || factScanIdx < 0 || activeIdx > factScanIdx {
			t.Fatalf("dimension %q inventory query must resolve active generations before scanning fact_records:\n%s", dimension, query)
		}
		if !strings.Contains(query, expr+" AS bucket") {
			t.Fatalf("dimension %q inventory query missing its group expression:\n%s", dimension, query)
		}
	}
}

func TestSecurityAlertReconciliationAggregateSourceFreshnessUsesCurrentFactAlias(t *testing.T) {
	t.Parallel()

	if strings.Contains(sourceFreshnessGroupExpr, "payload") {
		t.Fatalf("source freshness expression must use the extracted current_fact columns after the CTE, not payload:\n%s", sourceFreshnessGroupExpr)
	}
	for _, want := range []string{
		"NULLIF(current_fact.source_freshness, '')",
		"current_fact.collection_coverage_state = 'incomplete'",
	} {
		if !strings.Contains(sourceFreshnessGroupExpr, want) {
			t.Fatalf("source freshness expression missing %q:\n%s", want, sourceFreshnessGroupExpr)
		}
	}
}

func TestSecurityAlertReconciliationInventoryGroupExpressionEnumIsClosed(t *testing.T) {
	t.Parallel()

	cases := []supplychain.SecurityAlertReconciliationInventoryDimension{
		supplychain.SecurityAlertReconciliationInventoryByStatus,
		supplychain.SecurityAlertReconciliationInventoryByProvider,
		supplychain.SecurityAlertReconciliationInventoryByProviderState,
		supplychain.SecurityAlertReconciliationInventoryByRepository,
		supplychain.SecurityAlertReconciliationInventoryByPackage,
	}
	for _, dim := range cases {
		if _, err := inventoryGroupExpression(dim); err != nil {
			t.Fatalf("dimension %q must be supported: %v", dim, err)
		}
	}
	if _, err := inventoryGroupExpression("ecosystem"); err == nil {
		t.Fatal("inventoryGroupExpression must reject unknown dimensions to keep SQL substitution safe")
	}
}

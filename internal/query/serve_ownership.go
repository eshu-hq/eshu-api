// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	pgtfstate "github.com/eshu-hq/eshu-api/internal/pgstore/tfstate"
	queryownership "github.com/eshu-hq/eshu-api/internal/query/ownership"
	"github.com/eshu-hq/eshu-api/internal/query/service"
	"github.com/eshu-hq/eshu-api/internal/relationships/tfstatebackend"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

const cloudInventoryActiveStateByARNRead = "cloud_inventory_active_state_by_arn"

const listActiveTerraformStateMatchesForAWSARNsQuery = `
WITH requested_arns AS (
    SELECT DISTINCT value AS arn
    FROM jsonb_array_elements_text($1::jsonb) AS value
    WHERE btrim(value) <> ''
),
state_arn_matches AS MATERIALIZED (
    SELECT
        aws_arn.arn         AS arn,
        state.fact_id       AS fact_id,
        state.scope_id      AS scope_id,
        state.generation_id AS generation_id,
        state.is_tombstone  AS is_tombstone,
        state.payload       AS payload
    FROM requested_arns AS aws_arn
    CROSS JOIN LATERAL (
        SELECT fact.fact_id, fact.scope_id, fact.generation_id, fact.is_tombstone, fact.payload
        FROM fact_records AS fact
        WHERE fact.fact_kind = 'terraform_state_resource'
          AND btrim(COALESCE(fact.payload->'attributes'->>'arn', '')) <> ''
          AND fact.payload->'attributes'->>'arn' = aws_arn.arn
          AND (fact.domain_family = 'cloud_infra' OR fact.domain_family IS NULL)
        OFFSET 0
    ) AS state
)
SELECT
    state.arn                                     AS arn,
    state.scope_id                                AS state_scope_id,
    state.generation_id                           AS state_generation_id,
    COALESCE(state.payload->>'address', '')       AS address,
    COALESCE(
        NULLIF(btrim(state.payload->>'type'), ''),
        NULLIF(btrim(state.payload->>'resource_type'), ''),
        ''
    )                                             AS resource_type,
    COALESCE(snap.lineage, '')                    AS lineage
FROM state_arn_matches AS state
JOIN ingestion_scopes AS scope
  ON scope.scope_id = state.scope_id
 AND scope.active_generation_id = state.generation_id
LEFT JOIN LATERAL (
    SELECT btrim(COALESCE(s.payload->>'lineage', '')) AS lineage
    FROM fact_records AS s
    WHERE s.scope_id = state.scope_id
      AND s.generation_id = state.generation_id
      AND s.fact_kind = 'terraform_state_snapshot'
      AND s.is_tombstone = FALSE
      AND (s.domain_family = 'cloud_infra' OR s.domain_family IS NULL)
    ORDER BY s.observed_at DESC, s.fact_id DESC
    LIMIT 1
) AS snap ON TRUE
WHERE state.is_tombstone = FALSE
  AND COALESCE(NULLIF(btrim(state.payload->>'mode'), ''), 'managed') = 'managed'
ORDER BY state.arn ASC, state.scope_id ASC, COALESCE(state.payload->>'address', '') ASC, state.fact_id ASC
`

type postgresTerraformStateARNLookup struct {
	db db.Queryer
}

func (l postgresTerraformStateARNLookup) LoadActiveTerraformStateMatchesByARN(
	ctx context.Context,
	_ string,
	_ string,
	arns []string,
) ([]queryownership.ActiveStateARNMatch, error) {
	if l.db == nil {
		return nil, fmt.Errorf("terraform state ARN lookup database is required")
	}
	cleanARNs := make([]string, 0, len(arns))
	seenARN := make(map[string]struct{}, len(arns))
	for _, arn := range arns {
		trimmed := strings.TrimSpace(arn)
		if trimmed == "" {
			continue
		}
		if _, exists := seenARN[trimmed]; exists {
			continue
		}
		seenARN[trimmed] = struct{}{}
		cleanARNs = append(cleanARNs, trimmed)
	}
	sort.Strings(cleanARNs)
	if len(cleanARNs) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(cleanARNs)
	if err != nil {
		return nil, fmt.Errorf("marshal terraform state aws arn allowlist: %w", err)
	}
	rows, err := l.db.QueryContext(
		db.WithQuerySummary(ctx, cloudInventoryActiveStateByARNRead),
		listActiveTerraformStateMatchesForAWSARNsQuery,
		string(encoded),
	)
	if err != nil {
		return nil, fmt.Errorf("query active terraform state matches by arn: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var matches []queryownership.ActiveStateARNMatch
	for rows.Next() {
		var m queryownership.ActiveStateARNMatch
		if err := rows.Scan(
			&m.ARN,
			&m.StateScopeID,
			&m.StateGenerationID,
			&m.Address,
			&m.ResourceType,
			&m.Lineage,
		); err != nil {
			return nil, fmt.Errorf("scan active terraform state match by arn: %w", err)
		}
		matches = append(matches, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active terraform state matches by arn: %w", err)
	}
	return matches, nil
}

// NewTerraformStateARNLookup returns the Postgres-backed Leg 1b Terraform-state
// ARN fallback lookup over reader.
func NewTerraformStateARNLookup(reader db.Queryer) queryownership.StateARNLookup {
	return postgresTerraformStateARNLookup{db: reader}
}

// NewOwnershipHandler builds the POST /api/v0/ownership/resolve handler with
// its Postgres-backed dependencies: the service-catalog correlation store and
// the #12977 Leg 1b Terraform-state ARN fallback stores.
func NewOwnershipHandler(
	graphReader GraphQuery,
	contentReader ContentStore,
	reader db.ReadStore,
	profile QueryProfile,
	instruments *telemetry.Instruments,
) *queryownership.Handler {
	var correlations ServiceCatalogCorrelationStore
	var tfstateARNs queryownership.StateARNLookup
	var tfstateBackends *tfstatebackend.Resolver
	if reader != nil {
		correlations = service.NewPostgresServiceCatalogCorrelationStoreWithReadStore(reader)
		tfstateARNs = postgresTerraformStateARNLookup{db: reader}
		tfstateBackends = tfstatebackend.NewResolver(pgtfstate.PostgresTerraformBackendQuery{DB: reader, Instruments: instruments, Caller: pgtfstate.TerraformBackendCallerAPI})
	}
	return &queryownership.Handler{
		Neo4j:                  graphReader,
		Content:                contentReader,
		Correlations:           correlations,
		TerraformStateARNs:     tfstateARNs,
		TerraformStateBackends: tfstateBackends,
		Profile:                profile,
		Instruments:            instruments,
	}
}

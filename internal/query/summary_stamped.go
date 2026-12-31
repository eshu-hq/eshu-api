// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	ownerstore "github.com/eshu-hq/eshu-api/internal/pgstore/graphownerread"
	"github.com/eshu-hq/eshu-api/internal/pgstore/sqlpredicates"
)

// cloudResourceStampedPaths reports the query paths for cloud resource
// summaries and origin-filtered reads. Owner-row liveness stamps (#12438) are
// unconditional after the #12922 retirement of the completed one-shot stamp
// backfill, so this probes ONLY the #12444 origin-inputs marker
// (cloud_resource_origin_inputs:v1). A probe error is returned, never a silent
// path choice.
func (s *PostgresCloudResourceListStore) cloudResourceStampedPaths(ctx context.Context) (stamped bool, originStamped bool, err error) {
	originComplete, err := ownerstore.CloudResourceOriginInputsComplete(ctx, s.db)
	if err != nil {
		return false, false, fmt.Errorf("cloud resource origin inputs gate: %w", err)
	}
	return true, originComplete, nil
}

// buildCloudResourceSummaryForRequest picks the origin-stamped or stamped
// summary builder for one request by the origin-inputs marker and logs the
// choice at debug level, so an operator can confirm which path serves
// count_cloud_resources without a per-request info log.
func (s *PostgresCloudResourceListStore) buildCloudResourceSummaryForRequest(
	ctx context.Context,
	filter CloudResourceSummaryFilter,
	matches cloudResourceFactMatches,
) (string, []any, error) {
	_, originStamped, err := s.cloudResourceStampedPaths(ctx)
	if err != nil {
		return "", nil, err
	}
	originPath := "legacy_fact_origin"
	if originStamped {
		originPath = "stamped_origin_inputs"
	}
	slog.DebugContext(ctx, "cloud resource summary query path",
		"event_name", "cloud_resource_summary.query_path",
		"query_path", "stamped_owner_liveness",
		"origin_path", originPath,
	)
	if originStamped {
		query, args := buildCloudResourceSummaryOriginStampedQueryWithMatches(filter, matches)
		return query, args, nil
	}
	query, args := buildCloudResourceSummaryStampedQueryWithMatches(filter, matches)
	return query, args, nil
}

// buildOwningRepoSummaryBatchForPath picks the stamped or legacy owning-repo
// candidate batch builder for a path chosen once per summary request.
func buildOwningRepoSummaryBatchForPath(
	stamped bool,
	filter CloudResourceSummaryFilter,
	matches cloudResourceFactMatches,
	afterResourceType, afterID string,
	batchLimit int,
) (string, []any) {
	if stamped {
		return buildCloudResourceOwningRepoSummaryStampedBatchQuery(filter, matches, afterResourceType, afterID, batchLimit)
	}
	return buildCloudResourceOwningRepoSummaryBatchQuery(filter, matches, afterResourceType, afterID, batchLimit)
}

// stampedOriginStampKeyExpr returns a bijective length-prefixed key for one
// (scope_id, generation_id) stamp so JSONB map lookups cannot collide across
// arbitrary scope or generation identifiers.
func stampedOriginStampKeyExpr(alias string) string {
	return stampedOriginStampKeyExprWithGen(alias, alias+".generation_id")
}

func stampedOriginStampKeyExprWithGen(alias, generationExpr string) string {
	return "length(" + alias + ".scope_id)::text || ':' || " + alias + ".scope_id || ':' || " + generationExpr
}

// buildStampedLiveOriginStampsCTE resolves active (scope_id, active_generation_id)
// pairs directly from ingestion_scopes and scope_generations into a single JSONB
// map (~1.3k non-vulnerability active scopes vs scanning a 635 MB
// cloud_resource_origin_inputs heap, #12554/#13588). Excluding
// vulnerability_intelligence drops ~22k unrelated scopes while keeping every
// cloud, terraform_state, repository, and test scope. When !allScopes each entry
// stores whether the scope itself is directly granted; state legs also admit rows
// matching inp.config_repo_id = ANY(repoArg).
func buildStampedLiveOriginStampsCTE(allScopes bool, repoArg, scopeArg string) string {
	valExpr := "true"
	if !allScopes {
		valExpr = "((scope.scope_kind = 'repository' AND scope.source_key = ANY(" + repoArg + "::text[])) OR scope.scope_id = ANY(" + scopeArg + "::text[]))"
	}
	return `live_origin_stamps AS MATERIALIZED (
  SELECT COALESCE(jsonb_object_agg(` + stampedOriginStampKeyExprWithGen("scope", "scope.active_generation_id") + `, ` + valExpr + `), '{}'::jsonb) AS stamps
  FROM ingestion_scopes AS scope
  JOIN scope_generations AS generation
    ON generation.scope_id = scope.scope_id
   AND generation.generation_id = scope.active_generation_id
   AND generation.status = 'active'
  WHERE scope.collector_kind IS DISTINCT FROM 'vulnerability_intelligence'
)`
}

// stampedLiveOriginPredicate filters one cloud_resource_origin_inputs row
// against the materialized live_origin_stamps InitPlan JSONB map, eliminating
// per-row correlated EXISTS(SubPlan) scope probes (#12554).
func stampedLiveOriginPredicate(alias string, allScopes bool, repoArg string, state bool) string {
	key := stampedOriginStampKeyExpr(alias)
	if allScopes {
		return "(SELECT stamps FROM live_origin_stamps) ? (" + key + ")"
	}
	if !state {
		return "((SELECT stamps FROM live_origin_stamps) ->> (" + key + ")) = 'true'"
	}
	return "((SELECT stamps FROM live_origin_stamps) ? (" + key + ")) AND (((SELECT stamps FROM live_origin_stamps) ->> (" + key + ")) = 'true' OR " + alias + ".config_repo_id = ANY(" + repoArg + "::text[]))"
}

// stampedOriginRowFilter chooses between the materialized live_origin_stamps
// JSONB predicate (summary and managed-origin list paths) and the per-row
// EXISTS probe (early-stop observed list path, which never builds the map).
func stampedOriginRowFilter(allScopes bool, repoArg, scopeArg string, state, useLiveStampMap bool) string {
	if useLiveStampMap {
		return stampedLiveOriginPredicate("inp", allScopes, repoArg, state)
	}
	return stampedOriginActiveExists(allScopes, repoArg, scopeArg, state)
}

// stampedGroupedFromTallyCTE filters owner_tally against active owner scopes
// via standard liveness joins so PostgreSQL picks a bounded Hash Join instead
// of a cost-inflating LATERAL loop (keeping total cost below jit_above_cost).
func stampedGroupedFromTallyCTE(liveGrant string) string {
	whereClause := ""
	if liveGrant != "" {
		whereClause = "\n  WHERE " + liveGrant
	}
	return `grouped AS (
  SELECT tally.group_key, SUM(tally.owner_count)::bigint AS group_count
  FROM owner_tally AS tally
  ` + cloudResourceStampedLivenessJoinsOn("tally.scope_id", "tally.generation_id") + whereClause + `
  GROUP BY 1
)`
}

// stampedEstimatedLiveOriginPredicate is stampedLiveOriginPredicate wrapped
// in COALESCE(..., FALSE) for the managed summary leg CTEs (#12565). The
// planner has no statistics for the JSONB map lookups: it gives the `?`
// probe a 0.01 default and the granted `->> = 'true'` check 0.005, so a
// scoped tfstate leg of 1,650 live keys estimated 1 row and the tally
// nested-looped over its CTE scan (5.4M join-filter rows, 2.2 s). Wrapped,
// the planner uses its 0.5 boolean default. WHERE drops NULL and FALSE
// alike, so the wrapper changes no row.
func stampedEstimatedLiveOriginPredicate(allScopes bool, repoArg string, state bool) string {
	return "COALESCE(" + stampedLiveOriginPredicate("inp", allScopes, repoArg, state) + ", FALSE)"
}

// buildStampedManagedSummaryCTEs tallies candidate-driven applied/declared
// summaries through owner_tally (#12554). The inner OFFSET 0 fence computes
// raw_identity once per candidate owner, and the outer keyed OFFSET 0 fence
// keeps the group keys plain columns so the HashAggregate stays hashed and
// unspilled (#12553).
//
// The origin legs resolve once each into materialized per-key CTEs that the
// candidates hash-join (#12565). They return what the list path's
// per-owner LIMIT 1 laterals return: the identity legs keep the newest live
// row per key, and a tfstate key is present exactly when a live row matches
// it. The laterals cost about 4.5 per candidate each. At the scale fixture
// that came to about 128k of a 148k plan, over jit_above_cost, so every
// request compiled JIT code. The origin predicate is COALESCE-wrapped as in
// buildStampedGroupSummaryCTEs: bare, it gets the 0.005 default selectivity
// and the tally sorts under a GroupAggregate. The origin expression ends in
// 'unknown', never NULL, so the wrapper changes no row.
//
// withState joins the two tfstate legs. Only applied needs them: a tfstate
// match only ever yields 'applied' in cloudResourceEffectiveOriginSQL, and
// both of its 'declared' arms come before it, so the legs cannot change
// whether an owner is declared.
func buildStampedManagedSummaryCTEs(groupExpr, effectiveOriginExpr, originArg string, ownerConditions []string, liveGrant string, allScopes bool, repoArg string, withState bool) []string {
	innerWhere := append([]string{sqlpredicates.CloudResourceOwnerSearchPartialWhereSQL("owner.")}, ownerConditions...)
	ctes := []string{
		stampedIdentityLegCTE("identity_uid", "active_origin_by_uid", stampedEstimatedLiveOriginPredicate(allScopes, repoArg, false)),
		stampedIdentityLegCTE("identity_raw", "active_origin_by_raw", stampedEstimatedLiveOriginPredicate(allScopes, repoArg, false)),
	}
	stateJoins := ""
	if withState {
		ctes = append(ctes,
			stampedStateKeysCTE("tfstate_arn", "active_origin_state_arn", "match_key", stampedEstimatedLiveOriginPredicate(allScopes, repoArg, true)),
			stampedStateKeysCTE("tfstate_mc", "active_origin_state_mc", "match_key", stampedEstimatedLiveOriginPredicate(allScopes, repoArg, true)))
		stateJoins = `
  LEFT JOIN active_origin_state_arn AS st_arn
    ON st_arn.match_key = ` + stampedStateARNKeyExpr + `
   AND ` + stampedStateARNGuard + `
  LEFT JOIN active_origin_state_mc AS st_mc
    ON st_mc.match_key = owner.raw_identity
   AND ` + stampedStateMultiCloudGuard("owner.raw_identity")
	}
	return append(ctes,
		`owner_tally AS MATERIALIZED (
  SELECT keyed.group_key, keyed.scope_id, keyed.generation_id, COUNT(*)::bigint AS owner_count
  FROM (
  SELECT `+groupExpr+` AS group_key,
         owner.winning_row->>'scope_id' AS scope_id,
         owner.winning_row->>'generation_id' AS generation_id
  FROM (
    SELECT owner.uid, owner.winning_row, `+cloudResourceOwnerRawIdentityExpr+` AS raw_identity
    FROM candidate_owners AS cand
    JOIN graph_node_owner AS owner ON owner.uid = cand.uid
    WHERE `+strings.Join(innerWhere, "\n      AND ")+`
    OFFSET 0
  ) AS owner
  LEFT JOIN active_origin_by_uid AS id_uid ON id_uid.match_key = owner.uid
  LEFT JOIN active_origin_by_raw AS id_raw ON id_raw.match_key = owner.raw_identity`+stateJoins+`
  WHERE COALESCE((`+effectiveOriginExpr+`) = `+originArg+`, FALSE)
  OFFSET 0
  ) AS keyed
  GROUP BY 1, 2, 3
)`,
		stampedGroupedFromTallyCTE(liveGrant),
	)
}

// buildStampedLiveOwnerStampsCTE resolves active (scope_id, active_generation_id)
// pairs directly from ingestion_scopes and scope_generations into a small
// materialized table (~1.3k non-vulnerability active scopes, filtered to the
// caller's grant when !allScopes) so graph_node_owner summaries hash-join
// active generations in one pass instead of running per-owner nested-loop
// scope probes (#13683).
func buildStampedLiveOwnerStampsCTE(allScopes bool, repoArg, scopeArg string) string {
	grant := ""
	if !allScopes {
		grant = "\n   AND ((scope.scope_kind = 'repository' AND scope.source_key = ANY(" + repoArg + "::text[])) OR scope.scope_id = ANY(" + scopeArg + "::text[]))"
	}
	return `live_owner_stamps AS MATERIALIZED (
  SELECT scope.scope_id, scope.active_generation_id AS generation_id
  FROM ingestion_scopes AS scope
  JOIN scope_generations AS generation
    ON generation.scope_id = scope.scope_id
   AND generation.generation_id = scope.active_generation_id
   AND generation.status = 'active'
  WHERE scope.collector_kind IS DISTINCT FROM 'vulnerability_intelligence'` + grant + `
)`
}

// buildStampedOriginGroupSummaryCTEs counts group_by=management_origin and
// management_origin=observed summaries by filtering live, authorized owners
// first via live_owner_stamps and running short-circuited per-owner LIMIT 1
// index-only LATERAL probes on cloud_resource_origin_inputs_match_idx (#13683).
// This avoids scanning and DISTINCT ON-sorting the full multi-generation
// cloud_resource_origin_inputs table on every request while preserving exact
// effective-origin precedence and grant semantics.
func buildStampedOriginGroupSummaryCTEs(
	filter CloudResourceSummaryFilter,
	hoistedAttrFilters, callerFilters, ownerConds []string,
	repoArg, scopeArg string,
	bind func(any) string,
) []string {
	var ctes []string
	if filter.AllScopes {
		ctes = append(ctes,
			buildStampedLiveOwnerStampsCTE(true, "", ""),
			`live_origin_stamps AS MATERIALIZED (
  SELECT COALESCE(jsonb_object_agg(`+stampedOriginStampKeyExpr("scope")+`, true), '{}'::jsonb) AS stamps
  FROM live_owner_stamps AS scope
)`,
		)
	} else {
		ctes = append(ctes,
			buildStampedLiveOwnerStampsCTE(false, repoArg, scopeArg),
			buildStampedLiveOriginStampsCTE(false, repoArg, scopeArg),
		)
	}

	baseWhere := sqlpredicates.CloudResourceOwnerSearchPartialWhereSQL("owner.")
	if len(hoistedAttrFilters) > 0 {
		baseWhere = strings.Join(hoistedAttrFilters, "\n    AND ")
	}
	ownerWhere := append([]string{baseWhere}, ownerConds...)
	if len(callerFilters) > 0 {
		ownerWhere = append(ownerWhere, "COALESCE(("+strings.Join(callerFilters, "\n      AND ")+"), FALSE)")
	}

	groupDimSelect := ""
	if filter.GroupBy != "management_origin" {
		groupDimSelect = ",\n         " + cloudResourceSummaryGroupExpr(filter.GroupBy, "") + " AS group_dim"
	}

	ctes = append(ctes, `live_owners AS MATERIALIZED (
  SELECT owner.uid,
         `+cloudResourceOwnerRawIdentityExpr+` AS raw_identity,
         NULLIF(BTRIM(owner.winning_row->>'management_origin'), '') AS owner_origin`+groupDimSelect+`
  FROM graph_node_owner AS owner
  JOIN live_owner_stamps AS ls
    ON ls.scope_id = owner.winning_row->>'scope_id'
   AND ls.generation_id = owner.winning_row->>'generation_id'
  WHERE `+strings.Join(ownerWhere, "\n    AND ")+`
)`)

	idPred := stampedLiveOriginPredicate("inp", filter.AllScopes, repoArg, false)
	statePred := stampedLiveOriginPredicate("inp", filter.AllScopes, repoArg, true)
	effectiveOriginExpr := cloudResourceEffectiveOriginWithOwnerSQL(
		"id_uid.management_origin",
		"id_raw.management_origin",
		"owner.owner_origin",
		"st.matched IS NOT NULL",
		"'unknown'",
	)
	groupExpr := "owner.group_dim"
	if filter.GroupBy == "management_origin" {
		groupExpr = effectiveOriginExpr
	}
	originWhere := ""
	if filter.ManagementOrigin != "" {
		originWhere = "\n  WHERE COALESCE((" + effectiveOriginExpr + ") = " + bind(filter.ManagementOrigin) + ", FALSE)"
	}

	ctes = append(ctes, `grouped AS (
  SELECT `+groupExpr+` AS group_key,
         COUNT(*)::bigint AS group_count
  FROM live_owners AS owner
  LEFT JOIN LATERAL (
    SELECT NULLIF(btrim(inp.management_origin), '') AS management_origin
    FROM cloud_resource_origin_inputs AS inp
    WHERE inp.leg = 'identity_uid'
      AND inp.match_key = owner.uid
      AND inp.is_tombstone = FALSE
      AND inp.management_origin IS NOT NULL
      AND `+idPred+`
    ORDER BY inp.observed_at DESC, inp.fact_id DESC
    LIMIT 1
  ) AS id_uid ON TRUE
  LEFT JOIN LATERAL (
    SELECT NULLIF(btrim(inp.management_origin), '') AS management_origin
    FROM cloud_resource_origin_inputs AS inp
    WHERE id_uid.management_origin IS NULL
      AND owner.raw_identity IS NOT NULL
      AND inp.leg = 'identity_raw'
      AND inp.match_key = owner.raw_identity
      AND inp.is_tombstone = FALSE
      AND inp.management_origin IS NOT NULL
      AND `+idPred+`
    ORDER BY inp.observed_at DESC, inp.fact_id DESC
    LIMIT 1
  ) AS id_raw ON TRUE
  LEFT JOIN LATERAL (
    SELECT 1 AS matched
    FROM cloud_resource_origin_inputs AS inp
    WHERE COALESCE(id_uid.management_origin, id_raw.management_origin) IS DISTINCT FROM 'declared'
      AND COALESCE(id_uid.management_origin, id_raw.management_origin) IS DISTINCT FROM 'applied'
      AND (COALESCE(id_uid.management_origin, id_raw.management_origin) IS NOT NULL OR owner.owner_origin IS DISTINCT FROM 'declared')
      AND owner.raw_identity IS NOT NULL
      AND inp.leg = 'tfstate_scan'
      AND inp.match_key = owner.raw_identity
      AND inp.is_tombstone = FALSE
      AND `+statePred+`
    LIMIT 1
  ) AS st ON TRUE`+originWhere+`
  GROUP BY 1
)`)
	return ctes
}

// buildStampedOriginSummaryBranch emits the stamped summary query for either
// the owner-driven group_by=management_origin / observed path (#13683) or the
// candidate-driven applied / declared path (#12554).
func buildStampedOriginSummaryBranch(
	filter CloudResourceSummaryFilter,
	groupBranch bool,
	callerFilterStart int,
	conditions []string,
	liveGrant, repoArg, scopeArg string,
	ctes []string,
	bind func(any) string,
) string {
	if groupBranch {
		hoistedAttrFilters := appendCloudResourceAttributeFilterConditions(nil, filter.Attributes, filter.AttributePrefix, bind)
		callerFilters := slices.Clone(conditions[callerFilterStart:])
		ownerConds := conditions[:callerFilterStart]
		ctes = append(ctes, buildStampedOriginGroupSummaryCTEs(filter, hoistedAttrFilters, callerFilters, ownerConds, repoArg, scopeArg, bind)...)
		limit := bind(filter.Limit)
		offset := ""
		if filter.Offset > 0 {
			offset = bind(filter.Offset)
		}
		return cloudResourceSummarySelect(ctes, limit, offset)
	}
	originArg := bind(filter.ManagementOrigin)
	ctes = append(ctes, buildStampedManagedOriginCandidateCTEs(filter.ManagementOrigin, filter.AllScopes, originArg, repoArg, scopeArg)...)
	withState := filter.ManagementOrigin == "applied"
	stateMatch := "FALSE"
	if withState {
		stateMatch = "(st_arn.match_key IS NOT NULL OR st_mc.match_key IS NOT NULL)"
	}
	effectiveOriginExpr := cloudResourceEffectiveOriginSQL("id_uid.management_origin", "id_raw.management_origin", stateMatch, "'unknown'")
	ctes = append(ctes, buildStampedManagedSummaryCTEs(cloudResourceSummaryGroupExpr(filter.GroupBy, effectiveOriginExpr), effectiveOriginExpr, originArg, conditions, liveGrant, filter.AllScopes, repoArg, withState)...)
	limit := bind(filter.Limit)
	offset := ""
	if filter.Offset > 0 {
		offset = bind(filter.Offset)
	}
	return cloudResourceSummarySelect(ctes, limit, offset)
}

// stampedStateProbeFrom emits the FROM/WHERE of one tfstate existence probe
// over cloud_resource_origin_inputs. The LEFT JOIN LATERAL probes
// (stampedStateLateral) and the observed-list anti-join
// (stampedStateAbsent) share it, so both match the same rows.
func stampedStateProbeFrom(leg, matchKeyExpr, guard string, allScopes bool, repoArg, scopeArg string, useLiveStampMap bool) string {
	return `FROM cloud_resource_origin_inputs AS inp
  WHERE ` + guard + `
    AND inp.leg = '` + leg + `'
    AND inp.match_key = ` + matchKeyExpr + `
    AND inp.is_tombstone = FALSE
    AND ` + stampedOriginRowFilter(allScopes, repoArg, scopeArg, true, useLiveStampMap)
}

// stampedStateAbsent emits a NOT EXISTS predicate that is true when no live
// tfstate row of the leg matches the owner: the row set a
// stampedStateLateral with the same arguments would find empty.
//
// The observed list uses this instead of filtering a LEFT JOIN LATERAL's
// constant column with IS NULL (#12563). The planner gives that IS NULL its
// default 0.005 selectivity once per probe, so 43,343 estimated owners fell
// to 217 and then 1. With LIMIT 51 the plan cost could not scale down and
// priced as a full scan (3.48M), so every request paid ~470 ms of JIT for a
// sub-millisecond early-stopping execution. As an anti join the estimate
// stays at the owner count and the plan keeps the owner page index order.
func stampedStateAbsent(leg, matchKeyExpr, guard string, allScopes bool, repoArg, scopeArg string) string {
	return `NOT EXISTS (
  SELECT 1
  ` + stampedStateProbeFrom(leg, matchKeyExpr, guard, allScopes, repoArg, scopeArg, false) + `
)`
}

// buildStampedIdentityLateralJoins emits the two identity-leg probes. The
// full stamped lateral set builds on it, and the observed list uses it
// alone because it tests the tfstate legs with stampedStateAbsent.
func buildStampedIdentityLateralJoins(allScopes bool, repoArg, scopeArg string, useLiveStampMap bool, raw string) string {
	return stampedIdentityLateral("identity_uid", "owner.uid", "id_uid", "TRUE", allScopes, repoArg, scopeArg, useLiveStampMap) + "\n" +
		stampedIdentityLateral("identity_raw", raw, "id_raw", "TRUE", allScopes, repoArg, scopeArg, useLiveStampMap)
}

// observedListOriginConditions returns the management_origin=observed list
// predicates over the id_uid/id_raw probes: no live managed tfstate row, and
// the identity-then-owner origin precedence resolves to the requested value.
// originStamped selects the #12563 anti-join form of the tfstate test; the
// legacy fact_records path still filters its lateral probes.
func observedListOriginConditions(originStamped, allScopes bool, repoArg, scopeArg, originArg string) []string {
	var state []string
	if originStamped {
		state = []string{
			stampedStateAbsent("tfstate_arn", stampedStateARNKeyExpr, stampedStateARNGuard, allScopes, repoArg, scopeArg),
			stampedStateAbsent("tfstate_mc", cloudResourceOwnerRawIdentityExpr, stampedStateMultiCloudGuard(cloudResourceOwnerRawIdentityExpr), allScopes, repoArg, scopeArg),
		}
	} else {
		state = []string{"st_arn.matched IS NULL", "st_mc.matched IS NULL"}
	}
	return append(state,
		"(id_uid.management_origin = 'observed' OR (id_uid.management_origin IS NULL AND id_raw.management_origin = 'observed') OR (id_uid.management_origin IS NULL AND id_raw.management_origin IS NULL AND NULLIF(BTRIM(owner.winning_row->>'management_origin'), '') = "+originArg+"))")
}

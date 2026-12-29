// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package advisory

import "strings"

// This file builds the scoped form of the newest-copy election
// (ghsa_newest_copy_sql.go) for the evidence read.
//
// The catalog enumerates every advisory, so it elects a winner for the whole
// active GHSA corpus. The evidence read is anchored on named advisories: its
// keep predicate only ever asks about the advisories its seed or matched
// candidate rows carry. Electing winners across the whole corpus first (a
// DISTINCT ON over every active GHSA vulnerability.cve fact plus one
// correlated package probe per advisory) made GET
// /api/v0/security/cve/{cve_id}/correlation spend its entire 10s Postgres
// deadline before it looked at the one advisory requested
// (eshu-hq/eshu-api#930).
//
// The scoped election reads only the copies of the candidate rows' advisories,
// through the payload-leading advisory_id, ghsa_id, and cve_id lookup indexes
// (fact_records_vulnerability_active_{advisory,ghsa,cve}_lookup_v2_idx), and
// ranks them with the same ordering, so each advisory's winner and
// winner_has_package are the values the corpus-wide election produced for it.
//
// Index-backed lookup needs the stored spelling of an id, but the election key
// is UPPER(TRIM(...)). The probe values are therefore the candidate rows' own
// stored ids plus the upper, lower, and GHSA-canonical (upper "GHSA-" prefix,
// lower body) spellings of each election key; the election key equality in the
// final filter keeps the result exact for every copy found. A superseded copy
// stored with a spelling outside those forms (for example padded with
// whitespace) is not reached through the index; the GHSA collector writes one
// canonical spelling per advisory, so the forms cover every shipped copy.

// ghsaScopedNewestCopyCTE returns the scoped election for one evidence stage.
// name is the winners CTE (also the prefix of its two helper CTEs) and
// candidates is the earlier CTE whose rows the election is scoped to. Both
// must be fixed identifiers: they are spliced into SQL text, never bound.
//
// The three CTEs are, in order: name_norms (the distinct election keys of the
// candidate rows the keep predicate can drop), name_ids (every spelling worth
// probing), and name (the winners, with the same columns as ghsa_newest_copy).
func ghsaScopedNewestCopyCTE(name, candidates string) string {
	raw := func(field string) string {
		return `NULLIF(TRIM(fact.payload->>'` + field + `'), '')`
	}
	// OFFSET 0 keeps each leg a parameterized probe of the payload index. The
	// planner prices an expression on a partial index at the default
	// selectivity, so left to itself it prefers a hash join that scans every
	// vulnerability fact over a handful of index probes.
	leg := func(field string) string {
		return `
        SELECT fact.fact_id, fact.scope_id, fact.generation_id, fact.payload
        FROM ` + name + `_ids AS lookup
        JOIN LATERAL (
            SELECT fact.fact_id, fact.scope_id, fact.generation_id, fact.payload
            FROM fact_records AS fact
            WHERE fact.payload->>'` + field + `' = lookup.value
              AND fact.fact_kind IN (
                'vulnerability.cve',
                'vulnerability.affected_package',
                'vulnerability.affected_product',
                'vulnerability.epss_score',
                'vulnerability.known_exploited',
                'vulnerability.reference'
              )
              AND fact.fact_kind = 'vulnerability.cve'
              AND fact.is_tombstone = FALSE
              AND fact.domain_family = 'supply_chain'
            OFFSET 0
        ) AS fact ON TRUE`
	}
	// winnerProbe is the shared winner_has_package test, correlated to the
	// elected winner w and pinned to one correlated probe per winner with
	// OFFSET 0. Without the pin the planner rewrites the EXISTS into a hashed
	// sub-plan that reads every active affected_package fact in the corpus
	// once (336k rows, 10s in the #930 reproduction) to answer a handful of
	// winners.
	winnerProbe := strings.ReplaceAll(
		strings.Replace(advisoryGHSAWinnerHasPackageSQL, "\n        ) AS winner_has_package", "\n            OFFSET 0\n        ) AS winner_has_package", 1),
		"ranked.", "w.",
	)
	return name + `_norms AS MATERIALIZED (
    SELECT DISTINCT scoped.advisory_norm
    FROM (
        SELECT ` + advisoryGHSACopyNormSQL + ` AS advisory_norm
        FROM ` + candidates + ` AS fact
        WHERE fact.fact_kind IN ('vulnerability.cve', 'vulnerability.affected_package')
          AND LOWER(TRIM(fact.payload->>'source')) = 'ghsa'
    ) AS scoped
    WHERE scoped.advisory_norm IS NOT NULL
),
` + name + `_ids AS MATERIALIZED (
    SELECT DISTINCT probe.value
    FROM (
        SELECT norms.advisory_norm AS value FROM ` + name + `_norms AS norms
        UNION ALL
        SELECT LOWER(norms.advisory_norm) FROM ` + name + `_norms AS norms
        UNION ALL
        SELECT UPPER(LEFT(norms.advisory_norm, 5)) || LOWER(SUBSTRING(norms.advisory_norm FROM 6))
        FROM ` + name + `_norms AS norms
        UNION ALL
        SELECT ` + raw("advisory_id") + ` FROM ` + candidates + ` AS fact
        UNION ALL
        SELECT ` + raw("ghsa_id") + ` FROM ` + candidates + ` AS fact
        UNION ALL
        SELECT ` + raw("cve_id") + ` FROM ` + candidates + ` AS fact
    ) AS probe
    WHERE NULLIF(probe.value, '') IS NOT NULL
),
` + name + ` AS (
    SELECT w.advisory_norm, w.scope_id, w.generation_id,
        ` + winnerProbe + `
    FROM (
        SELECT DISTINCT ON (ranked.advisory_norm) ranked.advisory_norm, ranked.scope_id, ranked.generation_id
        FROM (
            SELECT ` + advisoryGHSACopyNormSQL + ` AS advisory_norm,
                fact.scope_id, fact.generation_id, fact.fact_id AS fact_id,
                ` + advisoryGHSACopyModifiedSQL + ` AS modified_ts,
                ` + advisoryGHSACopyRetractedSQL + ` AS retracted
            FROM (` + leg("advisory_id") + `
            UNION ALL` + leg("ghsa_id") + `
            UNION ALL` + leg("cve_id") + `
            ) AS fact
            JOIN ingestion_scopes AS scope
              ON fact.scope_id = scope.scope_id
             AND scope.active_generation_id = fact.generation_id
            JOIN scope_generations AS generation
              ON generation.scope_id = fact.scope_id
             AND generation.generation_id = fact.generation_id
            WHERE generation.status = 'active'
              AND LOWER(TRIM(fact.payload->>'source')) = 'ghsa'
        ) AS ranked
        WHERE ranked.advisory_norm IS NOT NULL
          AND ranked.advisory_norm IN (SELECT advisory_norm FROM ` + name + `_norms)
        ORDER BY ranked.advisory_norm, ranked.modified_ts DESC NULLS LAST, ranked.retracted ASC, ranked.fact_id DESC
    ) AS w
),
`
}

// ghsaCopyKeepPredicateOver is advisoryGHSACopyKeepPredicate reading the
// winners from the named CTE instead of ghsa_newest_copy.
func ghsaCopyKeepPredicateOver(name string) string {
	return strings.ReplaceAll(advisoryGHSACopyKeepPredicate, "ghsa_newest_copy", name)
}

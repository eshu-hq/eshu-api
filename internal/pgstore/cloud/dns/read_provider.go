// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dns

import (
	"fmt"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgstore/array"
)

// Provider-filtered reads (eshu-hq/eshu-api#929).
//
// Live QA dns_records_current holds hundreds of thousands of rows per provider
// across superseded generations (>99% inactive). Walking the global keyset
// index with a per-row active-generation EXISTS probe rejects hundreds of
// thousands of rows and hits the 10 s deadline; a count-based sparse-provider
// density probe also misses whenever total historical rows exceed the threshold
// even if active rows are small (e.g. 610k total vs 2.5k active cloudflare
// rows on ops-qa).
//
// Provider-filtered reads therefore resolve active (scope_id, generation_id)
// pairs first in a single statement:
//
//   - scope-only grants anchor active_dns_scopes directly on s.scope_id;
//   - unscoped or repo-granted reads discover the small set of distinct
//     scope_id values present in dns_records_current via a recursive index-only
//     skip-scan over dns_records_current_scope_keyset_idx, then join
//     ingestion_scopes and scope_generations by primary key.
//
// An OFFSET 0-fenced LATERAL probe then scans dns_records_current_pkey on
// (scope_id, generation_id) with all caller filters and keyset cursor inside
// the probe before the outer top-N heapsort. Provider (closed enum) and LIMIT
// (validated int) are inlined so cached generic plans see real values.

// Query summaries label the postgres.query span (db.query.summary) so an
// operator can split read latency by access path.
const (
	summaryReadDNSRecords    = "clouddns.read_dns_records"
	summaryProviderActiveGen = "clouddns.read_dns_records.provider_active_gen"
)

// readPlan selects the SQL shape buildReadDNSRecordsSQLForPlan emits.
type readPlan int

const (
	// readPlanUnfiltered is the pre-#929 shape used without a provider filter.
	readPlanUnfiltered readPlan = iota
	// readPlanProviderActiveGen resolves active DNS generations first, then
	// probes dns_records_current by (scope_id, generation_id).
	readPlanProviderActiveGen
)

func (p readPlan) summary() string {
	switch p {
	case readPlanProviderActiveGen:
		return summaryProviderActiveGen
	default:
		return summaryReadDNSRecords
	}
}

// providerSQLLiteral maps a validated provider to a fixed SQL string literal.
// The literal never comes from caller text: unknown values are refused.
func providerSQLLiteral(provider string) (string, bool) {
	switch provider {
	case "aws":
		return "'aws'", true
	case "gcp":
		return "'gcp'", true
	case "azure":
		return "'azure'", true
	case "cloudflare":
		return "'cloudflare'", true
	default:
		return "", false
	}
}

func buildActiveGenProviderDNSRecordsSQL(filter Filter, cursor *Cursor, providerLiteral string) (string, []any) {
	var b strings.Builder
	args := make([]any, 0, 14)
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	scopeOnlyGrant := !filter.AllScopes && len(filter.AllowedScopeIDs) > 0 && len(filter.AllowedRepoIDs) == 0
	if scopeOnlyGrant {
		b.WriteString(`WITH active_dns_scopes AS MATERIALIZED (
    SELECT s.scope_id, s.active_generation_id AS generation_id
    FROM ingestion_scopes s
    INNER JOIN scope_generations g
        ON g.scope_id = s.scope_id
       AND g.generation_id = s.active_generation_id
       AND g.status = 'active'
`)
		if len(filter.AllowedScopeIDs) == 1 {
			sp := addArg(filter.AllowedScopeIDs[0])
			fmt.Fprintf(&b, "    WHERE s.scope_id = %s\n", sp)
		} else {
			sp := addArg(array.StringArray(filter.AllowedScopeIDs))
			fmt.Fprintf(&b, "    WHERE s.scope_id = ANY(%s::text[])\n", sp)
		}
		b.WriteString("      AND s.status = 'active'\n      AND s.active_generation_id IS NOT NULL\n)\n")
	} else {
		b.WriteString(`WITH RECURSIVE dns_scopes(scope_id) AS (
    (SELECT r.scope_id FROM dns_records_current r ORDER BY r.scope_id ASC LIMIT 1)
    UNION ALL
    SELECT next_s.scope_id
    FROM dns_scopes prev
    CROSS JOIN LATERAL (
        SELECT r.scope_id
        FROM dns_records_current r
        WHERE r.scope_id > prev.scope_id
        ORDER BY r.scope_id ASC
        LIMIT 1
    ) next_s
),
active_dns_scopes AS MATERIALIZED (
    SELECT s.scope_id, s.active_generation_id AS generation_id
    FROM dns_scopes d
    INNER JOIN ingestion_scopes s
        ON s.scope_id = d.scope_id
       AND s.status = 'active'
       AND s.active_generation_id IS NOT NULL
    INNER JOIN scope_generations g
        ON g.scope_id = s.scope_id
       AND g.generation_id = s.active_generation_id
       AND g.status = 'active'
)
`)
	}

	b.WriteString("SELECT")
	b.WriteString(dnsRecordColumns)
	b.WriteString("\nFROM active_dns_scopes a\nJOIN LATERAL (\n    SELECT")
	b.WriteString(strings.ReplaceAll(dnsRecordColumns, "\n    ", "\n        "))
	b.WriteString("\n    FROM dns_records_current r\n    WHERE r.scope_id = a.scope_id\n      AND r.generation_id = a.generation_id")
	fmt.Fprintf(&b, "\n      AND r.provider = %s", providerLiteral)

	if !filter.AllScopes && !scopeOnlyGrant {
		writeGrantPredicates(&b, filter, addArg, "\n      AND ")
	}
	writeCommonDNSFilterPredicates(&b, filter, cursor, addArg, "\n      AND ")

	b.WriteString("\n    OFFSET 0\n) r ON TRUE")
	fmt.Fprintf(
		&b,
		"\nORDER BY r.normalized_record_name ASC, r.record_type ASC, r.hosted_zone_id ASC, r.record_uid ASC\nLIMIT %d",
		filter.Limit+1,
	)
	return b.String(), args
}

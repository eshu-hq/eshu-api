// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dns

import (
	"context"
	"fmt"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// Provider-filtered reads (eshu-hq/eshu-api#929).
//
// The pre-#929 read left the access path to the planner. When the planner
// walks the global keyset index in order with a per-row active-generation
// EXISTS probe, a small provider such as cloudflare makes that walk cover the
// whole table before LIMIT is satisfied; production hit the 10 s deadline.
// One locally reproduced way to get that plan: pgx caches server-side
// prepared statements, and a generic plan cannot see a bound provider value,
// so it estimates `provider = $n` at one third of the table (934k-row local
// proof under plan_cache_mode=force_generic_plan: 2.5-3.6 s). The production
// plan regime was not observed for this change. A bound LIMIT under a generic
// plan is also costed at 10% of the table, which can add ~100 ms of JIT.
//
// No index leads with provider followed by the keyset columns, so the read
// stops depending on that planner choice and picks its shape from a density
// probe bounded by LIMIT providerSparseThreshold+1 on the provider-leading
// prefix (provider, account_id, record_type):
//
//   - sparse (at most providerSparseThreshold matching rows): materialize the
//     provider subset first, then apply the keyset cursor, active-generation
//     check, ORDER BY, and LIMIT over that bounded set;
//   - dense: keep the ordered keyset walk, which stops after LIMIT matches.
//
// Both shapes inline provider (a closed enum) and LIMIT (a validated int) as
// literals so generic plans see real values. Both shapes apply identical
// predicates and ordering, so the probe only chooses an access path: a row
// written between probe and read can change the path, never the answer.

// providerSparseThreshold bounds the provider subset the sparse shape
// materializes. The probe reads at most providerSparseThreshold+1 index
// entries, so its cost is bounded too.
const providerSparseThreshold = 10000

// Query summaries label the postgres.query span (db.query.summary) so an
// operator can split read latency by access path.
const (
	summaryReadDNSRecords = "clouddns.read_dns_records"
	summaryProviderProbe  = "clouddns.read_dns_records.provider_probe"
	summaryProviderSparse = "clouddns.read_dns_records.provider_sparse"
	summaryProviderDense  = "clouddns.read_dns_records.provider_dense"
)

// readPlan selects the SQL shape buildReadDNSRecordsSQLForPlan emits.
type readPlan int

const (
	// readPlanUnfiltered is the pre-#929 shape used without a provider filter.
	readPlanUnfiltered readPlan = iota
	// readPlanProviderDense walks the keyset index with a literal provider.
	readPlanProviderDense
	// readPlanProviderSparse materializes the provider subset first.
	readPlanProviderSparse
)

func (p readPlan) summary() string {
	switch p {
	case readPlanProviderDense:
		return summaryProviderDense
	case readPlanProviderSparse:
		return summaryProviderSparse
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

// chooseProviderPlan runs the bounded density probe for a provider-filtered
// read and returns the sparse or dense plan.
func (r *Reader) chooseProviderPlan(ctx context.Context, filter Filter) (readPlan, error) {
	literal, ok := providerSQLLiteral(filter.Provider)
	if !ok {
		return readPlanUnfiltered, fmt.Errorf("%w: unsupported provider %q", ErrInvalidFilter, filter.Provider)
	}
	query, args := buildProviderDensityProbeSQL(filter, literal)
	rows, err := r.DB.QueryContext(db.WithQuerySummary(ctx, summaryProviderProbe), query, args...)
	if err != nil {
		return readPlanUnfiltered, fmt.Errorf("probe dns_records_current provider density: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return readPlanUnfiltered, fmt.Errorf("probe dns_records_current provider density: %w", err)
		}
		return readPlanUnfiltered, fmt.Errorf("probe dns_records_current provider density: no count row")
	}
	var matched int64
	if err := rows.Scan(&matched); err != nil {
		return readPlanUnfiltered, fmt.Errorf("scan dns_records_current provider density: %w", err)
	}
	if err := rows.Err(); err != nil {
		return readPlanUnfiltered, fmt.Errorf("probe dns_records_current provider density: %w", err)
	}
	if matched <= providerSparseThreshold {
		return readPlanProviderSparse, nil
	}
	return readPlanProviderDense, nil
}

// buildProviderDensityProbeSQL counts up to providerSparseThreshold+1 rows
// matching the provider-leading index prefix (provider, account_id,
// record_type) across all scopes and generations. Overcounting inactive rows
// only makes the sparse choice more conservative.
func buildProviderDensityProbeSQL(filter Filter, providerLiteral string) (string, []any) {
	var b strings.Builder
	args := make([]any, 0, 2)
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	b.WriteString("SELECT count(*)\nFROM (\n    SELECT 1\n    FROM dns_records_current r\n    WHERE r.provider = ")
	b.WriteString(providerLiteral)
	writeProviderPrefixPredicates(&b, filter, addArg, "\n      AND ")
	fmt.Fprintf(&b, "\n    LIMIT %d\n) probe", providerSparseThreshold+1)
	return b.String(), args
}

// writeProviderPrefixPredicates appends the account_id and record_type
// equality predicates that share the provider-leading index prefix. With a
// provider filter, normalizeFilter has already lower-cased Azure account IDs.
func writeProviderPrefixPredicates(b *strings.Builder, filter Filter, addArg func(any) string, joiner string) {
	if filter.AccountID != "" {
		fmt.Fprintf(b, "%sr.account_id = %s", joiner, addArg(filter.AccountID))
	}
	if filter.RecordType != "" {
		fmt.Fprintf(b, "%sr.record_type = %s", joiner, addArg(filter.RecordType))
	}
}

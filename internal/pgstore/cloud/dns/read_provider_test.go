// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dns

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/array"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// sequencedQueryer answers each QueryContext call with the next scripted
// result and records every statement, its args, and its query summary.
type sequencedQueryer struct {
	results   []sequencedResult
	queries   []string
	args      [][]any
	summaries []string
}

type sequencedResult struct {
	rows *stubRows
	err  error
}

func (q *sequencedQueryer) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	q.queries = append(q.queries, query)
	q.args = append(q.args, args)
	q.summaries = append(q.summaries, db.QuerySummaryFromContext(ctx))
	if len(q.results) == 0 {
		return &stubRows{}, nil
	}
	next := q.results[0]
	q.results = q.results[1:]
	if next.err != nil {
		return nil, next.err
	}
	if next.rows == nil {
		return &stubRows{}, nil
	}
	return next.rows, nil
}

func dnsRow(uid, provider, name, recordType, zone string) []any {
	return []any{
		uid, provider, provider + ":scope", "gen-1", "acct-1", "global",
		zone, "example.com.", name + ".", name, recordType,
		sql.NullInt64{Int64: 300, Valid: true},
		array.StringArray{"192.0.2.1"},
		"", "", "", "",
		false, "", time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC),
	}
}

// TestReadDNSRecordsProviderUsesActiveGenerationFirstSkipScan is the
// eshu-hq/eshu-api#929 regression: live ops-qa dns_records_current holds
// ~610k cloudflare and ~1.55M aws rows (>99% superseded generations), so a
// density probe on total provider rows misses the sparse threshold and falls
// back to a global keyset scan with per-row EXISTS that times out at 10s.
// Provider-filtered reads must execute in one statement that discovers
// distinct scopes via index-only recursive skip-scan, resolves their active
// generation first, and probes dns_records_current by (scope_id, generation_id).
func TestReadDNSRecordsProviderUsesActiveGenerationFirstSkipScan(t *testing.T) {
	t.Parallel()

	q := &sequencedQueryer{results: []sequencedResult{
		{rows: &stubRows{data: [][]any{dnsRow("dns:cf:1", "cloudflare", "a.example.com", "A", "cfz1")}}},
	}}
	page, err := NewReader(q).ReadDNSRecords(context.Background(), Filter{
		AllScopes: true,
		Provider:  "cloudflare",
		Limit:     100,
	})
	if err != nil {
		t.Fatalf("ReadDNSRecords() error = %v", err)
	}
	if page.Count != 1 || page.Truncated || page.NextCursor != "" {
		t.Fatalf("unexpected page: %+v", page)
	}
	if len(q.queries) != 1 {
		t.Fatalf("queries = %d, want 1 single-statement active-generation-first read:\n%s", len(q.queries), strings.Join(q.queries, "\n---\n"))
	}

	read := q.queries[0]
	for _, want := range []string{
		"WITH RECURSIVE dns_scopes(scope_id) AS (",
		"FROM dns_records_current r",
		"WHERE r.scope_id > prev.scope_id",
		"active_dns_scopes AS MATERIALIZED (",
		"INNER JOIN ingestion_scopes s",
		"INNER JOIN scope_generations g",
		"FROM active_dns_scopes a",
		"JOIN LATERAL (",
		"WHERE r.scope_id = a.scope_id",
		"AND r.generation_id = a.generation_id",
		"AND r.provider = 'cloudflare'",
		"OFFSET 0",
		"ORDER BY r.normalized_record_name ASC, r.record_type ASC, r.hosted_zone_id ASC, r.record_uid ASC\nLIMIT 101",
	} {
		if !strings.Contains(read, want) {
			t.Fatalf("provider read missing %q:\n%s", want, read)
		}
	}
	if strings.Contains(read, "WHERE EXISTS (") {
		t.Fatalf("provider read must resolve active generations first instead of per-row EXISTS:\n%s", read)
	}
	if strings.Contains(read, "r.provider = $") || len(q.args[0]) != 0 {
		t.Fatalf("provider read must inline closed-enum provider and validated limit: args=%v\n%s", q.args[0], read)
	}
	if got := q.summaries[0]; got != summaryProviderActiveGen {
		t.Fatalf("query summary = %q, want %q", got, summaryProviderActiveGen)
	}
}

// TestReadDNSRecordsProviderFiltersAndCursorApplyInsideLateral pins that
// optional filters (account_id, record_type, hosted_zone_id, cursor) run
// inside the per-scope lateral probe before the outer top-N heapsort.
func TestReadDNSRecordsProviderFiltersAndCursorApplyInsideLateral(t *testing.T) {
	t.Parallel()

	q := &sequencedQueryer{results: []sequencedResult{
		{rows: &stubRows{data: [][]any{
			dnsRow("dns:cf:1", "cloudflare", "a.example.com", "CNAME", "cfz1"),
			dnsRow("dns:cf:2", "cloudflare", "b.example.com", "CNAME", "cfz1"),
			dnsRow("dns:cf:3", "cloudflare", "c.example.com", "CNAME", "cfz1"),
		}}},
		{rows: &stubRows{data: [][]any{dnsRow("dns:cf:3", "cloudflare", "c.example.com", "CNAME", "cfz1")}}},
	}}
	reader := NewReader(q)
	first, err := reader.ReadDNSRecords(context.Background(), Filter{
		AllScopes:    true,
		Provider:     "cloudflare",
		AccountID:    " cf-acct-1 ",
		RecordType:   "cname",
		HostedZoneID: "cfz1",
		Limit:        2,
	})
	if err != nil {
		t.Fatalf("page 1 error = %v", err)
	}
	if !first.Truncated || first.Count != 2 || first.NextCursor == "" {
		t.Fatalf("page 1 = %+v, want 2 records, truncated, cursor", first)
	}
	second, err := reader.ReadDNSRecords(context.Background(), Filter{
		AllScopes:    true,
		Provider:     "cloudflare",
		AccountID:    " cf-acct-1 ",
		RecordType:   "cname",
		HostedZoneID: "cfz1",
		Limit:        2,
		Cursor:       first.NextCursor,
	})
	if err != nil {
		t.Fatalf("page 2 error = %v", err)
	}
	if second.Truncated || second.Count != 1 || second.NextCursor != "" || second.Records[0].RecordUID != "dns:cf:3" {
		t.Fatalf("page 2 = %+v, want final record and no cursor", second)
	}
	if len(q.queries) != 2 {
		t.Fatalf("queries = %d, want 1 per page", len(q.queries))
	}

	read := q.queries[1]
	lateralStart := strings.Index(read, "JOIN LATERAL (")
	lateralEnd := strings.Index(read, ") r ON TRUE")
	if lateralStart < 0 || lateralEnd <= lateralStart {
		t.Fatalf("missing lateral block:\n%s", read)
	}
	lateralBody := read[lateralStart:lateralEnd]
	for _, want := range []string{
		"AND r.provider = 'cloudflare'",
		"AND r.account_id = $1",
		"AND r.hosted_zone_id = $2",
		"AND r.record_type = $3",
		"(r.normalized_record_name, r.record_type, r.hosted_zone_id, r.record_uid) > ($4, $5, $6, $7)",
	} {
		if !strings.Contains(lateralBody, want) {
			t.Fatalf("lateral body missing %q:\n%s", want, lateralBody)
		}
	}
	if fmt.Sprint(q.args[1]) != "[cf-acct-1 cfz1 CNAME b.example.com CNAME cfz1 dns:cf:2]" {
		t.Fatalf("page 2 args = %v", q.args[1])
	}
	if !strings.HasSuffix(read, "LIMIT 3") {
		t.Fatalf("page 2 must read limit+1 rows:\n%s", read)
	}
}

// TestReadDNSRecordsProviderScopedGrantsAnchorActiveScopes pins that
// scope-only grants anchor active_dns_scopes directly on s.scope_id (no
// recursive skip-scan), while repo-bearing grants keep the skip-scan and
// enforce the combined scope/repo predicate inside the lateral probe.
func TestReadDNSRecordsProviderScopedGrantsAnchorActiveScopes(t *testing.T) {
	t.Parallel()

	singleSQL, singleArgs, err := BuildReadDNSRecordsSQLForTest(Filter{
		Provider:        "aws",
		AllowedScopeIDs: []string{"aws:1:global:route53"},
		Limit:           10,
	}, nil)
	if err != nil {
		t.Fatalf("single-scope error = %v", err)
	}
	if strings.Contains(singleSQL, "WITH RECURSIVE") {
		t.Fatalf("scope-only grant should not run recursive skip-scan:\n%s", singleSQL)
	}
	if !strings.Contains(singleSQL, "WHERE s.scope_id = $1") || fmt.Sprint(singleArgs) != "[aws:1:global:route53]" {
		t.Fatalf("single-scope grant SQL/args = %v\n%s", singleArgs, singleSQL)
	}

	multiSQL, multiArgs, err := BuildReadDNSRecordsSQLForTest(Filter{
		Provider:        "aws",
		AllowedScopeIDs: []string{"aws:1:global:route53", "aws:2:global:route53"},
		Limit:           10,
	}, nil)
	if err != nil {
		t.Fatalf("multi-scope error = %v", err)
	}
	if strings.Contains(multiSQL, "WITH RECURSIVE") {
		t.Fatalf("multi-scope grant should not run recursive skip-scan:\n%s", multiSQL)
	}
	if !strings.Contains(multiSQL, "WHERE s.scope_id = ANY($1::text[])") || len(multiArgs) != 1 {
		t.Fatalf("multi-scope grant SQL/args = %v\n%s", multiArgs, multiSQL)
	}

	mixedSQL, mixedArgs, err := BuildReadDNSRecordsSQLForTest(Filter{
		Provider:        "aws",
		AllowedScopeIDs: []string{"aws:1:global:route53"},
		AllowedRepoIDs:  []string{"repository:r_1"},
		Limit:           10,
	}, nil)
	if err != nil {
		t.Fatalf("mixed grant error = %v", err)
	}
	if !strings.Contains(mixedSQL, "WITH RECURSIVE dns_scopes(scope_id) AS (") {
		t.Fatalf("mixed scope+repo grant must keep skip-scan so repo-granted rows in other scopes remain visible:\n%s", mixedSQL)
	}
	if !strings.Contains(mixedSQL, "(r.scope_id = ANY($1::text[]) OR (r.owning_repo_id <> '' AND r.owning_repo_id = ANY($2::text[])))") || len(mixedArgs) != 2 {
		t.Fatalf("mixed grant predicate missing: args=%v\n%s", mixedArgs, mixedSQL)
	}
}

// TestReadDNSRecordsWithoutProviderKeepsLegacySQL pins that reads without a
// provider filter issue one statement, byte-for-byte the pre-#929 shape with
// bound LIMIT.
func TestReadDNSRecordsWithoutProviderKeepsLegacySQL(t *testing.T) {
	t.Parallel()

	q := &sequencedQueryer{}
	if _, err := NewReader(q).ReadDNSRecords(context.Background(), Filter{AllScopes: true, RecordType: "A", Limit: 5}); err != nil {
		t.Fatalf("ReadDNSRecords() error = %v", err)
	}
	if len(q.queries) != 1 {
		t.Fatalf("queries = %d, want 1", len(q.queries))
	}
	if q.queries[0] != legacyUnfilteredRecordTypeSQL || fmt.Sprint(q.args[0]) != "[A 6]" {
		t.Fatalf("unfiltered read drifted from the pre-#929 text:\ngot  %s %v\nwant %s [A 6]", q.queries[0], q.args[0], legacyUnfilteredRecordTypeSQL)
	}
	if !strings.HasSuffix(q.queries[0], "LIMIT $2") || q.summaries[0] != summaryReadDNSRecords {
		t.Fatalf("unfiltered read must keep bound LIMIT and summary %q: %s (%q)", summaryReadDNSRecords, q.queries[0], q.summaries[0])
	}
}

// TestReadDNSRecordsQueryErrorIsWrapped pins that a read error surfaces wrapped.
func TestReadDNSRecordsQueryErrorIsWrapped(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("query boom")
	q := &sequencedQueryer{results: []sequencedResult{{err: sentinel}}}
	_, err := NewReader(q).ReadDNSRecords(context.Background(), Filter{AllScopes: true, Provider: "gcp"})
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want wrapped query error", err)
	}
}

// TestProviderSQLLiteralCoversEveryValidProvider pins that every provider
// IsValidProvider admits maps to a fixed SQL literal, so the inlined
// predicate is never built from caller text.
func TestProviderSQLLiteralCoversEveryValidProvider(t *testing.T) {
	t.Parallel()

	for _, p := range []string{"aws", "gcp", "azure", "cloudflare"} {
		lit, ok := providerSQLLiteral(p)
		if !IsValidProvider(p) || !ok || lit != "'"+p+"'" {
			t.Fatalf("providerSQLLiteral(%q) = %q, %v", p, lit, ok)
		}
	}
	for _, p := range []string{"", "AWS", "aws' OR '1'='1", "oracle"} {
		if _, ok := providerSQLLiteral(p); ok {
			t.Fatalf("providerSQLLiteral(%q) accepted a non-enum value", p)
		}
	}
}

// TestBuildReadDNSRecordsSQLForPlanWithoutLiteralKeepsBoundShape pins that a
// provider plan without a fixed literal (unreachable after normalizeFilter)
// degrades to the bound-parameter shape rather than inlining caller text.
func TestBuildReadDNSRecordsSQLForPlanWithoutLiteralKeepsBoundShape(t *testing.T) {
	t.Parallel()

	query, args := buildReadDNSRecordsSQLForPlan(Filter{AllScopes: true, Provider: "oracle", Limit: 4}, nil, readPlanProviderActiveGen)
	if strings.Contains(query, "WITH RECURSIVE") || strings.Contains(query, "oracle") {
		t.Fatalf("non-literal provider leaked into SQL text:\n%s", query)
	}
	if !strings.Contains(query, "AND r.provider = $1") || !strings.HasSuffix(query, "LIMIT $2") || fmt.Sprint(args) != "[oracle 5]" {
		t.Fatalf("fallback shape = %v\n%s", args, query)
	}
	if readPlan(99).summary() != summaryReadDNSRecords {
		t.Fatalf("unknown plan summary = %q", readPlan(99).summary())
	}
}

// legacyUnfilteredRecordTypeSQL is the pre-#929 builder's exact output for
// Filter{AllScopes: true, RecordType: "A", Limit: 5}, captured from the
// origin/main builder; reads without a provider must not drift from it.
const legacyUnfilteredRecordTypeSQL = `SELECT
    r.record_uid,
    r.provider,
    r.scope_id,
    r.generation_id,
    r.account_id,
    r.region,
    r.hosted_zone_id,
    r.hosted_zone_name,
    r.record_name,
    r.normalized_record_name,
    r.record_type,
    r.ttl,
    r.targets,
    r.alias_target_dns_name,
    r.alias_target_hosted_zone_id,
    r.target_cloud_resource_uid,
    r.zone_cloud_resource_uid,
    r.is_fingerprinted,
    r.owning_repo_id,
    r.updated_at
FROM dns_records_current r
WHERE EXISTS (
    SELECT 1
    FROM ingestion_scopes s
    INNER JOIN scope_generations g
        ON g.scope_id = s.scope_id
       AND g.generation_id = s.active_generation_id
       AND g.status = 'active'
    WHERE s.scope_id = r.scope_id
      AND s.status = 'active'
      AND s.active_generation_id = r.generation_id
    OFFSET 0
)
  AND r.record_type = $1
ORDER BY r.normalized_record_name ASC, r.record_type ASC, r.hosted_zone_id ASC, r.record_uid ASC
LIMIT $2`

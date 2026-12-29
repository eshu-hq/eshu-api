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
// result so a test can drive the provider density probe and the page read
// independently. It records every statement, its args, and its summary.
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

func probeCount(n int64) sequencedResult {
	return sequencedResult{rows: &stubRows{data: [][]any{{n}}}}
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

// TestReadDNSRecordsSparseProviderMaterializesProviderRowsFirst is the
// eshu-hq/eshu-api#929 regression: a provider=cloudflare read must not walk
// the global keyset index with a per-row EXISTS probe. A bounded density
// probe on the provider-leading index runs first; when the provider is
// sparse the page reads a MATERIALIZED provider subset and applies the
// keyset cursor, active-generation check, ORDER BY, and LIMIT over it.
func TestReadDNSRecordsSparseProviderMaterializesProviderRowsFirst(t *testing.T) {
	t.Parallel()

	q := &sequencedQueryer{results: []sequencedResult{
		probeCount(60),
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
	if len(q.queries) != 2 {
		t.Fatalf("queries = %d, want probe + page read:\n%s", len(q.queries), strings.Join(q.queries, "\n---\n"))
	}

	probe := q.queries[0]
	for _, want := range []string{
		"FROM dns_records_current r",
		"r.provider = 'cloudflare'",
		fmt.Sprintf("LIMIT %d", providerSparseThreshold+1),
	} {
		if !strings.Contains(probe, want) {
			t.Fatalf("probe missing %q:\n%s", want, probe)
		}
	}
	if len(q.args[0]) != 0 {
		t.Fatalf("probe args = %v, want none (provider is an inlined enum literal)", q.args[0])
	}

	read := q.queries[1]
	cte := strings.Index(read, "WITH provider_rows AS MATERIALIZED (")
	outer := strings.Index(read, "FROM provider_rows r")
	if cte != 0 || outer < 0 {
		t.Fatalf("sparse read must start with the MATERIALIZED provider CTE and read from it:\n%s", read)
	}
	cteBody := read[cte:outer]
	if !strings.Contains(cteBody, "r.provider = 'cloudflare'") {
		t.Fatalf("provider predicate must live inside the CTE:\n%s", read)
	}
	for _, notInCTE := range []string{"EXISTS", "ORDER BY", "normalized_record_name, r.record_type, r.hosted_zone_id, r.record_uid) >"} {
		if strings.Contains(cteBody, notInCTE) {
			t.Fatalf("CTE must stay a bounded provider scan; found %q inside it:\n%s", notInCTE, read)
		}
	}
	outerSQL := read[outer:]
	for _, want := range []string{
		"WHERE EXISTS (",
		"s.active_generation_id = r.generation_id",
		"ORDER BY r.normalized_record_name ASC, r.record_type ASC, r.hosted_zone_id ASC, r.record_uid ASC",
		"LIMIT 101",
	} {
		if !strings.Contains(outerSQL, want) {
			t.Fatalf("outer page read missing %q:\n%s", want, read)
		}
	}
	if strings.Contains(read, "r.provider = $") || len(q.args[1]) != 0 {
		t.Fatalf("sparse read must not bind provider or limit (generic plans mis-estimate them): args=%v\n%s", q.args[1], read)
	}
	if got := q.summaries; got[0] != summaryProviderProbe || got[1] != summaryProviderSparse {
		t.Fatalf("query summaries = %v, want [%s %s]", got, summaryProviderProbe, summaryProviderSparse)
	}
}

// TestReadDNSRecordsDenseProviderKeepsOrderedKeysetWalk pins that a provider
// over the sparse threshold keeps the ordered keyset walk, which stops after
// LIMIT matches, instead of materializing and sorting the whole provider.
func TestReadDNSRecordsDenseProviderKeepsOrderedKeysetWalk(t *testing.T) {
	t.Parallel()

	q := &sequencedQueryer{results: []sequencedResult{probeCount(providerSparseThreshold + 1), {}}}
	if _, err := NewReader(q).ReadDNSRecords(context.Background(), Filter{AllScopes: true, Provider: "AWS", Limit: 25}); err != nil {
		t.Fatalf("ReadDNSRecords() error = %v", err)
	}
	if len(q.queries) != 2 {
		t.Fatalf("queries = %d, want probe + page read", len(q.queries))
	}
	read := q.queries[1]
	if strings.Contains(read, "MATERIALIZED") {
		t.Fatalf("dense provider must not materialize the provider subset:\n%s", read)
	}
	for _, want := range []string{
		"FROM dns_records_current r\nWHERE EXISTS (",
		"OFFSET 0",
		"AND r.provider = 'aws'",
		"ORDER BY r.normalized_record_name ASC, r.record_type ASC, r.hosted_zone_id ASC, r.record_uid ASC\nLIMIT 26",
	} {
		if !strings.Contains(read, want) {
			t.Fatalf("dense read missing %q:\n%s", want, read)
		}
	}
	if len(q.args[1]) != 0 {
		t.Fatalf("dense read args = %v, want none", q.args[1])
	}
	if q.summaries[1] != summaryProviderDense {
		t.Fatalf("summary = %q, want %q", q.summaries[1], summaryProviderDense)
	}
}

// TestReadDNSRecordsProviderAccountTypeFiltersBoundInProbeAndCTE pins the
// combined provider + account_id + record_type shape: the probe and the CTE
// share the provider-leading index prefix (provider, account_id,
// record_type) so the CTE row count stays within the probed bound.
func TestReadDNSRecordsProviderAccountTypeFiltersBoundInProbeAndCTE(t *testing.T) {
	t.Parallel()

	q := &sequencedQueryer{results: []sequencedResult{probeCount(3), {}}}
	_, err := NewReader(q).ReadDNSRecords(context.Background(), Filter{
		AllScopes:    true,
		Provider:     "cloudflare",
		AccountID:    " cf-acct-1 ",
		RecordType:   "cname",
		HostedZoneID: "cfz1",
		Limit:        10,
	})
	if err != nil {
		t.Fatalf("ReadDNSRecords() error = %v", err)
	}
	probe, read := q.queries[0], q.queries[1]
	for _, want := range []string{"r.account_id = $1", "r.record_type = $2"} {
		if !strings.Contains(probe, want) {
			t.Fatalf("probe missing %q:\n%s", want, probe)
		}
	}
	if fmt.Sprint(q.args[0]) != "[cf-acct-1 CNAME]" {
		t.Fatalf("probe args = %v, want [cf-acct-1 CNAME]", q.args[0])
	}
	cteBody := read[:strings.Index(read, "FROM provider_rows r")]
	for _, want := range []string{"r.provider = 'cloudflare'", "r.account_id = $1", "r.record_type = $2"} {
		if !strings.Contains(cteBody, want) {
			t.Fatalf("CTE missing %q:\n%s", want, read)
		}
	}
	if strings.Contains(cteBody, "r.hosted_zone_id =") {
		t.Fatalf("non-prefix filters belong outside the CTE:\n%s", read)
	}
	if !strings.Contains(read[len(cteBody):], "AND r.hosted_zone_id = $3") {
		t.Fatalf("outer read missing hosted_zone_id filter:\n%s", read)
	}
	if fmt.Sprint(q.args[1]) != "[cf-acct-1 CNAME cfz1]" {
		t.Fatalf("read args = %v, want [cf-acct-1 CNAME cfz1]", q.args[1])
	}
}

// TestReadDNSRecordsSparseProviderKeysetPaginatesAcrossPages walks two
// pages: page one truncates and emits a cursor for its last row, and page
// two binds exactly that cursor tuple outside the CTE.
func TestReadDNSRecordsSparseProviderKeysetPaginatesAcrossPages(t *testing.T) {
	t.Parallel()

	q := &sequencedQueryer{results: []sequencedResult{
		probeCount(3),
		{rows: &stubRows{data: [][]any{
			dnsRow("dns:cf:1", "cloudflare", "a.example.com", "A", "cfz1"),
			dnsRow("dns:cf:2", "cloudflare", "b.example.com", "A", "cfz1"),
			dnsRow("dns:cf:3", "cloudflare", "c.example.com", "A", "cfz1"),
		}}},
		probeCount(3),
		{rows: &stubRows{data: [][]any{dnsRow("dns:cf:3", "cloudflare", "c.example.com", "A", "cfz1")}}},
	}}
	reader := NewReader(q)
	first, err := reader.ReadDNSRecords(context.Background(), Filter{AllScopes: true, Provider: "cloudflare", Limit: 2})
	if err != nil {
		t.Fatalf("page 1 error = %v", err)
	}
	if !first.Truncated || first.Count != 2 || first.NextCursor == "" {
		t.Fatalf("page 1 = %+v, want 2 records, truncated, cursor", first)
	}
	second, err := reader.ReadDNSRecords(context.Background(), Filter{AllScopes: true, Provider: "cloudflare", Limit: 2, Cursor: first.NextCursor})
	if err != nil {
		t.Fatalf("page 2 error = %v", err)
	}
	if second.Truncated || second.Count != 1 || second.NextCursor != "" || second.Records[0].RecordUID != "dns:cf:3" {
		t.Fatalf("page 2 = %+v, want the final record and no cursor", second)
	}
	read := q.queries[3]
	cteEnd := strings.Index(read, "FROM provider_rows r")
	cursorAt := strings.Index(read, "(r.normalized_record_name, r.record_type, r.hosted_zone_id, r.record_uid) > ($1, $2, $3, $4)")
	if cteEnd < 0 || cursorAt < cteEnd {
		t.Fatalf("cursor predicate must apply outside the CTE:\n%s", read)
	}
	if fmt.Sprint(q.args[3]) != "[b.example.com A cfz1 dns:cf:2]" {
		t.Fatalf("page 2 cursor args = %v, want page 1 last row", q.args[3])
	}
	if !strings.Contains(read, "LIMIT 3") {
		t.Fatalf("page 2 must read limit+1 rows:\n%s", read)
	}
}

// TestReadDNSRecordsWithoutProviderSkipsProbeAndKeepsLegacySQL pins that
// reads without a provider filter issue exactly one statement, byte-for-byte
// the pre-#929 shape with bound LIMIT.
func TestReadDNSRecordsWithoutProviderSkipsProbeAndKeepsLegacySQL(t *testing.T) {
	t.Parallel()

	q := &sequencedQueryer{}
	if _, err := NewReader(q).ReadDNSRecords(context.Background(), Filter{AllScopes: true, RecordType: "A", Limit: 5}); err != nil {
		t.Fatalf("ReadDNSRecords() error = %v", err)
	}
	if len(q.queries) != 1 {
		t.Fatalf("queries = %d, want 1 (no probe without a provider filter)", len(q.queries))
	}
	if q.queries[0] != legacyUnfilteredRecordTypeSQL || fmt.Sprint(q.args[0]) != "[A 6]" {
		t.Fatalf("unfiltered read drifted from the pre-#929 text:\ngot  %s %v\nwant %s [A 6]", q.queries[0], q.args[0], legacyUnfilteredRecordTypeSQL)
	}
	if !strings.HasSuffix(q.queries[0], "LIMIT $2") || q.summaries[0] != summaryReadDNSRecords {
		t.Fatalf("unfiltered read must keep bound LIMIT and summary %q: %s (%q)", summaryReadDNSRecords, q.queries[0], q.summaries[0])
	}
}

// TestReadDNSRecordsProbeErrorIsWrapped pins that a failed density probe
// surfaces as a wrapped error and never issues the page read.
func TestReadDNSRecordsProbeErrorIsWrapped(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("probe boom")
	q := &sequencedQueryer{results: []sequencedResult{{err: sentinel}}}
	_, err := NewReader(q).ReadDNSRecords(context.Background(), Filter{AllScopes: true, Provider: "gcp"})
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want wrapped probe error", err)
	}
	if len(q.queries) != 1 {
		t.Fatalf("queries = %d, want only the failed probe", len(q.queries))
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

// TestChooseProviderPlanRefusesMissingCountAndUnknownProvider pins the
// probe's fail-closed edges: an empty count result is an error, not a
// silent dense or sparse choice, and an unmapped provider never probes.
func TestChooseProviderPlanRefusesMissingCountAndUnknownProvider(t *testing.T) {
	t.Parallel()

	empty := &sequencedQueryer{results: []sequencedResult{{rows: &stubRows{}}}}
	if _, err := (&Reader{DB: empty}).chooseProviderPlan(context.Background(), Filter{Provider: "aws"}); err == nil || !strings.Contains(err.Error(), "no count row") {
		t.Fatalf("empty probe err = %v, want no count row", err)
	}

	unknown := &sequencedQueryer{}
	if _, err := (&Reader{DB: unknown}).chooseProviderPlan(context.Background(), Filter{Provider: "oracle"}); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("unknown provider err = %v, want ErrInvalidFilter", err)
	}
	if len(unknown.queries) != 0 {
		t.Fatalf("unknown provider issued %d queries, want 0", len(unknown.queries))
	}
}

// TestBuildReadDNSRecordsSQLForPlanWithoutLiteralKeepsBoundShape pins that a
// provider plan without a fixed literal (unreachable after normalizeFilter)
// degrades to the bound-parameter shape rather than inlining caller text.
func TestBuildReadDNSRecordsSQLForPlanWithoutLiteralKeepsBoundShape(t *testing.T) {
	t.Parallel()

	query, args := buildReadDNSRecordsSQLForPlan(Filter{AllScopes: true, Provider: "oracle", Limit: 4}, nil, readPlanProviderSparse)
	if strings.Contains(query, "MATERIALIZED") || strings.Contains(query, "oracle") {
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

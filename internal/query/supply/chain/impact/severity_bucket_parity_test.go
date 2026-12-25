// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"strings"
	"testing"
)

// TestSeverityBucketFactSQLIsTheSharedBucket pins the read side of the #9693
// bucket parity after Seam 7 inlining: severityBucketFactSQL is produced by
// cvssBucketSQL("fact.payload") and preserves the exact CVSS v3.1/v4.0 numeric
// thresholds (9.0, 7.0, 4.0, >0.0) and qualitative label fallback arms
// (critical, high, important, medium, moderate, low, else none) so stored
// winners and live filters cannot disagree.
func TestSeverityBucketFactSQLIsTheSharedBucket(t *testing.T) {
	t.Parallel()

	if want := cvssBucketSQL("fact.payload"); severityBucketFactSQL != want {
		t.Fatalf("severityBucketFactSQL differs from cvssBucketSQL(\"fact.payload\"):\n%s\n---\n%s", severityBucketFactSQL, want)
	}
	for _, want := range []string{
		"COALESCE(NULLIF(fact.payload->>'cvss_score', '')::numeric, 0)",
		"lower(btrim(fact.payload #>> '{provenance,selected_severity_label}'))",
		">= 9.0 THEN 'critical'",
		">= 7.0 THEN 'high'",
		">= 4.0 THEN 'medium'",
		"> 0.0 THEN 'low'",
		"WHEN 'critical' THEN 'critical'",
		"WHEN 'high' THEN 'high'",
		"WHEN 'important' THEN 'high'",
		"WHEN 'medium' THEN 'medium'",
		"WHEN 'moderate' THEN 'medium'",
		"WHEN 'low' THEN 'low'",
		"ELSE 'none'",
	} {
		if !strings.Contains(severityBucketFactSQL, want) {
			t.Errorf("severityBucketFactSQL missing expected CVSS clause %q", want)
		}
	}
}

// TestReadQueriesBucketThroughTheSharedExpression proves every read query that
// filters or groups by severity embeds the shared expression rather than a
// private copy.
func TestReadQueriesBucketThroughTheSharedExpression(t *testing.T) {
	t.Parallel()

	for name, query := range map[string]string{
		"ListFindingsQuery":            ListFindingsQuery,
		"ListFindingsFromWinnersQuery": ListFindingsFromWinnersQuery,
		"AggregateCanonicalFactsCTE":   AggregateCanonicalFactsCTE,
	} {
		if name == "ListFindingsFromWinnersQuery" {
			// The winners read filters on the stored column, not the payload.
			if !strings.Contains(query, "w.severity_bucket") {
				t.Errorf("%s does not filter on the stored severity_bucket", name)
			}
			continue
		}
		if !strings.Contains(query, severityBucketFactSQL) {
			t.Errorf("%s does not embed severityBucketFactSQL", name)
		}
	}
}

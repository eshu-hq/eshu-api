// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplywrite

import (
	"context"
	"database/sql/driver"
	"slices"
	"strings"
	"testing"
)

// TestProbeQueryPinsFactRecordsDualArbiter pins the Stage 2B
// dual-mode fact_records arbiter: exactly two valid unique shapes —
// legacy (fact_id) and composite (domain_family, fact_id) in that
// order — with relkind 'r'/'p' intact. The fake driver cannot
// evaluate SQL, so this pins the statement text.
func TestProbeQueryPinsFactRecordsDualArbiter(t *testing.T) {
	for _, want := range []string{
		"WHEN 'fact_records' THEN EXISTS (",
		"i.indnkeyatts = 1",
		"i.indnkeyatts = 2",
		"rel.relkind IN ('r', 'p')",
	} {
		if !strings.Contains(probeQuery, want) {
			t.Errorf("probeQuery lacks dual-mode arbiter check %q", want)
		}
	}
	// Positional pairing: indkey[0] must bind to domain_family and indkey[1] to fact_id.
	i2 := strings.Index(probeQuery, "i.indnkeyatts = 2")
	if i2 < 0 {
		return
	}
	comp := probeQuery[i2:]
	k0 := strings.Index(comp, "i.indkey[0]")
	df := strings.Index(comp, "'domain_family'")
	k1 := strings.Index(comp, "i.indkey[1]")
	fi := strings.Index(comp, "'fact_id'")
	if !(k0 >= 0 && df > k0 && k1 > df && fi > k1) {
		t.Errorf("composite arbiter does not pair indkey[0]='domain_family' before indkey[1]='fact_id' (offsets k0=%d df=%d k1=%d fi=%d)", k0, df, k1, fi)
	}
}

// TestProbeQueryRejectsArbiterImpostors pins the fail-closed legs:
// partial indexes (indpred), invalid/unready indexes, and wrong
// column order must never satisfy the fact_records arbiter. The
// composite leg names indkey[0] = domain_family and indkey[1] =
// fact_id positionally, so a reversed (fact_id, domain_family)
// index cannot match either leg.
func TestProbeQueryRejectsArbiterImpostors(t *testing.T) {
	for _, want := range []string{
		"i.indisvalid",
		"i.indisready",
		"i.indimmediate",
		"i.indpred IS NULL",
	} {
		if !strings.Contains(probeQuery, want) {
			t.Errorf("probeQuery lacks fail-closed arbiter check %q: a partial or invalid index would probe compatible and 500 at request time", want)
		}
	}
}

// TestProbeIncompatibleOnFactRecordsMissingArbiter pins the
// verdict mapping for the dual-mode table: whatever shape the
// fact_records arbiter takes (reversed order, wrong key count,
// partial, invalid, or dropped — all fail the text legs pinned
// above), the table row files shaped=false, so Probe files
// incompatible naming table fact_records once, with every
// per-column row of that table suppressed.
func TestProbeIncompatibleOnFactRecordsMissingArbiter(t *testing.T) {
	rows := fullCensusRows()
	for i, row := range rows {
		if row[0] == "table" && row[1] == "fact_records" {
			rows[i] = []driver.Value{"table", "fact_records", true, true, false}
		}
	}
	report, err := Probe(context.Background(), probeDB(t, rows, nil))
	if err != nil || report.Verdict != VerdictIncompatible {
		t.Fatalf("Probe = (%v, %v), want incompatible for a fact_records arbiter impostor", report, err)
	}
	if !slices.Equal(report.Missing, []string{"table fact_records"}) {
		t.Fatalf("Missing = %v, want the mis-shaped table named once", report.Missing)
	}
}

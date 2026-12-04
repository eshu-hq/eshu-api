// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Posture-summary scanner corpus (eshu-hq/eshu-api#271, census
// docs/decisions/secrets-iam-census.md "Graph leg"): the five
// grant-posture statements join the recorded-statement corpus the
// impact lane started (api/impact_corpus_test.go). They are recorded
// from the real pinned handler through the real QueryRunner, never
// hand-copied, and each must scan with zero write findings under the
// production scanner. The count and distinctness gates make a leg that
// stops rendering fail here instead of silently recording fewer.

import (
	"net/http"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestSecretsIAMSummaryScannerCorpus records the summary's graph
// statements and scans each one.
func TestSecretsIAMSummaryScannerCorpus(t *testing.T) {
	t.Parallel()

	graph := &secretsIAMGraphFake{}
	_, handler, _, _ := secretsIAMServer(t, secretsIAMSummaryMux(t, secretsIAMSummarySeed(), graph), true)
	for _, accept := range []string{"", EnvelopeMIME} {
		if rec := serveSecretsIAMIdentical(handler, secretsIAMPostureSummaryTarget, accept, nil); rec.Code != http.StatusOK {
			t.Fatalf("summary accept=%q = %d %q, want 200", accept, rec.Code, rec.Body.String())
		}
	}
	stmts, _ := graph.recorded()
	if len(stmts) != 10 {
		t.Fatalf("recorded %d statements over two requests, want 5 each", len(stmts))
	}
	distinct := map[string]bool{}
	for _, stmt := range stmts {
		distinct[stmt] = true
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("statement scans with write findings %v:\n%s", findings, stmt)
		}
	}
	if len(distinct) != 5 {
		t.Fatalf("distinct statements = %d, want the five grant-posture statements", len(distinct))
	}
}

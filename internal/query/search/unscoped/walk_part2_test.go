// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package unscoped_test

import (
	"context"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/search/unscoped"
)

func TestSearchRejectsInvalidArguments(t *testing.T) {
	t.Parallel()

	corpus := newCorpus(10, 0, func(int) bool { return true })
	clock := newFakeClock()
	searcher := &unscoped.Searcher{Store: newFakeDB(corpus, clock), Now: clock.Now, Logger: quietLogger}
	cases := []struct {
		name            string
		pattern         string
		limit, offset   int
		wantErrContains string
	}{
		{"empty pattern", "", 10, 0, "pattern"},
		{"zero limit", "x", 0, 0, "limit"},
		{"negative offset", "x", 10, -1, "offset"},
	}
	for _, tc := range cases {
		if _, err := searcher.Search(context.Background(), tc.pattern, tc.limit, tc.offset, querycontract.SearchCursor{}); err == nil {
			t.Errorf("%s: error = nil", tc.name)
		}
	}
}

func TestBudgetFromEnv(t *testing.T) {
	t.Parallel()

	get := func(v string) func(string) string {
		return func(string) string { return v }
	}
	if got, err := unscoped.BudgetFromEnv(get("")); err != nil || got != 2000*ms {
		t.Fatalf("unset = (%v, %v), want 2000ms", got, err)
	}
	if got, err := unscoped.BudgetFromEnv(get(" 1200 ")); err != nil || got != 1200*ms {
		t.Fatalf("1200 = (%v, %v)", got, err)
	}
	for _, bad := range []string{"abc", "0", "-5", "50", "20000", "1.5"} {
		if _, err := unscoped.BudgetFromEnv(get(bad)); err == nil {
			t.Errorf("BudgetFromEnv(%q) error = nil, want a startup error", bad)
		}
	}
}

// #7975: a partial answer names how many documents no completed statement
// read, so an unread document is never silent. The count is the rows strictly
// after the resume cursor: every completed window ends at the cursor, and a
// cancelled or skipped tail advances nothing.
func TestSearchPartialCarriesDocumentsNotSearched(t *testing.T) {
	t.Parallel()

	corpus := newCorpus(60000, 50*time.Microsecond, func(i int) bool { return i >= 3000 && i%500 == 0 })
	corpus.tailCost = func(int) time.Duration { return 3 * time.Second }
	page, _, _, err := run(t, corpus, 200, 0, querycontract.SearchCursor{})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if page.Partial == nil {
		t.Fatalf("Partial = nil, want a partial result; page = %+v", page)
	}
	want := int64(len(corpus.rows) - page.Partial.RowsScannedInOrder)
	if page.DocumentsNotSearched != want {
		t.Fatalf("DocumentsNotSearched = %d, want %d (rows after the resume cursor)", page.DocumentsNotSearched, want)
	}
}

// #7975: a complete answer searched every document, so the count is zero and
// rides on every answer, exact as well as partial.
func TestSearchExactCarriesZeroDocumentsNotSearched(t *testing.T) {
	t.Parallel()

	rows := map[int]bool{10: true, 70: true, 140: true}
	corpus := newCorpus(150, 50*time.Microsecond, func(i int) bool { return rows[i] })
	page, _, _, err := run(t, corpus, 3, 0, querycontract.SearchCursor{})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if page.Partial != nil {
		t.Fatalf("Partial = %+v, want a complete answer", page.Partial)
	}
	if page.DocumentsNotSearched != 0 {
		t.Fatalf("DocumentsNotSearched = %d, want 0 on an exact answer", page.DocumentsNotSearched)
	}
}

// #7975: a cancelled disclosure reports unknown instead of zero, and it must
// not rewrite the walk's overrun: the partial reason names the phase that
// lost the budget, not the post-walk bookkeeping.
func TestSearchCancelledCountReportsUnknownWithoutTouchingOverrun(t *testing.T) {
	t.Parallel()

	corpus := newCorpus(60000, 50*time.Microsecond, func(i int) bool { return i >= 3000 && i%500 == 0 })
	corpus.tailCost = func(int) time.Duration { return 3 * time.Second }
	corpus.tailLag = 150 * ms
	// The count runs under the 375 ms tail floor at the default budget; a
	// 650 ms count is cancelled 275 ms past it, past the tail's 150 ms.
	corpus.countCost = 650 * ms
	page, _, _, err := run(t, corpus, 200, 0, querycontract.SearchCursor{})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if page.Partial == nil {
		t.Fatalf("Partial = nil, want a partial result; page = %+v", page)
	}
	if page.DocumentsNotSearched != -1 {
		t.Fatalf("DocumentsNotSearched = %d, want -1 for a cancelled count", page.DocumentsNotSearched)
	}
	if page.Partial.OverrunMS != 150 {
		t.Fatalf("OverrunMS = %d, want the tail's 150 ms, not the count's 500 ms", page.Partial.OverrunMS)
	}
	if page.Partial.Reason != querycontract.SearchPartialBudgetExceededOnLargeDocument {
		t.Fatalf("Reason = %q, want the tail's large-document reason", page.Partial.Reason)
	}
}

// #7975: the recheck reads the stored lowercase copy, so the search refuses
// to run before its trigram index exists instead of falling back to a slow
// unindexed scan.
func TestSearcherChecksLowerTrgmIndexReadiness(t *testing.T) {
	t.Parallel()

	corpus := newCorpus(150, 50*time.Microsecond, func(i int) bool { return false })
	page, fdb, _, err := run(t, corpus, 3, 0, querycontract.SearchCursor{})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if page.Partial != nil {
		t.Fatalf("Partial = %+v, want a complete answer", page.Partial)
	}
	var readiness int
	for _, label := range fdb.tx.log {
		if label == "readiness" {
			readiness++
		}
	}
	if readiness != 2 {
		t.Fatalf("readiness statements = %d, want the substring-index check and the lowercase-index check", readiness)
	}
}

// #12314 AC #3: when a trigram query finds zero matches in the initial probe
// window on content_files, Phase 1 continuation is skipped so the walk does
// not spend 55% of budget detoasting non-matching PK rows before consulting
// the content_files_content_lower_trgm_idx trigram index.
func TestSearchSelectiveTrigramSkipsPhaseOneContinuation(t *testing.T) {
	t.Parallel()

	corpus := newCorpus(60000, 50*time.Microsecond, func(i int) bool { return i == 50000 })
	corpus.tailCost = func(int) time.Duration { return 160 * ms }
	page, fdb, clock, err := run(t, corpus, 50, 0, querycontract.SearchCursor{})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if page.Partial != nil || len(page.Files) != 1 {
		t.Fatalf("page = %+v, want exact 1-match page", page)
	}
	want := matchKeys(corpus)
	if got := keys(page.Files); !equalKeys(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	if got := fdb.tx.labels(t, "step", "tail"); len(got) != 2 || got[0] != "step" || got[1] != "tail" {
		t.Fatalf("statements = %v, want only [step tail] (no Phase 1 continuation before tail)", got)
	}
	if elapsed := clock.Now().Sub(time.Unix(1_700_000_000, 0)); elapsed >= 300*ms {
		t.Fatalf("elapsed = %v, want < 300ms without Phase 1 waste", elapsed)
	}
}

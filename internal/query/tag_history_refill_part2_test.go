// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/taghistory"
)

// TestTagHistoryCursorPagingReachesEveryVisibleRowExactlyOnce walks a history
// that mixes granted, ungranted and unattributed observations and proves the
// cursor contract has no duplicate and no skip at several page sizes.
func TestTagHistoryCursorPagingReachesEveryVisibleRowExactlyOnce(t *testing.T) {
	t.Parallel()

	specs := []string{
		"none", "granted", "other", "granted", "other", "other", "none", "granted",
		"granted", "other", "none", "none", "granted", "other", "granted", "granted",
	}
	for _, limit := range []int{1, 2, 3, 5, 50} {
		t.Run(fmt.Sprintf("limit=%d", limit), func(t *testing.T) {
			t.Parallel()

			graph := newSeededTagHistoryGraph(specs...)
			want := graph.visibleTags()
			got, _ := pageTagHistoryByCursor(t, graph, limit, 4*len(specs))
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("paged tags = %v, want %v (every visible row exactly once, in order)", got, want)
			}
		})
	}
}

// TestTagHistoryFullyWithheldWindowStillPages proves a request whose every read
// row belongs to another tenant returns a usable page: an honest empty page
// with a cursor that resumes correctly, never a silent short page presented as
// complete and never an endpoint the caller cannot advance past.
//
// The seed has to exceed the WHOLE per-request read budget, not one window.
// With fixed MaxLimit-sized windows a shorter withheld run is stepped over
// inside a single request and the caller never sees an empty page for it -- a
// strict improvement over limit-sized windows, where a 40-row withheld run at
// limit=2 cost a caller twenty empty pages and told it where each of those rows
// sat.
func TestTagHistoryFullyWithheldWindowStillPages(t *testing.T) {
	t.Parallel()

	withheld := taghistory.MaxRefillReads * taghistory.MaxLimit
	specs := make([]string, 0, withheld+1)
	for range withheld {
		specs = append(specs, "other")
	}
	specs = append(specs, "granted")

	graph := newSeededTagHistoryGraph(specs...)
	got, pages := pageTagHistoryByCursor(t, graph, 2, 8)
	if want := []string{fmt.Sprintf("t%d", withheld)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("paged tags = %v, want %v", got, want)
	}
	if pages < 2 {
		t.Fatalf("pages = %d, want more than one: a fully withheld scan must page on rather than end the history", pages)
	}
}

// TestTagHistoryRefillHonoursReadCap proves the refill loop is bounded: a
// history that is entirely another tenant's stops after
// taghistory.MaxRefillReads windows and reports that honestly, with a cursor
// naming the key the scan stopped on rather than a silent short page presented
// as complete.
func TestTagHistoryRefillHonoursReadCap(t *testing.T) {
	t.Parallel()

	raw := taghistory.MaxRefillReads * taghistory.MaxLimit
	specs := make([]string, 0, raw+1)
	for range raw + 1 {
		specs = append(specs, "other")
	}
	graph := newSeededTagHistoryGraph(specs...)

	const limit = 5
	w := serveTagHistoryAs(t, graph, scopedTagHistoryAuth("repo-granted"), fmt.Sprintf("%s&limit=%d", tagHistoryGrantTarget, limit))
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
	if got, want := graph.tagReads, taghistory.MaxRefillReads; got != want {
		t.Fatalf("tag reads = %d, want %d (the per-request refill cap)", got, want)
	}
	if got, want := graph.builtReads, taghistory.MaxRefillReads; got != want {
		t.Fatalf("BUILT_FROM reads = %d, want %d (one lookup per window)", got, want)
	}

	data := decodeTagHistoryBody(t, w)
	if got, want := data["count"], float64(0); got != want {
		t.Fatalf("count = %#v, want %#v", got, want)
	}
	if got := data["truncated"]; got != true {
		t.Fatalf("truncated = %#v, want true: a capped page is not a complete page", got)
	}
	key, err := taghistory.DecodeCursor(tagHistoryTestCursorKeyring, tagHistoryCursorString(t, data), tagHistoryTestImageRef, tagHistoryScopedAudience("repo-granted"))
	if err != nil {
		t.Fatalf("taghistory.DecodeCursor() error = %v", err)
	}
	want := taghistory.Key{
		At:  seededTagHistoryObservedAt(raw - 1),
		UID: fmt.Sprintf("uid-sha256:d%02d", raw-1),
	}
	if key != want {
		t.Fatalf("cursor key = %#v, want %#v (resume at the last raw row the capped scan reached)", key, want)
	}
}

// TestTagHistoryBuiltFromFanOutOverflowFailsClosed closes review finding 2:
// taghistory.BuiltFromCypher's result set is not bounded by its key count, so
// overflow must fail the read closed rather than serve a page built from a
// partially read edge set. It also pins #6564 re-review finding 4: the 500 body
// carries no repository id AND no row or key count, both of which are taken
// over the raw pre-filter window across every tenant.
func TestTagHistoryBuiltFromFanOutOverflowFailsClosed(t *testing.T) {
	t.Parallel()

	graph := tagHistoryGrantMatrix()
	graph.builtFromRows = make([]map[string]any, 0, taghistory.BuiltFromMaxRows+1)
	for i := 0; i <= taghistory.BuiltFromMaxRows; i++ {
		graph.builtFromRows = append(graph.builtFromRows, map[string]any{
			"digest":        "sha256:d1",
			"repository_id": fmt.Sprintf("repo-%04d", i),
		})
	}

	w := serveTagHistoryAs(t, graph, scopedTagHistoryAuth("repo-granted"), tagHistoryGrantTarget)
	if got, want := w.Code, http.StatusInternalServerError; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
	// Neither the repository id nor either COUNT may reach the caller: both
	// counts are taken over the raw pre-filter window, which spans every
	// tenant's images on this image_ref (#6564 re-review finding 4).
	body := w.Body.String()
	for _, leaked := range []string{
		"repo-0001",
		strconv.Itoa(taghistory.BuiltFromMaxRows + 1),
		strconv.Itoa(taghistory.BuiltFromMaxRows),
	} {
		if strings.Contains(body, leaked) {
			t.Fatalf("error body leaked %q, which describes the raw pre-filter window: %s", leaked, body)
		}
	}
}

// TestTagHistoryBuiltFromBoundsAreBelowTheRegisteredFanOut keeps the Go bound
// and the queryplan registration in agreement: the entry registered for
// LookupBuiltFromRepositories in
// go/internal/queryplan/testdata/query-source-coverage.yaml is only honest
// because these two constants enforce it.
func TestTagHistoryBuiltFromBoundsAreBelowTheRegisteredFanOut(t *testing.T) {
	t.Parallel()

	if got, want := taghistory.BuiltFromMaxKeys, 2*taghistory.MaxLimit; got != want {
		t.Fatalf("taghistory.BuiltFromMaxKeys = %d, want %d (resolved + previous digest per row)", got, want)
	}
	if taghistory.BuiltFromMaxRows <= taghistory.BuiltFromMaxKeys {
		t.Fatalf(
			"taghistory.BuiltFromMaxRows = %d, want above the %d key bound: a digest built from several repositories fans out past the key count",
			taghistory.BuiltFromMaxRows, taghistory.BuiltFromMaxKeys,
		)
	}
}

// TestTagHistoryScopeOnlyGrantMatchesCanonicalRepository closes review finding
// 3: deleting the WithCanonicalScopeRepositories() call in listTagHistory left
// every test green. A token holding ONLY a git-repository-scope grant must
// still match the canonical Repository.id a BUILT_FROM edge lands on.
func TestTagHistoryScopeOnlyGrantMatchesCanonicalRepository(t *testing.T) {
	t.Parallel()

	const canonicalRepositoryID = "repository:r_payments"
	graph := newSeededTagHistoryGraph("granted", "other")
	graph.builtFrom["sha256:d00"] = []string{canonicalRepositoryID}

	auth := &AuthContext{
		Mode:            AuthModeScoped,
		TenantID:        "tenant_a",
		WorkspaceID:     "workspace_a",
		AllowedScopeIDs: []string{"git-repository-scope:" + canonicalRepositoryID},
	}
	w := serveTagHistoryAs(t, graph, auth, tagHistoryGrantTarget+"&limit=10")
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
	data := decodeTagHistoryBody(t, w)
	if got, want := tagHistoryResultTags(t, data), []string{"t00"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tags = %v, want %v: a scope-only grant must resolve to its canonical repository id", got, want)
	}
	if got := data["grant_filtered"]; got != true {
		t.Fatalf("grant_filtered = %#v, want true", got)
	}
}

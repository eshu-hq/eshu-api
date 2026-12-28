// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pagination

import (
	"encoding/base64"
	"errors"
	"math"
	"testing"
)

func TestMetadataWithCurrentPage(t *testing.T) {
	t.Parallel()

	// Untracked walk (seen == 0): total_count keeps only the observed lower
	// bound so it can never exceed the true total when limit grew between
	// pages, while total_pages still covers the known page position.
	page2More := CursorLowerBound(10, 10, true, true, map[string]any{"cursor": "c3"}, "").WithCurrentPage(2)
	if page2More.CurrentPage != 2 {
		t.Fatalf("page2More.CurrentPage = %d, want 2", page2More.CurrentPage)
	}
	if page2More.TotalPages < 3 {
		t.Fatalf("page2More.TotalPages = %d, want >= 3", page2More.TotalPages)
	}
	if page2More.TotalCount != 11 {
		t.Fatalf("page2More.TotalCount = %d, want observed lower bound 11", page2More.TotalCount)
	}

	page3Last := CursorLowerBound(4, 10, true, false, nil, "").WithCurrentPage(3)
	if page3Last.CurrentPage != 3 {
		t.Fatalf("page3Last.CurrentPage = %d, want 3", page3Last.CurrentPage)
	}
	if page3Last.TotalPages != 3 {
		t.Fatalf("page3Last.TotalPages = %d, want 3", page3Last.TotalPages)
	}
	if page3Last.TotalCount != 4 {
		t.Fatalf("page3Last.TotalCount = %d, want observed lower bound 4", page3Last.TotalCount)
	}

	legacy := CursorLowerBound(10, 10, true, true, map[string]any{"cursor": "c"}, "").WithCurrentPage(0)
	if legacy.CurrentPage != 0 {
		t.Fatalf("legacy.CurrentPage = %d, want 0", legacy.CurrentPage)
	}

	emptyPage1 := CursorExact(0, 10, 0, false, false, nil, "").WithCurrentPage(1)
	if emptyPage1.CurrentPage != 1 || emptyPage1.TotalCount != 0 || emptyPage1.TotalPages != 0 {
		t.Fatalf("emptyPage1 = %+v, want CurrentPage=1 TotalCount=0 TotalPages=0", emptyPage1)
	}
}

func TestMetadataWithCursorPageSeenLowerBound(t *testing.T) {
	t.Parallel()

	// Tracked walk: 10 items on page 1, 10 more on page 2 with more to come.
	page2 := CursorLowerBound(10, 10, true, true, map[string]any{"cursor": "c3"}, "").WithCursorPage(2, 10)
	if page2.TotalCount != 21 || page2.CurrentPage != 2 || page2.TotalPages != 3 {
		t.Fatalf("page2 = %+v, want TotalCount=21 CurrentPage=2 TotalPages=3", page2)
	}

	// Tracked terminal page 3: 20 seen + 4 returned.
	page3 := CursorLowerBound(4, 10, true, false, nil, "").WithCursorPage(3, 20)
	if page3.TotalCount != 24 || page3.TotalPages != 3 {
		t.Fatalf("page3 = %+v, want TotalCount=24 TotalPages=3", page3)
	}
}

// TestMetadataMixedLimitPagingStaysWithinTrueTotal is the F3 regression: a
// 4-row corpus paged with limit=1 then limit=200 must never report a
// total_count above 4, on either the tracked or the untracked path.
func TestMetadataMixedLimitPagingStaysWithinTrueTotal(t *testing.T) {
	t.Parallel()

	const trueTotal = 4
	// Page 2 after one item on page 1 (limit=1), now limit=200, 3 returned,
	// terminal.
	base := CursorLowerBound(3, 200, true, false, nil, "")
	if got := base.WithCursorPage(2, 1); got.TotalCount != trueTotal || got.CurrentPage != 2 || got.TotalPages != 2 {
		t.Fatalf("tracked mixed-limit = %+v, want TotalCount=%d CurrentPage=2 TotalPages=2", got, trueTotal)
	}
	if got := base.WithCurrentPage(2); got.TotalCount > trueTotal || got.CurrentPage != 2 {
		t.Fatalf("untracked mixed-limit = %+v, want TotalCount <= %d and CurrentPage=2", got, trueTotal)
	}

	// Same corpus, page 2 still truncated (2 returned, one more remains).
	mid := CursorLowerBound(2, 200, true, true, map[string]any{"cursor": "c"}, "").WithCursorPage(2, 1)
	if mid.TotalCount != trueTotal {
		t.Fatalf("tracked mixed-limit truncated TotalCount = %d, want %d", mid.TotalCount, trueTotal)
	}
}

// TestMetadataWithCursorPageOverflowSafe is the F1 regression at the metadata
// layer: hostile page/seen values clamp instead of overflowing into negative
// totals.
func TestMetadataWithCursorPageOverflowSafe(t *testing.T) {
	t.Parallel()

	for _, page := range []int{math.MaxInt, MaxCursorPage + 1, MaxCursorPage} {
		got := CursorLowerBound(5, 10, true, true, map[string]any{"cursor": "c"}, "").WithCursorPage(page, 10)
		if got.CurrentPage != MaxCursorPage || got.TotalCount < 0 || got.TotalPages < 0 || got.TotalPages < got.CurrentPage {
			t.Fatalf("page %d => %+v, want clamped non-negative metadata", page, got)
		}
	}
	got := CursorLowerBound(5, 10, true, true, map[string]any{"cursor": "c"}, "").WithCursorPage(2, math.MaxInt)
	if got.TotalCount < 0 || got.TotalCount > MaxCursorSeen+6 {
		t.Fatalf("huge seen TotalCount = %d, want clamped", got.TotalCount)
	}
	if NextCursorPage(MaxCursorPage) != MaxCursorPage || NextCursorPage(math.MaxInt) != MaxCursorPage {
		t.Fatal("NextCursorPage must cap at MaxCursorPage")
	}
	if NextCursorSeen(MaxCursorSeen, 10, true) != MaxCursorSeen || NextCursorSeen(5, 3, false) != 0 {
		t.Fatal("NextCursorSeen must cap tracked walks and keep legacy walks untracked")
	}
}

func TestRelationshipEdgeCursorPageRoundTripAndValidation(t *testing.T) {
	t.Parallel()

	token, err := EncodeRelationshipEdgeCursor(RelationshipEdgeCursor{
		Verb:        "CALLS",
		SourceLabel: "Function",
		SourceKey:   "fn:1",
		TargetKey:   "fn:2",
		Page:        2,
		Seen:        25,
	})
	if err != nil {
		t.Fatalf("EncodeRelationshipEdgeCursor(Page=2) error = %v", err)
	}
	decoded, err := DecodeRelationshipEdgeCursor(token, "CALLS", "", []string{"Function"})
	if err != nil {
		t.Fatalf("DecodeRelationshipEdgeCursor error = %v", err)
	}
	if decoded.Page != 2 || decoded.Seen != 25 {
		t.Fatalf("decoded = %+v, want Page=2 Seen=25", decoded)
	}

	legacyToken, err := EncodeRelationshipEdgeCursor(RelationshipEdgeCursor{
		Verb:        "CALLS",
		SourceLabel: "Function",
		SourceKey:   "fn:1",
		TargetKey:   "fn:2",
	})
	if err != nil {
		t.Fatalf("EncodeRelationshipEdgeCursor(legacy) error = %v", err)
	}
	decodedLegacy, err := DecodeRelationshipEdgeCursor(legacyToken, "CALLS", "", []string{"Function"})
	if err != nil {
		t.Fatalf("DecodeRelationshipEdgeCursor(legacy) error = %v", err)
	}
	if decodedLegacy.Page != 0 || decodedLegacy.Seen != 0 {
		t.Fatalf("decodedLegacy = %+v, want Page=0 Seen=0", decodedLegacy)
	}

	for _, bad := range []RelationshipEdgeCursor{
		{Verb: "CALLS", SourceLabel: "Function", SourceKey: "fn:1", TargetKey: "fn:2", Page: -1},
		{Verb: "CALLS", SourceLabel: "Function", SourceKey: "fn:1", TargetKey: "fn:2", Page: MaxCursorPage + 1},
		{Verb: "CALLS", SourceLabel: "Function", SourceKey: "fn:1", TargetKey: "fn:2", Seen: -1},
		{Verb: "CALLS", SourceLabel: "Function", SourceKey: "fn:1", TargetKey: "fn:2", Seen: MaxCursorSeen + 1},
	} {
		if _, err := EncodeRelationshipEdgeCursor(bad); err == nil {
			t.Fatalf("EncodeRelationshipEdgeCursor(%+v) succeeded, want error", bad)
		}
	}
}

// TestDecodeRelationshipEdgeCursorRejectsOversizedPage is the F1 regression at
// the decode layer: an unsigned cursor with a hostile page or seen counter is
// invalid (HTTP 400), never a 500 from overflowed page arithmetic.
func TestDecodeRelationshipEdgeCursorRejectsOversizedPage(t *testing.T) {
	t.Parallel()

	encode := func(raw string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(raw))
	}
	for _, tc := range []struct{ name, raw string }{
		{name: "page MaxInt64", raw: `{"v":1,"verb":"CALLS","source_label":"Function","source_key":"a","target_key":"b","page":9223372036854775807}`},
		{name: "page cap+1", raw: `{"v":1,"verb":"CALLS","source_label":"Function","source_key":"a","target_key":"b","page":1000001}`},
		{name: "negative seen", raw: `{"v":1,"verb":"CALLS","source_label":"Function","source_key":"a","target_key":"b","page":2,"seen":-1}`},
		{name: "seen cap+1", raw: `{"v":1,"verb":"CALLS","source_label":"Function","source_key":"a","target_key":"b","page":2,"seen":1000000001}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := DecodeRelationshipEdgeCursor(encode(tc.raw), "CALLS", "", []string{"Function"}); !errors.Is(err, ErrInvalidRelationshipEdgeCursor) {
				t.Fatalf("decode error = %v, want ErrInvalidRelationshipEdgeCursor", err)
			}
		})
	}
}

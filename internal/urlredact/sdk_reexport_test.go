// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package urlredact

import (
	"errors"
	"net/url"
	"testing"

	sdkurlredact "github.com/eshu-hq/eshu-sdk/collector/urlredact"
)

// TestSDKReexportMatchesCollectorURLRedact pins every constant, type, and
// function re-exported by sdk_reexport.go against
// github.com/eshu-hq/eshu-sdk/collector/urlredact.
func TestSDKReexportMatchesCollectorURLRedact(t *testing.T) {
	t.Parallel()

	if EscapeWidth != sdkurlredact.EscapeWidth {
		t.Fatalf("EscapeWidth = %d, want %d", EscapeWidth, sdkurlredact.EscapeWidth)
	}
	if PairSeparators != sdkurlredact.PairSeparators {
		t.Fatalf("PairSeparators = %q, want %q", PairSeparators, sdkurlredact.PairSeparators)
	}
	if LiteralOnly != sdkurlredact.LiteralOnly || LiteralOrEscaped != sdkurlredact.LiteralOrEscaped {
		t.Fatalf("BoundaryDepth constants diverged from SDK")
	}

	rawURL := "svc:pw@h.internal:5432/tool"
	gotURL, gotRewritten, gotErr := Authority(rawURL)
	wantURL, wantRewritten, wantErr := sdkurlredact.Authority(rawURL)
	if (gotErr != nil) != (wantErr != nil) || gotRewritten != wantRewritten || gotURL.String() != wantURL.String() {
		t.Fatalf("Authority(%q) = (%v, %v, %v), want (%v, %v, %v)",
			rawURL, gotURL, gotRewritten, gotErr, wantURL, wantRewritten, wantErr)
	}
	if CarriesUserinfo(rawURL) != sdkurlredact.CarriesUserinfo(rawURL) {
		t.Fatalf("CarriesUserinfo(%q) diverged from SDK", rawURL)
	}

	parseInvalid := func(raw string) error {
		_, err := url.Parse(raw)
		if err == nil {
			t.Fatalf("url.Parse(%q) error = nil, want error", raw)
		}
		return err
	}
	parseErr := parseInvalid("https://h.internal:badport/x")
	if got, want := ParseErrorReason(parseErr), sdkurlredact.ParseErrorReason(parseErr); got != want {
		t.Fatalf("ParseErrorReason = %q, want %q", got, want)
	}
	if got, want := ParseErrorReason(errors.New("unknown")), sdkurlredact.ParseErrorReason(errors.New("unknown")); got != want {
		t.Fatalf("ParseErrorReason(unknown) = %q, want %q", got, want)
	}

	gotB, gotW := DecodedByteAt("a%3Db", 1)
	wantB, wantW := sdkurlredact.DecodedByteAt("a%3Db", 1)
	if gotB != wantB || gotW != wantW {
		t.Fatalf("DecodedByteAt = (%q, %d), want (%q, %d)", gotB, gotW, wantB, wantW)
	}

	gotPrev, gotOK := DecodedEscapeBefore("api%5F", 6)
	wantPrev, wantOK := sdkurlredact.DecodedEscapeBefore("api%5F", 6)
	if gotPrev != wantPrev || gotOK != wantOK {
		t.Fatalf("DecodedEscapeBefore = (%q, %v), want (%q, %v)", gotPrev, gotOK, wantPrev, wantOK)
	}

	gotIdx, gotIW := IndexBoundary("ab%3Dc", "=", LiteralOrEscaped)
	wantIdx, wantIW := sdkurlredact.IndexBoundary("ab%3Dc", "=", sdkurlredact.LiteralOrEscaped)
	if gotIdx != wantIdx || gotIW != wantIW {
		t.Fatalf("IndexBoundary = (%d, %d), want (%d, %d)", gotIdx, gotIW, wantIdx, wantIW)
	}

	gotSIdx, gotSIW := IndexBoundaryBySpelling("a%26b", "&", "&")
	wantSIdx, wantSIW := sdkurlredact.IndexBoundaryBySpelling("a%26b", "&", "&")
	if gotSIdx != wantSIdx || gotSIW != wantSIW {
		t.Fatalf("IndexBoundaryBySpelling = (%d, %d), want (%d, %d)", gotSIdx, gotSIW, wantSIdx, wantSIW)
	}

	gotDec, gotChg := Decode("api%5Fkey")
	wantDec, wantChg := sdkurlredact.Decode("api%5Fkey")
	if gotDec != wantDec || gotChg != wantChg {
		t.Fatalf("Decode = (%q, %v), want (%q, %v)", gotDec, gotChg, wantDec, wantChg)
	}

	rawQuery := "a=1;token=secret&next=/v0/y%3Fapi_key%3Dsecret"
	if got, want := Query(rawQuery, "redacted"), sdkurlredact.Query(rawQuery, "redacted"); got != want {
		t.Fatalf("Query = %q, want %q", got, want)
	}
}

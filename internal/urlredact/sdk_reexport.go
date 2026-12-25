// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package urlredact

import (
	"net/url"

	sdkurlredact "github.com/eshu-hq/eshu-sdk/collector/urlredact"
)

// Constants re-exported from github.com/eshu-hq/eshu-sdk/collector/urlredact.
const (
	// EscapeWidth is the byte length of one percent-escape, as in "%3F".
	EscapeWidth = sdkurlredact.EscapeWidth
	// PairSeparators are the characters that end one key=value pair inside
	// query-shaped text: "?" opens a nested query, "&" and ";" separate pairs
	// within one.
	PairSeparators = sdkurlredact.PairSeparators
)

// BoundaryDepth selects which spellings of a structural byte a scan counts as
// that byte.
type BoundaryDepth = sdkurlredact.BoundaryDepth

// BoundaryDepth values re-exported from github.com/eshu-hq/eshu-sdk/collector/urlredact.
const (
	// LiteralOnly counts a structural byte only where it is written as itself.
	LiteralOnly = sdkurlredact.LiteralOnly
	// LiteralOrEscaped also counts one percent-escape standing for the byte.
	LiteralOrEscaped = sdkurlredact.LiteralOrEscaped
)

// Authority delegates to github.com/eshu-hq/eshu-sdk/collector/urlredact.Authority.
func Authority(value string) (parsed *url.URL, rewritten bool, err error) {
	return sdkurlredact.Authority(value)
}

// CarriesUserinfo delegates to github.com/eshu-hq/eshu-sdk/collector/urlredact.CarriesUserinfo.
func CarriesUserinfo(value string) bool {
	return sdkurlredact.CarriesUserinfo(value)
}

// ParseErrorReason delegates to github.com/eshu-hq/eshu-sdk/collector/urlredact.ParseErrorReason.
func ParseErrorReason(err error) string {
	return sdkurlredact.ParseErrorReason(err)
}

// DecodedByteAt delegates to github.com/eshu-hq/eshu-sdk/collector/urlredact.DecodedByteAt.
func DecodedByteAt(s string, i int) (byte, int) {
	return sdkurlredact.DecodedByteAt(s, i)
}

// DecodedEscapeBefore delegates to github.com/eshu-hq/eshu-sdk/collector/urlredact.DecodedEscapeBefore.
func DecodedEscapeBefore(s string, i int) (byte, bool) {
	return sdkurlredact.DecodedEscapeBefore(s, i)
}

// IndexBoundary delegates to github.com/eshu-hq/eshu-sdk/collector/urlredact.IndexBoundary.
func IndexBoundary(s, set string, depth BoundaryDepth) (int, int) {
	return sdkurlredact.IndexBoundary(s, set, depth)
}

// IndexBoundaryBySpelling delegates to github.com/eshu-hq/eshu-sdk/collector/urlredact.IndexBoundaryBySpelling.
func IndexBoundaryBySpelling(s, literal, escaped string) (int, int) {
	return sdkurlredact.IndexBoundaryBySpelling(s, literal, escaped)
}

// Decode delegates to github.com/eshu-hq/eshu-sdk/collector/urlredact.Decode.
func Decode(s string) (string, bool) {
	return sdkurlredact.Decode(s)
}

// Query delegates to github.com/eshu-hq/eshu-sdk/collector/urlredact.Query.
func Query(rawQuery, marker string) string {
	return sdkurlredact.Query(rawQuery, marker)
}

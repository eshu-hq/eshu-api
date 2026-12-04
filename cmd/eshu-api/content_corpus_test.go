// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"strings"
	"testing"
)

// Shared content differential corpus (epic eshu-hq/eshu-api#69 content
// section). Each operation owns one corpus in its own file
// (content_corpus_<op>_test.go): its rows and any rows it seeds beyond
// the shared base corpus. A leaf extends only its own operation's file
// and flips only its own row in contentLiveFlipped; nothing here
// changes per leaf.

// contentDifferentialCase is one request the differential replays on
// both sides; want pins the reference status so the corpus exercises
// real hits, not only matching errors. Every row names its status.
type contentDifferentialCase struct {
	path, body string
	want       int
}

// contentOpCorpus is one operation's corpus: route is the canonical
// wave path (a row may use its trailing-slash twin), seed plants the
// operation's extra rows after the base corpus (nil when it needs
// none), cases are its differential rows, and canary are request
// bodies built from contentCanaryValues that the telemetry proof sends
// once the route is flipped. At least one canary body must take a
// store error path (a NUL byte PostgreSQL refuses in a text parameter)
// so the library's RecordError spans are scanned too.
type contentOpCorpus struct {
	route  string
	seed   func(*testing.T, *retireLiveDB)
	cases  []contentDifferentialCase
	canary []string
}

// contentCanaryValues are request-body values no dest log line,
// metric, or exported span (the library's own included) may carry
// (TestContentFlippedTelemetryLive scans every span exported in its
// window).
var contentCanaryValues = []string{
	"repo-canary-5e1d", "canary-selector-3a7c", "canary/path-9b2f.go", "entity-canary-c4d2", "424242", "434343",
}

// contentCorpora lists every operation's corpus in wave order; each
// value lives in its operation's own file.
var contentCorpora = []contentOpCorpus{
	contentFilesReadCorpus,
	contentFilesLinesCorpus,
	contentEntitiesReadCorpus,
	contentFilesSearchCorpus,
	contentEntitiesSearchCorpus,
	contentDockerfileInstallsCorpus,
	contentPHPConfigCorpus,
}

// contentDifferentialCases is every corpus row, in wave order.
var contentDifferentialCases = flattenContentCorpora(contentCorpora)

// contentLiveFlipped records, per route, whether its leaf has flipped
// the route-switch line to the local terminal; it mirrors
// contentRouteFlipped in api/content_seam_test.go. A leaf sets its own
// rows to true in the change that flips them; the rows sit on separate
// lines so parallel leaves merge cleanly.
var contentLiveFlipped = map[string]bool{
	// Point reads (leaf PR-2: #404, #403, #401).
	"/api/v0/content/files/read": true,

	"/api/v0/content/files/lines": true,

	"/api/v0/content/entities/read": true,

	// Files and entities search (leaf PR-3a: #405, #402).
	"/api/v0/content/files/search": false,

	"/api/v0/content/entities/search": false,

	// Dockerfile-installs and php-config search (leaf PR-3b: #400, #406).
	"/api/v0/content/dockerfile-installs/search": false,

	"/api/v0/content/php-config/search": false,
}

// flattenContentCorpora concatenates the rows of corpora in order.
func flattenContentCorpora(corpora []contentOpCorpus) []contentDifferentialCase {
	var out []contentDifferentialCase
	for _, c := range corpora {
		out = append(out, c.cases...)
	}
	return out
}

// contentCaseRoute is the canonical route of a row (its path without
// the trailing-slash twin's slash).
func contentCaseRoute(tc contentDifferentialCase) string {
	return strings.TrimSuffix(tc.path, "/")
}

// seedContentCorpora plants every operation's extra rows.
func seedContentCorpora(t *testing.T, db *retireLiveDB) {
	t.Helper()
	for _, c := range contentCorpora {
		if c.seed != nil {
			c.seed(t, db)
		}
	}
}

// TestContentCorporaCoverEveryRoute pins the corpus shape: one corpus
// per route, every row on its corpus's route (or the twin), every row
// with an explicit status, and one flip row per corpus.
func TestContentCorporaCoverEveryRoute(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	for _, c := range contentCorpora {
		if seen[c.route] {
			t.Errorf("%s has two corpora", c.route)
		}
		seen[c.route] = true
		if _, ok := contentLiveFlipped[c.route]; !ok {
			t.Errorf("%s has no row in contentLiveFlipped", c.route)
		}
		if len(c.cases) == 0 {
			t.Errorf("%s has no rows", c.route)
		}
		if contentLiveFlipped[c.route] && len(c.canary) == 0 {
			t.Errorf("%s is flipped but has no canary bodies for the telemetry proof", c.route)
		}
		for _, tc := range c.cases {
			if contentCaseRoute(tc) != c.route || tc.want == 0 {
				t.Errorf("%s row %s %s (want %d): every row sits on its route and names its status", c.route, tc.path, tc.body, tc.want)
			}
		}
	}
	if len(seen) != len(contentLiveFlipped) || len(contentDifferentialCases) == 0 {
		t.Errorf("corpora %d, flip rows %d: want one corpus per route", len(seen), len(contentLiveFlipped))
	}
}

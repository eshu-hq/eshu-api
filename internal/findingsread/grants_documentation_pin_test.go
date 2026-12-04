// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedDocumentationSources pins, by sha256, the 20 core files the
// documentation grant census rests on at the linked parent module
// (docs/decisions/documentation-census.md "Statements and columns"):
// every non-test documentation*.go file of internal/query (the six
// handlers, the read models that build Q1–Q13, the aggregate store,
// the repository-scope lookup, the packet and aggregate authz, and the
// payload helpers), the content reader those handlers read through,
// the serve wiring that builds the content reader and the aggregate
// store from CoreServeDeps.DB (serve_router.go), the read store
// adapter that passes each statement straight to *sql.DB
// (adapters.go), and the three migrations defining the censused
// tables. coreserve exports no documentation read manifest, so
// grants_documentation.go rests on having read exactly this code; any
// edit to a pinned file, a comment included, needs a reviewed
// re-census and a re-pin here. The live proof (cmd/eshu-api
// TestDocumentationReaderLive) is the second guard.
var pinnedDocumentationSources = map[string]string{
	"internal/query/documentation.go":                                "af429e040826ab69dc34e4c32ce899f937e50fa6c12d78837d96b33bf0ed445b",
	"internal/query/documentation_authz.go":                          "83e2aab448d5eec4804c0a2bd5d763f3327dab854f1f4bf820927a5d7ab2f591",
	"internal/query/documentation_facts.go":                          "9d0981ca47cb1d4811bf0621021ca08e05f4a621b20cf5db89759e8730a5fef3",
	"internal/query/documentation_finding_aggregate_authz.go":        "6896d0058466efedfd1eacfd5486ec8aa61ac59f09b7ea46fd757ecdfd84f89e",
	"internal/query/documentation_finding_aggregates.go":             "f6d61225d3ebdb50e2d143a72f0f1954a64ef9c3b9905ea9b1b05ca43eab223a",
	"internal/query/documentation_finding_aggregates_handler.go":     "364c1247308fce3e975f37b6c2f2dcf0e39d41c2bff5133089767127ab57ce41",
	"internal/query/documentation_packet_authz.go":                   "82cca72510e47ade3ac1fd5737647dbad276541cc7a9be4465a66c5cac64f70b",
	"internal/query/documentation_packet_read_model.go":              "c5f114fe3619669a0f2376132f7592b4f8d49da991becea415e2c1e4f64e3aaf",
	"internal/query/documentation_payload_helpers.go":                "e9608dbad888f368f2269cb54e8dbd8b21b9c44574c3c9f9d03e17bf4ca98a22",
	"internal/query/documentation_read_admission.go":                 "d76f6363b4674626072ca87afac162d9b2e88f20b622673aa54f9a49f3d3017d",
	"internal/query/documentation_read_model.go":                     "c1fc0841156c972dd2c4f31c526cd48a4cfee577a9a71c8e7ff77e6baa63d006",
	"internal/query/documentation_repository_scope.go":               "8c789575acf4f0f7fe3eb32bafa9d33161c960a290675782137f754607e624c7",
	"internal/query/documentation_source_only.go":                    "3858bb0ce4c1c0b9393808d7e7adbf4b9484073f06156855c40dfb7f0cf67eaf",
	"internal/query/documentation_target_read_model.go":              "e9fcc33196cdccec5419c7a915c3d255327c143b8c3e83857508b612eff4ce21",
	"internal/query/content_reader.go":                               "ba470147f8ba3a15e2470afebfc998bc1dfc3ccb907f7f9d648c876dd8e67d87",
	"internal/query/serve_router.go":                                 "fbeac7dcfe65edddc9a35e5f7c61e1f6a56aeb3df3abafd1094b941769b2147c",
	"internal/storage/postgres/adapters.go":                          "fc02d43b41c8442b97f19faacae0d96ad7d4adb4028dfbf03b1522d8711ab4b6",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":  "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql": "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":      "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
}

// pinnedDocumentationPrefix names the handler family the census pins
// whole: a new non-test internal/query/documentation*.go file could
// add a statement without touching any pinned file, so
// TestPinnedDocumentationSources also fails on any unpinned one.
const pinnedDocumentationPrefix = "internal/query/documentation"

// TestPinnedDocumentationSources fails when the linked core module's
// documentation source differs from what the census read.
func TestPinnedDocumentationSources(t *testing.T) {
	dir := linkedCoreModule(t)
	for rel, want := range pinnedDocumentationSources {
		src, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		sum := sha256.Sum256(src)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s = %s, pinned %s: re-census grants_documentation.go against the new source", rel, got, want)
		}
	}
	queryDir := filepath.Dir(filepath.FromSlash(pinnedDocumentationPrefix))
	entries, err := os.ReadDir(filepath.Join(dir, queryDir))
	if err != nil {
		t.Fatalf("list %s: %v", queryDir, err)
	}
	base := filepath.Base(pinnedDocumentationPrefix)
	found := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, base) || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		found++
		if _, ok := pinnedDocumentationSources["internal/query/"+name]; !ok {
			t.Errorf("internal/query/%s is not pinned: the census pins every non-test documentation file", name)
		}
	}
	if found != 14 {
		t.Errorf("found %d non-test documentation files, the census read 14", found)
	}
}

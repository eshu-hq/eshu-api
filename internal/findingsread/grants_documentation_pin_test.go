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
	"internal/query/documentation.go":                                "0a4d18ac0d20ac4db6f98b7bcd1dcbae3f8bb8977610ce62bab6e30ac88608d4",
	"internal/query/documentation_authz.go":                          "83e2aab448d5eec4804c0a2bd5d763f3327dab854f1f4bf820927a5d7ab2f591",
	"internal/query/documentation_facts.go":                          "3f2522d4d9a11c6187dd9ac7ff0f8baef2238a8bfcdeaa80a5e3e2135c304f15",
	"internal/query/documentation_finding_aggregate_authz.go":        "6896d0058466efedfd1eacfd5486ec8aa61ac59f09b7ea46fd757ecdfd84f89e",
	"internal/query/documentation_finding_aggregates.go":             "f6d61225d3ebdb50e2d143a72f0f1954a64ef9c3b9905ea9b1b05ca43eab223a",
	"internal/query/documentation_finding_aggregates_handler.go":     "314911828ea771020b5a6a7d0bbda7d18430ded7dcabdb2df9220e3436fe261c",
	"internal/query/documentation_packet_authz.go":                   "82cca72510e47ade3ac1fd5737647dbad276541cc7a9be4465a66c5cac64f70b",
	"internal/query/documentation_packet_read_model.go":              "7bfced0c06b6d7b2bfd698afaa9ea68ec2663cb4aaa9fcb715d1af99ace20cdb",
	"internal/query/documentation_payload_helpers.go":                "23aef2151c606ede75c9a501263696d78815d1571c7405dfa3cc1d2612009c9d",
	"internal/query/documentation_read_admission.go":                 "d76f6363b4674626072ca87afac162d9b2e88f20b622673aa54f9a49f3d3017d",
	"internal/query/documentation_read_model.go":                     "f3b0fc13b03736fc970d7b5f763fc09a551c88de9379f226f9b0ffc407d5cef7",
	"internal/query/documentation_repository_scope.go":               "9b65dbd1602800a22f390bdae22a093a625936d97e06b328c16688a356c00b67",
	"internal/query/documentation_source_only.go":                    "3858bb0ce4c1c0b9393808d7e7adbf4b9484073f06156855c40dfb7f0cf67eaf",
	"internal/query/documentation_target_read_model.go":              "94741f419806ed5442b311432e8042e2fb6ae27d6e0b06a6c3c7530f1712d2c6",
	"internal/query/content_reader.go":                               "598b571bc1a060808203ce77e9607d0e6e0207b5aa34855dd5f324a6d139a89f",
	"internal/query/serve_router.go":                                 "3d32cebe7966fc1a7718306681e6bbef42cf806642fd201a0ff313a7c1e50ca3",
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

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeownersread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, the 28 core files the Grants
// census rests on at the linked parent module
// (github.com/eshu-hq/eshu/go v0.0.0-20261210225027-ca144f438a77,
// coreserve v0.9.19): the service-catalog correlation SQL
// (ListServiceCatalogCorrelationsQuery and
// ListServiceCatalogCorrelationsBatchQuery), the repository catalog SQL
// (content_reader_repository_catalog.go), every non-test source of
// internal/query/codeowners and internal/query/ownership, the router and
// adapter wiring (serve_router.go, serve_adapters_core.go,
// serve_adapters_data.go), and migrations 001..003 defining the three
// censused tables. Any edit to a pinned file or any module bump fails
// this test until the census is retaken.
var pinnedCensusSources = map[string]string{
	"internal/query/service/catalog_correlations.go":                 "36358f0c482cf28af6cb836c7e0cb4a3957b30283cbdba3839007efa925f17cc",
	"internal/query/content_reader_repository_catalog.go":            "062ac9473ac4722390ea660761e277afcae40e334f5ddb011f943e56fa4b0dfb",
	"internal/query/codeowners/capabilities.go":                      "53916f5153d412539e93aaada0f7dd0270bb4a107a5bc34be1ab1d2bdf09df73",
	"internal/query/codeowners/doc.go":                               "bd4cb2578f235ef19f63d11e17ef2e70ec0283e76d0d419f028a14cad31bc68b",
	"internal/query/codeowners/handler_tracing.go":                   "46319416637960199b16281eaec2981cf0a67d2b7017f6cb26a6850f303a88ff",
	"internal/query/codeowners/ownership.go":                         "e865ec5a509ba04c084c09aeee6c5e41efd241a97b75874e8faebb5b79348b7d",
	"internal/query/codeowners/ownership_bulk.go":                    "0fa9e4eb161b30a47194a5962a7e673a296f91d090625f4be795123595b8f645",
	"internal/query/codeowners/ownership_bulk_selectors.go":          "049196155fa91914812de01a8be2f25c55e6d6471a40829f41654cdecbc76f3d",
	"internal/query/codeowners/ownership_cypher.go":                  "4f08d3ee184d55fd1c4f1d0984a8436e9bc8b79723a2eae8133d10dfe6d7226d",
	"internal/query/codeowners/ownership_precedence.go":              "aa0dae68460dce80f5facf6a3eb1c62a139d65e6792470e65b1cf0add8b21a5f",
	"internal/query/codeowners/ownership_read_admission.go":          "c231fcbcf5560ae441c07b0f2e8d7ae7bc99ab7999bcd9126a78a059e08ee9b5",
	"internal/query/codeowners/ownership_rows.go":                    "76c5853ab8b2cf481fc69dcb913334884d1d9283ece0e6b606d2bc499f06fc65",
	"internal/query/codeowners/ownership_summary.go":                 "6bdaa3c928dfaa00b770bd2597b572ef06672a2ddaa2d15a9e7a8f1f417661f3",
	"internal/query/ownership/capabilities.go":                       "a95382d4241669a5ada577c907f0792904f2cba819e3f0a954e1836f1239d2fd",
	"internal/query/ownership/cypher.go":                             "c59c56917e4de0d7038465ba6e516fe044a59284c370ae662af08a29e96dd47f",
	"internal/query/ownership/decode.go":                             "d35b9cd1f1e046da7e08765424c72dc7e0e87dca6e3a744e31835edca172029f",
	"internal/query/ownership/doc.go":                                "916a488e5d5ea3564f68a2c7fcd6165fce7dda58df46b996806bfa15af2d6054",
	"internal/query/ownership/handler.go":                            "2282277fbcad28c434c20f9073f6f489411477ada2d12ecf22eaba325b318d75",
	"internal/query/ownership/handler_tracing.go":                    "eedbd6974154955c16fdcf1408a7fe94ca30e18f1aa4a29d26375e3950140b0f",
	"internal/query/ownership/hydrate.go":                            "9009b0c228c7ae0dea14070f5c89273535616c87b19e3b9e5aaca22186d9e554",
	"internal/query/ownership/resolve.go":                            "5aa6ea77de54e9a68190094ad376c3b363592a0a864cb8fab904f0c1a0255bb2",
	"internal/query/ownership/types.go":                              "73ad628a287357f48ef9ee11881703cd856072cdfd62bc33bc79067537ee1af9",
	"internal/query/serve_router.go":                                 "f6358eb2e4bae6f94b27522356f52562b3121389520594cd5f2dfa50904f02a6",
	"internal/query/serve_adapters_core.go":                          "bc2764070340e6c1532785cf43952c66f345c27095edd08eccbbd42d0fdb7f65",
	"internal/query/serve_adapters_data.go":                          "03dfc957eb9e1f78fbb47b007ce3fe245a78fef04f892eadc2480a2fb6195ed7",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":  "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql": "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":      "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
}

var legDispatchSources = []string{
	"internal/query/service/catalog_correlations.go",
	"internal/query/content_reader_repository_catalog.go",
	"internal/query/codeowners/ownership.go",
	"internal/query/codeowners/ownership_bulk.go",
	"internal/query/codeowners/ownership_bulk_selectors.go",
	"internal/query/codeowners/ownership_rows.go",
	"internal/query/codeowners/ownership_cypher.go",
	"internal/query/codeowners/ownership_precedence.go",
	"internal/query/codeowners/ownership_read_admission.go",
	"internal/query/codeowners/ownership_summary.go",
	"internal/query/ownership/handler.go",
	"internal/query/ownership/hydrate.go",
	"internal/query/ownership/resolve.go",
	"internal/query/ownership/cypher.go",
	"internal/query/ownership/decode.go",
	"internal/query/serve_router.go",
	"internal/query/serve_adapters_core.go",
	"internal/query/serve_adapters_data.go",
}

const (
	pinnedParentVersion    = "v0.0.0-20261210225027-ca144f438a77"
	pinnedCoreserveVersion = "v0.9.19"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 28 {
		t.Errorf("pinnedCensusSources has %d files, want 28", len(pinnedCensusSources))
	}
	for _, rel := range legDispatchSources {
		if _, ok := pinnedCensusSources[rel]; !ok {
			t.Errorf("%s is a leg-dispatch source but has no digest pin", rel)
		}
	}
}

func TestPinnedCensusSource(t *testing.T) {
	t.Parallel()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}} {{.Version}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	dir, version, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	if version != pinnedParentVersion {
		t.Fatalf("parent module = %s, pinned %s: re-census grants.go and re-pin this file", version, pinnedParentVersion)
	}
	out, err = exec.Command("go", "list", "-m", "-f", "{{.Version}}", "github.com/eshu-hq/eshu/go/coreserve").Output()
	if err != nil {
		t.Fatalf("locate the linked coreserve module: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != pinnedCoreserveVersion {
		t.Fatalf("coreserve = %s, pinned %s: re-census grants.go and re-pin this file", got, pinnedCoreserveVersion)
	}
	for rel, want := range pinnedCensusSources {
		src, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		sum := sha256.Sum256(src)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s at %s = %s, pinned %s: re-census grants.go against the new SQL", rel, version, got, want)
		}
	}
}

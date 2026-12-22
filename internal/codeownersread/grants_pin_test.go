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

// pinnedCensusSources pins, by sha256, the 33 core files the Grants
// census rests on at the linked parent module
// (github.com/eshu-hq/eshu/go v0.0.0-20261222160311-569125d3186e,
// coreserve v0.9.28): the service-catalog correlation SQL
// (ListServiceCatalogCorrelationsQuery and
// ListServiceCatalogCorrelationsBatchQuery), the repository catalog SQL
// (content_reader_repository_catalog.go), every non-test source of
// internal/query/codeowners and internal/query/ownership, the router and
// adapter wiring (serve_router.go, serve_adapters_core.go,
// serve_adapters_data.go), and migrations 001..003 defining the three
// censused tables. Any edit to a pinned file or any module bump fails
// this test until the census is retaken.
var pinnedCensusSources = map[string]string{
	"internal/query/service/catalog_correlations.go":                 "8fb3592f267c3822b1604ee761df3dd0d7d31055ee641d38084b9a0861a68af6",
	"internal/query/content_reader_repository_catalog.go":            "ff9a073c7275e287e7ddeebd0b70aa6e6e3ff42544e706df1f495a1f4300446e",
	"internal/query/codeowners/capabilities.go":                      "53916f5153d412539e93aaada0f7dd0270bb4a107a5bc34be1ab1d2bdf09df73",
	"internal/query/codeowners/doc.go":                               "bd4cb2578f235ef19f63d11e17ef2e70ec0283e76d0d419f028a14cad31bc68b",
	"internal/query/codeowners/handler_tracing.go":                   "46319416637960199b16281eaec2981cf0a67d2b7017f6cb26a6850f303a88ff",
	"internal/query/codeowners/ownership.go":                         "6243af01fbc7e990c9c278c29b31e2d2e59348d96396893b2bdda0de8603752a",
	"internal/query/codeowners/ownership_bulk.go":                    "c19835b42a0d2157ed0b435a6432299f99d651b2107ea95811b5a089d80ba7b8",
	"internal/query/codeowners/ownership_bulk_selectors.go":          "049196155fa91914812de01a8be2f25c55e6d6471a40829f41654cdecbc76f3d",
	"internal/query/codeowners/ownership_cypher.go":                  "4f08d3ee184d55fd1c4f1d0984a8436e9bc8b79723a2eae8133d10dfe6d7226d",
	"internal/query/codeowners/ownership_precedence.go":              "aa0dae68460dce80f5facf6a3eb1c62a139d65e6792470e65b1cf0add8b21a5f",
	"internal/query/codeowners/ownership_read_admission.go":          "c231fcbcf5560ae441c07b0f2e8d7ae7bc99ab7999bcd9126a78a059e08ee9b5",
	"internal/query/codeowners/ownership_rows.go":                    "76c5853ab8b2cf481fc69dcb913334884d1d9283ece0e6b606d2bc499f06fc65",
	"internal/query/codeowners/ownership_summary.go":                 "6bdaa3c928dfaa00b770bd2597b572ef06672a2ddaa2d15a9e7a8f1f417661f3",
	"internal/query/ownership/capabilities.go":                       "a95382d4241669a5ada577c907f0792904f2cba819e3f0a954e1836f1239d2fd",
	"internal/query/ownership/cypher.go":                             "7cfd92f3d0f19bd5e5d25e96769eb84e6158a715cd6bb3040c38e46c7cbe3482",
	"internal/query/ownership/decode.go":                             "d35b9cd1f1e046da7e08765424c72dc7e0e87dca6e3a744e31835edca172029f",
	"internal/query/ownership/doc.go":                                "713a09502871ba7dd50af406d27e0ec9e20879c778728a0fe6090ab0ddda7b4b",
	"internal/query/ownership/handler.go":                            "091aab5f8ada0006c9040d4d6adbbce90b0edabab185c76d0ba702ff513c1939",
	"internal/query/ownership/handler_tracing.go":                    "b39d73ad51bb022b72589a400a22d68172c025b74a18fad75c21d95cc2817431",
	"internal/query/ownership/hydrate.go":                            "9009b0c228c7ae0dea14070f5c89273535616c87b19e3b9e5aaca22186d9e554",
	"internal/query/ownership/resolve.go":                            "86cc00fcf3696fefc85f57c34f45cfce472211322f3fa237c524e2d36cee1cc3",
	"internal/query/ownership/resolve_multiresource.go":              "12039d23ed90e4d987e78c10d52e18ee63bb2eab116ea9590ab64e8e62d031b8",
	"internal/query/ownership/tfstate_fallback.go":                   "8ca9e239dae2cc0fb5ef3eb9e180114d289573bfb760daec435e23cb73ded84d",
	"internal/query/ownership/types.go":                              "42e5fd30f14202ef3b8690ac3cdd3faf89e8a434520fd6554822d5fcb23d0396",
	"internal/query/serve_ownership.go":                              "9835927a16628c6b1ce500e4ca418731ed87c45d6cea31394d2d6b8822721b3e",
	"internal/query/serve_router.go":                                 "35f56446b70861f9f02502dd76d579db4198bb60dc26493b8a8484a8966b8d31",
	"internal/query/serve_adapters_core.go":                          "6620b4b41ae5a41e21855d6b2748aa5e27ca4dab069b892f3ba4625bfb09c2ba",
	"internal/query/serve_adapters_data.go":                          "6e421a79541863fad27e1eb780ad489354a88641b580a920816ab812acf9eaca",
	"internal/storage/postgres/cloud_inventory_evidence_sql.go":      "10bfaefbaeef5e3680a524dcf9c3bc722d9ed4d096ed5eb852d238eff7b598a4",
	"internal/storage/postgres/tfstate/backend_canonical.go":         "9772814912b627344d46c8fe48a1d70c5677552d46f45e3faf8e29dc7890d03c",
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
	"internal/query/ownership/resolve_multiresource.go",
	"internal/query/ownership/tfstate_fallback.go",
	"internal/query/ownership/cypher.go",
	"internal/query/ownership/decode.go",
	"internal/query/serve_ownership.go",
	"internal/query/serve_router.go",
	"internal/query/serve_adapters_core.go",
	"internal/query/serve_adapters_data.go",
	"internal/storage/postgres/cloud_inventory_evidence_sql.go",
	"internal/storage/postgres/tfstate/backend_canonical.go",
}

const (
	pinnedParentVersion    = "v0.0.0-20261222160311-569125d3186e"
	pinnedCoreserveVersion = "v0.9.28"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 33 {
		t.Errorf("pinnedCensusSources has %d files, want 33", len(pinnedCensusSources))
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

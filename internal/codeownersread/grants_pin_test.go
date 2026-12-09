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

// pinnedCensusSources pins, by sha256, the 15 core files the Grants
// census rests on at the linked parent module
// (github.com/eshu-hq/eshu/go v0.0.0-20261208233242-9759df51a618,
// coreserve v0.9.13): the service-catalog correlation SQL
// (ListServiceCatalogCorrelationsQuery), every non-test source of
// internal/query/codeowners, the router and adapter wiring
// (serve_router.go, serve_adapters_core.go, serve_adapters_data.go),
// and migrations 001..003 defining the three censused tables. Any edit
// to a pinned file or any module bump fails this test until the census
// is retaken.
var pinnedCensusSources = map[string]string{
	"internal/query/service/catalog_correlations.go":                 "0e29ddcde9d183e79e95cec634c52016327b042aefa6fcab6431d098c4271e65",
	"internal/query/codeowners/capabilities.go":                      "53916f5153d412539e93aaada0f7dd0270bb4a107a5bc34be1ab1d2bdf09df73",
	"internal/query/codeowners/doc.go":                               "c9cf9c4cf428827a9d40d73d3c4f6c1ea1b0b3c448eb827de5297b510e03dc64",
	"internal/query/codeowners/handler_tracing.go":                   "46319416637960199b16281eaec2981cf0a67d2b7017f6cb26a6850f303a88ff",
	"internal/query/codeowners/ownership.go":                         "b0ee005dd9ffce22d310a8fa6e33fe434ce6b01d6d4d6b79c806c3848ee16c4b",
	"internal/query/codeowners/ownership_cypher.go":                  "d6055f18250a9007762ca43c23853d9d5c3e37630ea0f32982183ee1397af72b",
	"internal/query/codeowners/ownership_precedence.go":              "a24aaf9f5f3cdf3d1eb7a44748e7b2aa633aab4e083252c9aa9295942314f8b0",
	"internal/query/codeowners/ownership_read_admission.go":          "c231fcbcf5560ae441c07b0f2e8d7ae7bc99ab7999bcd9126a78a059e08ee9b5",
	"internal/query/codeowners/ownership_rows.go":                    "76c5853ab8b2cf481fc69dcb913334884d1d9283ece0e6b606d2bc499f06fc65",
	"internal/query/serve_router.go":                                 "522c9204cf7545208dd0e5eca5e9967f1afc06e15f9d7aa544e591e86243670a",
	"internal/query/serve_adapters_core.go":                          "bc2764070340e6c1532785cf43952c66f345c27095edd08eccbbd42d0fdb7f65",
	"internal/query/serve_adapters_data.go":                          "a9c3de946a4eca24906fb162b214ac5ebe475349ecc59cdc877691a6d060b31d",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":  "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql": "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":      "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
}

var legDispatchSources = []string{
	"internal/query/service/catalog_correlations.go",
	"internal/query/codeowners/ownership.go",
	"internal/query/codeowners/ownership_rows.go",
	"internal/query/codeowners/ownership_cypher.go",
	"internal/query/codeowners/ownership_precedence.go",
	"internal/query/codeowners/ownership_read_admission.go",
	"internal/query/serve_router.go",
	"internal/query/serve_adapters_core.go",
	"internal/query/serve_adapters_data.go",
}

const (
	pinnedParentVersion    = "v0.0.0-20261208233242-9759df51a618"
	pinnedCoreserveVersion = "v0.9.13"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 15 {
		t.Errorf("pinnedCensusSources has %d files, want 15", len(pinnedCensusSources))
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

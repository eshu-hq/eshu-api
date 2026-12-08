// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package manifestread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, every core file the Grants census
// and the lane's execution rest on, at the linked parent module
// (github.com/eshu-hq/eshu/go v0.0.0-20261208055543-fe7412f880ed,
// coreserve v0.9.11 — both versions asserted in TestPinnedCensusSource):
// the serve wiring (serve_router.go); every non-test file of the
// manifest handler package (internal/query/manifest); the Postgres fact
// store, SQL, delta-overlay, retention prune probe, and envelope scanner
// legs; and the migrations defining the four census tables and delta
// commit columns.
var pinnedCensusSources = map[string]string{
	"internal/query/serve_router.go":                                                             "3b0b1e20e831b931b3c9b09d73b65d6c0bcc6546099878bb3768c6326bb20f7a",
	"internal/query/manifest/capability.go":                                                      "f9830ce7dd601d469fb236f1a0b216ef3921f7e289b091b3718b027bf3900710",
	"internal/query/manifest/doc.go":                                                             "768ad3c2ea15bc4a6c54c469a1a3d447d1cb524dee936631051cb812d4e112f0",
	"internal/query/manifest/handler.go":                                                         "a88895021218b430f567a9eb6162420c355d8508d01a4aedcc788e8c19d9065a",
	"internal/query/manifest/handler_tracing.go":                                                 "afbf8a5b15d5d7a476bb8e7930442ee54ab8aeae32df1df29b8f5dacd76f9994",
	"internal/query/manifest/read_admission.go":                                                  "cc073a4177c75d80edbbc8311c6d5926e1f8d3632800ae1f2f66aea81975e27b",
	"internal/query/manifest/section.go":                                                         "459c94eaf4e156742d7fac782f0f3c9263bbe0f1899ff1b78d37df5c7313b682",
	"internal/query/manifest/store.go":                                                           "5bc6519931a5d2e4e6b26250363984b92774db7af2ce11cb062e844b349db9cb",
	"internal/storage/postgres/active_repository_manifest_dependency.go":                         "d628fee0d2bb66897b336355b0804318fb77c992b1d951a6a9bd185f67617629",
	"internal/storage/postgres/manifest_dependency_read_sql.go":                                  "abf2989c43a79749a87d3a71aa8412d275fdba60b7a270981efe2b6e13967afb",
	"internal/storage/postgres/delta_overlay.go":                                                 "fd6d3807ed231ff23b1e57ecbb45e6f9f305465395059a059279846d5ca08de3",
	"internal/storage/postgres/delta_overlay_query.go":                                           "9b95de113ecc4e01cbcac272be73a62704c35b63993f1392a1799c48e01ea3e0",
	"internal/storage/postgres/delta_overlay_refusal.go":                                         "a9792ebe8cf17427356d0d05b39d25d4ce62566a4cb4a8601f3b7c127f496f09",
	"internal/storage/postgres/delta_union_base.go":                                              "1f56aa6219356aa543bd8812004557f8c7f6749da52e8d5bfcd9327e74f95c57",
	"internal/storage/postgres/backfill/scan.go":                                                 "bc2aceb5d39ee1ef273b2136175eb6105fe58916892812595d744a099a053d4c",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                              "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":                             "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                                  "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/006d_generation_retention_events.sql":                  "09019aa15da75c6e14fa5cc37da89d07ff8f16310c065b06163e27a9dac90a15",
	"internal/storage/postgres/migrations/148_scope_generations_delta_baseline_commit_sha.sql":   "6ade9953fb931e663a6214c087126503b800fb53be3a5e450dc384916cff692a",
	"internal/storage/postgres/migrations/210_scope_generations_delta_union_base_commit_sha.sql": "a7cd14f10e5846168063b4d85ddb95b895dfc4214c63326c354963b5a3445af5",
}

const (
	pinnedParentVersion    = "v0.0.0-20261208055543-fe7412f880ed"
	pinnedCoreserveVersion = "v0.9.11"
)

// TestPinnedCensusSource fails when the linked core module's manifest
// SQL or dispatch differs from the source the grant census was taken
// against.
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
			t.Errorf("%s at %s = %s, pinned %s: re-census grants.go against the new source", rel, version, got, want)
		}
	}
}

// TestPinnedCensusCoversManifestHandlerPackage pins that every non-test
// Go file of internal/query/manifest has a digest.
func TestPinnedCensusCoversManifestHandlerPackage(t *testing.T) {
	t.Parallel()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	dir := strings.TrimSpace(string(out))
	const pkg = "internal/query/manifest"
	files, err := filepath.Glob(filepath.Join(dir, filepath.FromSlash(pkg), "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("list %s: %v (%d files)", pkg, err, len(files))
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		rel := pkg + "/" + filepath.Base(f)
		if _, ok := pinnedCensusSources[rel]; !ok {
			t.Errorf("%s has no digest pin: re-census grants.go", rel)
		}
	}
}

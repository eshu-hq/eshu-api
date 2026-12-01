// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, the core files whose SQL the
// Grants census was taken from at the linked parent module
// (github.com/eshu-hq/eshu/go v0.0.0-20261130151331-ff8dd3c7b7a7,
// coreserve v0.4.1). coreserve exports no advisory-read manifest, so
// the dest manifest rests on having read exactly this SQL; any edit
// to a pinned file, a comment included, needs a reviewed re-census
// of grants.go and a re-pin of this file — the failureread
// vocabulary-pin approach. The live proof
// (cmd/eshu-api/supplychain_advisory_live_test.go) is the second
// guard: it serves every route as a role holding only Grants.
var pinnedCensusSources = map[string]string{
	"internal/query/supply/chain/advisory/catalog_sql.go":               "04ceea403819be82b7721df3cf601840dc0df265bbc3aac07b602ae31c671ae0",
	"internal/query/supply/chain/advisory/catalog_filtered_sql.go":      "124ede1e3cbbef3f7bf1c6b4a85a2caa25c7d7df403aacb92bfc2b9df4ca7aa2",
	"internal/query/supply/chain/advisory/catalog_rollup_sql.go":        "2d80f6f00965de5cbf17321d84ba15ea14b227abbd5b6be169487da902241e4f",
	"internal/query/supply/chain/advisory/evidence_sql.go":              "47d8ad4a858e8dbaf171b75d74d82632676f35d58528e86405f27b6894141528",
	"internal/query/supply/chain/advisory/evidence_sql_package_legs.go": "051bf1462bb82eb6abec6890f61c1e646112c37b7142e64720eec7ab12937c27",
	"internal/query/supply/chain/advisory/ghsa_newest_copy_sql.go":      "fc82ed5c8da5605418f701f6f987859444b39f96ddd8eff415fb4e4ee436a4ee",
	"internal/storage/postgres/advisory/rollup/cte.go":                  "83de22e56cd04ea78c2ac37a49f23eaedef76159a4a76bd5b1d33dde39dfcec3",
	"internal/storage/postgres/advisory/rollup/sql.go":                  "62d909da298ce54a9dd716933a4fef03d75aa8a8f755fb4bfa8eedae92a86619",
	"internal/query/content_reader_repository_catalog.go":               "062ac9473ac4722390ea660761e277afcae40e334f5ddb011f943e56fa4b0dfb",
}

// TestPinnedCensusSource fails when the linked core module's advisory
// SQL differs from the source the grant census was taken against.
func TestPinnedCensusSource(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}} {{.Version}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	dir, version, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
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

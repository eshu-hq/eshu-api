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

// pinnedCensusSources pins, by sha256, the core files the Grants
// census and the lane's execution rest on at the linked parent
// module (github.com/eshu-hq/eshu/go
// v0.0.0-20261201104524-9673ef548772, coreserve v0.5.0): the store
// SQL the census was taken from, plus the execution-deciding files
// around it — the two stores and the supports derivation, the
// winners-gate parse (impact/findings.go), the serve wiring that
// resolves both gates from Getenv (serve_router.go,
// serve_adapters_data.go), the repository selector, the three
// route handlers, the rollup store, and the supports readiness
// predicate. coreserve exports no advisory-read manifest, so the
// dest manifest rests on having read exactly this code; any edit
// to a pinned file, a comment included, needs a reviewed
// re-census of grants.go and a re-pin of this file — the
// failureread vocabulary-pin approach. The live proof
// (cmd/eshu-api/supplychain_advisory_live_test.go) is the second
// guard: it serves every route as a role holding only Grants.
var pinnedCensusSources = map[string]string{
	"internal/query/supply/chain/advisory/catalog_sql.go":                "04ceea403819be82b7721df3cf601840dc0df265bbc3aac07b602ae31c671ae0",
	"internal/query/supply/chain/advisory/catalog_filtered_sql.go":       "124ede1e3cbbef3f7bf1c6b4a85a2caa25c7d7df403aacb92bfc2b9df4ca7aa2",
	"internal/query/supply/chain/advisory/catalog_rollup_sql.go":         "2d80f6f00965de5cbf17321d84ba15ea14b227abbd5b6be169487da902241e4f",
	"internal/query/supply/chain/advisory/catalog_store.go":              "ec7733366f6eedb1bf27b5a5fa79db5ea6cc75f1a5ba0339e2cceb73d88281ec",
	"internal/query/supply/chain/advisory/evidence_sql.go":               "47d8ad4a858e8dbaf171b75d74d82632676f35d58528e86405f27b6894141528",
	"internal/query/supply/chain/advisory/evidence_sql_package_legs.go":  "051bf1462bb82eb6abec6890f61c1e646112c37b7142e64720eec7ab12937c27",
	"internal/query/supply/chain/advisory/evidence_store.go":             "06a83c052a9a920b2e225fc60e7b125f7068d3ae89aaa9d97a634e64be73daef",
	"internal/query/supply/chain/advisory/evidence_supports.go":          "6fcc43a165497eba34f2d3ceef5515a3aa0097e81d6a80d425439be7766944c9",
	"internal/query/supply/chain/advisory/ghsa_newest_copy_sql.go":       "fc82ed5c8da5605418f701f6f987859444b39f96ddd8eff415fb4e4ee436a4ee",
	"internal/query/supply/chain/impact/findings.go":                     "05ec85ac52b34810ca4e7b02b2b6f5a2dc940aa27c3fc63ae0870c3c18dc453e",
	"internal/query/supply/chain/catalog_handler.go":                     "685f3273bc04fc9cd4ed0b4cd068fe3402f32dcfda27cc73be029be8d9436492",
	"internal/query/supply/chain/evidence_handler.go":                    "1a7025c758a444e10d980e8d57bed2836b58eb94e5e40078d9a5e7fb1d2f97a8",
	"internal/query/supply/chain/vulnerability_detail_handler.go":        "c64a8cade9d848a4c7c7a69ed2312c4a1173ad2e719fdbb167ad419ad504be11",
	"internal/query/serve_router.go":                                     "fbeac7dcfe65edddc9a35e5f7c61e1f6a56aeb3df3abafd1094b941769b2147c",
	"internal/query/serve_adapters_data.go":                              "a9c3de946a4eca24906fb162b214ac5ebe475349ecc59cdc877691a6d060b31d",
	"internal/query/selector/selector.go":                                "1eafe7331d9095a9300ab3c9c7db9bd7248d4f8c1c6435c811b8add8ce66d7e3",
	"internal/storage/postgres/advisory/rollup/cte.go":                   "83de22e56cd04ea78c2ac37a49f23eaedef76159a4a76bd5b1d33dde39dfcec3",
	"internal/storage/postgres/advisory/rollup/sql.go":                   "62d909da298ce54a9dd716933a4fef03d75aa8a8f755fb4bfa8eedae92a86619",
	"internal/storage/postgres/advisory/rollup/store.go":                 "a5ca92c554ade02cdbcccd99ca44e7c9c490e8fd6a94aaa525cc3827817b5802",
	"internal/storage/postgres/supply_chain_impact_supports_backfill.go": "e010c621db27e80a505187930679dc224fbae66d419329000c40d3d2cf3e2898",
	"internal/query/content_reader_repository_catalog.go":                "062ac9473ac4722390ea660761e277afcae40e334f5ddb011f943e56fa4b0dfb",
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

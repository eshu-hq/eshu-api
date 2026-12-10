// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package freshnessread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, all 25 core .go files (including
// the whole internal/query/freshness package) plus all 9 migrations that
// the Grants census and Option A ledger-parity freshness route dispatch
// rest on at github.com/eshu-hq/eshu/go
// v0.0.0-20261210074907-f53e709c884c (coreserve v0.9.17). Any edit to a
// pinned file, any file added to internal/query/freshness/, or any module
// bump fails this test until the census is retaken.
var pinnedCensusSources = map[string]string{
	"internal/query/serve_router.go":                                                                "f07fe7c4e6376e5114a95c8ffe7e7b3a53308077a82dcbd65c7b1f464c16ce57",
	"internal/query/serve_adapters_data.go":                                                         "03dfc957eb9e1f78fbb47b007ce3fe245a78fef04f892eadc2480a2fb6195ed7",
	"internal/query/handler.go":                                                                     "38a10fd35803d4f8dae77d5b2c6a8105e9b51e150a44b6764a4dcd880a8a31ab",
	"internal/query/freshness/capabilities.go":                                                      "b7b24454b185e11adcf82e53a5be03fdffa1ce91e7b0d0289f36c55cf2b860b7",
	"internal/query/freshness/causality.go":                                                         "5b5c711c930fcfa43d2ba11d7c31ecc038fb23befbd6d81e6ee0b8cf38f4fd79",
	"internal/query/freshness/causality_report.go":                                                  "c93846be908daf82c62f6d13866f0670f700d8cb719c1c3db6da92c9970bfb3e",
	"internal/query/freshness/changed_since.go":                                                     "235f85fa4d1092654603bfd968143c121a4f3137564ad78ebfc5b539164edea0",
	"internal/query/freshness/doc.go":                                                               "23d08cc7f515cb4e066145c110f07cc391186958c58ed3328f14fa3ef1825d5d",
	"internal/query/freshness/generations.go":                                                       "0229fcd3a916f06dbdb2583e7d9bcd731cafaa60de290a099c1c1a6ce4b852ee",
	"internal/query/freshness/handler_tracing.go":                                                   "b958c6274455625c4e6ad28f86c6136e5d524c10835f981c1318adf6d9ec9416",
	"internal/query/freshness/read_admission.go":                                                    "1f8afff875be6d107b2ff8c64e26de3ba4843bccc08ab525c061a95d07847f79",
	"internal/query/freshness/service_changed_since.go":                                             "2b4c08fbba8682d08888eecea8d8bb0a12831337991db00b7bdc9ffb3a980b2d",
	"internal/storage/postgres/status.go":                                                           "e97dbc397a4b822c5f258170f7358af4785547164f0959c9344c7d7a4652c08b",
	"internal/storage/postgres/changed_since.go":                                                    "b478075a35630998f165199e1e5ad15413984db0a846514639709a9f8e16a885",
	"internal/storage/postgres/changed_since_sql.go":                                                "613ac4a89faf90e793924f052e9fda84af47f1fafd6a8ad5fff721c37492fe0d",
	"internal/storage/postgres/changed_since_ledger_read.go":                                        "0423c675c871575388961d36bbdfa9892fc6569f573f52e690b240959320f008",
	"internal/storage/postgres/changed_since_ledger_compose.go":                                     "475942c495ee372dc84d7c560f2fad58fcac4c7667c6e8750162861b5618bf37",
	"internal/storage/postgres/generation_lifecycle.go":                                             "407aeb8c3a8097a70e003ec0059c5c5fd6d930e61cb01eb8e6053c9672aca2f8",
	"internal/storage/postgres/generation_lifecycle_sql.go":                                         "2dc2e664f4d7dfae0d38aa7b5e84c90ff9fa5feeb6360c079d6655537f2fefb6",
	"internal/storage/postgres/generation_retention_events.go":                                      "6bd993435c02d8e43bf2c437193061bc4b6e19c305ab6bbf2372a3a81bc08ff4",
	"internal/storage/postgres/service_changed_since.go":                                            "4c194a868ae92f51a48a35a1a1b8edbbaf4c93cdfa9023cb89c2d4e10d76496f",
	"internal/storage/postgres/service_changed_since_sql.go":                                        "d3acee0594ee3f60a03c0912781c4fef2e23c80c9b074f9f304596d88367573f",
	"internal/storage/postgres/freshness/links/digest.go":                                           "9d2e4763a8efe30b7adbb6aa85c09e8cc8ab6b8c7127ac169e42871c2ec12d96",
	"internal/storage/postgres/freshness/links/read.go":                                             "d9b5dba650762fcd8f2fc50cc05679df1deaf3d9551d09f4232354b3d4247985",
	"internal/storage/postgres/freshness/links/read_sql.go":                                         "17c7286b263c251cc580573a60ef7b29e8778ffe3c0ca36f1165280fb7571616",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                                 "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":                                "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                                     "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/005_fact_work_items.sql":                                  "1ec8e11fcab1e34bc5655e2a0e72f7d30181d3f3a81e737a85e22adf416b61df",
	"internal/storage/postgres/migrations/006d_generation_retention_events.sql":                     "09019aa15da75c6e14fa5cc37da89d07ff8f16310c065b06163e27a9dac90a15",
	"internal/storage/postgres/migrations/025_service_materialization_generations.sql":              "d790722c6901d2424906e58cd65440e7b7bbfb401831bd5a505c36dc75acf409",
	"internal/storage/postgres/migrations/026_service_evidence_snapshots.sql":                       "72b686f16657b264923f1a75a6c2f8278631626e5d986ed32215e80a88ad2667",
	"internal/storage/postgres/migrations/126_service_materialization_generations_scope_column.sql": "9ab0b6b4ab80dd2bfe0c62ce1fa57b0ba0e2df85b66bf290523e4933830544d6",
	"internal/storage/postgres/migrations/136_changed_since_link_ledger.sql":                        "36f729b946cda5fdbf10a4be17cc7a464379a67843c33397e5e4da2570a01567",
}

var legDispatchSources = []string{
	"internal/query/serve_router.go",
	"internal/query/serve_adapters_data.go",
	"internal/query/handler.go",
	"internal/query/freshness/changed_since.go",
	"internal/query/freshness/generations.go",
	"internal/query/freshness/service_changed_since.go",
	"internal/query/freshness/capabilities.go",
	"internal/query/freshness/causality.go",
	"internal/query/freshness/handler_tracing.go",
	"internal/storage/postgres/status.go",
	"internal/storage/postgres/changed_since.go",
	"internal/storage/postgres/changed_since_sql.go",
	"internal/storage/postgres/changed_since_ledger_read.go",
	"internal/storage/postgres/changed_since_ledger_compose.go",
	"internal/storage/postgres/generation_lifecycle.go",
	"internal/storage/postgres/generation_lifecycle_sql.go",
	"internal/storage/postgres/generation_retention_events.go",
	"internal/storage/postgres/service_changed_since.go",
	"internal/storage/postgres/service_changed_since_sql.go",
	"internal/storage/postgres/freshness/links/digest.go",
	"internal/storage/postgres/freshness/links/read.go",
	"internal/storage/postgres/freshness/links/read_sql.go",
}

const (
	pinnedParentVersion    = "v0.0.0-20261210074907-f53e709c884c"
	pinnedCoreserveVersion = "v0.9.17"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 34 {
		t.Errorf("pinnedCensusSources has %d files, want 34 (25 go + 9 migrations)", len(pinnedCensusSources))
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
	// Whole-package guard over internal/query/freshness/*.go (non-test).
	pkgFiles, err := filepath.Glob(filepath.Join(dir, "internal", "query", "freshness", "*.go"))
	if err != nil {
		t.Fatalf("glob freshness package: %v", err)
	}
	nonTestCount := 0
	for _, abs := range pkgFiles {
		if strings.HasSuffix(abs, "_test.go") {
			continue
		}
		nonTestCount++
		rel := "internal/query/freshness/" + filepath.Base(abs)
		if _, ok := pinnedCensusSources[rel]; !ok {
			t.Errorf("unpinned file %s added to internal/query/freshness/: re-census grants.go and pin it", rel)
		}
	}
	if nonTestCount != 9 {
		t.Errorf("internal/query/freshness non-test .go file count = %d, want 9", nonTestCount)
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

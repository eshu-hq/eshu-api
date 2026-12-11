// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	pinnedCoreServeVersion = "v0.9.19"
	pinnedParentVersion    = "v0.0.0-20261210225027-ca144f438a77"
)

var pinnedUpstreamDigests = map[string]string{
	"internal/query/semantic_search_alias.go":                                            "da13005b2bddd1de0c2c2111219ac8ba0d7482b7096902893cc35561e4011e61",
	"internal/query/semanticsearch/capability.go":                                        "9b41270be0c6d8f5272ea444a78314d300f1ee9fc9cf8aa61299dd23f8865b7f",
	"internal/query/semanticsearch/doc.go":                                               "31ac7676f2504f1f8ce4515ff478c21708779698952d48ac18b0423c2968471a",
	"internal/query/semanticsearch/failure.go":                                           "197c1f9099b92e82276a9e85032004f544a319ce5c88c48e6ef00437c02db1a0",
	"internal/query/semanticsearch/handler_tracing.go":                                   "a175eea0f7deda0214b4bcda4adb2f8ed825563d17c2a483650eed85c8340748",
	"internal/query/semanticsearch/read_admission.go":                                    "890bd6574005fbc9c64dd73a8f8478631c0b0e8a384af1de8760a90c03396851",
	"internal/query/semanticsearch/semantic_search.go":                                   "f894c5abb7bf51c4ac31326d8cc5bb956bd3eba63f67eecb834de699a46d485d",
	"internal/query/semanticsearch/semantic_search_freshness.go":                         "9a62854491f7475b68c8de61c5850086242147b6750a78edb6c938a835e281c4",
	"internal/query/semanticsearch/semantic_search_hybrid.go":                            "9be9a888db6ec39f32dcbd6e5c5157fadff978258618af76ba516a8821a92ae8",
	"internal/query/semanticsearch/semantic_search_index_cache.go":                       "1eeade42ea496b4675665fc9569044956ce4a46fc6045c4ff8093f970620b1ce",
	"internal/query/semanticsearch/semantic_search_params.go":                            "ca08b0dc52d9abeb4258acd15497cb5b08a0ef9c1cb0b5d0fcf36e6be3ba0694",
	"internal/query/semanticsearch/semantic_search_persisted_vector.go":                  "b697fb0bf4c124025812d047df0f981afda0d890a8fa7b89a7f8b46df607f006",
	"internal/query/semanticsearch/semantic_search_postgres.go":                          "8c4bd9147027c23dc8e525f86376342838192fc812ec97e7aa93e6d5d8fec286",
	"internal/query/semanticsearch/semantic_search_rerank.go":                            "23c6564a5b9c80d2a67ee8cfccece20af325253efd1a17b0cf18fad453fa3fd9",
	"internal/query/semanticsearch/semantic_search_response.go":                          "86f89d204494d79c58ef1ba00bf872603b7a15a556c367b8b9ab8f3fa984e860",
	"internal/query/semanticsearch/semantic_search_scope.go":                             "6544e86b6e1dac160fc47a58b90a9d90547dcaddcf4eed0f0865dbe64da9e434",
	"internal/query/semanticsearch/semantic_search_scope_resolution.go":                  "9929111715f7bfa3979b7d5c7952ec5f3a2943fc0dc55750a21c409f7df52be8",
	"internal/query/semanticsearch/semantic_search_snapshot.go":                          "aff19c636c2a59bdb989dd0d7fc1e417dd02c814f6e0ccdb7a5c9c460be3a14a",
	"internal/query/semanticsearch/semantic_search_telemetry.go":                         "e4dc4e3d7af02a91ae12be72bb9c7eec821d3bfaa50d1703e6e5e43294e89ac8",
	"internal/query/semanticsearch/semantic_search_vector_ready_store.go":                "775cd82faa0c6455ff2ef08f3f9a8c6e1a6a7bdbc9ebca3a3a2b62d15e719471",
	"internal/query/serve_adapters_data.go":                                              "03dfc957eb9e1f78fbb47b007ce3fe245a78fef04f892eadc2480a2fb6195ed7",
	"internal/query/serve_router.go":                                                     "f6358eb2e4bae6f94b27522356f52562b3121389520594cd5f2dfa50904f02a6",
	"internal/searchembedruntime/config.go":                                              "9fcc168e51e11e5d6dd14ba1090b0811cb2dab6365615ccc5bf77218398d3dd5",
	"internal/storage/postgres/eshu_search_document.go":                                  "48917342f949e9a5537acb7b69db2a368c475132ede2259ce79c19b1104f082d",
	"internal/storage/postgres/eshu_search_vector_documents.go":                          "4e59cc62759a31ab0cd5cb01d2b1d2713ffb8ea03b61a445604f3e49c88c329b",
	"internal/storage/postgres/eshu_search_vector_metadata.go":                           "63b9f995c94e93fa32cf639770c6d47584f02e5d01cf09ae177464782afd86be",
	"internal/storage/postgres/eshu_search_vector_values.go":                             "2bf464585329dd7980777a349241b05d63482b71d39951f572879682a39023ec",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                      "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/003_fact_records.sql":                          "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/003b_eshu_search_index.sql":                    "93480acd3d21b8da7053982b8aa603fdc06f78a0734053a08f8920ae2fe2e1e4",
	"internal/storage/postgres/migrations/003c_eshu_search_vector_metadata.sql":          "c6e381bbd3757bfe24ea083472bba6412aaf39a46706497ebc531ae5848024f0",
	"internal/storage/postgres/migrations/003d_eshu_search_vector_values.sql":            "96879e760cb0075c0b5320f75d6bfaf0847082cc43da936e82cde2dbb2a4707e",
	"internal/storage/postgres/migrations/039a_partition_eshu_search_index_terms.sql":    "ddaa96f8cbf2c781ec2f384ccb6a79cae188a08dbc9958804d2a2877e1909a13",
	"internal/storage/postgres/migrations/040_search_vector_build_materialization.sql":   "bfb2a36f3798530110e2c37978c4f979c7302b4c4af4ba5fc41a00786b08cd93",
	"internal/storage/postgres/migrations/054_eshu_search_document_projection_state.sql": "1e209cf9517d6f52e854ae913f888008f0e488f1ee31e9a37e852a8ae8ad252d",
	"internal/storage/postgres/migrations/055_eshu_search_vector_scope_state.sql":        "c2644c353d61cf6db49cea42db5319f9d51877a57f667f47da2540a99f96da17",
	"internal/storage/postgres/search/index/store.go":                                    "ed466df0ce55976b1e2e133ce8ffa7def2a6192785dbccee7609f354fb2f377a",
}

func TestSemanticSearchUpstreamDigestsPinned(t *testing.T) {
	checkModuleVersion(t, "github.com/eshu-hq/eshu/go/coreserve", pinnedCoreServeVersion)
	parentDir := checkModuleVersion(t, "github.com/eshu-hq/eshu/go", pinnedParentVersion)

	// Guard against newly added non-test source files inside semanticsearch/.
	entries, err := os.ReadDir(filepath.Join(parentDir, "internal/query/semanticsearch"))
	if err != nil {
		t.Fatalf("ReadDir semanticsearch: %v", err)
	}
	var nonTestGo []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			rel := filepath.ToSlash(filepath.Join("internal/query/semanticsearch", name))
			nonTestGo = append(nonTestGo, rel)
			if _, ok := pinnedUpstreamDigests[rel]; !ok {
				t.Fatalf("new upstream semanticsearch file %s is not in pinnedUpstreamDigests; re-census Grants()", rel)
			}
		}
	}
	sort.Strings(nonTestGo)
	if len(nonTestGo) == 0 {
		t.Fatalf("no semanticsearch non-test files found")
	}

	for rel, want := range pinnedUpstreamDigests {
		raw, err := os.ReadFile(filepath.Join(parentDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		sum := sha256.Sum256(raw)
		got := hex.EncodeToString(sum[:])
		if got != want {
			t.Fatalf("upstream %s digest changed (%q != %q); re-census searchread.Grants()", rel, got, want)
		}
	}
}

func checkModuleVersion(t *testing.T, modPath, wantVersion string) string {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "-json", modPath).Output()
	if err != nil {
		t.Fatalf("go list -m %s: %v", modPath, err)
	}
	var mod struct {
		Version string
		Dir     string
	}
	if err := json.Unmarshal(out, &mod); err != nil {
		t.Fatalf("decode go list output for %s: %v", modPath, err)
	}
	if mod.Version != wantVersion {
		t.Fatalf("%s version = %s; want %s (re-census searchread before bumping)", modPath, mod.Version, wantVersion)
	}
	if mod.Dir == "" {
		t.Fatalf("%s Dir is empty", modPath)
	}
	return mod.Dir
}

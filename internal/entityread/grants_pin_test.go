// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entityread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, all 35 core files the Grants
// census rests on at github.com/eshu-hq/eshu/go
// v0.0.0-20261209170812-5bbb7e7a89bd (coreserve v0.9.14). Any edit to a
// pinned file or any module bump fails this test until the census is
// retaken.
var pinnedCensusSources = map[string]string{
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                                 "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/004_content_store.sql":                                    "236862da7ff45760fad77bd97d7bb82d323f0f3509e52032def81da77476b1cc",
	"internal/storage/postgres/migrations/057_content_substring_index_state.sql":                    "f0d10012b0bd3f727fe3a3af20cc58866dac6b22337ca0f43d85f6e2bd25d642",
	"internal/storage/postgres/migrations/135_content_files_relative_path_trgm_index_lifecycle.sql": "c98cc20840bda7de6df8b7745b1f2ce93a8323469265c6b51043dd7764f8c268",
	"internal/query/serve_router.go":                                                                "f07fe7c4e6376e5114a95c8ffe7e7b3a53308077a82dcbd65c7b1f464c16ce57",
	"internal/content/artifacts/statements.go":                                                      "2b64a3c43e4e19fb4663ac593bec2ca8d23fd2d8fde534106fa25f7322371762",
	"internal/query/querycontract/ports.go":                                                         "ca812c10f66aaad4ed0727002e5d7c32e57065bc92f06013cc3409cd3f2a9e3e",
	"internal/query/querycontract/content.go":                                                       "5907a2887193a85fdfd9a2861a931037de443e7fad7c0ed1f83f4e875b64b971",
	"internal/query/querycontract/content_relationships_port.go":                                    "45147c2c08559f0c72cd66154a0f4d71fd73413c95d0d0b4a6857ae2ed5a88f2",
	"internal/query/querycontract/entity/name_search.go":                                            "2159dad28b82d78f84011bd7338dcb942383fcacc3abb26c90d86148a2aca4f3",
	"internal/query/entity/handler.go":                                                              "0758d13980435fa3ee064f963d92771a315147c381273faa76a56e37efedb290",
	"internal/query/entity/context_handler.go":                                                      "6a077d93e523cb0c6d6cc97f3cf4126e15dab4ca3a98deedb4cb67fa5ef77c17",
	"internal/query/entity/context_anchor_neo4j.go":                                                 "125ebdc10c99df6cf145c8cc0b1873c62b1bf309190ea243688f7504984b2555",
	"internal/query/entity/context_content.go":                                                      "345c181cc8857dd448906c803937f9e78f153b5ff3035980a38b32dd0493adc4",
	"internal/query/entity/content_types.go":                                                        "290395b05e535465e41be5b45f15b87a94f53dca9397328dd3ca9804680accd8",
	"internal/query/entity/metadata.go":                                                             "c47a54c8510243b9e68bea911a44d63da4cd5c265fc6f2ac64b99052a4e0e6fb",
	"internal/query/entity/resolve_cloud_resource.go":                                               "e937642ad277856d4e9e2562d90d170d18b4440793ecc452a2aa5ccd363e33df",
	"internal/query/entity/resolve_namefirst.go":                                                    "7ca67885ae8740bdaef81873dc7931895405657593d03f4b9a38d75bbb9e5a41",
	"internal/query/entity/resolve_workload.go":                                                     "1579309750e0c8d7de266f80452c1ad389be5ebe79fed6890fb71d0952167d56",
	"internal/query/entity/resolve_workload_query.go":                                               "5df3d1062ad29785cce1ee467910f8fb7eaa2dc1809e571a5e42f3ae0e5302e1",
	"internal/query/entity/content/fallback/builder.go":                                             "948bb9f2ca9d5ea57da1c828acad0855a8f324f14cdb4b0c60a167654ddea521",
	"internal/query/entity/content/fallback/content.go":                                             "0b9be72c063ab72c85f7ed09b238383c0021e3a9d014b94f3fa81daca237edee",
	"internal/query/entity/content/fallback/content_cloudformation.go":                              "cd880440f37f7edc7be3350b45d8b836295e991693d25fc3345ca4a61ee143ee",
	"internal/query/entity/content/fallback/content_k8s.go":                                         "6ce866e5b0648e0d8a9d96d5af5f9c689b944e9876d83d16733bb340ac0c383d",
	"internal/query/entity/content/fallback/content_rust.go":                                        "e5bcb2c7c2c62157ad43edaaaa75d760b25fa9bd1a8a13f75c7b26a3f5c420b0",
	"internal/query/selector/entity_repo_identity.go":                                               "7d2180424e4ffed9a497ed26d6b9973415cb9464e70b6e3c9088525884d3ad81",
	"internal/query/selector/selector.go":                                                           "e4030c13af1294670a1502bf9efe91d7ff2f7821fd094fde50188a5272d29371",
	"internal/query/content_reader.go":                                                              "1dfff89fb09658d366664c5a020156ea017483544445578cb6a717d9d0fa3d73",
	"internal/query/content_reader_by_type.go":                                                      "7eab2154975a0ae6e5ee6df868ad04d6bd97d6473c2eaf0f23d0faba0c6e0626",
	"internal/query/content_reader_entities_by_ids.go":                                              "5ea4fb133dc6d17c4a2d155b11c5aaeae606c5644f03f958717c48e27f6c7634",
	"internal/query/content_reader_entity.go":                                                       "c244c9eae69b72e661b0dd272f6ea91ab7ce6da330d90f2f9922067eef4de102",
	"internal/query/content_reader_entity_names.go":                                                 "dd79b072d05fc63308919a96a39fcb9b32174cfca578fd77a237e5cfeab89a3e",
	"internal/query/content_reader_names.go":                                                        "1ea89539afa3139deb99d381b68304f20982b03f61fe796a8e0c087ff07b38cc",
	"internal/query/content_reader_repository_catalog.go":                                           "062ac9473ac4722390ea660761e277afcae40e334f5ddb011f943e56fa4b0dfb",
	"internal/query/elixir_semantic_types.go":                                                       "7b038af68a111410cb2150ff386dfa3a5e4e59c6c55f6b0ec787ff9f60d03ded",
}

const (
	pinnedParentVersion    = "v0.0.0-20261209170812-5bbb7e7a89bd"
	pinnedCoreserveVersion = "v0.9.14"
)

func TestPinnedCensusSource(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 35 {
		t.Fatalf("pinnedCensusSources has %d files, want 35", len(pinnedCensusSources))
	}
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

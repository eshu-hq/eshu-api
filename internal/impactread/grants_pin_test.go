// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impactread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, the 17 core files the Grants
// census and the lane's execution rest on (one map entry per file)
// at the linked parent module (github.com/eshu-hq/eshu/go
// v0.0.0-20261202023614-8b87ff529ab3, coreserve v0.6.2): the store
// SQL the census was taken from — the nine ContentReader impact
// legs with their shared filter builders and the parallel topic
// reader, the ECS task store, and both live pod-template store
// files — plus the execution-deciding files around it: the serve
// wiring that builds those stores from CoreServeDeps.DB
// (serve_router.go) and the two migrations defining the content
// tables and the substring-index state table the topic read's
// readiness function reads. coreserve exports no impact-read
// manifest, so the dest manifest rests on having read exactly this
// code; any edit to a pinned file, a comment included, needs a
// reviewed re-census of grants.go and a re-pin of this file — the
// supplyread vocabulary-pin approach. The live proof (the L5-head
// integration's live lane) is the second guard: it serves every
// PG-legged route as a role holding only Grants.
var pinnedCensusSources = map[string]string{
	"internal/query/content_reader.go":                                           "ba470147f8ba3a15e2470afebfc998bc1dfc3ccb907f7f9d648c876dd8e67d87",
	"internal/query/content_reader_by_type.go":                                   "7eab2154975a0ae6e5ee6df868ad04d6bd97d6473c2eaf0f23d0faba0c6e0626",
	"internal/query/content_reader_code_topic.go":                                "8b7fa655a038c748bbdbe00e76e9e9547b7b58345c7630053bb5158a85610bd5",
	"internal/query/content_reader_entities_by_ids.go":                           "5ea4fb133dc6d17c4a2d155b11c5aaeae606c5644f03f958717c48e27f6c7634",
	"internal/query/content_reader_entities_by_paths.go":                         "5ee0539f0e042935dcab046c59a38eb843e8e1150be5dbe83f4ab7940d1e658e",
	"internal/query/content_reader_entity.go":                                    "c244c9eae69b72e661b0dd272f6ea91ab7ce6da330d90f2f9922067eef4de102",
	"internal/query/content_reader_k8s_select_candidates.go":                     "689d032609d60d1e994eb5f719840dca65c5ace01f42c78eeb891053e1f6db80",
	"internal/query/content_reader_names.go":                                     "1ea89539afa3139deb99d381b68304f20982b03f61fe796a8e0c087ff07b38cc",
	"internal/query/content_reader_search_page.go":                               "2ca3b131e5bb05fe1ebbe3ed27ef3ffa45855a92ec557290fc77433d68439c66",
	"internal/query/codetopicparallel/reader.go":                                 "0ed9645932e5b1b34e471a47689cd8548652ad04432c09ac080864c9670e644a",
	"internal/query/elixir_semantic_types.go":                                    "7b038af68a111410cb2150ff386dfa3a5e4e59c6c55f6b0ec787ff9f60d03ded",
	"internal/query/impact/deployment/ecs_task_store.go":                         "22da811ae51c0ef977e861296bd565c40a51716e9cbbd87e6724b26e46ae10e8",
	"internal/query/impact/deployment/live_evidence_store.go":                    "f10baaac30cb8e50b6a88e13f08371f102270303cd185ba2e12e2139a6f3685a",
	"internal/query/impact/deployment/live_evidence_store_declared.go":           "dd8a3bc13037118d5346b5046062e243a240399c6246b07bd8a7e58d7ca59bd0",
	"internal/query/serve_router.go":                                             "fbeac7dcfe65edddc9a35e5f7c61e1f6a56aeb3df3abafd1094b941769b2147c",
	"internal/storage/postgres/migrations/004_content_store.sql":                 "236862da7ff45760fad77bd97d7bb82d323f0f3509e52032def81da77476b1cc",
	"internal/storage/postgres/migrations/057_content_substring_index_state.sql": "f0d10012b0bd3f727fe3a3af20cc58866dac6b22337ca0f43d85f6e2bd25d642",
}

// TestPinnedCensusSource fails when the linked core module's impact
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

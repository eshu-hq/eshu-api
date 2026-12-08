// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// The semantic evidence routes (#274 GET /api/v0/semantic/code-hints,
// #275 GET /api/v0/semantic/documentation-observations; census
// docs/decisions/semantic-census.md) reuse the findings reader pool via
// b.findingsReader.source() with +0 grants and +0 poolbudget terms.
//
// Their store queries (ContentReader.SemanticEvidence in
// internal/query/semantic_evidence*.go) share the active-scope and
// generation-binding helpers in internal/query/documentation*.go and
// touch a strict subset of DocumentationGrants():
//
//   - fact_records: 8 cols (fact_id, fact_kind, generation_id,
//     is_tombstone, observed_at, payload, scope_id, source_system)
//   - ingestion_scopes: 4 cols (active_generation_id, scope_id, status;
//     plus payload on scoped-token empty-state fallback)
//   - scope_generations: 3 cols (generation_id, scope_id, status)
//
// Every consulted upstream file is SHA-256 pinned below so any change
// in the linked core version invalidates this test for re-census.

var semanticConsultedFiles = map[string]string{
	"internal/query/semantic_evidence.go":                                                              "66d3583f8e9840dccac46698964ec0167d5121859078d2ca2657b7c2bca56125",
	"internal/query/semantic_evidence_read_admission.go":                                               "c5f4560e5ad2e283f7f59f9ee4f050d821f41f98fc963dd84bac19b103dd700e",
	"internal/query/semantic_evidence_read_model.go":                                                   "f0886e09c82391b800a81104f0d415b9a6e277a6959072afc5826fae656a4844",
	"internal/query/documentation.go":                                                                  "af429e040826ab69dc34e4c32ce899f937e50fa6c12d78837d96b33bf0ed445b",
	"internal/query/documentation_authz.go":                                                            "83e2aab448d5eec4804c0a2bd5d763f3327dab854f1f4bf820927a5d7ab2f591",
	"internal/query/documentation_facts.go":                                                            "9d0981ca47cb1d4811bf0621021ca08e05f4a621b20cf5db89759e8730a5fef3",
	"internal/query/documentation_payload_helpers.go":                                                  "e9608dbad888f368f2269cb54e8dbd8b21b9c44574c3c9f9d03e17bf4ca98a22",
	"internal/query/documentation_read_model.go":                                                       "c1fc0841156c972dd2c4f31c526cd48a4cfee577a9a71c8e7ff77e6baa63d006",
	"internal/query/documentation_target_read_model.go":                                                "e9fcc33196cdccec5419c7a915c3d255327c143b8c3e83857508b612eff4ce21",
	"internal/query/content_reader.go":                                                                 "e49e61d73e4edc699e35758583a01beb54d6950af8e370554cfea372dd08fc76",
	"internal/query/serve_router.go":                                                                   "1b7a0e5f00150a6f625f4f8da57b7e20683b8be65216560c5876d19fadcdd8b8",
	"internal/query/source_acl_state.go":                                                               "e3fa0d94a8908d41bea8a59d9854025801d13a54b3739885e2d9c1e55728cf3b",
	"internal/query/source_acl_disclosure.go":                                                          "28d9e6bb10cbc8d83b7e5784a97bd6895b92dd192b2bb2541b4bd2bde05f5d1e",
	"internal/storage/postgres/adapters.go":                                                            "fc02d43b41c8442b97f19faacae0d96ad7d4adb4028dfbf03b1522d8711ab4b6",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                                    "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":                                   "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                                        "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/124_fact_records_documentation_semantic_target_refs_idx.sql": "78b76f88b0983ae492bb4a75c34a3db3081611a0147a6d8e5abdeae03a98b0c0",
	"internal/storage/postgres/migrations/131_fact_records_semantic_code_hint_order_idx.sql":           "22139251d3ed5043f67470c3e02a33372a715be0e42c69039342216cfddbe6b4",
}

var semanticRequiredGrants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"fact_id", "fact_kind", "generation_id", "is_tombstone",
			"observed_at", "payload", "scope_id", "source_system",
		},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "payload", "scope_id", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "scope_id", "status"},
	},
}

func TestSemanticEvidencePin(t *testing.T) {
	t.Parallel()
	dir := linkedCoreModule(t)

	rels := make([]string, 0, len(semanticConsultedFiles))
	for rel := range semanticConsultedFiles {
		rels = append(rels, rel)
	}
	sort.Strings(rels)

	for _, rel := range rels {
		raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read pinned upstream %s: %v", rel, err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != semanticConsultedFiles[rel] {
			t.Errorf("%s digest changed:\n got  %s\n want %s\n(re-run semantic census before bumping)", rel, got, semanticConsultedFiles[rel])
		}
	}

	entries, err := os.ReadDir(filepath.Join(dir, "internal", "query"))
	if err != nil {
		t.Fatalf("read internal/query dir: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "semantic_evidence") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		rel := "internal/query/" + name
		if _, ok := semanticConsultedFiles[rel]; !ok {
			t.Errorf("unpinned semantic evidence query file %s introduced in linked core; re-run semantic census", rel)
		}
	}
}

func TestSemanticGrantsSubsetOfDocumentationGrants(t *testing.T) {
	t.Parallel()
	docUnion := DocumentationGrants()
	fullUnion := Grants()

	for _, req := range semanticRequiredGrants {
		if !coveredBy(req, docUnion) {
			t.Errorf("semantic census grant %+v is not covered by DocumentationGrants()", req)
		}
		if !coveredBy(req, fullUnion) {
			t.Errorf("semantic census grant %+v is not covered by Grants()", req)
		}
	}

	families := familyManifests()
	wantFamilies := []string{"secrets-iam", "documentation", "iac"}
	if len(families) != len(wantFamilies) {
		t.Fatalf("familyManifests() len = %d, want %d (+0 grant delta rule)", len(families), len(wantFamilies))
	}
	for i, want := range wantFamilies {
		if families[i].name != want {
			t.Errorf("familyManifests()[%d].name = %q, want %q", i, families[i].name, want)
		}
	}
}

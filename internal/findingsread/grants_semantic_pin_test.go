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
	"internal/query/semantic_evidence.go":                                                              "57baa20f6fbf43a36d14a4c979bc3f63affe10aaf7f64cee766febd08cdd8d42",
	"internal/query/semantic_evidence_read_admission.go":                                               "c5f4560e5ad2e283f7f59f9ee4f050d821f41f98fc963dd84bac19b103dd700e",
	"internal/query/semantic_evidence_read_model.go":                                                   "f0886e09c82391b800a81104f0d415b9a6e277a6959072afc5826fae656a4844",
	"internal/query/documentation.go":                                                                  "0a4d18ac0d20ac4db6f98b7bcd1dcbae3f8bb8977610ce62bab6e30ac88608d4",
	"internal/query/documentation_authz.go":                                                            "83e2aab448d5eec4804c0a2bd5d763f3327dab854f1f4bf820927a5d7ab2f591",
	"internal/query/documentation_facts.go":                                                            "3f2522d4d9a11c6187dd9ac7ff0f8baef2238a8bfcdeaa80a5e3e2135c304f15",
	"internal/query/documentation_payload_helpers.go":                                                  "23aef2151c606ede75c9a501263696d78815d1571c7405dfa3cc1d2612009c9d",
	"internal/query/documentation_read_model.go":                                                       "f3b0fc13b03736fc970d7b5f763fc09a551c88de9379f226f9b0ffc407d5cef7",
	"internal/query/documentation_target_read_model.go":                                                "94741f419806ed5442b311432e8042e2fb6ae27d6e0b06a6c3c7530f1712d2c6",
	"internal/query/content_reader.go":                                                                 "598b571bc1a060808203ce77e9607d0e6e0207b5aa34855dd5f324a6d139a89f",
	"internal/query/serve_router.go":                                                                   "3d32cebe7966fc1a7718306681e6bbef42cf806642fd201a0ff313a7c1e50ca3",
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

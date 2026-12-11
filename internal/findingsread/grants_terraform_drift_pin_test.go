// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu/go/coreserve"
)

// pinnedTerraformDriftSources records the SHA-256 digests of every
// upstream Go and SQL file consulted to derive the read-privilege
// census for POST /api/v0/terraform/config-state-drift/findings
// (eshu-hq/eshu-api#444).
//
// An upstream edit changes one of these digests and fails this test,
// forcing re-inspection of SQL statements, handler read admission, and
// grants before bumped coreserve versions ship.
var pinnedTerraformDriftSources = map[string]string{
	"internal/query/terraform/drift/capability.go":                       "869831ea9ccef5709ca96ea1e0fe2dbbcf63759de0d22bf93832401eca093a28",
	"internal/query/terraform/drift/config_state_evidence_access.go":     "6dab36d8c7e77c01748a2a9fec4662e1560482581a12784b7edb4ec0d93e6b84",
	"internal/query/terraform/drift/doc.go":                              "5da4e85190f19de29068eb1b85b673e569e738e0f1d27ca76adf364affe0d843",
	"internal/query/terraform/drift/handler.go":                          "6fedeaafee74b36305e99064c7a30afae15f91a726ca9523e86fb71302de64de",
	"internal/query/terraform/drift/handler_tracing.go":                  "12f7fc6060a6174ad681ea3d70a8d0a1e50dd93eb6d01298b6db515df68faf0e",
	"internal/query/terraform/drift/read_admission.go":                   "44e8e4c558435ca9c5b1c952241b4820a81183ef3a54aac64bfba82a685d81c1",
	"internal/query/terraform/drift/read_store.go":                       "0478b30fab1714123ef24e941fe47f7f1ba2095e2835531eaf8717cb3e221c77",
	"internal/storage/postgres/terraform_config_state_drift_findings.go": "adb6c35df1e7d29b73f34a32176bad01ecf9f0779f753dd75bcb832b449622ad",
	"internal/query/terraform_drift_alias.go":                            "75c8a56b66b7fe5fe37c5f4cbce7518fe484be1902145b57b8e26ae5df0c69d1",
	"internal/query/serve_router.go":                                     "8a168f0aecea65d61f99ca5c9bbb495bd8977618411ed77513ed445d5e63e0f3",
	"internal/storage/postgres/instrumented.go":                          "430ea6b32c3b0424931255f5213c52e97b8e848b6ba7e29b420e6a58811a6fa5",
	"internal/storage/postgres/adapters.go":                              "fc02d43b41c8442b97f19faacae0d96ad7d4adb4028dfbf03b1522d8711ab4b6",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":      "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/003_fact_records.sql":          "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
}

const pinnedTerraformDriftDir = "internal/query/terraform/drift"

func TestPinnedTerraformDriftSources(t *testing.T) {
	t.Parallel()

	modRoot := linkedCoreModule(t)

	for rel, want := range pinnedTerraformDriftSources {
		raw, err := os.ReadFile(filepath.Join(modRoot, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read upstream %s: %v", rel, err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Fatalf("upstream %s digest = %s, want %s — re-audit Terraform drift census and grant subset", rel, got, want)
		}
	}

	err := filepath.WalkDir(filepath.Join(modRoot, filepath.FromSlash(pinnedTerraformDriftDir)), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(modRoot, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if _, ok := pinnedTerraformDriftSources[rel]; !ok {
			t.Errorf("upstream file %s added to %s without digest pin — audit SQL/DB usage", rel, pinnedTerraformDriftDir)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", pinnedTerraformDriftDir, err)
	}
}

func TestTerraformDriftGrantsSubsetOfIaCGrants(t *testing.T) {
	t.Parallel()

	need := []coreserve.AdminMutationGrant{
		{
			Kind:      coreserve.AdminMutationObjectSchema,
			Schema:    "public",
			Privilege: coreserve.AdminMutationPrivilegeUsage,
		},
		{
			Kind:      coreserve.AdminMutationObjectTable,
			Schema:    "public",
			Table:     "fact_records",
			Privilege: coreserve.AdminMutationPrivilegeSelect,
			Columns: []string{
				"fact_id",
				"fact_kind",
				"generation_id",
				"is_tombstone",
				"observed_at",
				"payload",
				"scope_id",
				"source_system",
			},
		},
		{
			Kind:      coreserve.AdminMutationObjectTable,
			Schema:    "public",
			Table:     "ingestion_scopes",
			Privilege: coreserve.AdminMutationPrivilegeSelect,
			Columns: []string{
				"active_generation_id",
				"scope_id",
			},
		},
	}

	iac := IaCGrants()
	union := Grants()
	for _, row := range need {
		if !coveredBy(row, iac) {
			t.Errorf("terraform drift grant %+v is not covered by IaCGrants()", row)
		}
		if !coveredBy(row, union) {
			t.Errorf("terraform drift grant %+v is not covered by Grants()", row)
		}
	}
}

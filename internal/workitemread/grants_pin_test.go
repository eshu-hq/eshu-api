// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workitemread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	pinnedParentMod     = "github.com/eshu-hq/eshu/go"
	pinnedParentVersion = "v0.0.0-20261216050314-41a6b4128aeb"
	pinnedCoreServeMod  = "github.com/eshu-hq/eshu/go/coreserve"
	pinnedCoreServeVer  = "v0.9.22"
)

func TestGrants_CoreWorkItemFilesPinned(t *testing.T) {
	t.Parallel()

	parentDir := goListMod(t, pinnedParentMod, pinnedParentVersion)
	_ = goListMod(t, pinnedCoreServeMod, pinnedCoreServeVer)

	pins := map[string]string{
		"internal/query/workitem/capability.go":                                                     "481c4c1ce746ab1a70b9568452046437449a38af549027287239a597eb5a795e",
		"internal/query/workitem/doc.go":                                                            "b6c3099e08b570d0a866d698141c8c11bc95e47cba191db968ad15c4b9720925",
		"internal/query/workitem/evidence.go":                                                       "f5923212f3a09ebb4d7fd1ea67d16253fb2eb1037287f75eb298b634e0245ec9",
		"internal/query/workitem/evidence_read_admission.go":                                        "743851d6820aaba27c58bd9e4268a309d2de3c2be6fd9cb87cf917b61564a77a",
		"internal/query/workitem/handler.go":                                                        "474a376c7250af1e1ebeea4f40fd0ced9ef8fc78984f601f12d552b6a265c384",
		"internal/query/workitem/handler_tracing.go":                                                "3cfbec8bffeeb0e03923ea3ddda1b3fc18b4ceb68c45862fcec651946eca40b1",
		"internal/query/workitem/page.go":                                                           "6777833139b1f5fbfe27214a6036bd148d57cc2242bbe85eabfbe876f82471de",
		"internal/query/workitem/read_kinds.go":                                                     "c46c6f097db0e130fc90f5c2c1d2afc4040356a154b7c86b75acde50d6fb2750",
		"internal/query/workitem/read_model.go":                                                     "203d70aef2959f4fa310454218adf49a4aa8a3981e8057103fad3d38075a8871",
		"internal/query/workitem/read_model_store.go":                                               "b0f9c73047be12126681c587f63db0b7cc6e72fabc534a1e67fdfb13a6dd395c",
		"internal/query/workitem/scope.go":                                                          "e62b861c8cd754b85c12f8e6ca4b3ea16175a0f7e63a489a7bde3fe28d45b13c",
		"internal/query/workitem/sql.go":                                                            "32ee1f12f18975d99543e3856c8c845e4280fa0a9edd0927e48aba6de9938326",
		"internal/query/workitem/state.go":                                                          "6be045b936c2522236edc8256f2fb3a99ce88d28f6c57c6d4ec7dc015592a6c1",
		"internal/query/workitem/store.go":                                                          "0fd4ddc318650e63a90c360792226b3b05b81544ba4869f58b663c1bc10d60fb",
		"internal/query/serve_router.go":                                                            "d82e853f17dd173327c9dd0774edca56d27563ecdcc3e3b899c521cd29226487",
		"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                             "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
		"internal/storage/postgres/migrations/002_scope_generations.sql":                            "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
		"internal/storage/postgres/migrations/003_fact_records.sql":                                 "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
		"internal/storage/postgres/migrations/501_goal5_work_items_and_vault_inventory_current.sql": "6aea1e8c3887026e1fac6d3b758d11969678c28761e6b29f1343a6f027eba339",
	}
	for rel, want := range pins {
		raw, err := os.ReadFile(filepath.Join(parentDir, rel))
		if err != nil {
			t.Fatalf("read pinned upstream %s: %v", rel, err)
		}
		sum := sha256.Sum256(raw)
		got := hex.EncodeToString(sum[:])
		if got != want {
			t.Fatalf("upstream %s sha256 = %s, want %s (re-census workitemread Grants and update pin)", rel, got, want)
		}
	}
}

func goListMod(t *testing.T, mod, wantVer string) string {
	t.Helper()
	cmd := exec.Command("go", "list", "-mod=readonly", "-m", "-f", "{{.Version}}\t{{.Dir}}", mod)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -m %s: %v\n%s", mod, err, out)
	}
	parts := strings.SplitN(strings.TrimSpace(string(out)), "\t", 2)
	if len(parts) != 2 || parts[0] != wantVer || parts[1] == "" {
		t.Fatalf("module %s = %q, want version %s and non-empty dir", mod, strings.TrimSpace(string(out)), wantVer)
	}
	return parts[1]
}

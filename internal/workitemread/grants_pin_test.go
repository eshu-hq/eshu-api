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
	pinnedParentVersion = "v0.0.0-20261210225027-ca144f438a77"
	pinnedCoreServeMod  = "github.com/eshu-hq/eshu/go/coreserve"
	pinnedCoreServeVer  = "v0.9.19"
)

func TestGrants_CoreWorkItemFilesPinned(t *testing.T) {
	t.Parallel()

	parentDir := goListMod(t, pinnedParentMod, pinnedParentVersion)
	_ = goListMod(t, pinnedCoreServeMod, pinnedCoreServeVer)

	pins := map[string]string{
		"internal/query/workitem/handler.go":                             "2ca16963c7327ab1ff377bc7acec8c0079a06f5c656951080ee657ce0f914056",
		"internal/query/workitem/sql.go":                                 "32ee1f12f18975d99543e3856c8c845e4280fa0a9edd0927e48aba6de9938326",
		"internal/query/workitem/store.go":                               "0fd4ddc318650e63a90c360792226b3b05b81544ba4869f58b663c1bc10d60fb",
		"internal/query/workitem/evidence.go":                            "f5923212f3a09ebb4d7fd1ea67d16253fb2eb1037287f75eb298b634e0245ec9",
		"internal/query/workitem/scope.go":                               "49e63982f5111b47910ce9e7df9f76468279ed1cbe54469c4b88f047cefa30c3",
		"internal/query/workitem/page.go":                                "6777833139b1f5fbfe27214a6036bd148d57cc2242bbe85eabfbe876f82471de",
		"internal/query/workitem/read_kinds.go":                          "c46c6f097db0e130fc90f5c2c1d2afc4040356a154b7c86b75acde50d6fb2750",
		"internal/query/workitem/state.go":                               "6be045b936c2522236edc8256f2fb3a99ce88d28f6c57c6d4ec7dc015592a6c1",
		"internal/query/workitem/capability.go":                          "632e1c2ad22271b3e108cc1fd44d44200023b09f2d32943bcbeb195708232370",
		"internal/query/workitem/evidence_read_admission.go":             "743851d6820aaba27c58bd9e4268a309d2de3c2be6fd9cb87cf917b61564a77a",
		"internal/query/serve_router.go":                                 "f6358eb2e4bae6f94b27522356f52562b3121389520594cd5f2dfa50904f02a6",
		"internal/storage/postgres/migrations/001_ingestion_scopes.sql":  "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
		"internal/storage/postgres/migrations/002_scope_generations.sql": "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
		"internal/storage/postgres/migrations/003_fact_records.sql":      "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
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

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicecatalogread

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
	pinnedParentVersion = "v0.0.0-20261218041126-27b073820a7e"
	pinnedCoreServeMod  = "github.com/eshu-hq/eshu/go/coreserve"
	pinnedCoreServeVer  = "v0.9.22"
)

func TestGrants_CoreServiceCatalogFilesPinned(t *testing.T) {
	t.Parallel()

	parentDir := goListMod(t, pinnedParentMod, pinnedParentVersion)
	_ = goListMod(t, pinnedCoreServeMod, pinnedCoreServeVer)

	pins := map[string]string{
		"internal/query/service/catalog.go":                              "e24d32aa48e09a28cba34d0b26f85b982945c349cdd130367e863a1b96e3d85d",
		"internal/query/service/catalog_correlations.go":                 "36358f0c482cf28af6cb836c7e0cb4a3957b30283cbdba3839007efa925f17cc",
		"internal/query/service/catalog_evidence_summary.go":             "954407ff23f976c2ab071398ac9463e982c89045e54f84571b88f1669af0bf1f",
		"internal/query/service/catalog_correlation_read_admission.go":   "b9bc3682a2d396593fc5d6075f038c402ed778f97f292206411303ad37145a0e",
		"internal/query/content_reader_repository_catalog.go":            "fb0e26b878a95f247b8574344b5d8bb7f0558d58b63942bb268054161a67ac4e",
		"internal/query/selector/selector.go":                            "e4030c13af1294670a1502bf9efe91d7ff2f7821fd094fde50188a5272d29371",
		"internal/query/serve_router.go":                                 "d82e853f17dd173327c9dd0774edca56d27563ecdcc3e3b899c521cd29226487",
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
			t.Fatalf("upstream %s sha256 = %s, want %s (re-census servicecatalogread Grants and update pin)", rel, got, want)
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

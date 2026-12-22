// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedSecretsIAMSources pins, by sha256, the 19 core files the
// secrets/IAM grant census rests on at the linked parent module
// (docs/decisions/secrets-iam-census.md "Digest pin set"): every
// non-test Go file of internal/query/secrets (the handlers, the
// leg dispatch, and the store SQL), the serve wiring that builds
// the stores from CoreServeDeps.DB (serve_router.go), the read
// store adapter that passes each statement straight to
// *sql.DB.QueryContext (adapters.go), and the four migrations
// defining the censused tables. coreserve exports no secrets/IAM
// read manifest, so grants_secretsiam.go rests on having read
// exactly this code; any edit to a pinned file, a comment
// included, needs a reviewed re-census and a re-pin here. The live
// proof (cmd/eshu-api TestFindingsReaderLive) is the second guard.
var pinnedSecretsIAMSources = map[string]string{
	"internal/query/secrets/access_paths.go":                                                    "b8ddce82e13311732ebc64939d69b66203177f3d1949bbf9d17847e5bb94107c",
	"internal/query/secrets/authz.go":                                                           "20c18a52e03e2b913b6fe2da5659358ed8b747c0c5ff1f476457215d57b96044",
	"internal/query/secrets/doc.go":                                                             "f336e5bb1d170c1fb506a0bd1002ee7e6ddac5cf247cd74fa4a8bba0f4fc686c",
	"internal/query/secrets/grant_posture.go":                                                   "58ba6913cdc6b7bffdb42826813397c490e36b2c6e862a3083241b8ee8e7789f",
	"internal/query/secrets/handler.go":                                                         "e39e02b434ff876ad4908a57b2f4ce452ee36bf605ea4d9d104ea7be3ed06f4c",
	"internal/query/secrets/handler_tracing.go":                                                 "fc655390d036dc0ca5bb494d128c07923fd63e68fd5476e69a95f5a516cc2595",
	"internal/query/secrets/posture_handlers.go":                                                "3ad005485b67653ec8c03ea05d8103d52d390e06ef2c00c6b79d0312a9376acb",
	"internal/query/secrets/posture_stores.go":                                                  "3915e66984400b7714ed5dd25c1216891ce3ab0982d125aac038f4ee6e449a6a",
	"internal/query/secrets/read_admission.go":                                                  "d855e842e0ff3f710ae4f6e19b60f4aa058b25e2412fbb5644c4daaf19e6f897",
	"internal/query/secrets/summary.go":                                                         "4879c3fde8bf325c4a5c6be3ae232d3b3bb9d1173e719f3ea8260e4b0cb08b0f",
	"internal/query/secrets/trust_chain.go":                                                     "11c8b594516e5aa319aa5e40440072cf096164adb708077221366af84c67a389",
	"internal/query/secrets/vault_inventory.go":                                                 "cc9cf502b65fb9d73fbd06a4c94bc3a701e66fd336af455d1bf3ea7a94bb98af",
	"internal/query/secrets/vault_inventory_store.go":                                           "7633450d9803c3bb024ccd441ae7befa337ffaa9665265607dd643574df6db87",
	"internal/query/serve_router.go":                                                            "35f56446b70861f9f02502dd76d579db4198bb60dc26493b8a8484a8966b8d31",
	"internal/storage/postgres/adapters.go":                                                     "fc02d43b41c8442b97f19faacae0d96ad7d4adb4028dfbf03b1522d8711ab4b6",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                             "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":                            "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                                 "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/501_goal5_work_items_and_vault_inventory_current.sql": "6aea1e8c3887026e1fac6d3b758d11969678c28761e6b29f1343a6f027eba339",
}

// pinnedSecretsIAMDir is the handler package the census pins whole:
// a new non-test file there could add a leg without touching any
// pinned file, so TestPinnedSecretsIAMSources also fails on any
// unpinned file in it.
const pinnedSecretsIAMDir = "internal/query/secrets"

// pinnedParentVersion and pinnedCoreserveVersion are the module
// versions the census was taken against. The digest loop alone
// cannot tell "same bytes at a new pin" from "the censused pin";
// the version assertions make every bump fail here by name, so
// re-pinning is always a reviewed census act.
const (
	pinnedParentVersion    = "v0.0.0-20261222012913-410c937a7830"
	pinnedCoreserveVersion = "v0.9.27"
)

// linkedCoreModule returns the linked core module directory after
// asserting both pinned versions.
func linkedCoreModule(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}} {{.Version}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	dir, version, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	if version != pinnedParentVersion {
		t.Fatalf("parent module = %s, pinned %s: re-census grants_secretsiam.go and re-pin this file", version, pinnedParentVersion)
	}
	out, err = exec.Command("go", "list", "-m", "-f", "{{.Version}}", "github.com/eshu-hq/eshu/go/coreserve").Output()
	if err != nil {
		t.Fatalf("locate the linked coreserve module: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != pinnedCoreserveVersion {
		t.Fatalf("coreserve = %s, pinned %s: re-census grants_secretsiam.go and re-pin this file", got, pinnedCoreserveVersion)
	}
	return dir
}

// TestPinnedSecretsIAMSources fails when the linked core module's
// secrets/IAM source differs from what the census read.
func TestPinnedSecretsIAMSources(t *testing.T) {
	dir := linkedCoreModule(t)
	for rel, want := range pinnedSecretsIAMSources {
		src, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		sum := sha256.Sum256(src)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s = %s, pinned %s: re-census grants_secretsiam.go against the new source", rel, got, want)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(pinnedSecretsIAMDir)))
	if err != nil {
		t.Fatalf("list %s: %v", pinnedSecretsIAMDir, err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if _, ok := pinnedSecretsIAMSources[pinnedSecretsIAMDir+"/"+name]; !ok {
			t.Errorf("%s/%s is not pinned: the census pins every non-test file of the handler package", pinnedSecretsIAMDir, name)
		}
	}
}

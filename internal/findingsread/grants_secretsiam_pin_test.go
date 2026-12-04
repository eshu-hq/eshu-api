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

// pinnedSecretsIAMSources pins, by sha256, the 15 core files the
// secrets/IAM grant census rests on at the linked parent module
// (docs/decisions/secrets-iam-census.md "Digest pin set"): every
// non-test Go file of internal/query/secrets (the handlers, the
// leg dispatch, and the store SQL), the serve wiring that builds
// the stores from CoreServeDeps.DB (serve_router.go), the read
// store adapter that passes each statement straight to
// *sql.DB.QueryContext (adapters.go), and the three migrations
// defining the censused tables. coreserve exports no secrets/IAM
// read manifest, so grants_secretsiam.go rests on having read
// exactly this code; any edit to a pinned file, a comment
// included, needs a reviewed re-census and a re-pin here. The live
// proof (cmd/eshu-api TestFindingsReaderLive) is the second guard.
var pinnedSecretsIAMSources = map[string]string{
	"internal/query/secrets/authz.go":                                "20c18a52e03e2b913b6fe2da5659358ed8b747c0c5ff1f476457215d57b96044",
	"internal/query/secrets/doc.go":                                  "2116310cb17826ae9b8300e1c47a023283a9193f205ba880720bc62e833e6c81",
	"internal/query/secrets/grant_posture.go":                        "58ba6913cdc6b7bffdb42826813397c490e36b2c6e862a3083241b8ee8e7789f",
	"internal/query/secrets/handler.go":                              "36fafb9e9470fb2295ad4e178592df53317fcf2dfcdf5872544d74a55f9b7d6b",
	"internal/query/secrets/handler_tracing.go":                      "1415d6eeb72dbe04a800a8c00dee9b1fbcddb6df3fd34b902bf13a9a8ca6bcd8",
	"internal/query/secrets/posture_handlers.go":                     "5c22311a6630bd93211d50e0ba6262f23019213fdd11612c1b761df3d3dcbe56",
	"internal/query/secrets/posture_stores.go":                       "57af805411730463cd3bfdaf11447310852c8037b484f579e03ef5a0ea91e099",
	"internal/query/secrets/read_admission.go":                       "d855e842e0ff3f710ae4f6e19b60f4aa058b25e2412fbb5644c4daaf19e6f897",
	"internal/query/secrets/summary.go":                              "5f753e165774f06fa397fa652f872fbe386549013bf3cc2129c0db644a6bf0b0",
	"internal/query/secrets/trust_chain.go":                          "90b59a79a6459724d27cf71fdcad13cd975fc12e9d9102cae85d92aec58841c1",
	"internal/query/serve_router.go":                                 "fbeac7dcfe65edddc9a35e5f7c61e1f6a56aeb3df3abafd1094b941769b2147c",
	"internal/storage/postgres/adapters.go":                          "fc02d43b41c8442b97f19faacae0d96ad7d4adb4028dfbf03b1522d8711ab4b6",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":  "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql": "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":      "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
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
	pinnedParentVersion    = "v0.0.0-20261203190035-6c4ebd579a0a"
	pinnedCoreserveVersion = "v0.8.1-0.20261204144425-8de5177c206d"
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

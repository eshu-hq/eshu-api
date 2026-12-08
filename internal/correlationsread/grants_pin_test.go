// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package correlationsread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, every core file the Grants
// census and the kubernetes (#244) and observability (#246) execution
// paths rest on at the linked parent module
// (github.com/eshu-hq/eshu/go v0.0.0-20261208055543-fe7412f880ed,
// coreserve v0.9.11 — both versions asserted in TestPinnedCensusSource):
// every non-test source of internal/query/kubernetes and
// internal/query/observability/coverage, the serve wiring
// (serve_router.go), the repository authz context filter
// (querycontract/repository_authz*.go), and the three migrations
// defining fact_records, ingestion_scopes, and scope_generations.
var pinnedCensusSources = map[string]string{
	"internal/query/kubernetes/capability.go":                             "0f27368f09b5243d1b36066c348be308b4df419d89e7b46af1875a5c0e609464",
	"internal/query/kubernetes/correlation_read_admission.go":             "a2e9b8484efdd63b71fbc51b13ef7e277f30757258072ebab79ad7119d80a524",
	"internal/query/kubernetes/correlations.go":                           "c294beb373cef0cd2e8636fdede78648eff9c20c767a80e482a7e2b242eb7ab3",
	"internal/query/kubernetes/doc.go":                                    "eb7b1c3c6bc8a86b9c2fb15ce15083ec2e7263ae7f08d7f78a433dcca09f87c9",
	"internal/query/kubernetes/handler.go":                                "1e1e5c7880895ddbcf68d2cb820869e1aa8e296bdcd51e086d4fadf5c07c9c2d",
	"internal/query/kubernetes/handler_tracing.go":                        "e2837cae0e8ff8e9f4c502d0d823f19d97eff5918c65fba4e548bc6099646a80",
	"internal/query/kubernetes/runtime_workload_store.go":                 "d64e4837b4e82d0121730a982f259cba35cfe39393b8c5fc90dc6e6c1b61bef0",
	"internal/query/observability/coverage/capability.go":                 "fd09c302cce7ece4355d4e24d632d4939d8f0e2a0529733a2f8320c7bf957957",
	"internal/query/observability/coverage/correlation_read_admission.go": "00016459529c4f97eb268559216ec9ec1c628c148e29a3c537eab09cdb7a084e",
	"internal/query/observability/coverage/correlations.go":               "31f266f67d2b5fe176595a1018a7db9a735ee535e7f6a3849f2d27390fdebefe",
	"internal/query/observability/coverage/doc.go":                        "c533d38a049d6c862a0fed593d6d83f18247d221f47ffaf245513a549d9e13a7",
	"internal/query/observability/coverage/handler.go":                    "b2530d8b30dab868e0d2049ca8165085ab3ef5072ce7b66f2a9b4c2ae2b2385e",
	"internal/query/observability/coverage/handler_tracing.go":            "74367c100373482ba98fc1d113eed4a41d6a341d26b4331b553d09900c0a24b7",
	"internal/query/serve_router.go":                                      "3b0b1e20e831b931b3c9b09d73b65d6c0bcc6546099878bb3768c6326bb20f7a",
	"internal/query/querycontract/repository_authz.go":                    "550c587af0bd797bc10f995b8c4e06a43475c20e11c1fb4ba066697a93d0e338",
	"internal/query/querycontract/repository_authz_context.go":            "ab9716e1ff47db74d7a6584f736dac102bbd09763972ce0ac3d5fabedcc04354",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":       "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":      "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":           "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
}

const (
	pinnedParentVersion    = "v0.0.0-20261208055543-fe7412f880ed"
	pinnedCoreserveVersion = "v0.9.11"
)

func TestPinnedCensusSource(t *testing.T) {
	t.Parallel()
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
			t.Errorf("%s at %s = %s, pinned %s: re-census grants.go against the new source", rel, version, got, want)
		}
	}
}

func TestPinnedCensusCoversTheHandlerPackages(t *testing.T) {
	t.Parallel()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	dir := strings.TrimSpace(string(out))
	for _, pkg := range []string{"internal/query/kubernetes", "internal/query/observability/coverage"} {
		files, err := filepath.Glob(filepath.Join(dir, filepath.FromSlash(pkg), "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("list %s: %v (%d files)", pkg, err, len(files))
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			rel := pkg + "/" + filepath.Base(f)
			if _, ok := pinnedCensusSources[rel]; !ok {
				t.Errorf("%s has no digest pin: re-census grants.go", rel)
			}
		}
	}
}

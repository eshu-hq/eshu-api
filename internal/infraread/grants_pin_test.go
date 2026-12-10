// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package infraread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, every core file the Grants census
// and infra route dispatch (#235, #236, #428, #429) rest on at
// github.com/eshu-hq/eshu/go v0.0.0-20261210013224-a785f747707b
// (coreserve v0.9.15).
var pinnedCensusSources = map[string]string{
	"internal/query/infra.go":                                              "20a04190f6b4b79222849ca80341beaf6d07609712382cd05b2666ea517a4751",
	"internal/query/infra_relationship_filter.go":                          "5ff2bb841ccb932b19a4fdb3c9a2dcdc84f9054b13675241114440aab108df04",
	"internal/query/infra_scope.go":                                        "e431cd1073a95cecd8f34892ac7bd0a7651894b99cd38103f1a480657398bd62",
	"internal/query/infra_scope_grant.go":                                  "bed32c0d9bb9f1d15634751ae1468583960d2d034edb6ec618522b49df7bd42e",
	"internal/query/infra_scope_grant_capped.go":                           "e0508be71515b7f9ba5a449971b9396921879c9cf41a0a3b7efad84f28ee0eab",
	"internal/query/infra_search_predicates.go":                            "daf6174dc3a0a50b4f8d452b0ff193fb4c5e5db4327a05272e03da485f7e29b6",
	"internal/query/infra_argocd_search.go":                                "63e8f6084df26abb39bcd8622b9d05d45b6c8be3fda0510d65c4e424091302a9",
	"internal/query/infra_resource_aggregates.go":                          "a188f805f5d808396f5f2eb0437122895d1e25aec06771f76a1b8405330ee151",
	"internal/query/infra_resource_aggregates_handler.go":                  "85ae16fed18aff9c222c43b3a533b4401854b0df05a2f23359935fb08949e002",
	"internal/query/infra_resource_aggregates_read_model.go":               "deddaaee854652101088e08cc9b05bfd83c80a34a0ef292c492f8280a97de2bb",
	"internal/query/infra_resource_aggregates_cypher.go":                   "2620a46cc29c79747273ff9367f958368b263f64b642a2f0e7425277013232d0",
	"internal/query/infra_resource_aggregates_scope.go":                    "d9f7181dd024a9417015e5cd97edeefd44096130b464832c822fa1d9bf4b18ca",
	"internal/query/infra/fulltext/start.go":                               "ee9ed4a3ca72e1c4f4a705a68b1bc56225ebb787817ed9768e9e629e2a65e167",
	"internal/query/serve_router.go":                                       "f07fe7c4e6376e5114a95c8ffe7e7b3a53308077a82dcbd65c7b1f464c16ce57",
	"internal/query/serve_adapters_core.go":                                "bc2764070340e6c1532785cf43952c66f345c27095edd08eccbbd42d0fdb7f65",
	"internal/storage/postgres/infra/inventory/reader.go":                  "ad0f16c4f453d14e2f0f8ca8846e73648d49a18347b50c41f3b50a5b96694b8e",
	"internal/storage/postgres/infra/inventory/fence.go":                   "85601d8ff39d9b739758fbaf1b79e6d756d707443d50a6a98a778095f7bd4f08",
	"internal/storage/postgres/infra/inventory/backfill.go":                "fda7f2637ba71e0819fd2b645af32d75c3eee4325ba34d334b5206b0afe1d0fa",
	"internal/storage/postgres/migrations/109_infra_resource_entities.sql": "c5c9d5f338eca77a594d38faabf9d9855069656931199421bd90d838212767e0",
}

var legDispatchSources = []string{
	"internal/query/infra.go",
	"internal/query/infra_relationship_filter.go",
	"internal/query/infra_scope.go",
	"internal/query/infra_resource_aggregates.go",
	"internal/query/infra_resource_aggregates_handler.go",
	"internal/query/infra_resource_aggregates_read_model.go",
	"internal/query/infra_resource_aggregates_cypher.go",
	"internal/query/infra/fulltext/start.go",
	"internal/query/serve_router.go",
	"internal/query/serve_adapters_core.go",
	"internal/storage/postgres/infra/inventory/reader.go",
	"internal/storage/postgres/infra/inventory/fence.go",
	"internal/storage/postgres/infra/inventory/backfill.go",
	"internal/storage/postgres/migrations/109_infra_resource_entities.sql",
}

const (
	pinnedParentVersion    = "v0.0.0-20261210013224-a785f747707b"
	pinnedCoreserveVersion = "v0.9.15"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 19 {
		t.Errorf("pinnedCensusSources has %d files, want 19", len(pinnedCensusSources))
	}
	for _, rel := range legDispatchSources {
		if _, ok := pinnedCensusSources[rel]; !ok {
			t.Errorf("%s is a leg-dispatch source but has no digest pin", rel)
		}
	}
}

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
			t.Errorf("%s at %s = %s, pinned %s: re-census grants.go against the new SQL", rel, version, got, want)
		}
	}
}

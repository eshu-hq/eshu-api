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
// (github.com/eshu-hq/eshu/go v0.0.0-20261211124719-764a2ee1976d,
// coreserve v0.9.20 — both versions asserted in TestPinnedCensusSource):
// every non-test source of internal/query/kubernetes and
// internal/query/observability/coverage, the serve wiring
// (serve_router.go), the repository authz context filter
// (querycontract/repository_authz*.go), the three migrations
// defining fact_records, ingestion_scopes, and scope_generations, and
// migration 466 defining kubernetes_live_objects_current (the v0.9.14
// live resource routes' read model).
var pinnedCensusSources = map[string]string{
	"internal/query/kubernetes/capability.go":                                          "1128b7f99b34a467b07ad75d8b26e29fd0a3663d37465440fc53143f56057fb4",
	"internal/query/kubernetes/correlation_read_admission.go":                          "a2e9b8484efdd63b71fbc51b13ef7e277f30757258072ebab79ad7119d80a524",
	"internal/query/kubernetes/correlations.go":                                        "c294beb373cef0cd2e8636fdede78648eff9c20c767a80e482a7e2b242eb7ab3",
	"internal/query/kubernetes/doc.go":                                                 "6ecd50cbf2b16498e21295c0ee5bb50ff5a63db7ad76f052a33998a2c5902669",
	"internal/query/kubernetes/handler.go":                                             "d9e841ce221a4ba33ccabc2f4e767578d05ca73fa898cebabd4cdec82b91c28d",
	"internal/query/kubernetes/handler_tracing.go":                                     "e2837cae0e8ff8e9f4c502d0d823f19d97eff5918c65fba4e548bc6099646a80",
	"internal/query/kubernetes/runtime_workload_store.go":                              "d64e4837b4e82d0121730a982f259cba35cfe39393b8c5fc90dc6e6c1b61bef0",
	"internal/query/observability/coverage/capability.go":                              "fd09c302cce7ece4355d4e24d632d4939d8f0e2a0529733a2f8320c7bf957957",
	"internal/query/observability/coverage/correlation_read_admission.go":              "00016459529c4f97eb268559216ec9ec1c628c148e29a3c537eab09cdb7a084e",
	"internal/query/observability/coverage/correlations.go":                            "31f266f67d2b5fe176595a1018a7db9a735ee535e7f6a3849f2d27390fdebefe",
	"internal/query/observability/coverage/doc.go":                                     "c533d38a049d6c862a0fed593d6d83f18247d221f47ffaf245513a549d9e13a7",
	"internal/query/observability/coverage/handler.go":                                 "b2530d8b30dab868e0d2049ca8165085ab3ef5072ce7b66f2a9b4c2ae2b2385e",
	"internal/query/observability/coverage/handler_tracing.go":                         "74367c100373482ba98fc1d113eed4a41d6a341d26b4331b553d09900c0a24b7",
	"internal/query/serve_router.go":                                                   "8a168f0aecea65d61f99ca5c9bbb495bd8977618411ed77513ed445d5e63e0f3",
	"internal/query/querycontract/repository_authz.go":                                 "550c587af0bd797bc10f995b8c4e06a43475c20e11c1fb4ba066697a93d0e338",
	"internal/query/querycontract/repository_authz_context.go":                         "ab9716e1ff47db74d7a6584f736dac102bbd09763972ce0ac3d5fabedcc04354",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                    "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":                   "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                        "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/query/kubernetes/enrich.go":                                              "1c6ee74ea240a88970c87850a74fe6d8996dcc558623ba4acb18ce665fc5c12e",
	"internal/query/kubernetes/enrich_target.go":                                       "8d8ab4fde5135ddc08ac89ddc3c2bbb951c2c16efc93cf6dc1d75b3954a60c52",
	"internal/query/kubernetes/graph_grant.go":                                         "ebbe2f840e2fad5c1366b08ccaa1f6d26a16a6b224bf0ae96691c9febd5f4561",
	"internal/query/kubernetes/resources.go":                                           "716b775e5bddaa8360d58ebd8e329efaf3d5024ec564cdd15f80f4cf18e001f3",
	"internal/query/kubernetes/resources_cursor.go":                                    "377939f068ee6db6c82cd117e6be782a60ab6228564e656aa21b1e4158dae5cd",
	"internal/query/kubernetes/resources_handler.go":                                   "eaaab1ace7ceaa1aaa593435ae9a073d6d3efc348ac3d470b5f9580e60a3c599",
	"internal/query/kubernetes/resources_sql.go":                                       "df51a358aa0fb96f348a147082415199c047c5f1158d673b13ab27d117a0b161",
	"internal/query/kubernetes/resources_store.go":                                     "9b8f23b00ad3d7f069911e5ec5de2f2e842b31c84333028a8e689ed3be6639ff",
	"internal/query/kubernetes/topology_cypher.go":                                     "2dff3774efef39341e75be018a6b77bf9a2d6de54431a31147c79dca0ebdac1a",
	"internal/query/kubernetes/topology_graph.go":                                      "33fe4c2cf9c494037c01bbcd3e8f5d714d950070361b37d2892e2031bd253410",
	"internal/query/kubernetes/topology_handler.go":                                    "0b621eb3ca28048e619877e90467904f28cb882dc696ec9fd6cdc6681026bf02",
	"internal/query/kubernetes/topology_hops.go":                                       "bb21b3e4cbfabb957abb387c411d6229233beff8ba697c15ccacbfe170a5dcd1",
	"internal/query/observability/assets/capability.go":                                "9b3e2877b30ca0ed52c447ecce70703828379a3bfa6fea2e69e3ba86fe89d216",
	"internal/query/observability/assets/cursor.go":                                    "068fd6c6e0e88ef076da87a102c5dad5486a78d26e21bf2104d904193abe0061",
	"internal/query/observability/assets/enrich.go":                                    "b39e6e6e67550f285e40557581bd3e332359d4595eaeb32ec59263e99592524c",
	"internal/query/observability/assets/graph_binder.go":                              "ec07ba483dfe12839112b591ade405d1f4c1716961efd9b5a710a0378e9332cb",
	"internal/query/observability/assets/graph_binder_cypher.go":                       "50d32d1c6187d9bac6b8bd854717e0980e4509fb8da2f0a3603568ec0adb7ec9",
	"internal/query/observability/assets/handler.go":                                   "b1402f4602c283edcb867572be9489d9bf6a2c8d0b1e4a14dd678451462e5a62",
	"internal/query/observability/assets/handler_tracing.go":                           "3a677ae2c706e6d808512b5e96f62724201ed1b74b1a5cd8b932d0050fb6cd99",
	"internal/query/observability/assets/sanitize.go":                                  "53e630cd4b7c8a7af33acb8592125f979697fd2979df04496aa6395b4b639072",
	"internal/query/observability/assets/sql.go":                                       "98ab1daf26f3e932837e78e91da142858debe274fe6257dfa4700a0d36663410",
	"internal/query/observability/assets/store.go":                                     "6fdc0d891a0ad188030875a9270245b08d8e11a08d66630fa9901b2642aeeaa6",
	"internal/query/observability/assets/types.go":                                     "6bdd915de02a18923b9ecdb81b85d908f5befd9750187bd8dd322e9736a3e9f7",
	"internal/storage/postgres/migrations/466_kubernetes_live_objects_current.sql":     "f04cff98e7a85bbc4711fb367fcbcfa044b457b79fa24233d8b55caefeea5266",
	"internal/storage/postgres/migrations/474_observability_pagerduty_read_models.sql": "60e735041e661579a26a5061a039753119b6b81211da281395e4fe49ffb7be87",
}

const (
	pinnedParentVersion    = "v0.0.0-20261211124719-764a2ee1976d"
	pinnedCoreserveVersion = "v0.9.20"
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

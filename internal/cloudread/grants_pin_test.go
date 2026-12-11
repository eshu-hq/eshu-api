// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cloudread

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
// and cloud route dispatch rest on at
// github.com/eshu-hq/eshu/go v0.0.0-20261211165252-5184e0de80ab
// (coreserve v0.9.20).
var pinnedCensusSources = map[string]string{
	"internal/query/cloud_inventory_readback.go":                                   "de692e395148504a7a309accc6169585539caaf8220cb0df45b49abde119485a",
	"internal/query/cloud_inventory_read_model.go":                                 "34d975ec702f6a455d30319ff2698ecbd51f7478005294721f2caedddd7a9277",
	"internal/query/cloud_inventory_rollout_signal.go":                             "82361b0c80ba58df7e72334f6e09ef7dccd552d7153d5bbd40bb8bc7e0771df6",
	"internal/query/cloud_resources.go":                                            "d263000c8ab9d2ff2a8245f627a6e206c17bab551aeda458833a4121b78bbd8d",
	"internal/query/cloud_resource_list_store.go":                                  "2a2a8b2fb254920626ab1f72d6aaccbc804f5bb52ba9351fbe7573ec1b8ebc36",
	"internal/query/summary_owning_repo.go":                                        "7d3e793dc667d47fdedd6279ab0662146525426017702257ea8c46cd23a3f542",
	"internal/query/summary_origin_stamped.go":                                     "4aa3a7839ebf8751f1aa435fa29cc7c0f504c4f99a534a45634442c681da7406",
	"internal/query/summary_stamped.go":                                            "7ecb929bde722d9611510c031294037b8caf84c6b20f66ea84f849956da8c5e9",
	"internal/storage/postgres/graph/owner/origin_backfill.go":                     "bcfac50c2a285040867daa1ad9322d1c007cadbc7018928e976b173490f8a218",
	"internal/storage/postgres/graph/owner/stamp_backfill.go":                      "fa83b0b9351525a354edea09d69967ad95443154c8c6d3147d0d29aebb662126",
	"internal/query/cloud/dns/handler.go":                                          "72a2d4c453e0a9892bc7e60ea5b9f39a21752168fadcd3fbeb086bf9348f6dab",
	"internal/storage/postgres/cloud/dns/read.go":                                  "fa2c83a5dbf28d2c700ab2e0d0ea84f40c064ca868390be4fa4f4e705b3e0c05",
	"internal/query/ssm_host_inventory_handler.go":                                 "7e6e3a629116b4a559465f6a2814c74d82bb349b7dc3dff0697ef1dfc45d4e46",
	"internal/query/ssm_host_inventory_read_model.go":                              "07ed2d157e3bceab7cfa5f7f8b92fcde28727b090e65e50a32979dc837917042",
	"internal/query/ssm_host_inventory_facts.go":                                   "5b9a59ca2dccea740283f5f35e54c1e0a92051cae08ed6a87603c24a4ea3f6b1",
	"internal/query/ssm_host_inventory_committed.go":                               "47b77de9d1652648d015457e7deadf529d4528c26ea99553b1dc0f57a2be1ca6",
	"internal/query/ssm_host_inventory_overlay.go":                                 "09fbdc7e61dc59e1f33b0e077b506115055ebcfd43b3548c37facca4251b719b",
	"internal/query/cloud_runtime_drift.go":                                        "f849bce5251f0eafcb7debc23735561ebe332ff3e5a20132206b605eb5c26d47",
	"internal/query/cloud_runtime_drift_store.go":                                  "47dc9ee6a259edb08c1c9caff4fa6541ec47ddcdd0d347f6b884a965b50b7486",
	"internal/storage/postgres/cloud_runtime_drift_aggregate_findings.go":          "b85a6700fe2dffdd98d7e4182937b1ccdd2e1e871632ff31705b234c45167ab2",
	"internal/query/serve_router.go":                                               "acf1748d2c87aabed65c79f89a2fa6d5b9ea5554841533a595cdc67910336e0a",
	"internal/query/serve_adapters_core.go":                                        "bc2764070340e6c1532785cf43952c66f345c27095edd08eccbbd42d0fdb7f65",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":               "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                    "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/056_graph_node_owner.sql":                "2de093c767ece4a2e7d48813a0e677a969c76ea3dd0961982340e2a147ae9435",
	"internal/storage/postgres/migrations/074_graph_node_owner_backfill_state.sql": "e470cb54fe4d94c3c175d80413da00226c0e740eb18fc1ae648f30123e5c0501",
	"internal/storage/postgres/migrations/448_dns_records_current.sql":             "02db28185cd998e33b7c4e5b5199fb96411763b4b8faed6de509d04e831e44d7",
	"internal/storage/postgres/migrations/485_cloud_resource_origin_inputs.sql":    "ae2e4d6b499e3e9ddf748237d84042fa884f191195d562490e007c268bf949c1",
}

var legDispatchSources = []string{
	"internal/query/cloud_inventory_readback.go",
	"internal/query/cloud_inventory_read_model.go",
	"internal/query/cloud_inventory_rollout_signal.go",
	"internal/query/cloud_resources.go",
	"internal/query/cloud_resource_list_store.go",
	"internal/query/summary_owning_repo.go",
	"internal/query/summary_origin_stamped.go",
	"internal/query/summary_stamped.go",
	"internal/storage/postgres/graph/owner/origin_backfill.go",
	"internal/storage/postgres/graph/owner/stamp_backfill.go",
	"internal/query/cloud/dns/handler.go",
	"internal/storage/postgres/cloud/dns/read.go",
	"internal/query/ssm_host_inventory_handler.go",
	"internal/query/ssm_host_inventory_read_model.go",
	"internal/query/ssm_host_inventory_facts.go",
	"internal/query/ssm_host_inventory_committed.go",
	"internal/query/ssm_host_inventory_overlay.go",
	"internal/query/cloud_runtime_drift.go",
	"internal/query/cloud_runtime_drift_store.go",
	"internal/storage/postgres/cloud_runtime_drift_aggregate_findings.go",
	"internal/query/serve_router.go",
	"internal/query/serve_adapters_core.go",
}

const (
	pinnedParentVersion    = "v0.0.0-20261211165252-5184e0de80ab"
	pinnedCoreserveVersion = "v0.9.20"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 29 {
		t.Errorf("pinnedCensusSources has %d files, want 29", len(pinnedCensusSources))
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

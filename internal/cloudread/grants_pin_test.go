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
// github.com/eshu-hq/eshu/go v0.0.0-20261220140249-2d6bff996b37
// (coreserve v0.9.24).
var pinnedCensusSources = map[string]string{
	"internal/query/cloud_inventory_code_correlation.go":                           "a410fe5042d3932a3a8369a718aa01403383b4420cbe4b8ffd18249444e9b3aa",
	"internal/query/cloud_inventory_readback.go":                                   "329230722b52313ccf28de29ccd8e2984f960efd2c022588b02309e067bc22ea",
	"internal/query/cloud_inventory_read_model.go":                                 "a68e685b268b6be4921df57da9f2aa0255559378ae63253d86325a19416be46a",
	"internal/query/cloud_inventory_rollout_signal.go":                             "7c672dbec137e850859acc825ca9a43cd4ac0d68ce5c4a5e8f0a5826a9445cca",
	"internal/query/cloud_resources.go":                                            "59b4e439a17d613107c385f14c4aa54fbec71387a88eb7f221a8ea499637d6b3",
	"internal/query/cloud_resource_list_store.go":                                  "d4de787410a844f34d123b2cde0c2d3433e8887b615f94337b432f34199a37f9",
	"internal/query/resource_types.go":                                             "4fe60c46da92fa5b32daaf3ea802c271db71633d665bbcef0d63008bbde67a4d",
	"internal/query/resource_types_catalog.go":                                     "9f37a57b7b96c2c05c5cfa654ce353192b489dc9e3670afb8c7217d95eb2cbc2",
	"internal/query/resource_types_store.go":                                       "4b371db112ff7aef19aefa69dfe4f3015c144b961d6f0ff4be4e814534f3ff4f",
	"internal/query/resource_relationships.go":                                     "16cd7bd4c137bc35f438b3cc9f1c71be22fcbef755902955ba622548ee9983f4",
	"internal/query/resource_enrichment_sql.go":                                    "ac7a610242e398f038e440a0fbfa72c3ccbcae94b8a89dcffa53891cbf821527",
	"internal/query/resource_list_provider_page.go":                                "4b4da487dbeee320d3a1c3295c3bd4222ee3589ce3e7d35938c65795f3edfc20",
	"internal/query/summary_owning_repo.go":                                        "46eb69b0ccb1f0be4da4f3114538d61321ad1bcf80463312b4bba234761f4b65",
	"internal/query/summary_origin_stamped.go":                                     "7cd58cde3e7223a640944a9465c64327b269dd2862eacc3d80485d22e5293235",
	"internal/query/summary_stamped.go":                                            "416342b2f12a1080b2e46ea341308ea44e277c8608a9393c1354564a0b53201b",
	"internal/storage/postgres/graph/owner/origin_backfill.go":                     "bcfac50c2a285040867daa1ad9322d1c007cadbc7018928e976b173490f8a218",
	"internal/storage/postgres/graph/owner/stamp_backfill.go":                      "200e9d69a2498f4003fa80cafaa5a26a1eaa2925e966ddf02d2c08fd571860e4",
	"internal/query/cloud/dns/handler.go":                                          "85a8f2727726aedc5dbc9ee882f684f1902b49fa79b64a806aee908fdc670e23",
	"internal/storage/postgres/cloud/dns/read.go":                                  "fa2c83a5dbf28d2c700ab2e0d0ea84f40c064ca868390be4fa4f4e705b3e0c05",
	"internal/query/ssm_host_inventory_handler.go":                                 "fbb99739c9a5d7c3e298e52ad2042efa9eba2282dc67700edea42c4534338309",
	"internal/query/ssm_host_inventory_read_model.go":                              "450ab3bf1464c31d9b1618c95c0e293b7db163f2b686073d9b7bd021810fa8f7",
	"internal/query/ssm_host_inventory_facts.go":                                   "8dd87cdad292e59d0fecd95907ea34e572b5d97a40dad49234ca589748d47135",
	"internal/query/ssm_host_inventory_committed.go":                               "47b77de9d1652648d015457e7deadf529d4528c26ea99553b1dc0f57a2be1ca6",
	"internal/query/ssm_host_inventory_overlay.go":                                 "09fbdc7e61dc59e1f33b0e077b506115055ebcfd43b3548c37facca4251b719b",
	"internal/query/cloud_runtime_drift.go":                                        "bed60c56e26ab46fff1173f3a44c88bc3b48285b152cf9da3c008250e9970698",
	"internal/query/cloud_runtime_drift_store.go":                                  "2f83e469958cc001c3f7a787177f1c1b95a9e4f1b3f3601cae461ba684283518",
	"internal/storage/postgres/cloud_runtime_drift_aggregate_findings.go":          "b85a6700fe2dffdd98d7e4182937b1ccdd2e1e871632ff31705b234c45167ab2",
	"internal/query/serve_router.go":                                               "35f56446b70861f9f02502dd76d579db4198bb60dc26493b8a8484a8966b8d31",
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
	"internal/query/cloud_inventory_code_correlation.go",
	"internal/query/cloud_inventory_readback.go",
	"internal/query/cloud_inventory_read_model.go",
	"internal/query/cloud_inventory_rollout_signal.go",
	"internal/query/cloud_resources.go",
	"internal/query/cloud_resource_list_store.go",
	"internal/query/resource_types.go",
	"internal/query/resource_types_catalog.go",
	"internal/query/resource_types_store.go",
	"internal/query/resource_relationships.go",
	"internal/query/resource_enrichment_sql.go",
	"internal/query/resource_list_provider_page.go",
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
	pinnedParentVersion    = "v0.0.0-20261220140249-2d6bff996b37"
	pinnedCoreserveVersion = "v0.9.24"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 36 {
		t.Errorf("pinnedCensusSources has %d files, want 36", len(pinnedCensusSources))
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

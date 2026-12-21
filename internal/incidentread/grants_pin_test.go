// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package incidentread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, every core file the Grants census and
// incident route dispatch rest on at the linked parent module.
var pinnedCensusSources = map[string]string{
	"internal/query/incident/handler.go":                                                                         "dc37d2a0580e974f7a66e69f24788ec500feefe622b8d8a177ef8f777f29077e",
	"internal/query/incident/scope.go":                                                                           "7c81a51066467b6b0a61947807192b796b3ae6a15ca7fd6f34fb43087ebc2586",
	"internal/query/incident/answer.go":                                                                          "64b5455ae55a844adc9e11ae3e6f3305d40035a719644b1abae0d41856f905e4",
	"internal/query/incident/capabilities.go":                                                                    "2f08e0f3c466cc1456214a2889740a1d538751ebda832cd1b8baf2f88bb070ce",
	"internal/query/incident/context_read_admission.go":                                                          "41992d662a150adffd0afd8837d24fe64a3765ea3d45258f8c346b502f89e8c8",
	"internal/query/incident/sql/context.go":                                                                     "88eb08d2ef12f049f8803e703a5b5611fff556b402303382cd34711321c58f91",
	"internal/query/incident/sql/review.go":                                                                      "e7e5c2421c93dd988cb876c48ca453e66c49a12e9a9d24349fddeebd5826bf71",
	"internal/query/incident/sql/routing.go":                                                                     "dde5fe9c72d99fa11edb1dfcbb07c41408b0828ac041e249e9bfe9d5c6fdd7f9",
	"internal/query/incident/sql/runtime.go":                                                                     "604b30ee5cc3e143b946bd5496934c9b0bdc40bcb453235daf09532df14cb0b0",
	"internal/query/incident/store/access.go":                                                                    "2ade447e6805275f9a1c56715e8fb1405457c1f497f7bcd90e264ff9f0819cf0",
	"internal/query/incident/store/authorizer.go":                                                                "ae65620519341e07b8df6773c258405532b10b9108d4209f327cc093d5ef263f",
	"internal/query/incident/store/candidates.go":                                                                "09c4f0735779e7e150ab6e72ea026ddca96c7c1a56ee654af4a1b4a26f772814",
	"internal/query/incident/store/commit.go":                                                                    "7ed4bcb10fd03cd226dad98cc624bccd52e98ac8d44805c4ed3c438655fa109d",
	"internal/query/incident/store/context.go":                                                                   "ba40b5d041efedd3c3c711fa028988a4536dba490bff94e25d1f53bd2f7d5031",
	"internal/query/incident/store/decode.go":                                                                    "7491ea59a574b7f5d033ddc35b1eed29d3a67db0513a3352ba6199eb5ab1c904",
	"internal/query/incident/store/factschema_decode_incident.go":                                                "ed4008f71426f04c531f8678389fbcfa6fcd945045f780a8edcb88e6a7e1b217",
	"internal/query/incident/store/review.go":                                                                    "2bd31bb17e0c665db06038648a3e7adb06b0f2f21e90becf127f63d8a6d9ce22",
	"internal/query/incident/store/review_evidence.go":                                                           "9e99edf77d24729773174685a05a35da658137b9b1b24252e4739ece9eb1d1a3",
	"internal/query/incident/store/routing.go":                                                                   "762179ee1f9174fae77ed8a2e3495185302f363c595199bca9e578d1fe907611",
	"internal/query/incident/store/routing_evidence.go":                                                          "143c1e128596903bcc5264d746a71d7253ebc1017fad6327c5a6aafc91d0c464",
	"internal/query/incident/store/runtime.go":                                                                   "9d8dc2053d00dec08eaa69d0f1c8e5150ec398794ccee37fe9db0a43dc26dc90",
	"internal/query/incident/store/runtime_cicd_runs.go":                                                         "37c79981930c1a239a9523755c554847d05452c418d947dfaac3162e8159124f",
	"internal/query/incident/store/runtime_evidence.go":                                                          "2dca30a65f0e2520f1a1d49b021b5a5b6df0ae510c0c82bebd79fb39c68672b4",
	"internal/query/incident/store/stage_telemetry.go":                                                           "3b279af143b735d31ecd01679d5608bdf0ca8f9f35e29b556dcafeacd2b54308",
	"internal/query/service/catalog_correlations.go":                                                             "8fb3592f267c3822b1604ee761df3dd0d7d31055ee641d38084b9a0861a68af6",
	"internal/query/cicd/run_correlations.go":                                                                    "7074de6d69a9bef0d7881252817330d11224670fb510de94d8e793896b785c2a",
	"internal/query/container_image_identities.go":                                                               "0967fdc5fb7f4b6ce2e0390273ba2c65aec294d86d7fc0e5ae8172f67d0254bb",
	"internal/query/container_image_identity_v3_sql.go":                                                          "6aa904be53441bb494e8e54d26489e56abd8707a3dbe91365654f2f23d79692b",
	"internal/query/supply/chain/container_images.go":                                                            "479e366da225f93096d3b1861e5259358721a708b8edaa7d4f607c2138320f84",
	"internal/query/supply/chain/container_image_identity_scope.go":                                              "6382875ea603088fccc51b9f46657d97a6b3ba4b7efbe3f2603c163bf702b2c1",
	"internal/query/supply/chain/store_container_image.go":                                                       "6751cf4081f3fb2a67a0b1dcab1de0203ca62cdf5ba02b4c929b90d72f8fe4e2",
	"internal/query/serve_router.go":                                                                             "35f56446b70861f9f02502dd76d579db4198bb60dc26493b8a8484a8966b8d31",
	"internal/query/serve_adapters_data.go":                                                                      "6e421a79541863fad27e1eb780ad489354a88641b580a920816ab812acf9eaca",
	"internal/query/incident_alias.go":                                                                           "56b1bb587cd29f40bbf38211497daa3e035778cccb66ca17d9c88882a30df923",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                                              "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":                                             "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                                                  "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/004_content_store.sql":                                                 "236862da7ff45760fad77bd97d7bb82d323f0f3509e52032def81da77476b1cc",
	"internal/storage/postgres/migrations/017_webhook_refresh_triggers.sql":                                      "704751513920912dc06ab972528e144456db1ebcaabc49018539b857886f69a1",
	"internal/storage/postgres/migrations/092_container_image_identity_support_store.sql":                        "51087593ff2ef2636a9296b74b4975fafd3f982233abcd5cee37cb1a407ed7e5",
	"internal/storage/postgres/migrations/092a_container_image_identity_support_current_view.sql":                "011766e601f76cfd23d5c0ed765b72f416faff748bd252478ca26edf7d0cd5bd",
	"internal/query/incident/fleet_cursor.go":                                                                    "50d3b2145bd70de357e2e4e9240825be4dc3f0d580dc49ed67ad35db5575d6ab",
	"internal/query/incident/fleet_enrich.go":                                                                    "a0f2991fd363f45e1a15163b400b021c51831a9e61a238cfee7b8c89628f7f1b",
	"internal/query/incident/fleet_enrich_graph.go":                                                              "61fc3e146a995776136185cf15ac3c7c3f66f13dc743fe24d49089684eba88d7",
	"internal/query/incident/fleet_handler.go":                                                                   "b90aa6733779a0c38d81a1ba8538d0fe3295cfb4f67beaefd2ce5919cc018474",
	"internal/query/incident/fleet_projections.go":                                                               "9620340f4cc3e794b238e18f8c81d9e6d69ce95056ba0463b725759da033ec17",
	"internal/query/incident/fleet_sql.go":                                                                       "4670a54a286490009a60a98ead9c5fd611d6bca31b4eeaa782260369d3f3f3ec",
	"internal/query/incident/fleet_store.go":                                                                     "e3963e58417cee295bc248a3744e62781795856e0e92e0cc5bc511cbf0808377",
	"internal/query/incident/fleet_types.go":                                                                     "ba6448a2599aa22779895b941902fbfa97204a04cb718d1c0d5af342402c3eec",
	"internal/query/observability/assets/enrich.go":                                                              "b39e6e6e67550f285e40557581bd3e332359d4595eaeb32ec59263e99592524c",
	"internal/query/observability/assets/sql.go":                                                                 "98ab1daf26f3e932837e78e91da142858debe274fe6257dfa4700a0d36663410",
	"internal/query/observability/assets/store.go":                                                               "6fdc0d891a0ad188030875a9270245b08d8e11a08d66630fa9901b2642aeeaa6",
	"internal/storage/postgres/migrations/168_webhook_refresh_triggers_claim_fencing.sql":                        "67f9b9e1af559735d3ed01f42109145f7bfe383c9480b4bf20d5d29fa80bb4f0",
	"internal/storage/postgres/migrations/474_observability_pagerduty_read_models.sql":                           "60e735041e661579a26a5061a039753119b6b81211da281395e4fe49ffb7be87",
	"internal/storage/postgres/migrations/478_container_image_identity_current_supports_legacy_materialized.sql": "d0a4bd4b0353289d5aef0b547eb7281a13aba3929b7d8c8f61b888bc6f8b8631",
	"internal/storage/postgres/migrations/480_incidents_current_fleet_created_browse_idx.sql":                    "6612f799eaabb789d70c74863617a85f2c6697bb0b3559c6b6c10691673e4f0f",
	"internal/storage/postgres/migrations/481_incidents_current_provider_status_created_idx.sql":                 "d356aaf4700235d32f8d6bdd32be4a8ef14a7b2bc8c1bd6499df747c08431c68",
	"internal/storage/postgres/migrations/497_supply_chain_read_models.sql":                                      "2bafb9aa97a06dc282950b37974b8158b342fda488c9243967e730851d7dee5f",
}

var legDispatchSources = []string{
	"internal/query/incident/handler.go",
	"internal/query/incident/scope.go",
	"internal/query/incident/answer.go",
	"internal/query/incident/capabilities.go",
	"internal/query/incident/context_read_admission.go",
	"internal/query/incident/store/access.go",
	"internal/query/incident/store/context.go",
	"internal/query/incident/store/review.go",
	"internal/query/incident/store/routing.go",
	"internal/query/incident/store/runtime.go",
	"internal/query/incident/store/runtime_cicd_runs.go",
	"internal/query/supply/chain/container_images.go",
	"internal/query/serve_router.go",
	"internal/query/serve_adapters_data.go",
	"internal/query/incident_alias.go",
}

const (
	pinnedParentVersion    = "v0.0.0-20261221201838-6ab398003d53"
	pinnedCoreserveVersion = "v0.9.26"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	if len(pinnedCensusSources) != 58 {
		t.Errorf("pinnedCensusSources has %d files, want 58", len(pinnedCensusSources))
	}
	for _, rel := range legDispatchSources {
		if _, ok := pinnedCensusSources[rel]; !ok {
			t.Errorf("%s is a leg-dispatch source but has no digest pin", rel)
		}
	}
}

func TestPinnedCensusSource(t *testing.T) {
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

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
	"internal/query/incident/handler.go":                                                                         "b6f1c16f4f1007228e98a477bd44d856bfddcb477b69454a9c7608ee4aaa4aea",
	"internal/query/incident/scope.go":                                                                           "7c81a51066467b6b0a61947807192b796b3ae6a15ca7fd6f34fb43087ebc2586",
	"internal/query/incident/answer.go":                                                                          "64b5455ae55a844adc9e11ae3e6f3305d40035a719644b1abae0d41856f905e4",
	"internal/query/incident/capabilities.go":                                                                    "2f08e0f3c466cc1456214a2889740a1d538751ebda832cd1b8baf2f88bb070ce",
	"internal/query/incident/context_read_admission.go":                                                          "41992d662a150adffd0afd8837d24fe64a3765ea3d45258f8c346b502f89e8c8",
	"internal/query/incident/sql/context.go":                                                                     "0767d6bd6ac926cb1c49ae4882a6ed8071bcdf942f65b3139cb5c622d5bbf86e",
	"internal/query/incident/sql/review.go":                                                                      "4c348177d42d62b29785d225ba5979557637d6c1dab758e16ba9bd875b3d6011",
	"internal/query/incident/sql/routing.go":                                                                     "65ce633707c4a6a9a6b0ab381f748d8661d075f21dfa74b8288b90d7870557a9",
	"internal/query/incident/sql/runtime.go":                                                                     "2d6d577e1fd9d6ede25ff4345d50a1bf943757d362306a86348ddcbd20bc5454",
	"internal/query/incident/store/access.go":                                                                    "2ade447e6805275f9a1c56715e8fb1405457c1f497f7bcd90e264ff9f0819cf0",
	"internal/query/incident/store/authorizer.go":                                                                "6b6a345cad68e9ad9ebcbee87a375fc7bd09e0e58fb012346cb7dafa5fc87746",
	"internal/query/incident/store/candidates.go":                                                                "09c4f0735779e7e150ab6e72ea026ddca96c7c1a56ee654af4a1b4a26f772814",
	"internal/query/incident/store/commit.go":                                                                    "7ed4bcb10fd03cd226dad98cc624bccd52e98ac8d44805c4ed3c438655fa109d",
	"internal/query/incident/store/context.go":                                                                   "17951a1e7d986826bb3ac555d1d9349dfc24868b8533f76e56ee6d4484e095e1",
	"internal/query/incident/store/decode.go":                                                                    "7491ea59a574b7f5d033ddc35b1eed29d3a67db0513a3352ba6199eb5ab1c904",
	"internal/query/incident/store/factschema_decode_incident.go":                                                "ed4008f71426f04c531f8678389fbcfa6fcd945045f780a8edcb88e6a7e1b217",
	"internal/query/incident/store/review.go":                                                                    "2bd31bb17e0c665db06038648a3e7adb06b0f2f21e90becf127f63d8a6d9ce22",
	"internal/query/incident/store/review_evidence.go":                                                           "9e99edf77d24729773174685a05a35da658137b9b1b24252e4739ece9eb1d1a3",
	"internal/query/incident/store/routing.go":                                                                   "762179ee1f9174fae77ed8a2e3495185302f363c595199bca9e578d1fe907611",
	"internal/query/incident/store/routing_evidence.go":                                                          "143c1e128596903bcc5264d746a71d7253ebc1017fad6327c5a6aafc91d0c464",
	"internal/query/incident/store/runtime.go":                                                                   "310ae2959aa9cecf7bc61e2086fa31b3495158eb943ee2e7c010d54be0c92826",
	"internal/query/incident/store/runtime_evidence.go":                                                          "87ff1512557df3bf4e558fc90f74f84a4b9cf29ae1bae685ef82f4c879a7ea4c",
	"internal/query/incident/store/stage_telemetry.go":                                                           "3b279af143b735d31ecd01679d5608bdf0ca8f9f35e29b556dcafeacd2b54308",
	"internal/query/service/catalog_correlations.go":                                                             "36358f0c482cf28af6cb836c7e0cb4a3957b30283cbdba3839007efa925f17cc",
	"internal/query/cicd/run_correlations.go":                                                                    "aabd376fa0e78252bf08afa3be4ddc7cc8f6aaeef9c9a567ae1d0c04b070fbe3",
	"internal/query/container_image_identities.go":                                                               "0967fdc5fb7f4b6ce2e0390273ba2c65aec294d86d7fc0e5ae8172f67d0254bb",
	"internal/query/container_image_identity_v3_sql.go":                                                          "6aa904be53441bb494e8e54d26489e56abd8707a3dbe91365654f2f23d79692b",
	"internal/query/supply/chain/container_images.go":                                                            "910804eb11f92c8b329986284b4544dba6be4e424b06d7b965c01dce26bb9037",
	"internal/query/supply/chain/container_image_identity_scope.go":                                              "c30f6556e861e0c59664b28fd27d6c4df6057f2c5bb795c4c75eb9816c20cad7",
	"internal/query/supply/chain/store_container_image.go":                                                       "6751cf4081f3fb2a67a0b1dcab1de0203ca62cdf5ba02b4c929b90d72f8fe4e2",
	"internal/query/serve_router.go":                                                                             "acf1748d2c87aabed65c79f89a2fa6d5b9ea5554841533a595cdc67910336e0a",
	"internal/query/serve_adapters_data.go":                                                                      "c601c765646e2d31207f83028b31291e4c56aa32d8ef67f84f877504904a200f",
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
	"internal/query/incident/fleet_handler.go":                                                                   "65614cb97b2b85828feb59737510fdf099c4e9e571302b72667cf6429afcc310",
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
	"internal/query/supply/chain/container_images.go",
	"internal/query/serve_router.go",
	"internal/query/serve_adapters_data.go",
	"internal/query/incident_alias.go",
}

const (
	pinnedParentVersion    = "v0.0.0-20261211165252-5184e0de80ab"
	pinnedCoreserveVersion = "v0.9.20"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	if len(pinnedCensusSources) != 56 {
		t.Errorf("pinnedCensusSources has %d files, want 56", len(pinnedCensusSources))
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

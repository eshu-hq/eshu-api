// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicesread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, the 73 core files under
// github.com/eshu-hq/eshu/go v0.0.0-20261220140249-2d6bff996b37
// (parent of coreserve v0.9.24) that the Grants census rests on.
// pinnedCoreserveSources pins coreserve v0.9.24's own wiring file. Any
// edit to a pinned file or any module bump fails this test until the
// census is retaken.
var pinnedCensusSources = map[string]string{
	"internal/query/entity/handler.go":                                                                           "6013e185a956e7d30cc4d28a45d2d6cd7006351ba64ac2156ea62718a7bb480f",
	"internal/query/entity/service_api_surface_endpoints.go":                                                     "0f17e6b0e1bc0faecea773700ecdb22d2b75385d53df10fbb73bc203844387dc",
	"internal/query/entity/service_context_handler.go":                                                           "9d29b04a836388c4b96fbfd5556a8b8a09823cbaf7c78ddbea2553a8579cdad9",
	"internal/query/entity/service_downstream_consumers.go":                                                      "c72a0bb0a3b851b002f0fb9c4a567e1523d648bff185e5c86acacc6963e2d9c0",
	"internal/query/entity/service_story_handler.go":                                                             "c7d0e8bc9b7c5c6db72312483585d4d2ebc2209ca132337619f30850e3404852",
	"internal/query/entity/service_story_seam.go":                                                                "b82931a51fe947b97b868aa6c4d72f61453198bc0e62b578d3c897995f4d1e7e",
	"internal/query/entity/service_story_supply_chain.go":                                                        "bbee0475485631c55d9f76f87b6a74fdd3094e9791f60259a72663d7d74b0902",
	"internal/query/entity/service_workload_resolution.go":                                                       "5503e3a6f407d115a3db75a652626cde56f68de46543369ab6e4cb022cd60252",
	"internal/query/entity/workload_context.go":                                                                  "bb14d77928b86eaea0fbb9a0b0d61d59820a42dbea17423dc4c3870084ae9c55",
	"internal/query/service/query_enrichment.go":                                                                 "84f2e279518e8110b3b0bfcc437cbdd39c4824e4c96120889f74c542aac3a2d5",
	"internal/query/service/downstream_consumers_list.go":                                                        "3d535af3fa1b1200f41f8f849ac57e1b4e1a1c682740b9637b73e26a14493cea",
	"internal/query/service/deployment_evidence.go":                                                              "c5ad61a0869393ee63f79733238e3e9be787aa268ecff851ca41ab9fc15673e6",
	"internal/query/service/story_target_support_reads.go":                                                       "f8ad298facc74a9c7eb4bb29c240f88bd1cae8e355fc6e0bf188abbe818743b8",
	"internal/query/service/story_supply_chain_scope.go":                                                         "e91e34e45fab7d0adbeb54301d3cf4b7189d4267a722de7dedba5a45ac5182d8",
	"internal/query/service_story_target_support.go":                                                             "6310aa62178aaff9deaa919d87028c6bbb903929de0bfe6e6c05a77fee537b7e",
	"internal/query/service_story_target_support_source_only.go":                                                 "f0ef493e9b4ac8d3018bdb8416ade7ca17736681cc6c4dd2ff8b303736b5fc6c",
	"internal/query/support/jira_issue_link.go":                                                                  "5778544aa44a1a8891398407c9260ac8a45f2eae5b2669c9924818c891d828e9",
	"internal/query/support/routing.go":                                                                          "42b0d6fb67e2f765d984a114e8d6426469576149f9e447dae38a5a02dbcb0422",
	"internal/query/cicd/run_correlations.go":                                                                    "7074de6d69a9bef0d7881252817330d11224670fb510de94d8e793896b785c2a",
	"internal/query/container_image_identities.go":                                                               "0967fdc5fb7f4b6ce2e0390273ba2c65aec294d86d7fc0e5ae8172f67d0254bb",
	"internal/query/container_image_identity_v3_sql.go":                                                          "6aa904be53441bb494e8e54d26489e56abd8707a3dbe91365654f2f23d79692b",
	"internal/query/container_image_candidate_explanation.go":                                                    "c937475ede4c2f226fda41444c15886ba75b3ec686eeebcc77231221c3dd0f56",
	"internal/query/sbom_attestation_attachments.go":                                                             "0801d28f53d6affc7f66f989a4e14f61a738c67a2124ae229160fa956c53cb36",
	"internal/query/documentation_read_model.go":                                                                 "b83a953dd220f3d95576d5932b6538b18f7898386525db11767ceccbda783b32",
	"internal/query/documentation_target_read_model.go":                                                          "9e53ea66e06adbab93b1ea7185176925826a481033220ebeb0bb057360d3b01b",
	"internal/query/documentation_source_only.go":                                                                "d86f8fecb1919b9cdeb4a23bd4cb6f5f14c7d8080c0135d6635a184b326b4737",
	"internal/query/documentation_facts.go":                                                                      "3f2522d4d9a11c6187dd9ac7ff0f8baef2238a8bfcdeaa80a5e3e2135c304f15",
	"internal/query/content_reader.go":                                                                           "598b571bc1a060808203ce77e9607d0e6e0207b5aa34855dd5f324a6d139a89f",
	"internal/query/content_reader_by_type.go":                                                                   "d1c3c68e09c24fdb3d64e09beeb78d9f430830dc7adc44b93cb5a8db21e0e60f",
	"internal/query/content_reader_framework_routes.go":                                                          "22cb504c1e33cce3db70ce44bba3a87144a47fab83c3b00aa9d3da141f3614a0",
	"internal/query/content_reader_language.go":                                                                  "91b12b9a5e9e5b4be09909704a55a5a8d3a71d350adb67b66dc6ea839c9fd690",
	"internal/query/content_reader_names.go":                                                                     "1ea89539afa3139deb99d381b68304f20982b03f61fe796a8e0c087ff07b38cc",
	"internal/query/content_reader_repository_catalog.go":                                                        "ff9a073c7275e287e7ddeebd0b70aa6e6e3ff42544e706df1f495a1f4300446e",
	"internal/query/repository_read_model_summary.go":                                                            "7e3882692627fa0a5a7c1be6d3caacc40da615316fc4f052035775d932884585",
	"internal/query/repository_deployment_evidence_read_model.go":                                                "a8516b536ed96f95320c746b3b734603e6f2cafe0c37a0cfe81581efc95af427",
	"internal/query/impact/deployment/consumer_search.go":                                                        "29b69909d29d281aa127437b3cb0d921a9b86efc81b74883120fba8b1b32a1fa",
	"internal/content/artifacts/statements.go":                                                                   "2b64a3c43e4e19fb4663ac593bec2ca8d23fd2d8fde534106fa25f7322371762",
	"internal/query/serve_router.go":                                                                             "35f56446b70861f9f02502dd76d579db4198bb60dc26493b8a8484a8966b8d31",
	"internal/serviceintelhttp/doc.go":                                                                           "d8087faa35d524ac1446d45056532ffa6c81ec90f634bd37cc0e5d82c4762ab8",
	"internal/serviceintelhttp/handler.go":                                                                       "0f82239646e7bec638e7a3028fdfef7df136f064ae6eaf22a54f7dba50f0f178",
	"internal/serviceintelhttp/incident_source.go":                                                               "92b1ce159dc4207d0a45bc09bdca91d9fc63af6fc3bc53cd417857087ef3acbd",
	"internal/serviceintelhttp/read_admission.go":                                                                "eff5dfdb56529df5b1ef8e9d1ee59bdd9c204cc19d057d7a60234ef306acb539",
	"internal/serviceintelhttp/supply_chain_source.go":                                                           "c18c25e417e8066706e926875e5727710a6d0bfcaedf30aecef954d5675d1256",
	"internal/storage/postgres/service_catalog_id_resolver.go":                                                   "69ee6977e496ac839b19a6afa4acd872314a29532b9feecc05f08578abaebe9d",
	"internal/storage/postgres/service_incident_evidence_loader.go":                                              "70492fa1a3623a08d8cb88ee04236cd2d7cbb5a8976346341e5a6a3c849ac592",
	"internal/storage/postgres/migrations/057_content_substring_index_state.sql":                                 "f0d10012b0bd3f727fe3a3af20cc58866dac6b22337ca0f43d85f6e2bd25d642",
	"internal/storage/postgres/migrations/092a_container_image_identity_support_current_view.sql":                "011766e601f76cfd23d5c0ed765b72f416faff748bd252478ca26edf7d0cd5bd",
	"internal/storage/postgres/migrations/478_container_image_identity_current_supports_legacy_materialized.sql": "d0a4bd4b0353289d5aef0b547eb7281a13aba3929b7d8c8f61b888bc6f8b8631",
	"internal/query/kubernetes/enrich.go":                                                                        "1c6ee74ea240a88970c87850a74fe6d8996dcc558623ba4acb18ce665fc5c12e",
	"internal/query/kubernetes/enrich_target.go":                                                                 "8d8ab4fde5135ddc08ac89ddc3c2bbb951c2c16efc93cf6dc1d75b3954a60c52",
	"internal/query/kubernetes/graph_grant.go":                                                                   "ebbe2f840e2fad5c1366b08ccaa1f6d26a16a6b224bf0ae96691c9febd5f4561",
	"internal/query/kubernetes/resources_sql.go":                                                                 "bafa3c37fb373407ea03d95a2def2ba53feb2927232602f3a2062bb85f6a3550",
	"internal/query/kubernetes/resources_store.go":                                                               "8779744b4253f2753e2167a06c1b3918b867f9c9d02c9810aff4c3fe224e7fbf",
	"internal/query/incident/fleet_enrich.go":                                                                    "a0f2991fd363f45e1a15163b400b021c51831a9e61a238cfee7b8c89628f7f1b",
	"internal/query/incident/fleet_sql.go":                                                                       "4670a54a286490009a60a98ead9c5fd611d6bca31b4eeaa782260369d3f3f3ec",
	"internal/query/incident/fleet_store.go":                                                                     "e3963e58417cee295bc248a3744e62781795856e0e92e0cc5bc511cbf0808377",
	"internal/query/observability/assets/enrich.go":                                                              "b39e6e6e67550f285e40557581bd3e332359d4595eaeb32ec59263e99592524c",
	"internal/query/observability/assets/sql.go":                                                                 "98ab1daf26f3e932837e78e91da142858debe274fe6257dfa4700a0d36663410",
	"internal/query/observability/assets/store.go":                                                               "6fdc0d891a0ad188030875a9270245b08d8e11a08d66630fa9901b2642aeeaa6",
	"internal/storage/postgres/migrations/466_kubernetes_live_objects_current.sql":                               "f04cff98e7a85bbc4711fb367fcbcfa044b457b79fa24233d8b55caefeea5266",
	"internal/storage/postgres/migrations/474_observability_pagerduty_read_models.sql":                           "60e735041e661579a26a5061a039753119b6b81211da281395e4fe49ffb7be87",
	"internal/storage/postgres/migrations/480_incidents_current_fleet_created_browse_idx.sql":                    "6612f799eaabb789d70c74863617a85f2c6697bb0b3559c6b6c10691673e4f0f",
	"internal/storage/postgres/migrations/481_incidents_current_provider_status_created_idx.sql":                 "d356aaf4700235d32f8d6bdd32be4a8ef14a7b2bc8c1bd6499df747c08431c68",
	// Service-story supply-chain posture (#12259): PostureEnricher and its SQL
	// (posture_sql.go reuses the grant predicates in sql.go and the Grant type in
	// types.go), the CVE impact readiness predicate it calls
	// (SupplyChainImpactSupportsReady), plus the migrations defining the seven
	// posture tables.
	"internal/query/supply/readmodel/posture.go":                                                        "64cda76063e9ebcc84b8919996efbe19330dd110765fd0dbb8542c240281169d",
	"internal/query/supply/readmodel/coverage_sql.go":                                                   "453a05e52a5f2170a706a77bcb06b2c0c8a0f2d60ef6cb94e4f8870f2479f3ab",
	"internal/query/supply/readmodel/posture_map.go":                                                    "e71b1b8afef0b602d1af294529dbef33bde36ee379869773856e8bab3444240b",
	"internal/query/supply/readmodel/posture_sql.go":                                                    "de7bd6ebb0d528971e251cb4b37fe6237f07320f9ab2d7016aa78ca0384f9003",
	"internal/query/supply/readmodel/sql.go":                                                            "cebe7d927babf7d94c9c084c8d36fdf9a06abd106447fe7c6e14c423ab29382e",
	"internal/query/supply/readmodel/types.go":                                                          "fe211a21b6adacb86c9bdc02e46118295114bb5424c9b48a7c05369996a9c96f",
	"internal/storage/postgres/supply_chain_impact_supports_backfill.go":                                "e010c621db27e80a505187930679dc224fbae66d419329000c40d3d2cf3e2898",
	"internal/storage/postgres/migrations/241a_scanner_typed_source_and_results.sql":                    "ffd95360d1dcb646c7ca502e8acfd0cd8326dcbd828a52a0d57ec69c8cc1826f",
	"internal/storage/postgres/migrations/338_supply_chain_impact_finding_supports.sql":                 "9355b094248c1efc43b060e499f5931ae9bdd3932fcbba20fbac996faf79f5e6",
	"internal/storage/postgres/migrations/408_supply_chain_impact_finding_supports_owner_scope_col.sql": "b4cf46a995f83cde428e9c8c134ab274d08eab3b6cfb12cdf351bfa811af278c",
	"internal/storage/postgres/migrations/497_supply_chain_read_models.sql":                             "2bafb9aa97a06dc282950b37974b8158b342fda488c9243967e730851d7dee5f",
}

var pinnedCoreserveSources = map[string]string{
	"service_intelligence.go": "279c216ed6d18d4bfbbfe5470e014707a2cdf122d77c453b257afd44d33bf162",
}

const (
	pinnedParentVersion    = "v0.0.0-20261220140249-2d6bff996b37"
	pinnedCoreserveVersion = "v0.9.24"
)

func TestPinnedCensusSource(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 74 {
		t.Fatalf("pinnedCensusSources has %d files, want 74", len(pinnedCensusSources))
	}
	if len(pinnedCoreserveSources) != 1 {
		t.Fatalf("pinnedCoreserveSources has %d files, want 1", len(pinnedCoreserveSources))
	}
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}} {{.Version}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	dir, version, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	if version != pinnedParentVersion {
		t.Fatalf("parent module = %s, pinned %s: re-census grants.go and re-pin this file", version, pinnedParentVersion)
	}
	out, err = exec.Command("go", "list", "-m", "-f", "{{.Dir}} {{.Version}}", "github.com/eshu-hq/eshu/go/coreserve").Output()
	if err != nil {
		t.Fatalf("locate the linked coreserve module: %v", err)
	}
	coreserveDir, coreserveVersion, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	if coreserveVersion != pinnedCoreserveVersion {
		t.Fatalf("coreserve = %s, pinned %s: re-census grants.go and re-pin this file", coreserveVersion, pinnedCoreserveVersion)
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
	for rel, want := range pinnedCoreserveSources {
		src, err := os.ReadFile(filepath.Join(coreserveDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read coreserve %s: %v", rel, err)
		}
		sum := sha256.Sum256(src)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("coreserve/%s at %s = %s, pinned %s: re-census grants.go against the new wiring", rel, coreserveVersion, got, want)
		}
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repositoriesread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, the 97 core files the Grants
// census and the lane's execution rest on (one map entry per file)
// at the linked parent module (github.com/eshu-hq/eshu/go
// v0.0.0-20261218181101-c31b0a1dedcc, coreserve v0.9.23 — both
// versions asserted in TestPinnedCensusSource): the store SQL the
// census was taken against — the ContentReader file, listing,
// aggregate, coverage, resolve, refs, workload-identity, and
// path-context legs with the shared file statements, the freshness
// composite, the list-page selection and retirement annotations, the
// membership live/batch reads, the manifest dependency reads with the
// delta-overlay snapshot and base resolution, the backfill generation
// CTE, the service-catalog correlation reads, and the #12308
// deployment-config query store/selector reads, and at v0.9.14 the
// coverage rollup (migration 473) and the live Kubernetes enrichment
// (deployed/infra live_kubernetes.go and handler.go, kubernetes enrich
// and resources SQL, migration 466) — the serve wiring
// that builds the stores from CoreServeDeps.DB (serve_router.go), the
// fourteen migrations defining the censused tables and partial index
// (repository_refs rides the already-pinned 004_content_store.sql;
// migration 010 covers the L6 story relationship tables; migration 453
// covers the #12308 content_entities config_kind partial index) plus
// the L6 story store reads (run correlations, read-model summary,
// deployment-evidence read model, documentation findings, target
// support, typed entity reads), and the leg-dispatch files (including
// the #198 catalog, dependency-edge pre-pass, and #12308
// deploy/config + selector files) that decide which store methods run
// at all (legDispatchSources below; a dispatch edit can reach an
// uncensused leg without touching any censused SQL file). coreserve
// exports no repositories-read manifest, so the dest manifest rests
// on having read exactly this code; any edit to a pinned file, a
// comment included, needs a reviewed re-census of grants.go and a
// re-pin of this file — the supplyread vocabulary-pin approach. The
// live proof (a live lane serving each PG-legged route as a role
// holding only Grants) is the second guard.
var pinnedCensusSources = map[string]string{
	"internal/query/content_reader.go":                                                      "598b571bc1a060808203ce77e9607d0e6e0207b5aa34855dd5f324a6d139a89f",
	"internal/query/content_reader_repository_refs.go":                                      "9710b83f7aba8289394007d019b4c29613fed4621d7d5ca994c363611415bb8f",
	"internal/query/content_reader_language.go":                                             "91b12b9a5e9e5b4be09909704a55a5a8d3a71d350adb67b66dc6ea839c9fd690",
	"internal/query/content_reader_language_inventory.go":                                   "7a4e630a4d486eec18908d34fd1f68abe080007ac485d0927a7e5dd87d59c87e",
	"internal/query/content_reader_coverage.go":                                             "7713d841a34c2bbf52d0efb6c7319fc33c5b503f0de340b1e3d261675bff7fe3",
	"internal/query/content_reader_repository_catalog.go":                                   "ff9a073c7275e287e7ddeebd0b70aa6e6e3ff42544e706df1f495a1f4300446e",
	"internal/content/artifacts/statements.go":                                              "2b64a3c43e4e19fb4663ac593bec2ca8d23fd2d8fde534106fa25f7322371762",
	"internal/storage/postgres/repository_freshness.go":                                     "6c71dc22be3efb8ed38ab711c448cf5ea61a973652e3dca23ecf4167e0ff2ffc",
	"internal/storage/postgres/repository_freshness_sql.go":                                 "58fac7d1ac985d656ff13f30e450edb77ba09939c05b3fb3c3f97bd9794575c1",
	"internal/storage/postgres/repository_selection_batch.go":                               "e51e38e10a20395ccc12bb5004cba400849c911e6b10b1d34244452479a52869",
	"internal/storage/postgres/repository_retirement_reads.go":                              "6ae3282865b756d5802ac2726015f1ac94de38b3b6f8b6d04b855712654e7744",
	"internal/storage/postgres/membership/batch_read.go":                                    "f1269b5ab172ccb22eea5ec36b14880a76bc64a0bd8d12c8c6434f627a199246",
	"internal/storage/postgres/membership/live_read.go":                                     "49ad619d16ddca0da14190eb899af9bd283d178f150b88d97d1c7dbf46985524",
	"internal/storage/postgres/manifest_dependency_read_sql.go":                             "abf2989c43a79749a87d3a71aa8412d275fdba60b7a270981efe2b6e13967afb",
	"internal/storage/postgres/active_repository_manifest_dependency.go":                    "be54be3a9712525a035687987828e8bec2e48fd66017dc0730ad87d0c53552bd",
	"internal/storage/postgres/delta_overlay.go":                                            "fd6d3807ed231ff23b1e57ecbb45e6f9f305465395059a059279846d5ca08de3",
	"internal/storage/postgres/delta_overlay_query.go":                                      "9b95de113ecc4e01cbcac272be73a62704c35b63993f1392a1799c48e01ea3e0",
	"internal/storage/postgres/delta_union_base.go":                                         "1f56aa6219356aa543bd8812004557f8c7f6749da52e8d5bfcd9327e74f95c57",
	"internal/storage/postgres/backfill/generation_cte.go":                                  "90ef91a38e4744f9a992134e2d15a2e7e2f5dd8432a6b25fcfbb99cda0c48848",
	"internal/query/repository/reads_read_admission.go":                                     "2501bf42b796010f010e6e6072f9e6f48177dbbd0223401480081d8b4973ad28",
	"internal/query/repository/reads_read_admission_contract_test.go":                       "413a668893d354e88cbafd5a77d6e1cebb187ff578673201bf173cd4434d0bf1",
	"internal/query/repository/handler.go":                                                  "9bf0b7d89f9944d1ff1ecf0aa78eb81588739b42febfbfc4841faae4d5aef915",
	"internal/query/repository/content_list.go":                                             "62b92867b32d26b8e42f3abff124b55d6a84ca8175b607a8da8a7407a846bf82",
	"internal/query/repository/list_filter.go":                                              "1d80ae04c1d3875fffd72469d0721f8f114863bf439a1e251d63e7c51924121c",
	"internal/query/repository/selection_annotation.go":                                     "d48a5c74c01c6be72b02231effbb99b2362cb54faca7c527403ce5bd75aa1036",
	"internal/query/repository/retirement_state.go":                                         "b62c0177cd57e7bc35bed572a5cd1cefcf164d9b3d131bf7750921458a1483be",
	"internal/query/repository/branches.go":                                                 "56dac54c3220ce27682d0fbde677df059ac155e06d377115f5fb49e0d0f8d6ae",
	"internal/query/repository/content.go":                                                  "5c5a6248fb66829afc76b26987b2427446e6dce143a4f1950e6868acd1e4103e",
	"internal/query/repository/tree.go":                                                     "f2fc4fdb02a8162b06a04c98c259ff2c875407389bcee043b5c6ad21a872d0c7",
	"internal/query/repository/coverage.go":                                                 "71c976c70a3130ddd66db43a5046cbf014e330bef54b89e6a4bbd9eae23c2e80",
	"internal/query/repository/stats.go":                                                    "b8b4adb1cd3a65d54f7b38641f85c5ae2931cfc7ca27c5a3386317eabd5e529b",
	"internal/query/repository/freshness.go":                                                "806c8c1fb967e61c136299f8110bbc3255d0d6290c7958cc5f2bd188f316e84a",
	"internal/query/repository/language_inventory.go":                                       "44fb54f5a4d26f3b175d3e0ffc3fd394b7ca50b7320043be09cd70dd643f8b2a",
	"internal/query/repository/context.go":                                                  "681d3ded09412e7fb630887a1712e2818e40c96e9f2b6917fd7e53190b331d28",
	"internal/query/repository/context_degrade.go":                                          "2f0b9e763140a51da3e16b93c511597c792e0b7c7aeef33442104a7943ecb33b",
	"internal/query/manifest/store.go":                                                      "5bc6519931a5d2e4e6b26250363984b92774db7af2ce11cb062e844b349db9cb",
	"internal/query/serve_router.go":                                                        "35f56446b70861f9f02502dd76d579db4198bb60dc26493b8a8484a8966b8d31",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                         "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":                        "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                             "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/004_content_store.sql":                            "236862da7ff45760fad77bd97d7bb82d323f0f3509e52032def81da77476b1cc",
	"internal/storage/postgres/migrations/005_fact_work_items.sql":                          "1ec8e11fcab1e34bc5655e2a0e72f7d30181d3f3a81e737a85e22adf416b61df",
	"internal/storage/postgres/migrations/006d_generation_retention_events.sql":             "09019aa15da75c6e14fa5cc37da89d07ff8f16310c065b06163e27a9dac90a15",
	"internal/storage/postgres/migrations/008_shared_projection_intents.sql":                "5b7357f41bb3756f82ca4a677b64dd16c03b41189fce49c1b3cef5d337bed6d6",
	"internal/storage/postgres/migrations/017_webhook_refresh_triggers.sql":                 "704751513920912dc06ab972528e144456db1ebcaabc49018539b857886f69a1",
	"internal/storage/postgres/migrations/166_repository_selection_observations.sql":        "a54e3077dc6c78c13362c8fcf462d01a6aa6a19483b5f57ec46cd0484088c2c7",
	"internal/storage/postgres/migrations/207_repository_retirements.sql":                   "7776852a103ef9a9c2b5db24beef2065614a1355405d344d35d8a17844eb590f",
	"internal/storage/postgres/migrations/010_relationship_tables.sql":                      "be371c26ed9c8d07d25b528f727b781edd1b3b1c536434b73e636182abe290a3",
	"internal/query/cicd/run_correlations.go":                                               "7074de6d69a9bef0d7881252817330d11224670fb510de94d8e793896b785c2a",
	"internal/query/repository_read_model_summary.go":                                       "7e3882692627fa0a5a7c1be6d3caacc40da615316fc4f052035775d932884585",
	"internal/query/repository_deployment_evidence_read_model.go":                           "a8516b536ed96f95320c746b3b734603e6f2cafe0c37a0cfe81581efc95af427",
	"internal/query/documentation_read_model.go":                                            "b83a953dd220f3d95576d5932b6538b18f7898386525db11767ceccbda783b32",
	"internal/query/documentation_target_read_model.go":                                     "9e53ea66e06adbab93b1ea7185176925826a481033220ebeb0bb057360d3b01b",
	"internal/query/documentation_facts.go":                                                 "3f2522d4d9a11c6187dd9ac7ff0f8baef2238a8bfcdeaa80a5e3e2135c304f15",
	"internal/query/documentation_source_only.go":                                           "d86f8fecb1919b9cdeb4a23bd4cb6f5f14c7d8080c0135d6635a184b326b4737",
	"internal/query/service_story_target_support.go":                                        "6310aa62178aaff9deaa919d87028c6bbb903929de0bfe6e6c05a77fee537b7e",
	"internal/query/service_story_target_support_source_only.go":                            "f0ef493e9b4ac8d3018bdb8416ade7ca17736681cc6c4dd2ff8b303736b5fc6c",
	"internal/query/content_reader_by_type.go":                                              "d1c3c68e09c24fdb3d64e09beeb78d9f430830dc7adc44b93cb5a8db21e0e60f",
	"internal/query/repository/story_coverage.go":                                           "006973bfe0a0b5c9c53b4b0baccc9d3056ac7e376ac74ccee4c4932ac21c3515",
	"internal/query/repository/story_counts.go":                                             "4075f7f2b91776101c458e569d4da4a7b282b867bfad195ae940d76869ee3850",
	"internal/query/repository/story_deployment_evidence.go":                                "b92bfce999f4cc1c9b5857023a0681279ea999d64fcf0529a09872d60323911a",
	"internal/query/repository/semantics.go":                                                "eca1bb92937c9f9d8d8a9fb750ca31d7f26437052a20e509847db09125bf228d",
	"internal/query/repository/infrastructure.go":                                           "7ee440201af5c5933451c56538bc8bf62a45b8cccff16e55c8bbf00c0532b882",
	"internal/query/repository/narrative_enrichment.go":                                     "d7be77eda71183becf4ed01d203f8072ecc1162f0f9b7d305281a26ede01c26d",
	"internal/query/repository/context_helpers.go":                                          "266cae616d24ed9eb9de61018660976ba3930ccc08c1e647b167ea813b3f487c",
	"internal/query/repository/story_evidence_detail.go":                                    "dac5ce86ef4c36066c015b0bac03575a208d15866feb00f7aa4a8374c5baa235",
	"internal/query/repository/deployment_artifacts_stage.go":                               "e5d53a45193d79530be4d4e5378e56bf9fd8956889f5820a2c0483e56b6da45a",
	"internal/query/repositoryartifacts/repository_deployment_artifacts_loader.go":          "842debd8f1766b681ddf614c5c071f77551d0b8e5448eceda2bfa925764be40e",
	"internal/query/repositoryartifacts/cicd_evidence.go":                                   "f3ad69fb6ff571efe8ba96e1fdd06b335ccab48f3595ccb725cd8cebb03afd14",
	"internal/query/repositoryartifacts/candidate_budget.go":                                "8b53deb41c09886f8bf8130e04789311eea910c45d0ffa41588b50d12aab0fa4",
	"internal/query/querycontract/cicd_run_correlations.go":                                 "8683af098fd2599461ea161674a82e9d77a7f4f7db8310c4d45e914a8e5dffc3",
	"internal/query/querycontract/documentation_story.go":                                   "42f14a2a488439a55e11d220f5f235339e346061b2203c3bba2f8c97bf85ee51",
	"internal/query/querycontract/repository/dependency_types.go":                           "aa2ad71ab5147efa2c7eba69d410b7a4d5a60a3f44b1b9fe8dc4b3fd78a163b4",
	"internal/query/querycontract/story_collection_helpers.go":                              "938701d62d5cf694ab203bb86b0798341be972a5a004607ff0f4fa0acbf700ef",
	"internal/query/support/routing.go":                                                     "42b0d6fb67e2f765d984a114e8d6426469576149f9e447dae38a5a02dbcb0422",
	"internal/query/support/jira_issue_link.go":                                             "5778544aa44a1a8891398407c9260ac8a45f2eae5b2669c9924818c891d828e9",
	"internal/query/repository/catalog.go":                                                  "6491d308bd8ec6b8a66fa7cf99698c0391c40ac301ae162fe910f6c5bb3a1618",
	"internal/query/repository/catalog_page.go":                                             "c80dbea3998bf3c4e4b81370b68c6bec17e1a9e810c6200a18422220b4c90b4d",
	"internal/query/repository/catalog_workload_environments.go":                            "746ff05dc720a1b1b747928eb401c07f9bf458ec10bf4287970eb38318bf03d0",
	"internal/query/repository/dependency_cluster.go":                                       "d28a0d56912a36c321efe6123fe5acd0a6fe3b68cb8d62a6084cdc3494b2afa8",
	"internal/query/repository/dependency_edge_unscoped.go":                                 "74742d1a436754b189e252ae22c9022c05bce5ee8d8cf7cdd90481c07c70ef58",
	"internal/query/repository/dependency_edge_cap.go":                                      "92d027a8e90e770faedf273e7800170e2eccf6e2043325a605a64f645ef88837",
	"internal/query/service/catalog_correlations.go":                                        "8fb3592f267c3822b1604ee761df3dd0d7d31055ee641d38084b9a0861a68af6",
	"internal/query/deploy/config/handler.go":                                               "8c87f6bed0120e4849458d2e8b9716f83a618b82ac320ca6d0cb3fa17dd2346a",
	"internal/query/deploy/config/service_scope.go":                                         "3f165e3fa86696cd0fe927afe595a58be664ca7f8d179bbd57723d5d622bdd52",
	"internal/query/selector/selector.go":                                                   "e4030c13af1294670a1502bf9efe91d7ff2f7821fd094fde50188a5272d29371",
	"internal/storage/postgres/deploy/config/store.go":                                      "673266c4d706a04bf8f3d507a13a1452dec2d4ec4034f0cc9cd204e85196dbc9",
	"internal/storage/postgres/migrations/453_content_entities_config_kind_partial_idx.sql": "d38002c41230732f41d74e8de8b4627da5e31b06ad011f2fb35628755667d753",
	// #12420 pre-computed coverage summary rollup read by ContentReader.RepositoryCoverage.
	"internal/storage/postgres/migrations/473_repository_content_coverage_summaries.sql": "75d79f4c3e274286c5e6abd1fece927077854e7a06170188d8777b228c1a245c",
	// eshu#12426 live Kubernetes enrichment on deployed-infrastructure.
	"internal/query/kubernetes/enrich.go":                                                        "1c6ee74ea240a88970c87850a74fe6d8996dcc558623ba4acb18ce665fc5c12e",
	"internal/query/kubernetes/enrich_target.go":                                                 "8d8ab4fde5135ddc08ac89ddc3c2bbb951c2c16efc93cf6dc1d75b3954a60c52",
	"internal/query/kubernetes/graph_grant.go":                                                   "ebbe2f840e2fad5c1366b08ccaa1f6d26a16a6b224bf0ae96691c9febd5f4561",
	"internal/query/kubernetes/resources_sql.go":                                                 "bafa3c37fb373407ea03d95a2def2ba53feb2927232602f3a2062bb85f6a3550",
	"internal/query/kubernetes/resources_store.go":                                               "8779744b4253f2753e2167a06c1b3918b867f9c9d02c9810aff4c3fe224e7fbf",
	"internal/query/repository/deployed/infra/live_kubernetes.go":                                "531a5a830c51bce79670e408d4b6b35d84c9535b8fe2e84e2beef9029e45d707",
	"internal/query/repository/deployed/infra/handler.go":                                        "3211c9d902fc0280384a96063193571cb3c063bc909d8c888a7a16ea209bdc27",
	"internal/query/incident/fleet_enrich.go":                                                    "a0f2991fd363f45e1a15163b400b021c51831a9e61a238cfee7b8c89628f7f1b",
	"internal/query/incident/fleet_sql.go":                                                       "4670a54a286490009a60a98ead9c5fd611d6bca31b4eeaa782260369d3f3f3ec",
	"internal/query/incident/fleet_store.go":                                                     "e3963e58417cee295bc248a3744e62781795856e0e92e0cc5bc511cbf0808377",
	"internal/query/observability/assets/enrich.go":                                              "b39e6e6e67550f285e40557581bd3e332359d4595eaeb32ec59263e99592524c",
	"internal/query/observability/assets/sql.go":                                                 "98ab1daf26f3e932837e78e91da142858debe274fe6257dfa4700a0d36663410",
	"internal/query/observability/assets/store.go":                                               "6fdc0d891a0ad188030875a9270245b08d8e11a08d66630fa9901b2642aeeaa6",
	"internal/storage/postgres/migrations/466_kubernetes_live_objects_current.sql":               "f04cff98e7a85bbc4711fb367fcbcfa044b457b79fa24233d8b55caefeea5266",
	"internal/storage/postgres/migrations/474_observability_pagerduty_read_models.sql":           "60e735041e661579a26a5061a039753119b6b81211da281395e4fe49ffb7be87",
	"internal/storage/postgres/migrations/480_incidents_current_fleet_created_browse_idx.sql":    "6612f799eaabb789d70c74863617a85f2c6697bb0b3559c6b6c10691673e4f0f",
	"internal/storage/postgres/migrations/481_incidents_current_provider_status_created_idx.sql": "d356aaf4700235d32f8d6bdd32be4a8ef14a7b2bc8c1bd6499df747c08431c68",
}

// legDispatchSources is the subset of pinnedCensusSources that
// decides WHICH Postgres legs run, as opposed to the SQL those legs
// execute: the read-admission port, the per-route handlers that
// fan out to ContentReader/Freshness/selection/retirement/manifest
// methods, and the degradation vocabulary that decides whether a
// failed read fails the route or degrades it. A dispatch edit can
// route a served handler to an uncensused store method without
// touching any censused SQL file, so these files are pinned too:
// any edit, a comment included, fails TestPinnedCensusSource
// until the leg set is re-censused. What this proves is exactly
// that — byte identity of the dispatch code against the censused
// parent. It does not prove the census complete for dispatch code
// outside this list; the live proof (every PG-legged route served
// as a role holding only Grants) is the guard for that.
var legDispatchSources = []string{
	"internal/query/repository/reads_read_admission.go",
	"internal/query/repository/handler.go",
	"internal/query/repository/content_list.go",
	"internal/query/repository/list_filter.go",
	"internal/query/repository/branches.go",
	"internal/query/repository/content.go",
	"internal/query/repository/tree.go",
	"internal/query/repository/coverage.go",
	"internal/query/repository/stats.go",
	"internal/query/repository/freshness.go",
	"internal/query/repository/language_inventory.go",
	"internal/query/repository/context.go",
	"internal/query/repository/context_degrade.go",
	"internal/query/repository/story_coverage.go",
	"internal/query/repository/story_counts.go",
	"internal/query/repository/story_deployment_evidence.go",
	"internal/query/repository/story_evidence_detail.go",
	"internal/query/repository/semantics.go",
	"internal/query/repository/infrastructure.go",
	"internal/query/repository/narrative_enrichment.go",
	"internal/query/repository/context_helpers.go",
	"internal/query/repository/deployment_artifacts_stage.go",
	"internal/query/repositoryartifacts/repository_deployment_artifacts_loader.go",
	"internal/query/repositoryartifacts/cicd_evidence.go",
	"internal/query/repositoryartifacts/candidate_budget.go",
	"internal/query/cicd/run_correlations.go",
	"internal/query/repository_read_model_summary.go",
	"internal/query/repository_deployment_evidence_read_model.go",
	"internal/query/documentation_read_model.go",
	"internal/query/documentation_target_read_model.go",
	"internal/query/documentation_facts.go",
	"internal/query/documentation_source_only.go",
	"internal/query/service_story_target_support.go",
	"internal/query/service_story_target_support_source_only.go",
	"internal/query/support/routing.go",
	"internal/query/support/jira_issue_link.go",
	"internal/query/content_reader_by_type.go",
	"internal/query/querycontract/cicd_run_correlations.go",
	"internal/query/querycontract/documentation_story.go",
	"internal/query/querycontract/story_collection_helpers.go",
	"internal/query/repository/catalog.go",
	"internal/query/repository/catalog_page.go",
	"internal/query/repository/catalog_workload_environments.go",
	"internal/query/repository/dependency_cluster.go",
	"internal/query/repository/dependency_edge_unscoped.go",
	"internal/query/repository/dependency_edge_cap.go",
	"internal/query/service/catalog_correlations.go",
	"internal/query/deploy/config/handler.go",
	"internal/query/deploy/config/service_scope.go",
	"internal/query/selector/selector.go",
	"internal/storage/postgres/deploy/config/store.go",
	"internal/query/serve_router.go",
}

// factTableMigrations is empty for this lane: unlike the impact
// lane's L7 fact-table deferral, the repositories census grants
// every fact table the 10 D4 legs read (fact_records plus the
// freshness work tables) at L0, so no REQUIRED-at-later-leaf
// table definition needs pinning while ungranted.
var factTableMigrations = []string{}

// pinnedParentVersion and pinnedCoreserveVersion are the module
// versions the census was taken against. The digest loop alone
// cannot distinguish "same bytes at a new pin" from "the censused
// pin"; the version assertions make every bump fail here by name,
// so re-pinning is always a reviewed census act.
const (
	pinnedParentVersion    = "v0.0.0-20261218181101-c31b0a1dedcc"
	pinnedCoreserveVersion = "v0.9.23"
)

// TestPinnedDispatchSourcesPresent pins that every leg-dispatch
// file named above is actually in the digest map
// TestPinnedCensusSource judges. A file listed here but missing
// from the map would make the dispatch claim in doc.go false
// while every digest still passed.
func TestPinnedDispatchSourcesPresent(t *testing.T) {
	if len(pinnedCensusSources) != 106 {
		t.Errorf("pinnedCensusSources has %d files, want 106", len(pinnedCensusSources))
	}
	for _, rel := range append(slices.Clone(legDispatchSources), factTableMigrations...) {
		if _, ok := pinnedCensusSources[rel]; !ok {
			t.Errorf("%s is a leg-dispatch or L7-census source but has no digest pin", rel)
		}
	}
}

// TestPinnedCensusSource fails when the linked core module's
// repositories SQL differs from the source the grant census was
// taken against.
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

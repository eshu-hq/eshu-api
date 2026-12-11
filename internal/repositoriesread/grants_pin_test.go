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
// v0.0.0-20261211165252-5184e0de80ab, coreserve v0.9.20 — both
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
	"internal/query/content_reader.go":                                                      "1dfff89fb09658d366664c5a020156ea017483544445578cb6a717d9d0fa3d73",
	"internal/query/content_reader_repository_refs.go":                                      "9710b83f7aba8289394007d019b4c29613fed4621d7d5ca994c363611415bb8f",
	"internal/query/content_reader_language.go":                                             "91b12b9a5e9e5b4be09909704a55a5a8d3a71d350adb67b66dc6ea839c9fd690",
	"internal/query/content_reader_language_inventory.go":                                   "7a4e630a4d486eec18908d34fd1f68abe080007ac485d0927a7e5dd87d59c87e",
	"internal/query/content_reader_coverage.go":                                             "7713d841a34c2bbf52d0efb6c7319fc33c5b503f0de340b1e3d261675bff7fe3",
	"internal/query/content_reader_repository_catalog.go":                                   "062ac9473ac4722390ea660761e277afcae40e334f5ddb011f943e56fa4b0dfb",
	"internal/content/artifacts/statements.go":                                              "2b64a3c43e4e19fb4663ac593bec2ca8d23fd2d8fde534106fa25f7322371762",
	"internal/storage/postgres/repository_freshness.go":                                     "6c71dc22be3efb8ed38ab711c448cf5ea61a973652e3dca23ecf4167e0ff2ffc",
	"internal/storage/postgres/repository_freshness_sql.go":                                 "58fac7d1ac985d656ff13f30e450edb77ba09939c05b3fb3c3f97bd9794575c1",
	"internal/storage/postgres/repository_selection_batch.go":                               "e51e38e10a20395ccc12bb5004cba400849c911e6b10b1d34244452479a52869",
	"internal/storage/postgres/repository_retirement_reads.go":                              "6ae3282865b756d5802ac2726015f1ac94de38b3b6f8b6d04b855712654e7744",
	"internal/storage/postgres/membership/batch_read.go":                                    "f1269b5ab172ccb22eea5ec36b14880a76bc64a0bd8d12c8c6434f627a199246",
	"internal/storage/postgres/membership/live_read.go":                                     "49ad619d16ddca0da14190eb899af9bd283d178f150b88d97d1c7dbf46985524",
	"internal/storage/postgres/manifest_dependency_read_sql.go":                             "abf2989c43a79749a87d3a71aa8412d275fdba60b7a270981efe2b6e13967afb",
	"internal/storage/postgres/active_repository_manifest_dependency.go":                    "d628fee0d2bb66897b336355b0804318fb77c992b1d951a6a9bd185f67617629",
	"internal/storage/postgres/delta_overlay.go":                                            "fd6d3807ed231ff23b1e57ecbb45e6f9f305465395059a059279846d5ca08de3",
	"internal/storage/postgres/delta_overlay_query.go":                                      "9b95de113ecc4e01cbcac272be73a62704c35b63993f1392a1799c48e01ea3e0",
	"internal/storage/postgres/delta_union_base.go":                                         "1f56aa6219356aa543bd8812004557f8c7f6749da52e8d5bfcd9327e74f95c57",
	"internal/storage/postgres/backfill/generation_cte.go":                                  "90ef91a38e4744f9a992134e2d15a2e7e2f5dd8432a6b25fcfbb99cda0c48848",
	"internal/query/repository/reads_read_admission.go":                                     "2501bf42b796010f010e6e6072f9e6f48177dbbd0223401480081d8b4973ad28",
	"internal/query/repository/reads_read_admission_contract_test.go":                       "413a668893d354e88cbafd5a77d6e1cebb187ff578673201bf173cd4434d0bf1",
	"internal/query/repository/handler.go":                                                  "6aede62a5ccc7cceca0c4d726916d35eebf85c294f610418a6c9aa7effdaa325",
	"internal/query/repository/content_list.go":                                             "bf71f892d77c1cf1a29d0b8941bc81c9b6fb5517aae072070f9b3ff8383753d4",
	"internal/query/repository/list_filter.go":                                              "f86da6bcedee4705667445c404f996b85e738348c300112cd829d3b7cc67b313",
	"internal/query/repository/selection_annotation.go":                                     "d48a5c74c01c6be72b02231effbb99b2362cb54faca7c527403ce5bd75aa1036",
	"internal/query/repository/retirement_state.go":                                         "b62c0177cd57e7bc35bed572a5cd1cefcf164d9b3d131bf7750921458a1483be",
	"internal/query/repository/branches.go":                                                 "48fa21b64a3bc4c1e94cbcd8f1fec5613dd4e6f17eaf3c81242a9d7d360e2a1c",
	"internal/query/repository/content.go":                                                  "5c5a6248fb66829afc76b26987b2427446e6dce143a4f1950e6868acd1e4103e",
	"internal/query/repository/tree.go":                                                     "f2dd900b784c9f96dfee84e3aace4ca5f2525da5444408273d1148a8ae3c1913",
	"internal/query/repository/coverage.go":                                                 "b98c61e387b846e1dd629572b2e105d3878a0e34290671815f776b626b2a480e",
	"internal/query/repository/stats.go":                                                    "b8b4adb1cd3a65d54f7b38641f85c5ae2931cfc7ca27c5a3386317eabd5e529b",
	"internal/query/repository/freshness.go":                                                "806c8c1fb967e61c136299f8110bbc3255d0d6290c7958cc5f2bd188f316e84a",
	"internal/query/repository/language_inventory.go":                                       "c621fa954bf1700ec533952b38a08c1e7fc7405343f23f063af3eee67a9e5ef1",
	"internal/query/repository/context.go":                                                  "3254012db3bc3edf8799b09e8d6e96202c2de7c3621ac72a9f200eb6b908b428",
	"internal/query/repository/context_degrade.go":                                          "2a5aae6011d4adc00847072cbdf6932975f0861e3c2b39ac16a8e1b030f7117e",
	"internal/query/manifest/store.go":                                                      "5bc6519931a5d2e4e6b26250363984b92774db7af2ce11cb062e844b349db9cb",
	"internal/query/serve_router.go":                                                        "acf1748d2c87aabed65c79f89a2fa6d5b9ea5554841533a595cdc67910336e0a",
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
	"internal/query/cicd/run_correlations.go":                                               "aabd376fa0e78252bf08afa3be4ddc7cc8f6aaeef9c9a567ae1d0c04b070fbe3",
	"internal/query/repository_read_model_summary.go":                                       "8ae0ec7525fca8a33ab14d038fcc4d36dffb0068776b7561c6eb455e10760d01",
	"internal/query/repository_deployment_evidence_read_model.go":                           "a8516b536ed96f95320c746b3b734603e6f2cafe0c37a0cfe81581efc95af427",
	"internal/query/documentation_read_model.go":                                            "c1fc0841156c972dd2c4f31c526cd48a4cfee577a9a71c8e7ff77e6baa63d006",
	"internal/query/documentation_target_read_model.go":                                     "e9fcc33196cdccec5419c7a915c3d255327c143b8c3e83857508b612eff4ce21",
	"internal/query/documentation_facts.go":                                                 "9d0981ca47cb1d4811bf0621021ca08e05f4a621b20cf5db89759e8730a5fef3",
	"internal/query/documentation_source_only.go":                                           "3858bb0ce4c1c0b9393808d7e7adbf4b9484073f06156855c40dfb7f0cf67eaf",
	"internal/query/service_story_target_support.go":                                        "81264d29a3c31cd0d6e29608d9c74e6c5ab1ed514d1c511ebf8f0c4572978321",
	"internal/query/service_story_target_support_source_only.go":                            "f0ef493e9b4ac8d3018bdb8416ade7ca17736681cc6c4dd2ff8b303736b5fc6c",
	"internal/query/content_reader_by_type.go":                                              "7eab2154975a0ae6e5ee6df868ad04d6bd97d6473c2eaf0f23d0faba0c6e0626",
	"internal/query/repository/story_coverage.go":                                           "006973bfe0a0b5c9c53b4b0baccc9d3056ac7e376ac74ccee4c4932ac21c3515",
	"internal/query/repository/story_counts.go":                                             "0e8a2654bb9fdb0adda2ae5ff7019ae6a594c1d176a91c5496615ee08cb43ad7",
	"internal/query/repository/story_deployment_evidence.go":                                "b92bfce999f4cc1c9b5857023a0681279ea999d64fcf0529a09872d60323911a",
	"internal/query/repository/semantics.go":                                                "eca1bb92937c9f9d8d8a9fb750ca31d7f26437052a20e509847db09125bf228d",
	"internal/query/repository/infrastructure.go":                                           "7ee440201af5c5933451c56538bc8bf62a45b8cccff16e55c8bbf00c0532b882",
	"internal/query/repository/narrative_enrichment.go":                                     "d7be77eda71183becf4ed01d203f8072ecc1162f0f9b7d305281a26ede01c26d",
	"internal/query/repository/context_helpers.go":                                          "29c055014b0feec22b11247d8846f02f94df8e0fb6a51e2711ab5fe9fa58c823",
	"internal/query/repository/story_evidence_detail.go":                                    "dac5ce86ef4c36066c015b0bac03575a208d15866feb00f7aa4a8374c5baa235",
	"internal/query/repository/deployment_artifacts_stage.go":                               "e5d53a45193d79530be4d4e5378e56bf9fd8956889f5820a2c0483e56b6da45a",
	"internal/query/repositoryartifacts/repository_deployment_artifacts_loader.go":          "842debd8f1766b681ddf614c5c071f77551d0b8e5448eceda2bfa925764be40e",
	"internal/query/repositoryartifacts/cicd_evidence.go":                                   "f3ad69fb6ff571efe8ba96e1fdd06b335ccab48f3595ccb725cd8cebb03afd14",
	"internal/query/repositoryartifacts/candidate_budget.go":                                "8b53deb41c09886f8bf8130e04789311eea910c45d0ffa41588b50d12aab0fa4",
	"internal/query/querycontract/cicd_run_correlations.go":                                 "8683af098fd2599461ea161674a82e9d77a7f4f7db8310c4d45e914a8e5dffc3",
	"internal/query/querycontract/documentation_story.go":                                   "42f14a2a488439a55e11d220f5f235339e346061b2203c3bba2f8c97bf85ee51",
	"internal/query/querycontract/repository/dependency_types.go":                           "aa2ad71ab5147efa2c7eba69d410b7a4d5a60a3f44b1b9fe8dc4b3fd78a163b4",
	"internal/query/querycontract/story_collection_helpers.go":                              "938701d62d5cf694ab203bb86b0798341be972a5a004607ff0f4fa0acbf700ef",
	"internal/query/support/routing.go":                                                     "c61865708d0af7740cec852f9f2830b18ab05db85cfeb26478ef6cd0c04add82",
	"internal/query/support/jira_issue_link.go":                                             "4d6ccae3fc6e21806652c5c8a4531b4b3ec2e13ca3eb6532725ec44f04236cff",
	"internal/query/repository/catalog.go":                                                  "c028d875468108060666b8cd81d684b38d69f4bde85f118ad11322581a12aa16",
	"internal/query/repository/catalog_page.go":                                             "415639e93ab36f197be7e5e90b6fb65cd8f9839af49c22879d5d1a4393150c5a",
	"internal/query/repository/catalog_workload_environments.go":                            "b344f8e857e8b01d79439c390e61d152a6c7f5f414e5909467930d8aed333944",
	"internal/query/repository/dependency_cluster.go":                                       "b483ae479235f2b8b174cec6b6eee3173becf3f661d8e47c36c24a639b2075b5",
	"internal/query/repository/dependency_edge_unscoped.go":                                 "74742d1a436754b189e252ae22c9022c05bce5ee8d8cf7cdd90481c07c70ef58",
	"internal/query/repository/dependency_edge_cap.go":                                      "92d027a8e90e770faedf273e7800170e2eccf6e2043325a605a64f645ef88837",
	"internal/query/service/catalog_correlations.go":                                        "36358f0c482cf28af6cb836c7e0cb4a3957b30283cbdba3839007efa925f17cc",
	"internal/query/deploy/config/handler.go":                                               "d73270740a48a2204bc4047b8b1495d2261ce2d6d5917947aaa4bfdf1dca8d31",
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
	"internal/query/kubernetes/resources_sql.go":                                                 "df51a358aa0fb96f348a147082415199c047c5f1158d673b13ab27d117a0b161",
	"internal/query/kubernetes/resources_store.go":                                               "9b8f23b00ad3d7f069911e5ec5de2f2e842b31c84333028a8e689ed3be6639ff",
	"internal/query/repository/deployed/infra/live_kubernetes.go":                                "531a5a830c51bce79670e408d4b6b35d84c9535b8fe2e84e2beef9029e45d707",
	"internal/query/repository/deployed/infra/handler.go":                                        "09685a1c834acc3cc676083a9d93b353ef47a1a524e349ac1087494f88e409e9",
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
	pinnedParentVersion    = "v0.0.0-20261211165252-5184e0de80ab"
	pinnedCoreserveVersion = "v0.9.20"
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

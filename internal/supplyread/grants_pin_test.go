// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, the 174 core files the Grants
// census and the lane's execution rest on (one map entry per file:
// 20 L-ADV files, 13 L-CIMG files, 80 L-IMPACT files, 8 L-SBOM files,
// 25 L-SECALERT files, 7 v0.9.14 DevSecOps files, 14 v0.9.20 Wave 3
// cloud posture/remediation/Trusted Advisor files, and 7 migration 497
// read-model files under their comments below) at the linked parent module (github.com/eshu-hq/eshu/go
// v0.0.0-20261222012913-410c937a7830, coreserve v0.9.27): the store
// SQL the census was taken from, plus the execution-deciding files
// around it — the two stores and the supports derivation, the
// winners-gate parse (impact/findings.go), the serve wiring that
// resolves both gates from Getenv (serve_router.go,
// serve_adapters_data.go), the repository selector, the three
// route handlers, and the rollup store (the supports readiness
// predicate retired in #12921: supports are unconditionally ready, so
// its backfill file left the census). coreserve exports no advisory-read manifest, so the
// dest manifest rests on having read exactly this code; any edit
// to a pinned file, a comment included, needs a reviewed
// re-census of grants.go and a re-pin of this file — the
// failureread vocabulary-pin approach. The live proof
// (cmd/eshu-api/supplychain_advisory_live_test.go) is the second
// guard: it serves every route as a role holding only Grants.
var pinnedCensusSources = map[string]string{
	"internal/query/supply/chain/advisory/catalog_sql.go":               "bf7d8fde41565262cf091e143075c9abb047a10136ea24e8f8ccd90f08552fda",
	"internal/query/supply/chain/advisory/catalog_filtered_sql.go":      "a95489cf210f1cc45143657917d8398c27ddcb56f6e32bc11246e26f74470667",
	"internal/query/supply/chain/advisory/catalog_rollup_sql.go":        "2d80f6f00965de5cbf17321d84ba15ea14b227abbd5b6be169487da902241e4f",
	"internal/query/supply/chain/advisory/catalog_store.go":             "ec7733366f6eedb1bf27b5a5fa79db5ea6cc75f1a5ba0339e2cceb73d88281ec",
	"internal/query/supply/chain/advisory/evidence_sql.go":              "5872b9a2748853cd8ebb1a0f5ef4ef6485eb7d6d8e798b4a13918a4152dfed1e",
	"internal/query/supply/chain/advisory/evidence_sql_package_legs.go": "2f5f8cf14b2b522ed4c6498d525489856aa7a6dbcb969da0dca83e7d1b44356c",
	"internal/query/supply/chain/advisory/evidence_store.go":            "80654132e022928e41541e56dc1a891d8ede802949f5688f1a016e0167ce766a",
	"internal/query/supply/chain/advisory/evidence_supports.go":         "f49e95d9068dea0d826ee86026bb8b3c3bd5db3ab655f1305b0860e796170854",
	"internal/query/supply/chain/advisory/ghsa_newest_copy_sql.go":      "78e71767a9533aca5bcba6194f0d297b817284590332dfabef03e59ae8f34007",
	"internal/query/supply/chain/impact/findings.go":                    "ae2e9de3ea5eec95c9c7c1169aafb4b15fd0d18a2cae3cd769b52e6ccea53d07",
	"internal/query/supply/chain/catalog_handler.go":                    "88c4c802a58855ca2ae13294f55d113fb10da2c00414234aa357d73ef2d70d3e",
	"internal/query/supply/chain/evidence_handler.go":                   "7d02bf790612e213c724ed7d8007b326e73a8abcd93094e003ebac583f9eeb0b",
	"internal/query/supply/chain/vulnerability_detail_handler.go":       "a02423c72e968fc753637c4c012e9126d8541cb1f512281a8b28e7693eb8e822",
	"internal/query/serve_router.go":                                    "35f56446b70861f9f02502dd76d579db4198bb60dc26493b8a8484a8966b8d31",
	"internal/query/serve_adapters_data.go":                             "6e421a79541863fad27e1eb780ad489354a88641b580a920816ab812acf9eaca",
	"internal/query/selector/selector.go":                               "e4030c13af1294670a1502bf9efe91d7ff2f7821fd094fde50188a5272d29371",
	"internal/storage/postgres/advisory/rollup/cte.go":                  "d3029615b12254dec3c9b5f3e2bee084628a266e737a80f371b4e058b48f68c1",
	"internal/storage/postgres/advisory/rollup/sql.go":                  "62d909da298ce54a9dd716933a4fef03d75aa8a8f755fb4bfa8eedae92a86619",
	"internal/storage/postgres/advisory/rollup/store.go":                "a5ca92c554ade02cdbcccd99ca44e7c9c490e8fd6a94aaa525cc3827817b5802",
	"internal/query/content_reader_repository_catalog.go":               "ff9a073c7275e287e7ddeebd0b70aa6e6e3ff42544e706df1f495a1f4300446e",
	// L-CIMG (#297/#298/#299): the three route handlers, their store
	// ports and Postgres stores, the V3 view SQL, the
	// collector-readiness probe the list handler runs on an empty
	// page, and the two migrations defining the supports tables and
	// the security-invoker current view.
	"internal/query/supply/chain/container_images.go":                                                            "479e366da225f93096d3b1861e5259358721a708b8edaa7d4f607c2138320f84",
	"internal/query/supply/chain/container_image_identity_aggregates_handler.go":                                 "532b85ae46f4f4d859266bb9d16cbc51bd66f75f6a33466167fc0e5f15b65d06",
	"internal/query/supply/chain/container_image_identity_scope.go":                                              "6382875ea603088fccc51b9f46657d97a6b3ba4b7efbe3f2603c163bf702b2c1",
	"internal/query/supply/chain/store_container_image.go":                                                       "6751cf4081f3fb2a67a0b1dcab1de0203ca62cdf5ba02b4c929b90d72f8fe4e2",
	"internal/query/supply/chain/handler.go":                                                                     "ba8b78c2e18137efd2f72a1fe5dbc5af29c9a519b32ffa2524a3d628a006db02",
	"internal/query/supply/chain/collector_readiness.go":                                                         "c1f0810def56fb194f569fa526f9fd513610dd5c40cdcbc25824ede70f218a61",
	"internal/query/container_image_identities.go":                                                               "0967fdc5fb7f4b6ce2e0390273ba2c65aec294d86d7fc0e5ae8172f67d0254bb",
	"internal/query/container_image_identity_aggregates.go":                                                      "5c3a192e9eba43091f50c0b711ce986025d415353957b95cc4d72523435a0aad",
	"internal/query/container_image_identity_v3_sql.go":                                                          "6aa904be53441bb494e8e54d26489e56abd8707a3dbe91365654f2f23d79692b",
	"internal/query/collector_list_readiness_postgres.go":                                                        "00ba666deed7d5a542bfdf53c4114f61708664d82400ab401204d9f607c091ae",
	"internal/storage/postgres/migrations/092_container_image_identity_support_store.sql":                        "51087593ff2ef2636a9296b74b4975fafd3f982233abcd5cee37cb1a407ed7e5",
	"internal/storage/postgres/migrations/092a_container_image_identity_support_current_view.sql":                "011766e601f76cfd23d5c0ed765b72f416faff748bd252478ca26edf7d0cd5bd",
	"internal/storage/postgres/migrations/478_container_image_identity_current_supports_legacy_materialized.sql": "d0a4bd4b0353289d5aef0b547eb7281a13aba3929b7d8c8f61b888bc6f8b8631",
	// L-IMPACT (#300/#301/#302/#303): the impact finding, aggregate,
	// grouped-inventory, explanation, and readiness stores with
	// every SQL fragment their executed statements assemble (the
	// protected-source authority vectors and runtime-filter CTEs
	// included), the read-route gate decision, the four route
	// handlers with the cloud/kubernetes/runtime-context probes and
	// repository selector they run, the cloud owner-ledger store,
	// and the migrations defining the supports (the key_presence
	// bitmask included), winners, and watermark tables, plus the
	// v0.8.1 owner_scope_id columns on supports and winners.
	// impact/findings.go and the serve wiring are
	// already pinned in the L-ADV block above.
	"internal/query/supply/chain/impact/aggregates.go":                                                    "b216471c944c4a9a4ef813cb1e69d14a1327955c529b3f28e7ffee08bb897e76",
	"internal/query/supply/chain/impact/aggregates_queries.go":                                            "b41f2ad9e45fc73d003cab20b8d4300c8680c62903a6322f4d428988996dc729",
	"internal/query/supply/chain/impact/aggregates_supplement_queries.go":                                 "3aab7edc36fc856963ee465f26b8e302b7b4f54c48bf3916532f806136ca5995",
	"internal/query/supply/chain/impact/aggregates_supports_queries.go":                                   "03cbbda5b7cf23da59db3965fc4bfeae5b8c5128cc3e93738a673424f8780ed5",
	"internal/query/supply/chain/impact/aggregates_winners_guard.go":                                      "5df0b963c411527a33d629a858b10411df49acd3ca845f35e3c3b8b5e9dcab08",
	"internal/query/supply/chain/impact/aggregates_winners_queries.go":                                    "79c4d5b4cf59facc69aa741b5bef5d09a5531d72192449e05ee8cc3c6587f556",
	"internal/query/supply/chain/impact/explain.go":                                                       "7ad427be508e16beeb876cc5e5bbdf2de8369ccf2e38f6ea0030c35fbf17fde9",
	"internal/query/supply/chain/impact/explain_decide_first.go":                                          "d1eab8e04f295425a58c4451219885e1f317e8630345d427022d045f75115814",
	"internal/query/supply/chain/impact/explain_postgres.go":                                              "093e2d529fa3a82d9796ad86df96f4022c08fd9046bb09dcd4298e7c65c3da4a",
	"internal/query/supply/chain/impact/explain_supports.go":                                              "4e18d48a2967136cfed282a1152121e47dfc69ee40d46ae2b85acdba01fb15f5",
	"internal/query/supply/chain/impact/finding_advisory_vector_sql.go":                                   "dadc3fe35218dbd517911760590c35b1c9a949eead4c93fd719169f8d9550711",
	"internal/query/supply/chain/impact/finding_authority_sql.go":                                         "b33a93ec99eb027d7214086a19855a5ce4c49f6a94f2ce7a348ff86d373d6bf4",
	"internal/query/supply/chain/impact/finding_caller_authorization.go":                                  "b68c9b8d34f468cffb0e155318e0aec337ef7faee4b7ff13544ec8752bdb47f5",
	"internal/query/supply/chain/impact/finding_source_vector_sql.go":                                     "ce0b25e07bf9bbfe1d22bea2ad0d85ab82c55d5ba6972bf4e1084e10d1cb6f78",
	"internal/query/supply/chain/impact/finding_static_advisory_sql.go":                                   "2929867e0eda4b0a758b08cd12e70e74bb75b761bbe2a08b334fd34a666ac0c8",
	"internal/query/supply/chain/impact/findings_queries.go":                                              "3f8e7a5615825b772a7d58cadb6fb8c65ed65b1c2361f453ed74f59d670abf91",
	"internal/query/supply/chain/impact/findings_split_queries.go":                                        "f9f5502931277f209ce7ee5996346b4b5b8f2cf39bc84c291d210bf8c92c6f53",
	"internal/query/supply/chain/impact/findings_supplement_queries.go":                                   "a4a3d2a6eaaba93b72c125fed1316df44f89a94fd04257eb14e39669e3354265",
	"internal/query/supply/chain/impact/findings_supports_queries.go":                                     "3d6c04aa58d3100cf9a3f2eda219b812c8c6b2a8e2d7d13f4fd69989285d9fa0",
	"internal/query/supply/chain/impact/findings_supports_route.go":                                       "7803fd95f36afa284ad8a9f632eb869237fe990ef776d1cd66cb6a47b8e0a7dc",
	"internal/query/supply/chain/impact/grouped_inventory.go":                                             "1cc6bd50b5fc852bbfe83d4b0ab7c8c998455bba4901478815c24baf1721b437",
	"internal/query/supply/chain/impact/grouped_inventory_aws.go":                                         "36819064eb6817749bc60f4f05af593ef7d6169b2572d958cd9042db28e35fb7",
	"internal/query/supply/chain/impact/grouped_inventory_postgres.go":                                    "bcf06d132d5b30913ac903e477c91bdbf57fe6b0bba636e97019707ee359acc9",
	"internal/query/supply/chain/impact/grouped_inventory_sql.go":                                         "7c1792cdf342a0400fe1464b0a3464fa53497e4bf23fa2c02783e94f88d2c12a",
	"internal/query/supply/chain/impact/grouped_inventory_supplement.go":                                  "fe1defca2a0eab78da37c6e13efb87fb2214ae883800a5d0a15bcc1e9997cd4f",
	"internal/query/supply/chain/impact/grouped_inventory_supports.go":                                    "b379c9e93219c342db6f0fed5dd59a086aaf6a87ad17c662241161b2a01fd003",
	"internal/query/supply/chain/impact/helpers.go":                                                       "1566ac6ea75f570a9bac77df70e8120d9c22f393ceb605720b54c77d6fa19ae7",
	"internal/query/supply/chain/impact/image_read_queries.go":                                            "e0b35ba20e7c1c958366d01555757f8ce99f6ffd7c2b62d55cd76d16f58c37eb",
	"internal/query/supply/chain/impact/jit_off.go":                                                       "7a20f4a93b9b5545ad5705cdc1fa5c7a316a704b30fe74f219c8600679eda67e",
	"internal/query/supply/chain/impact/kev_reachability.go":                                              "086bba5fb2103cf161ce945f5e71b86b7434cfce9afd79ecd1a85118b3753b56",
	"internal/query/supply/chain/impact/precise_filter_sql.go":                                            "98a7c5accaf5e2580bf8839a20cd04ffa4247a2b7928f1d44bfad62f3f18a6f8",
	"internal/query/supply/chain/impact/priority_filter.go":                                               "dd1bded2966259ee6ffe97078f9d9b5ffc6212311c593269feb26b779f87fddb",
	"internal/query/supply/chain/impact/read_route.go":                                                    "8e3b78f8e67638ccab8aa60c07e02dc7bfaf5b07ddf14139b524fdf8d82d6432",
	"internal/query/supply/chain/impact/readiness.go":                                                     "7c69b2b310a982a91e2689b9fd78f2064ae3d97b2324623eeeef0fa2e8ad7b45",
	"internal/query/supply/chain/impact/readiness_package_consumption_query.go":                           "d19369f465b4488f80dae5418fdf4cb4057440325825cddceede3eba49594398",
	"internal/query/supply/chain/impact/readiness_postgres.go":                                            "d29af4c28fbd018bc12ae5e74d8ae93d93dced47f3ea0b9dc60bcee65619f9fc",
	"internal/query/supply/chain/impact/readiness_postgres_query.go":                                      "1338d3693ebe6aa4d2dfe8a1a20ef3403b85fcdaf121127968baeb3d13fa9dc0",
	"internal/query/supply/chain/impact/readiness_postgres_query_ghsa_window.go":                          "1f66a233c0735e2365c792c5fd80188fed994edc567fff4b5d10911f7c7d6327",
	"internal/query/supply/chain/impact/readiness_postgres_query_nvd_window.go":                           "b3a1ca3973c6d3e1e5ff51e886b3852c4210e75ffdc37e77f45b1780e7a7969f",
	"internal/query/supply/chain/impact/readiness_postgres_query_release.go":                              "7ce8dbe7fe82576eeb5c7fbdbc055634fdebf67a28416ab1ffa37da00395972c",
	"internal/query/supply/chain/impact/readiness_postgres_query_select.go":                               "aacae24cdfc11090e682803df6891afe474ea655146f6ef35a3f5b42f9325672",
	"internal/query/supply/chain/impact/readiness_postgres_query_source.go":                               "5c7271dda12baac2aee21ecc511927733aae7da5b8266f575d7bf0586a662200",
	"internal/query/supply/chain/impact/readiness_postgres_query_source_scantier.go":                      "699572ba00ef45e9929e767742123cfc5ef339337d6b8d6dc06da80f4688f3f8",
	"internal/query/supply/chain/impact/readiness_postgres_query_targets.go":                              "75928cef8a9c92a79a47d72c8417667c35a23a36e93406a1da82e663805defab",
	"internal/query/supply/chain/impact/readiness_postgres_query_targets_config.go":                       "9e2593a77b8662e9bb937382d66410c7ab574302b49450eba641ace2469613d4",
	"internal/query/supply/chain/impact/readiness_scanner_authorization.go":                               "8f867936767db88f1c4893ba082392dbe09561efec8a1d75b69f867d91838b5e",
	"internal/query/supply/chain/impact/readiness_target_ownership.go":                                    "df3b7e231fddbe020b15e012962c0b645cfc170cebd0e174b1793f861139e0a0",
	"internal/query/supply/chain/impact/readiness_target_resolution.go":                                   "568cda8803c836c61480adf9df0ad16fe9e97e878c54a5698e314b88b317422b",
	"internal/query/supply/chain/impact/runtime_context_arms_sql.go":                                      "ce41a6219390e71ea4393f281039f4b4abef7b79dc970a39382e47d67da51a3f",
	"internal/query/supply/chain/impact/runtime_context_store.go":                                         "2546dcab6d7fe75fb4b419b29bd6e61726dd2d42c7432482725c8644e4925bef",
	"internal/query/supply/chain/impact/runtime_environment_store.go":                                     "34a3b4dd1c7b4579db136e864e35792ffee103d9fb720dbc0899cc9cc5a35d5f",
	"internal/query/supply/chain/impact/runtime_filter_sql.go":                                            "fe8cafe8cc38b0ae89e1bf012e1e91f610baad68e7a788230c2a6efd0b6f78d5",
	"internal/query/supply/chain/impact/runtime_repository_sql.go":                                        "10390783710a2825e4507a52efc09361cfe5626b3c09415e49c40863fcca8f25",
	"internal/query/supply/chain/impact/scanner_filters.go":                                               "6b59e19bb7cc13514b43b29663dd00d8fb9bece43566cf9690ae1a7e7442e4bf",
	"internal/query/supply/chain/impact/supplement_sql.go":                                                "c0055126f72bfd3ab74ec557d900e1cb98cd2839e00d61d646f06aa4e1de8314",
	"internal/query/supply/chain/impact/suppression_split_sql.go":                                         "418eda09d06e4d3a12a0c9aca8d60e7021c7e459a5ba2f3c020dc0acadf696bf",
	"internal/query/supply/chain/explain_handler.go":                                                      "51eb78749895f6bdd51b1bed2bb120395ae6a8a54e55a55fa53618c09c4aa2ca",
	"internal/query/supply/chain/findings_aggregates_handler.go":                                          "9c16726385ca8feec9377206ff88b76d168f1705803932d43f7f741e2f37bda0",
	"internal/query/supply/chain/findings_grouped_inventory_handler.go":                                   "bbccc6537cd982bb02f46c54ca6ac76617b715872d686e2c0b404b133f6ce564",
	"internal/query/supply/chain/findings_handler.go":                                                     "bb8cc9aef86461c3409f199effca99fe54f1d52323856875a32a1093e4500542",
	"internal/query/supply/chain/findings_scope.go":                                                       "4f1c42622e07ef44c4bf50d6f98160da1ebef8a9632fa6c074a7c442c0941eb4",
	"internal/query/supply/chain/findings_supports_unavailable.go":                                        "64df838f6809a88c47cd5c7fed3cc66b4594b3b1248a749b96985dbf1c7e3eec",
	"internal/query/supply/chain/cloud_runtime_probe.go":                                                  "53495b5ec38d82ed9a2a1e5f6a9e0e78843aab8a2e111f887a993f00db116cc1",
	"internal/query/supply/chain/kubernetes_runtime_probe.go":                                             "b505484435b45535d756220cec3f576cd4ddaf195b1aa3b381542b858f9dd156",
	"internal/query/supply/chain/kubernetes_runtime_probe_fair.go":                                        "50dfb0f4c336d6d8208addbf2f215f05f74c69201c9b5f368f49704e05ad1053",
	"internal/query/supply/chain/runtime_context_probe.go":                                                "e3da45a4adc171d4dc9926dd23f4588fc1f8b50cdee454b8018639fc9e2a0452",
	"internal/query/supply/chain/repository_selector.go":                                                  "84dc9cba10bd2e93c02ee3e9ce6e73aa1c42031f980e4e93529b4b19d5f413c5",
	"internal/query/supply/chain/store_cloud_resource.go":                                                 "cd4bab3302957228c834bc2c7c11dbad88e8e12505f0a17ec152beb0f5668683",
	"internal/query/cloud_resource_list_store.go":                                                         "d4de787410a844f34d123b2cde0c2d3433e8887b615f94337b432f34199a37f9",
	"internal/storage/postgres/migrations/033_supply_chain_impact_canonical_winners.sql":                  "066ba0e5400bfbcf497b18ba19cfe8e235c838f424d452c6e3e8ca9d3f84154e",
	"internal/storage/postgres/migrations/034_supply_chain_impact_winners_materialization.sql":            "e2d20c5830e1aeb5470cf121c32cb297b9fc88bb2577aeee4d20b0130b134049",
	"internal/storage/postgres/migrations/331_supply_chain_impact_winners_payload.sql":                    "c3179cbcf63f56d81c7fc9eef4872148d4fe4a8671b66c5b10d076c979cea5bb",
	"internal/storage/postgres/migrations/338_supply_chain_impact_finding_supports.sql":                   "9355b094248c1efc43b060e499f5931ae9bdd3932fcbba20fbac996faf79f5e6",
	"internal/storage/postgres/migrations/350_supply_chain_impact_finding_supports_stable_fact_key.sql":   "ccc38b897b2e04bfed6fc0df1401d55e43a8e765da3cd1f4945a8030d83d62a1",
	"internal/storage/postgres/migrations/362_supply_chain_impact_supports_key_presence.sql":              "401269fc49a983b3837dc5f7b0af63771596b888254bf9902babc9d441793da3",
	"internal/storage/postgres/migrations/383_supply_chain_impact_winners_sharding.sql":                   "9730d05e6383eead5d28287a4fee5b5f08ef2043808d8fab24984d76a34cb03e",
	"internal/storage/postgres/migrations/408_supply_chain_impact_finding_supports_owner_scope_col.sql":   "b4cf46a995f83cde428e9c8c134ab274d08eab3b6cfb12cdf351bfa811af278c",
	"internal/storage/postgres/migrations/409_supply_chain_impact_canonical_winners_owner_scope_col.sql":  "efbd1ccfdedb102fca526937159ae4b08f30894f232868ac0f587b40c353a6b3",
	"internal/storage/postgres/migrations/451_supply_chain_impact_winners_repo_severity_priority_idx.sql": "086539ff64a8d2520c8845a90b7aa5d30551775d49711f9726e4acc206dcf6e7",
	"internal/storage/postgres/migrations/466_kubernetes_live_objects_current.sql":                        "f04cff98e7a85bbc4711fb367fcbcfa044b457b79fa24233d8b55caefeea5266",
	// L-SBOM (#304/#305/#306): the attachment list and aggregate
	// stores with their missing-evidence leg, row decode, the
	// three route handlers, scope resolution, and store ports.
	// collector_readiness.go and repository_selector.go are
	// already pinned above. Zero new grant columns: every read
	// lands on already-granted fact/scope/view/collector columns.
	"internal/query/sbom_attestation_attachments.go":                                "0801d28f53d6affc7f66f989a4e14f61a738c67a2124ae229160fa956c53cb36",
	"internal/query/sbom_attestation_attachment_aggregates.go":                      "d8db14daafc841b930f49290613fc282f30d6d087a4731662cbacd5d564cf16e",
	"internal/query/sbom_attestation_attachment_evidence_rows.go":                   "688f01941b3871a9ad653fbe3a7df8ec45f75c1133facf48c1b43ebce2c1abfb",
	"internal/query/sbom_attestation_attachment_rows.go":                            "91e38eb41c6adf8c61e8c64b741ccdbb848915b1547f4511b3e1d1c71deff447",
	"internal/query/supply/chain/sbom_attachments.go":                               "4255b97b343a185f4c2e3ac56cfe04d945f7045f9025a71e64b436e1bdd4c68c",
	"internal/query/supply/chain/sbom_attestation_attachment_aggregates_handler.go": "cac92df713f4e99bc48b4a19c6eca2f63868d8d7a18132574a6c562362668871",
	"internal/query/supply/chain/sbom_attestation_attachment_scope.go":              "8d2a677abcb6f48badcadc76818386e23595a7676a8f3a32996ed884ef0efb51",
	"internal/query/supply/chain/store_sbom_attestation.go":                         "785fcc6663a62a55717fb76a9896ea212fd92270dcc0f6bda552cdb319024fa5",
	// L-SECALERT (#307/#308/#309): the alerts list and aggregate
	// stores with their SQL and shard grant disjuncts, the three
	// route handlers with scope enforcement, the empty-answer
	// classifier (verdict, grant-slug, queue, unread legs) with
	// its Postgres store, the store ports, the execution-deciding
	// scope files (the target-set payload key and the shard
	// partition/retirement/scope-id code the pinned SQL and the
	// verdict interpolate), and the migrations defining
	// scope_generations, fact_work_items, workflow_work_items
	// (+failure classification), and the security-alert
	// read-state tables. handler.go, repository_selector.go, and
	// the serve wiring are already pinned above. Primary paths
	// add zero columns; the classifier adds the rows grants.go
	// records.
	"internal/scope/security_alert_target_set.go":                                             "8e3547b3627d076c39f0d8844e05c13b6d54cc9d6e895e0da5625d2a6247f0aa",
	"internal/scope/org/shard/partition.go":                                                   "d5b4977a048cd77fa29ee86f0ae89bd130dfe4818c9ba031352c4dccb537bd09",
	"internal/scope/org/shard/retirement.go":                                                  "59622cf1dbdd94bee8034db9d8ecab51a85a44fab294212329b47f7682fd1d0c",
	"internal/scope/org/shard/scope_id.go":                                                    "d183d20b03d59c630806dc1686d23065cc433bc921983015a2785a8c48138058",
	"internal/query/supply/chain/alerts/store.go":                                             "807adbd4aa8b004fb468b71b5fafcd46d81206e006d11e858f50b9269b33ed0b",
	"internal/query/supply/chain/alerts/queries.go":                                           "c02b83ca81682723d9f4d9db48069a753b450c9a23851ebd3dbe1bf67d30f381",
	"internal/query/supply/chain/alerts/aggregates.go":                                        "bf6864a94a5dddf92632d2049a967d854c91ed6f040e77b56995cada3a4905e4",
	"internal/query/supply/chain/alerts/aggregate_queries.go":                                 "74513a823510915104d08ab74a7811f66f09413cc8d0592a33e1e6359fe939df",
	"internal/query/supply/chain/alerts/grant_scope.go":                                       "4f55e8e9f436f95bef460186ee3ee218b2fc2bc95480c2299982a7d0f0fd53fd",
	"internal/query/supply/chain/security_alerts.go":                                          "7b5de71e8090dc5a25ba90ba2e2abce604343f18c62aecd59a96b4664138d96f",
	"internal/query/supply/chain/security_alert_reconciliation_aggregates_handler.go":         "bd77e8eea1b5d7f6f27444753a969e31e0f2446e4c35898a44d07e3e255e5a47",
	"internal/query/supply/chain/security_alert_reconciliation_scope.go":                      "9b6640e8cc0d1c59bfabdbe1e8cb73aa543dac8199488eb167617f2b6a55040c",
	"internal/query/supply/chain/security_alert_collection_state.go":                          "56846c953565e3d640564a17ebc417eadcf9a4be286cd0a08220602d4d83eb63",
	"internal/query/supply/chain/security_alert_satellite_envelope.go":                        "f701a8e9635532ea27b189a41d2deefc36634abd73ecbabd52fad7e801abb58b",
	"internal/query/supply/chain/security_alert_coverage_truth.go":                            "4cdbb45d05b59b212422ef45d8c26ff7680332477cf45dc5fe1fb1b72f640583",
	"internal/query/supply/chain/security_alert_grant_scope.go":                               "ed499bfa2a215c0daf7c14c0e2c4e8868a7e4046d61e243ac1dbea86d4275bf4",
	"internal/query/supply/chain/security_alert_reconciliation_queue.go":                      "39680eba1088ed8d426f6da7690f08173fc9c0ba8f32e0567ef8f3d1fea8d895",
	"internal/query/supply/chain/security_alert_unread_reason.go":                             "40fb288eb74ea48919306c2a59b33acda29865a20941f8afc05365e00185ec86",
	"internal/query/supply/chain/store_security_alert.go":                                     "061858e55af53cf49f552ef4a55f48424faffd02c1656c4f07c2792632601ada",
	"internal/query/security_alert_collection_state_postgres.go":                              "5bdc21ba64d740eee1f070622ebe7d14e3289b06b9e99b511e02d9e542742797",
	"internal/storage/postgres/migrations/002_scope_generations.sql":                          "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/005_fact_work_items.sql":                            "1ec8e11fcab1e34bc5655e2a0e72f7d30181d3f3a81e737a85e22adf416b61df",
	"internal/storage/postgres/migrations/014_workflow_control_plane.sql":                     "9be1e2752e027d9638c40edadc2c66be610b57b78a51fddfa31cb049c82a791a",
	"internal/storage/postgres/migrations/185_workflow_work_items_failure_classification.sql": "7e1e00a2ea37f2d6c05617a1056ccd256d99c877ec24d108fa96896c8a020922",
	"internal/storage/postgres/migrations/230_security_alert_target_read_states.sql":          "6d848dedd4024f28d4848de632e263383a2358826d085b60eb3d8971dd690a77",
	// v0.9.14 DevSecOps security routes (#840): collector readiness, hardcoded secrets, and security handler wiring.
	"internal/storage/postgres/status/collectors/readiness.go": "a8a2cc9bbf4a322cddcf0bd40ac118e1edf72e31ace2f42c1ccd4fa5ae9ca867",
	"internal/query/content_reader_security_secrets.go":        "e6ee01422f35544a31c4233527acdb39f7ca10e4bc0438f7dac517ee31784b49",
	"internal/storage/postgres/secret/lines/session.go":        "c3b1805aa02c3d32762f7a48ef7969f54df6865256195491d667d404c9282f4d",
	"internal/query/security/handler.go":                       "abdfbfe9d7e4c838c8c7f35721d87f80b6981ead98e2f401135db787d2858d9a",
	"internal/query/security/posture_fetch.go":                 "ae19a117415864c99e6b0055e403342ab217cacdb89eefb72cf401f65fabc9a8",
	"internal/query/security/cve_correlation_fetch.go":         "ab50148467ba169b38c93f5d4a0bee1619c8aec60c65be63e489192bd0d41528",
	"internal/query/security/remediation.go":                   "9b42a903c94b95db840db5e157a4ec0d1bdd2bd5f8feb2615d7443ebc54d4ad9",
	// v0.9.20 Wave 3 (#12458/#12514): migration-482 cloud posture read models and
	// compute-posture, remediation-progress, and Trusted Advisor handlers.
	"internal/storage/postgres/migrations/482_cloud_vulnerability_posture_read_models.sql": "674eaee928844c91201ab26b65fd42c7098979da8eaa888749fb2a467bd5a738",
	"internal/storage/postgres/cloudposture/account_store.go":                              "140773585648c67673ab0d1f84d3e614f56f9096ebe0064c95d1a3b99aeeec57",
	"internal/storage/postgres/cloudposture/finding_store.go":                              "2f32fca7fdfa6b154ea42dd10ea0c8466269eeb951fd49e1cdd54baeb1ea5413",
	"internal/storage/postgres/cloudposture/posture_rollup.go":                             "347b9ca2327b783e1e2473c2fcd82b79d815802eb4b14d4b271a2d9b246cd62e",
	"internal/storage/postgres/cloudposture/posture_store.go":                              "30606aa09eb2ea0efd79356177409ac184b8b085d5ad1533b20c569254580678",
	"internal/storage/postgres/cloudposture/snapshot_store.go":                             "ed3c8bae5683b9a4f59f345655182768f0d3790f48f33893709c203af3342b37",
	"internal/storage/postgres/cloudposture/trusted_advisor_checks_store.go":               "4b2e08c8132025b7c1cb8113bc69f3a9b8b4a3fd3464ce7add8f7cfd6e3135dc",
	"internal/storage/postgres/cloudposture/trusted_advisor_resources_store.go":            "dc7bf79113696e6347cae40a7d46a8d14cbe14649404df2c06281f122773959f",
	"internal/storage/postgres/cloudposture/trusted_advisor_rollup.go":                     "4cfd2c166e6d0b4bb3db80de10268afa2cc1840c7882c63b69f7bea386db87a1",
	"internal/query/security/compute/posture/handler.go":                                   "1bb0ef2c9e7eea737cee0f02f6f919affd2ed35bbb0dd5a14be5efcf9a61e174",
	"internal/query/security/progress/handler.go":                                          "12c8e0de90df78d44d5703b76506d913e9e3cab82f938d96d165558f4afaa2f1",
	"internal/query/security/progress/regression_adapter.go":                               "53e637d0c8e246d97181bbdcaf144e695a286ff39a1e04835614470a717f53e2",
	"internal/query/security/progress/work_item_adapter.go":                                "7e4c5b864e9018e8c5b148320f0fd96778eda5a992d0266545eec2d4e08cf1af",
	"internal/query/security/trusted/advisor/handler.go":                                   "324574a61d1ee0f21a15b17eb1d66a5e2d91be8b9a4299ba70223a1a1052ccec",
	// Migration 497 read models (#12257/#12258/#12259): the supply/readmodel
	// handler, cursor, capability, store, SQL, and row types behind the SBOM
	// component and code/secret scanning alert routes, plus the migration
	// defining sbom_components_current and security_scanning_alerts_current.
	"internal/query/supply/readmodel/capability.go":                         "a26a93dd5e31a584ca576b3d742ba49a3b74f875ff71de7c6a0afedfdaa86713",
	"internal/query/supply/readmodel/cursor.go":                             "46a124e484da0103401a9b88f381ee4976e673a7387bee3e0c119964266055c6",
	"internal/query/supply/readmodel/handler.go":                            "06facfeeeb9eae66b23f8dffebfd168618cf2b989c22727be24ac45628bf7735",
	"internal/query/supply/readmodel/coverage_sql.go":                       "453a05e52a5f2170a706a77bcb06b2c0c8a0f2d60ef6cb94e4f8870f2479f3ab",
	"internal/query/supply/readmodel/sql.go":                                "cebe7d927babf7d94c9c084c8d36fdf9a06abd106447fe7c6e14c423ab29382e",
	"internal/query/supply/readmodel/store.go":                              "9ef005ffc119b12d7fdc63ac44c3bd711bdf8037c834a782c7dd5143981bbd5d",
	"internal/query/supply/readmodel/types.go":                              "fe211a21b6adacb86c9bdc02e46118295114bb5424c9b48a7c05369996a9c96f",
	"internal/storage/postgres/migrations/497_supply_chain_read_models.sql": "2bafb9aa97a06dc282950b37974b8158b342fda488c9243967e730851d7dee5f",
}

// TestPinnedCensusSource fails when the linked core module's advisory
// SQL differs from the source the grant census was taken against.
func TestPinnedCensusSource(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}} {{.Version}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	dir, version, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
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

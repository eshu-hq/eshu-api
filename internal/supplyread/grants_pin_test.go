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
// 21 L-ADV files, 13 L-CIMG files, 79 L-IMPACT files, 8 L-SBOM files,
// 25 L-SECALERT files, 7 v0.9.14 DevSecOps files, 14 v0.9.20 Wave 3
// cloud posture/remediation/Trusted Advisor files, and 7 migration 497
// read-model files under their comments below) at the linked parent module (github.com/eshu-hq/eshu/go
// v0.0.0-20261218004557-10c387243189, coreserve v0.9.22): the store
// SQL the census was taken from, plus the execution-deciding files
// around it — the two stores and the supports derivation, the
// winners-gate parse (impact/findings.go), the serve wiring that
// resolves both gates from Getenv (serve_router.go,
// serve_adapters_data.go), the repository selector, the three
// route handlers, the rollup store, and the supports readiness
// predicate. coreserve exports no advisory-read manifest, so the
// dest manifest rests on having read exactly this code; any edit
// to a pinned file, a comment included, needs a reviewed
// re-census of grants.go and a re-pin of this file — the
// failureread vocabulary-pin approach. The live proof
// (cmd/eshu-api/supplychain_advisory_live_test.go) is the second
// guard: it serves every route as a role holding only Grants.
var pinnedCensusSources = map[string]string{
	"internal/query/supply/chain/advisory/catalog_sql.go":                "04ceea403819be82b7721df3cf601840dc0df265bbc3aac07b602ae31c671ae0",
	"internal/query/supply/chain/advisory/catalog_filtered_sql.go":       "124ede1e3cbbef3f7bf1c6b4a85a2caa25c7d7df403aacb92bfc2b9df4ca7aa2",
	"internal/query/supply/chain/advisory/catalog_rollup_sql.go":         "2d80f6f00965de5cbf17321d84ba15ea14b227abbd5b6be169487da902241e4f",
	"internal/query/supply/chain/advisory/catalog_store.go":              "ec7733366f6eedb1bf27b5a5fa79db5ea6cc75f1a5ba0339e2cceb73d88281ec",
	"internal/query/supply/chain/advisory/evidence_sql.go":               "47d8ad4a858e8dbaf171b75d74d82632676f35d58528e86405f27b6894141528",
	"internal/query/supply/chain/advisory/evidence_sql_package_legs.go":  "e177d27483ec095572ce31fc1ca5352f87f4722eb2bec4687d6bd07576bdc31f",
	"internal/query/supply/chain/advisory/evidence_store.go":             "06a83c052a9a920b2e225fc60e7b125f7068d3ae89aaa9d97a634e64be73daef",
	"internal/query/supply/chain/advisory/evidence_supports.go":          "6fcc43a165497eba34f2d3ceef5515a3aa0097e81d6a80d425439be7766944c9",
	"internal/query/supply/chain/advisory/ghsa_newest_copy_sql.go":       "fc82ed5c8da5605418f701f6f987859444b39f96ddd8eff415fb4e4ee436a4ee",
	"internal/query/supply/chain/impact/findings.go":                     "11e491e075cf0efa3b7e70d9a0923d74a2c03789cd65ac5e59d215e500e4a39f",
	"internal/query/supply/chain/catalog_handler.go":                     "88c4c802a58855ca2ae13294f55d113fb10da2c00414234aa357d73ef2d70d3e",
	"internal/query/supply/chain/evidence_handler.go":                    "7d02bf790612e213c724ed7d8007b326e73a8abcd93094e003ebac583f9eeb0b",
	"internal/query/supply/chain/vulnerability_detail_handler.go":        "a02423c72e968fc753637c4c012e9126d8541cb1f512281a8b28e7693eb8e822",
	"internal/query/serve_router.go":                                     "d82e853f17dd173327c9dd0774edca56d27563ecdcc3e3b899c521cd29226487",
	"internal/query/serve_adapters_data.go":                              "68333af93bf158dcdaa069cd8c828b9baf6488b43585ddc48d49f2eebfacaaad",
	"internal/query/selector/selector.go":                                "e4030c13af1294670a1502bf9efe91d7ff2f7821fd094fde50188a5272d29371",
	"internal/storage/postgres/advisory/rollup/cte.go":                   "83de22e56cd04ea78c2ac37a49f23eaedef76159a4a76bd5b1d33dde39dfcec3",
	"internal/storage/postgres/advisory/rollup/sql.go":                   "62d909da298ce54a9dd716933a4fef03d75aa8a8f755fb4bfa8eedae92a86619",
	"internal/storage/postgres/advisory/rollup/store.go":                 "a5ca92c554ade02cdbcccd99ca44e7c9c490e8fd6a94aaa525cc3827817b5802",
	"internal/storage/postgres/supply_chain_impact_supports_backfill.go": "e010c621db27e80a505187930679dc224fbae66d419329000c40d3d2cf3e2898",
	"internal/query/content_reader_repository_catalog.go":                "fb0e26b878a95f247b8574344b5d8bb7f0558d58b63942bb268054161a67ac4e",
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
	"internal/query/supply/chain/impact/aggregates_queries.go":                                            "49d9d963fbf9d1e245d2210e4a9c69b44b0f07af96506819c4083ade187c1c59",
	"internal/query/supply/chain/impact/aggregates_supplement_queries.go":                                 "3aab7edc36fc856963ee465f26b8e302b7b4f54c48bf3916532f806136ca5995",
	"internal/query/supply/chain/impact/aggregates_supports_queries.go":                                   "0a89e972b1f52fd41d95d1226bb3a3770da1e503c35b3966007d108c6861b4f2",
	"internal/query/supply/chain/impact/aggregates_winners_guard.go":                                      "0856030bad2ed88fcbc6768118af3094f3ac42b19219fd8b3ab1f2a7be81f14c",
	"internal/query/supply/chain/impact/aggregates_winners_queries.go":                                    "4037c01f5014aa3e8b8fea525e0095d80b96b9be8dad4d7d7125e300eead27bd",
	"internal/query/supply/chain/impact/explain.go":                                                       "7ad427be508e16beeb876cc5e5bbdf2de8369ccf2e38f6ea0030c35fbf17fde9",
	"internal/query/supply/chain/impact/explain_decide_first.go":                                          "ad0c3fb99847f8776009b0a4e76f2836751fd0f5272e5eec70caaa0698493cf9",
	"internal/query/supply/chain/impact/explain_postgres.go":                                              "b3a03bb526e58d8c083d142010dc4ce700acb56ba5848dd3cb584d3fa7360058",
	"internal/query/supply/chain/impact/explain_supports.go":                                              "f53900f0dd647722cf5bb96475d149abf9a7178cb3568d5bf00b72f53828c1c5",
	"internal/query/supply/chain/impact/finding_advisory_vector_sql.go":                                   "69291691e22a091f7c1b5c3fa5eebff03d407e5a33672881d2d5c3f074805a8d",
	"internal/query/supply/chain/impact/finding_authority_sql.go":                                         "b33a93ec99eb027d7214086a19855a5ce4c49f6a94f2ce7a348ff86d373d6bf4",
	"internal/query/supply/chain/impact/finding_caller_authorization.go":                                  "b68c9b8d34f468cffb0e155318e0aec337ef7faee4b7ff13544ec8752bdb47f5",
	"internal/query/supply/chain/impact/finding_source_vector_sql.go":                                     "ce0b25e07bf9bbfe1d22bea2ad0d85ab82c55d5ba6972bf4e1084e10d1cb6f78",
	"internal/query/supply/chain/impact/finding_static_advisory_sql.go":                                   "d3f499cd76d29a5c2d91e280bd89e4bb588120f18311134989e7b82fa1bb3a43",
	"internal/query/supply/chain/impact/findings_queries.go":                                              "3c0f9a7266aa7746ca74aef43ae10b8e1c11975bc583baddfead913d9c5b56e4",
	"internal/query/supply/chain/impact/findings_split_queries.go":                                        "4e9d932b16e9462e05db71915b1c88daf42b3cf96f08f0dfa4ea73182f198b64",
	"internal/query/supply/chain/impact/findings_supplement_queries.go":                                   "a4a3d2a6eaaba93b72c125fed1316df44f89a94fd04257eb14e39669e3354265",
	"internal/query/supply/chain/impact/findings_supports_queries.go":                                     "8bfd8f992c1bfd6b53e695e7656129b23deecabebf5361aee513f1d57d9a5d6c",
	"internal/query/supply/chain/impact/findings_supports_route.go":                                       "b050fb2edc65655babb0bf7f9c858790db15534b60d67181a10f52fab1b648dd",
	"internal/query/supply/chain/impact/grouped_inventory.go":                                             "1cc6bd50b5fc852bbfe83d4b0ab7c8c998455bba4901478815c24baf1721b437",
	"internal/query/supply/chain/impact/grouped_inventory_aws.go":                                         "2f51fbb36fd7c6b0a318fa71de8f0e66246944afc136fbd9e355515c1193606a",
	"internal/query/supply/chain/impact/grouped_inventory_postgres.go":                                    "93abc35539a448f3acbff560e6077ab8d07334fc946bdb6cf7b4599f90fc8b9b",
	"internal/query/supply/chain/impact/grouped_inventory_sql.go":                                         "826b131bc27a5ec169e3acdec0d256b1ce5afae202a80cc0e24426fee8a28ab5",
	"internal/query/supply/chain/impact/grouped_inventory_supplement.go":                                  "fe1defca2a0eab78da37c6e13efb87fb2214ae883800a5d0a15bcc1e9997cd4f",
	"internal/query/supply/chain/impact/grouped_inventory_supports.go":                                    "7b08e6f522f44519517b56b60fa3fe8fad09665422094d426c4ffa480a1d40b2",
	"internal/query/supply/chain/impact/helpers.go":                                                       "1566ac6ea75f570a9bac77df70e8120d9c22f393ceb605720b54c77d6fa19ae7",
	"internal/query/supply/chain/impact/image_read_queries.go":                                            "e0b35ba20e7c1c958366d01555757f8ce99f6ffd7c2b62d55cd76d16f58c37eb",
	"internal/query/supply/chain/impact/jit_off.go":                                                       "7a20f4a93b9b5545ad5705cdc1fa5c7a316a704b30fe74f219c8600679eda67e",
	"internal/query/supply/chain/impact/kev_reachability.go":                                              "74ec44d2671a3c4b749bb92c8ec9a6c4e52d5a44ad2f479fd54383920c3757ac",
	"internal/query/supply/chain/impact/precise_filter_sql.go":                                            "98a7c5accaf5e2580bf8839a20cd04ffa4247a2b7928f1d44bfad62f3f18a6f8",
	"internal/query/supply/chain/impact/priority_filter.go":                                               "dd1bded2966259ee6ffe97078f9d9b5ffc6212311c593269feb26b779f87fddb",
	"internal/query/supply/chain/impact/read_route.go":                                                    "fb9289f80d088f15d9ba543c8d4066a006ae4d8ec8897f0043fc0087b759b5d5",
	"internal/query/supply/chain/impact/readiness.go":                                                     "7c69b2b310a982a91e2689b9fd78f2064ae3d97b2324623eeeef0fa2e8ad7b45",
	"internal/query/supply/chain/impact/readiness_package_consumption_query.go":                           "572632bca8fb87db3aa32b51359d5a2c060bd0ec2e21ba39648acc66d7cd97c8",
	"internal/query/supply/chain/impact/readiness_postgres.go":                                            "c950ae2cfc8a3ef664e71536a93ac3457285fd61f5e95132450df5ef723285d3",
	"internal/query/supply/chain/impact/readiness_postgres_query.go":                                      "69fae206e8d45f949f3d3fbfc2b671f02fff649c8262366f7529adc617230963",
	"internal/query/supply/chain/impact/readiness_postgres_query_ghsa_window.go":                          "1f66a233c0735e2365c792c5fd80188fed994edc567fff4b5d10911f7c7d6327",
	"internal/query/supply/chain/impact/readiness_postgres_query_nvd_window.go":                           "b3a1ca3973c6d3e1e5ff51e886b3852c4210e75ffdc37e77f45b1780e7a7969f",
	"internal/query/supply/chain/impact/readiness_postgres_query_release.go":                              "44377b6e40b63fd39f380bb851977722eec7d74d62b4f65fcf6222adcd735eca",
	"internal/query/supply/chain/impact/readiness_postgres_query_select.go":                               "b65cd67b51a9508c26b58b667526a766fb42c67b78682a714ea98307e9f095d0",
	"internal/query/supply/chain/impact/readiness_postgres_query_source.go":                               "4408c25339f6c2f44381ba677fca718f0207e0569299ad775f1b5ca9d8bfe95b",
	"internal/query/supply/chain/impact/readiness_postgres_query_source_scantier.go":                      "4483a13cba7ea2f0ae1dfc8ea6283b23d71c4c77356be46273e156b3ecb4eff2",
	"internal/query/supply/chain/impact/readiness_postgres_query_targets.go":                              "39eb2b74d2ebd7f15e7012e98acfa3611b1e88559ca8c0ffce7ef0854a5f2861",
	"internal/query/supply/chain/impact/readiness_scanner_authorization.go":                               "8f867936767db88f1c4893ba082392dbe09561efec8a1d75b69f867d91838b5e",
	"internal/query/supply/chain/impact/readiness_target_ownership.go":                                    "5762b27264de64c141c507ce8a71bad2d0e832b7d30e2ac52ae6ce622cd815ea",
	"internal/query/supply/chain/impact/readiness_target_resolution.go":                                   "fe421b1a828aaced8a5b25618fb368d0cc64ba8d053c085c18b50e77972720f5",
	"internal/query/supply/chain/impact/runtime_context_arms_sql.go":                                      "4aa3ec55e11e140eeb088a4b207c1370a8a00bc04be57da0a8412ad5157f8688",
	"internal/query/supply/chain/impact/runtime_context_store.go":                                         "2546dcab6d7fe75fb4b419b29bd6e61726dd2d42c7432482725c8644e4925bef",
	"internal/query/supply/chain/impact/runtime_environment_store.go":                                     "1ccf2e059d0bf9beb3e4350adcd5d60ed2b92e49fb660cd5bb0b8045d59c1895",
	"internal/query/supply/chain/impact/runtime_filter_sql.go":                                            "bf52aa9c619faeeec5f8f3afc99da9752130ca8f4cd5153849cfe0f3412c6929",
	"internal/query/supply/chain/impact/runtime_repository_sql.go":                                        "10390783710a2825e4507a52efc09361cfe5626b3c09415e49c40863fcca8f25",
	"internal/query/supply/chain/impact/scanner_filters.go":                                               "6b59e19bb7cc13514b43b29663dd00d8fb9bece43566cf9690ae1a7e7442e4bf",
	"internal/query/supply/chain/impact/supplement_sql.go":                                                "c0e00d80d28337f11671f757f1dfcaec94b5595c6b12721eced9e3f6d8945d0a",
	"internal/query/supply/chain/impact/suppression_split_sql.go":                                         "b892e4b374485ebd37b80de3567af28340311dd2b8e945051a91d203887e03cd",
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
	"internal/query/cloud_resource_list_store.go":                                                         "2a2a8b2fb254920626ab1f72d6aaccbc804f5bb52ba9351fbe7573ec1b8ebc36",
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
	"internal/query/sbom_attestation_attachments.go":                                "cb4f0112f5d94d04c6429a869aad85e4f556c82216e93e26f7ed5306bdc25911",
	"internal/query/sbom_attestation_attachment_aggregates.go":                      "23a98157e75e0e03a90a5dd811f7f1c19036c64d134f1db78a5429656f579b05",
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
	"internal/query/supply/chain/alerts/store.go":                                             "62491d0a0f573646b38cc8398ffb3480eea4911e8c906d0f34f421a859c578df",
	"internal/query/supply/chain/alerts/queries.go":                                           "e548517dda23dd39380a96052e6370f61c0f8b8f2e079f084dac0c1d1723d79e",
	"internal/query/supply/chain/alerts/aggregates.go":                                        "bf6864a94a5dddf92632d2049a967d854c91ed6f040e77b56995cada3a4905e4",
	"internal/query/supply/chain/alerts/aggregate_queries.go":                                 "628191b5006e83246e04ddcbc4cb3e13659f9cf6f2b89778fafe324a880634a8",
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
	"internal/query/security/handler.go":                       "9d07ad3958a01ce5eebb5d76e1d1c21e4e5d899f66fc9b5fb7961c862283d115",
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
	"internal/query/security/progress/regression_adapter.go":                               "58d822b68263f4f9c7c4563f4b53c119949ecfa7b272050ca04c64440a9bb2be",
	"internal/query/security/progress/work_item_adapter.go":                                "7f8d0c1341b20cc79f409d8ee9053cdfd85b8b8ece7d664495252d32a8fcbbfb",
	"internal/query/security/trusted/advisor/handler.go":                                   "324574a61d1ee0f21a15b17eb1d66a5e2d91be8b9a4299ba70223a1a1052ccec",
	// Migration 497 read models (#12257/#12258/#12259): the supply/readmodel
	// handler, cursor, capability, store, SQL, and row types behind the SBOM
	// component and code/secret scanning alert routes, plus the migration
	// defining sbom_components_current and security_scanning_alerts_current.
	"internal/query/supply/readmodel/capability.go":                         "a26a93dd5e31a584ca576b3d742ba49a3b74f875ff71de7c6a0afedfdaa86713",
	"internal/query/supply/readmodel/cursor.go":                             "46a124e484da0103401a9b88f381ee4976e673a7387bee3e0c119964266055c6",
	"internal/query/supply/readmodel/handler.go":                            "4b645c134d30125ee78effeb221e1311a188b78de89f1d759b2e3deb1bfa4496",
	"internal/query/supply/readmodel/sql.go":                                "cebe7d927babf7d94c9c084c8d36fdf9a06abd106447fe7c6e14c423ab29382e",
	"internal/query/supply/readmodel/store.go":                              "5a5f803a6b37a59875fd32dc733a03d4b7c6d150e49c6ccd7a1bd3880a8da913",
	"internal/query/supply/readmodel/types.go":                              "42e9664d981db7d5fbb19f834efedff1d8af6979827499375f62b1cead18460b",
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

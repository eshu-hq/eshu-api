// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package statusread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, the 63 core files the Grants
// census and the lane's execution rest on at the linked parent
// module (github.com/eshu-hq/eshu/go
// v0.0.0-20261221152705-cd94a04f39a6, coreserve v0.9.25): the route
// handler and its snapshot selection, the serve wiring that builds
// the status reader (and loads the summary config), the guarded
// snapshot reader, the snapshot store and every SQL file its
// ingester-selection read executes (counts, transitions, active
// work with its blockage and readiness fragments, coordinator with
// its backpressure/pacing/terminal-failure legs, degraded
// drilldown, AWS, infra fence, vulnerability, semantic, and the
// stored-summary read), the PR1 wider selections' extra SQL
// (the collector fact-evidence read and its active-scopes CTE,
// the Terraform-state live statements and their stored-model
// encoding), the PR2 projection handlers (collector-readiness,
// freshness-causality, semantic-extraction: their selections and
// in-memory projections over the already-pinned snapshot reads),
// plus the migrations defining fact_work_items' full
// column set (the SELECT * work input) and the ingestion_scopes,
// fact_records, and collector_evidence_summary columns PR1 adds,
// plus the PR4 governance handler, its audit summary statement
// and row mapping, and the governance_audit_events migration,
// plus the PR5 index tombstone aggregate and the
// repository_retirements migration, plus (v0.8.1 re-census) the
// domain_readiness_gates migration the claimable-signal readiness
// gate now reads. At the v0.9.20 re-census (#12477),
// collector_evidence_summary.go's activeCollectorScopesCTE reads
// scope_generations.payload->>'stream_dropped' for clean_scan
// evidence, widening grants.go with scope_generations.payload.
// coreserve exports no status-read manifest, so the dest manifest
// rests on having read exactly this code; any edit to a pinned
// file, a comment included, needs a reviewed re-census of grants.go
// and a re-pin of this file — the supplyread approach. The live
// proof (cmd/eshu-api/status_ingesters_live_test.go) is the second
// guard: it serves the route as a role holding only Grants.
var pinnedCensusSources = map[string]string{
	"internal/query/status.go":                                                               "1e2fb810001b6a045bec151f904390a7bb78c91aeba9a7caef98f0744bafb9ad",
	"internal/query/status_mappers.go":                                                       "176abd70d625a432740d5f47fc9dd2215bdc2c8ed97f51ef40d95f99854b7a14",
	"internal/query/status_collector_readiness.go":                                           "ceed287f3e9aa1832fecbf887b665c08d7d2ddcd1f366e8075c292b32a80d6a2",
	"internal/query/status_freshness_causality.go":                                           "5b5e103229cfbb347035921067603d0e0c050ff0d08afe8923b0bf3355658b7f",
	"internal/query/status_semantic_extraction.go":                                           "e6cc0ac2725f5e36b2917fd7753ba7cb0584c999d2be5572cf61e0c0ac05d088",
	"internal/query/serve_adapters_core.go":                                                  "6620b4b41ae5a41e21855d6b2748aa5e27ca4dab069b892f3ba4625bfb09c2ba",
	"internal/query/serve_router.go":                                                         "35f56446b70861f9f02502dd76d579db4198bb60dc26493b8a8484a8966b8d31",
	"internal/status/report.go":                                                              "985ea91eb0179275b0343eb63b432337f595573f754ac58fd9c79af6c7a4f3da",
	"internal/runtime/postgres/status_reader.go":                                             "706fe848e8e2eb1e960e570349859a60a1966c647b8887a8ee633d5a1b2b55b2",
	"internal/storage/postgres/status.go":                                                    "09b3f7bffe8626532fa900774251f6c78535d13fbe45cf83e75740109ee84ef2",
	"internal/storage/postgres/status_queries.go":                                            "b77a48b77dbf92f2700887d1cc6528b127c894f9ca5371aaf9cad9f28de27843",
	"internal/storage/postgres/status_active_work_summary.go":                                "dc50067f420a134ede81ab058543ce4c309d2ce38464b9d369c9dbde2b940cfc",
	"internal/storage/postgres/status_blockage.go":                                           "1fa92cec1528ffb8e7817cfbd273d8114d0f89f23c93b8772b3675c92439db38",
	"internal/storage/postgres/status_read_telemetry.go":                                     "a8afddd7bd075f76bc748b44e1d7ff5c1f7d80165075bfd7870cc027dd6da819",
	"internal/storage/postgres/reducer_generation_filter_sql.go":                             "d9e97133f0f92b945b859b52b7afcdbb98455738b30b5cf92b9e03ddc9653fee",
	"internal/storage/postgres/reducer_queue_readiness_sql.go":                               "aa60729dfa08c4c9e2f2443e2db7dfb48a7f98c9577f915c5b8a6b5c8d209347",
	"internal/storage/postgres/workflow_status.go":                                           "6fc979627853952b53d8ea25529c5dd5348e53de7eb17ebf4bc0eb711d31ef49",
	"internal/storage/postgres/workflow_backpressure_status.go":                              "0cc33739d2f3b8aa3dd385b19a1ed8973477cf2df164f161f95164dfddb5255c",
	"internal/storage/postgres/workflow_terminal_failure_status.go":                          "e01ef1ccefcc6e1c6857b80c8fb8e6fd0138793545601c5f185c2be3b93043f7",
	"internal/storage/postgres/source_pacing_status.go":                                      "463ce336963983fb072d629e73358637a4b6d10222d2b0f185b3d2bb5ee99586",
	"internal/storage/postgres/source_backpressure.go":                                       "fb2262c4029bc8885b47c6afb14b5336cb439b4537e61c12a110c3f4a18e5d81",
	"internal/storage/postgres/source_backpressure_probe.go":                                 "3b34d3fd5144979e9d5cd172dcac8028d64a609af0db3ccf4b5f73a38955c12e",
	"internal/storage/postgres/collector_generation_dead_letter_status.go":                   "737134f357966af3e5ae111982dccbad9778273123b2b5f23aca16d8bad86928",
	"internal/storage/postgres/supply_chain_impact_stuck_partial_status.go":                  "1afb7ba64eda13adf6bb997c95b03db068a333c0317e2304205ee70361d1355e",
	"internal/storage/postgres/status_aws_cloud.go":                                          "e2321704847a09b3c2f0bce66ac2b762620ef94bd01d43bb21cc1e2bec9fef40",
	"internal/storage/postgres/status_aws_freshness.go":                                      "153cea3ef636bfc9bde7ec07f6c919d7f3cab80bc2fc415f0c4281b55af0ba24",
	"internal/storage/postgres/infra/inventory/fence_state.go":                               "8ca800fe58c54bfb22a26c9c8b4b52de3859977c9f08394c9d10998e81cb0149",
	"internal/storage/postgres/vulnerability/source_state.go":                                "71148aa7e9db40bfbc365050b29826f5015e1c3df30767178b359f5976e480d0",
	"internal/storage/postgres/semantic/extraction_queue_observability.go":                   "8327072dbc5469350ef98287e93feb5e763183a246410308ae73a6578161d5c7",
	"internal/storage/postgres/status/summary/sql.go":                                        "80ca7cc240bdcc0593f9549d0d0bc21a22da981a84b7f08a4d8331dfdfe408c1",
	"internal/storage/postgres/status/summary/config.go":                                     "c7ca326a0cb982296fc7f36e711f59e41e3125f9847dcdcc608811fe00b9ac10",
	"internal/storage/postgres/status/summary/select.go":                                     "cb47340bbb1741336427f2988ac30c460ca7f1e1114403064c8b1c6c988a9660",
	"internal/storage/postgres/migrations/005_fact_work_items.sql":                           "1ec8e11fcab1e34bc5655e2a0e72f7d30181d3f3a81e737a85e22adf416b61df",
	"internal/storage/postgres/migrations/088_reducer_work_item_reopened_at.sql":             "21b0de129aeea5b901c164417011b271ede77af02068c5a9ec6e2a68edd0614a",
	"internal/storage/postgres/migrations/096_provenance_edge_identity_upgrade_seed.sql":     "0a0923fc11d61ab76a8e107615877b1541f69aa7a3a5fb487bc967bbcdef1230",
	"internal/storage/postgres/migrations/364_fact_work_items_last_requeue_reason.sql":       "b1a4d7481a435ff6978056c784313876c99fb1bc98d7456c080d2f1800bad365",
	"internal/storage/postgres/migrations/088_container_image_identity_cutover_guard.sql":    "5e880031afdbdc9c3111cb07ca4c79cb40268835bcda55a476d7490349017770",
	"internal/storage/postgres/migrations/092_container_image_identity_support_store.sql":    "51087593ff2ef2636a9296b74b4975fafd3f982233abcd5cee37cb1a407ed7e5",
	"internal/storage/postgres/migrations/093_cross_scope_completion_queue.sql":              "c95cae2762bd4d0d42da4720eb0ad5545d2d032914bded15a65ab01acb92ce42",
	"internal/storage/postgres/migrations/325_projector_admission_wait_attempts.sql":         "3a344dcf8104515b5da51370e8d8f673b2a9f234a10127198bd4ccfae2587bd4",
	"internal/storage/postgres/migrations/333_projector_source_paced_waits.sql":              "a515c9de888c429b2d5f855d710d80c972929573f383d5548dab74aa30b3a9bb",
	"internal/storage/postgres/migrations/334_fact_work_items_replay_attempt_baseline.sql":   "01b34d1e47815656588a5e6aa5159a53cf7c0ec526ba3135c85d1174cf5ad735",
	"internal/storage/postgres/migrations/382_cross_scope_completion_semantic_targeting.sql": "2d8fca4ea4dbc137cf0eba5d3ead364de78fa200b848e4dfcee1da003efd51fe",
	"internal/storage/postgres/migrations/415_domain_readiness_gates.sql":                    "d154bcc45c4e5bd45f131e9b13fef00ee12223f794dc20f625a37334d0776eb1",
	"internal/storage/postgres/status_collector_evidence.go":                                 "d8a12eb0a2d869cca297066da78a4029dea5484e902ec4e0b233448af95c13b8",
	"internal/storage/postgres/collector_evidence_summary.go":                                "aa8b416c803630527a7a0df8622ff96a25f017f19acccc161ca7d10974671b57",
	"internal/storage/postgres/terraform/state/status.go":                                    "59e7fbd6cbd763499453477a384520ac02493fb8bc64c50fef8f59726bd0d83e",
	"internal/storage/postgres/terraform/state/summary.go":                                   "ec3f65348ab89bf40720fddcfb7e08c7380da1b44055fd5b024a91a3f5305bfc",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                          "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/003_fact_records.sql":                              "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/036_collector_evidence_summary.sql":                "172929c082e1acb8b8516ed14598fd47ba94702537a95b8fc1e4ce04f6d09ad0",
	"internal/storage/postgres/migrations/296_collector_evidence_summary_instance_id.sql":    "c73898391b889bf378000a241cbf1aa8f692eb521f898586dc5a80a578600e88",
	"internal/query/status_operations.go":                                                    "8a31c1b05911ccb924fdb68d8b1b69d35543b563a61735922763e24dd927e81a",
	"internal/storage/postgres/status_operations.go":                                         "434b191e2e4633b5d0542f4528fb5cacf38dcdf2decda202494fe038f642879b",
	"internal/query/operator_control_plane.go":                                               "7f052bccff5167eb58b10baa033c283df563d0d6b3f639385fa5108651249e48",
	"internal/query/status_governance.go":                                                    "0372e383df69e6605d58d92f648c565575865c046b861baa809e760a59f9be62",
	"internal/storage/postgres/governance/audit/store.go":                                    "28ce9f8a85505b581343f196d24054dc6fce5d710563e6c9f99e61371b9449e7",
	"internal/storage/postgres/governance/audit/reader.go":                                   "8cdeb14f5264f80d6874e975cb044e37baf524820b70b1dbcfb620e94011e23e",
	"internal/storage/postgres/governance/audit/helpers.go":                                  "89574de6e251134d2efa9590d03fa4bbb24408b79b47dacc56627c81de9819e6",
	"internal/storage/postgres/migrations/006b_governance_audit_events.sql":                  "8660e65d71d05ace9193371e668efa7a0be375f0ae4b3949be37d4ce51a23f58",
	"internal/storage/postgres/repository_retirement_reads.go":                               "6ae3282865b756d5802ac2726015f1ac94de38b3b6f8b6d04b855712654e7744",
	"internal/storage/postgres/migrations/207_repository_retirements.sql":                    "7776852a103ef9a9c2b5db24beef2065614a1355405d344d35d8a17844eb590f",
	"internal/storage/postgres/migrations/488_aws_freshness_triggers_not_before.sql":         "6ac6d52c7f6cfd7d235f1551d23839880beb0a95401a5f4c4cf9414cd76a8c3a",
}

// TestPinnedCensusSource fails when the linked core module's status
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

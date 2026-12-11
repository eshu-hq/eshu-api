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
// v0.0.0-20261211124719-764a2ee1976d, coreserve v0.9.20): the route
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
	"internal/query/status.go":                                                               "6b2977e26ffa6ba520b27decfdab559b46578e5a4bc46096e1cefdfab05454f9",
	"internal/query/status_mappers.go":                                                       "5e52438157c19554cd4f86a50a2d8bef8084b327b9dbc96f8d47935fbd2e608f",
	"internal/query/status_collector_readiness.go":                                           "1c77d8858ae62dee2a861115f4aad5384d089e54ab660be6e9ec3a47d44187fe",
	"internal/query/status_freshness_causality.go":                                           "5b5e103229cfbb347035921067603d0e0c050ff0d08afe8923b0bf3355658b7f",
	"internal/query/status_semantic_extraction.go":                                           "6749a1fc88aa856c4daaf08d7addcffd8284bbb3c76e4719eec7aba9192d0558",
	"internal/query/serve_adapters_core.go":                                                  "bc2764070340e6c1532785cf43952c66f345c27095edd08eccbbd42d0fdb7f65",
	"internal/query/serve_router.go":                                                         "8a168f0aecea65d61f99ca5c9bbb495bd8977618411ed77513ed445d5e63e0f3",
	"internal/status/report.go":                                                              "cd11b563b2894b0c3da6e1336911d398a39956a2a1cf3eab80832c795df403ba",
	"internal/runtime/postgres/status_reader.go":                                             "706fe848e8e2eb1e960e570349859a60a1966c647b8887a8ee633d5a1b2b55b2",
	"internal/storage/postgres/status.go":                                                    "e97dbc397a4b822c5f258170f7358af4785547164f0959c9344c7d7a4652c08b",
	"internal/storage/postgres/status_queries.go":                                            "7a4c56d09203df80ad965742d42c05b6cb2c754f282ca78823b7f7b14a51e113",
	"internal/storage/postgres/status_active_work_summary.go":                                "5795b5e5c8e36609011319c27d34cc7c8381a31bb817a560007fed7a834c7640",
	"internal/storage/postgres/status_blockage.go":                                           "4adb9ec4d73fb2ac9e9efe2390b0853675395d74f46c6975c374368c6e7dc1b3",
	"internal/storage/postgres/status_read_telemetry.go":                                     "a8afddd7bd075f76bc748b44e1d7ff5c1f7d80165075bfd7870cc027dd6da819",
	"internal/storage/postgres/reducer_generation_filter_sql.go":                             "b4ddfa019e1566b565f583fd5d813f628a3e7e5c7616b9db0017295dd580ebfb",
	"internal/storage/postgres/reducer_queue_readiness_sql.go":                               "04df8fca712e9ed9d274c7d0160931f878ca34a86cb9dad03abef14f870d521f",
	"internal/storage/postgres/workflow_status.go":                                           "6fc979627853952b53d8ea25529c5dd5348e53de7eb17ebf4bc0eb711d31ef49",
	"internal/storage/postgres/workflow_backpressure_status.go":                              "0cc33739d2f3b8aa3dd385b19a1ed8973477cf2df164f161f95164dfddb5255c",
	"internal/storage/postgres/workflow_terminal_failure_status.go":                          "e01ef1ccefcc6e1c6857b80c8fb8e6fd0138793545601c5f185c2be3b93043f7",
	"internal/storage/postgres/source_pacing_status.go":                                      "463ce336963983fb072d629e73358637a4b6d10222d2b0f185b3d2bb5ee99586",
	"internal/storage/postgres/source_backpressure.go":                                       "198a1d8b805f9e124d930263499fa80b6247e26375c7f55b7c604cfb9152087f",
	"internal/storage/postgres/source_backpressure_probe.go":                                 "c199e7068a00e1773fb4b8ff7c577d1bd133d5615bbed1990ff7807cdc7a4b58",
	"internal/storage/postgres/collector_generation_dead_letter_status.go":                   "737134f357966af3e5ae111982dccbad9778273123b2b5f23aca16d8bad86928",
	"internal/storage/postgres/supply_chain_impact_stuck_partial_status.go":                  "1afb7ba64eda13adf6bb997c95b03db068a333c0317e2304205ee70361d1355e",
	"internal/storage/postgres/status_aws_cloud.go":                                          "3252ad652673b45dca1c625c2669dc8287320660efe607764dfc73ccfdd81fbd",
	"internal/storage/postgres/status_aws_freshness.go":                                      "153cea3ef636bfc9bde7ec07f6c919d7f3cab80bc2fc415f0c4281b55af0ba24",
	"internal/storage/postgres/infra/inventory/fence_state.go":                               "267427b8266928f2e24b3fc63a5542177c9bf1ec6add4b26057765c3e504e971",
	"internal/storage/postgres/vulnerability/source_state.go":                                "71148aa7e9db40bfbc365050b29826f5015e1c3df30767178b359f5976e480d0",
	"internal/storage/postgres/semantic/extraction_queue_observability.go":                   "8327072dbc5469350ef98287e93feb5e763183a246410308ae73a6578161d5c7",
	"internal/storage/postgres/status/summary/sql.go":                                        "80ca7cc240bdcc0593f9549d0d0bc21a22da981a84b7f08a4d8331dfdfe408c1",
	"internal/storage/postgres/status/summary/config.go":                                     "c7ca326a0cb982296fc7f36e711f59e41e3125f9847dcdcc608811fe00b9ac10",
	"internal/storage/postgres/status/summary/select.go":                                     "d27878305892e5ab253ba1af89b55ae142db76d07959b590a4fffc3d1ed35539",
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
	"internal/storage/postgres/status_collector_evidence.go":                                 "e6119a0c2a3ffc5784df24cd795e2714b4d4872a0a1c7bcbe07ed03d210c8736",
	"internal/storage/postgres/collector_evidence_summary.go":                                "c9fca51b0fd4dde44208cb019f18813de17196fdde3cbac5e24f3f9b6346e156",
	"internal/storage/postgres/terraform/state/status.go":                                    "59e7fbd6cbd763499453477a384520ac02493fb8bc64c50fef8f59726bd0d83e",
	"internal/storage/postgres/terraform/state/summary.go":                                   "ec3f65348ab89bf40720fddcfb7e08c7380da1b44055fd5b024a91a3f5305bfc",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                          "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/003_fact_records.sql":                              "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/036_collector_evidence_summary.sql":                "172929c082e1acb8b8516ed14598fd47ba94702537a95b8fc1e4ce04f6d09ad0",
	"internal/storage/postgres/migrations/296_collector_evidence_summary_instance_id.sql":    "c73898391b889bf378000a241cbf1aa8f692eb521f898586dc5a80a578600e88",
	"internal/query/status_operations.go":                                                    "9c043951f2342eee36620474f9f7430245d5955918fe98b6840e784c2ded7378",
	"internal/storage/postgres/status_operations.go":                                         "98bb312d3a874a25b7a059169731ee10c2039745af751d2323d4dd1747641399",
	"internal/query/operator_control_plane.go":                                               "d4b9d0571dcc375bcb439b92e2c91910d308051c3173e1f339cc72701b8ec013",
	"internal/query/status_governance.go":                                                    "0372e383df69e6605d58d92f648c565575865c046b861baa809e760a59f9be62",
	"internal/storage/postgres/governance/audit/store.go":                                    "7114a7da7befc5aa05d6949415253a4964451ae2aaebd5ba11ec05139dbe973a",
	"internal/storage/postgres/governance/audit/reader.go":                                   "8cdeb14f5264f80d6874e975cb044e37baf524820b70b1dbcfb620e94011e23e",
	"internal/storage/postgres/governance/audit/helpers.go":                                  "ed8de20bd338ca5c0626ef15645000ce40bd6b3d61b9841aa4b0b2265d0ea642",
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

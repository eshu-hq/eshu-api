// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impactread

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

// pinnedCensusSources pins, by sha256, the 70 core files the Grants
// census and the lane's execution rest on (one map entry per file)
// at the linked parent module (github.com/eshu-hq/eshu/go
// v0.0.0-20261216223517-e4362cc6812f, coreserve v0.9.22 — both
// versions asserted in TestPinnedCensusSource): the store SQL the
// census was taken from — the ContentReader impact legs with their
// shared filter builders and the parallel topic reader — the serve
// wiring that builds the stores from CoreServeDeps.DB
// (serve_router.go), the two migrations defining the content
// tables and the substring-index state table the topic read's
// readiness function reads, and the leg-dispatch files that decide
// which store methods run at all (legDispatchSources below; a
// dispatch edit can reach an uncensused leg without touching any
// censused SQL file). The three fact-table store files
// (ecs_task_store.go, live_evidence_store*.go), the fact-table
// migrations (factTableMigrations), and, at L7, the
// TraceContext/Entity closure sources (entity workload context,
// service enrichment with its operation gates, the read-model
// facets, the shared file statements, the consumer search, and
// migration 010) are pinned as the census source of the L7
// grant rows in grants.go: the record must not go stale
// silently. At v0.9.14 it adds the census sources of the live
// Kubernetes enrichment (kubernetes/enrich*.go, graph_grant.go,
// resources_sql.go, resources_store.go, impact/resource_investigation.go,
// and migration 466) behind the kubernetes_live_objects_current row.
// coreserve exports no impact-read manifest, so the dest manifest
// rests on having read exactly this code; any edit to a pinned
// file, a comment included, needs a reviewed re-census of
// grants.go and a re-pin of this file — the supplyread
// vocabulary-pin approach. The live proof (the L5-head
// integration's live lane) is the second guard: it proves columns
// now (probe + per-column reads/writes denied as a role holding only
// Grants); serving every PG-legged route over shaped rows is the
// census L8 DEFER.
var pinnedCensusSources = map[string]string{
	"internal/query/content_reader.go":                       "598b571bc1a060808203ce77e9607d0e6e0207b5aa34855dd5f324a6d139a89f",
	"internal/query/content_reader_by_type.go":               "d1c3c68e09c24fdb3d64e09beeb78d9f430830dc7adc44b93cb5a8db21e0e60f",
	"internal/query/content_reader_code_topic.go":            "551a66c8780e1048fbfde8afda64609ccde3d1c916152ad57421fba5b8aec13d",
	"internal/query/content_reader_entities_by_ids.go":       "5ea4fb133dc6d17c4a2d155b11c5aaeae606c5644f03f958717c48e27f6c7634",
	"internal/query/content_reader_entities_by_paths.go":     "5ee0539f0e042935dcab046c59a38eb843e8e1150be5dbe83f4ab7940d1e658e",
	"internal/query/content_reader_entity.go":                "c244c9eae69b72e661b0dd272f6ea91ab7ce6da330d90f2f9922067eef4de102",
	"internal/query/content_reader_k8s_select_candidates.go": "689d032609d60d1e994eb5f719840dca65c5ace01f42c78eeb891053e1f6db80",
	"internal/query/content_reader_names.go":                 "1ea89539afa3139deb99d381b68304f20982b03f61fe796a8e0c087ff07b38cc",
	"internal/query/content_reader_search_page.go":           "fa2466ceb3bada28ddcad403a84683ef4fc12390f71df1b10c03aaf93f78617b",
	"internal/query/codetopicparallel/reader.go":             "0ed9645932e5b1b34e471a47689cd8548652ad04432c09ac080864c9670e644a",
	"internal/query/elixir_semantic_types.go":                "7b038af68a111410cb2150ff386dfa3a5e4e59c6c55f6b0ec787ff9f60d03ded",
	// The ECS task store and both live pod-template stores are the
	// L7 census source for the fact-table grant rows (#425).
	"internal/query/impact/deployment/ecs_task_store.go":               "22da811ae51c0ef977e861296bd565c40a51716e9cbbd87e6724b26e46ae10e8",
	"internal/query/impact/deployment/live_evidence_store.go":          "f10baaac30cb8e50b6a88e13f08371f102270303cd185ba2e12e2139a6f3685a",
	"internal/query/impact/deployment/live_evidence_store_declared.go": "dd8a3bc13037118d5346b5046062e243a240399c6246b07bd8a7e58d7ca59bd0",
	"internal/query/serve_router.go":                                   "d82e853f17dd173327c9dd0774edca56d27563ecdcc3e3b899c521cd29226487",
	// Leg dispatch (legDispatchSources): which store legs run.
	"internal/query/family_impact_change_surface_code.go":                        "760290cf727a1de659909701bca67e988a3bdbabf11d31df691decfa0c2d1ffa",
	"internal/query/family_impact_trace_deployment.go":                           "d7b72907e59a3305088075577e234ee1c967800a3634c47bdd0bcdae84401858",
	"internal/query/impact/change_surface_code.go":                               "6efe85b8bcbc668d3a83939f26e578ff4a91b43463cc93bb1830846c2cad1727",
	"internal/query/impact/deployment/service_not_found.go":                      "65d692bad0f2411226313542afa750e7b1357a4feeedbda5c85fa8088f3ea059",
	"internal/query/impact/exposure_path.go":                                     "00cf0e65a43346b83df3d5067294e038b8bdca73230c3d97c8098e6256c02364",
	"internal/query/impact/read_admission.go":                                    "93cccd9e76dba1d56990c097beacc8ee811c3848ac3baf48be69fc331a30350c",
	"internal/query/impact/trace_deployment.go":                                  "91152fa1cd816f10a50da7e45a1eea76dd38fac34aa96f24cd066dd08a47f299",
	"internal/query/impact/trace_deployment_controllers.go":                      "928813e7777f41e99fcdb11ddb461c8c10ba61310d745f5b75021b46700d197b",
	"internal/query/impact/trace_deployment_ecs_count.go":                        "19c20ce85a593d7fd43cb0e4b468cd3c9405c725c545ae5efa93be8cc1993cf0",
	"internal/query/impact/trace_deployment_k8s_select.go":                       "0a9a25c28dfc64b7f42764b65badb3a9f4325905f170c22eb00d3b4660333d39",
	"internal/query/impact/trace_deployment_live_evidence.go":                    "be7dccf3317234796ebf84dcf8a2f6ec9cda77e655191d4e347239cbf1d2f0ff",
	"internal/query/impact/trace_deployment_live_evidence_count.go":              "0bd1ca32c1ea85b774687a9ab8e3927260c54d591a66fa5a7948829878871c0f",
	"internal/query/impact/trace_deployment_oci.go":                              "e457b1a104915f9825b5b44088cbaad5356b3a815c817a11408d9a8badecbc91",
	"internal/query/impact/trace_deployment_resources.go":                        "f41573dd48b770747662372fa61d6900f226dd15d9c04cb77341e8a91a078b2c",
	"internal/query/impact/trace_deployment_sources.go":                          "6c5d11e0e0a1e27cee2dc2c6483a8766b13c283073679ecf5d3c31e513473ab4",
	"internal/query/querycontract/entity/resolution.go":                          "b99a9ae0ae70be13a8de23bb75a96598231efbc05b412bcc16a8e1f370cfd12b",
	"internal/query/querycontract/repository/dependency_types.go":                "aa2ad71ab5147efa2c7eba69d410b7a4d5a60a3f44b1b9fe8dc4b3fd78a163b4",
	"internal/storage/postgres/migrations/004_content_store.sql":                 "236862da7ff45760fad77bd97d7bb82d323f0f3509e52032def81da77476b1cc",
	"internal/storage/postgres/migrations/057_content_substring_index_state.sql": "f0d10012b0bd3f727fe3a3af20cc58866dac6b22337ca0f43d85f6e2bd25d642",
	// Fact-table definitions (factTableMigrations): the L7 census source.
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":  "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql": "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":      "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	// L7 TraceContext/Entity closure (#419/#425): the workload
	// context and enrichment dispatch, the operation gates that
	// exclude the service-story facets, the read-model facet
	// SQL, the shared file statements, the consumer-search
	// fan-out and its hostname bound, and migration 010 (the
	// relationship tables, including the twelve
	// resolved_relationships columns the evidence CTE's r.*
	// requires).
	"internal/content/artifacts/statements.go":                                                   "2b64a3c43e4e19fb4663ac593bec2ca8d23fd2d8fde534106fa25f7322371762",
	"internal/query/content_reader_framework_routes.go":                                          "e1d237a58996dba30366950ebf4bd2c5d6670d0826178c369704ecfa7fb493f5",
	"internal/query/content_reader_language.go":                                                  "91b12b9a5e9e5b4be09909704a55a5a8d3a71d350adb67b66dc6ea839c9fd690",
	"internal/query/content_reader_repository_catalog.go":                                        "fb0e26b878a95f247b8574344b5d8bb7f0558d58b63942bb268054161a67ac4e",
	"internal/query/entity/read_admission.go":                                                    "0f7338a5ee62bb257dddaed08e993e00db456973e94e6a9e51dd62b0d3ce6a05",
	"internal/query/entity/workload_context.go":                                                  "bb14d77928b86eaea0fbb9a0b0d61d59820a42dbea17423dc4c3870084ae9c55",
	"internal/query/entity/workload_lookup.go":                                                   "85cc52ba1b9daa2cd45a1ca03e66be103a0289e403446a7766a5634f4e4561bf",
	"internal/query/impact/deployment/consumer_enrichment_sources.go":                            "bccb9bb48ad48ebe4213e5849b8512b9011353762837e1338244e34a62a46fe8",
	"internal/query/impact/deployment/consumer_search.go":                                        "29b69909d29d281aa127437b3cb0d921a9b86efc81b74883120fba8b1b32a1fa",
	"internal/query/impact/deployment/enrichment.go":                                             "ac4ed82ec0434143ceac898c4e1694f73feeb42f1ac5f0bdbb8acb1d7aa4ce30",
	"internal/query/impact/deployment/hostnames.go":                                              "72e3bb9ade7330c805b4524ed136d07382f7cdec78650e248bc365dc8504f015",
	"internal/query/impact/deployment/workload_selection.go":                                     "52589edfd13a35b4bfad3a41cb545eb038e175317f018d237f81957a0cd511f5",
	"internal/query/impact/deployment_config_influence.go":                                       "13ea98863e1b6ef8e36f3916629e07c8a3ca818b1d70e3b1db0eac9f0f44591a",
	"internal/query/repository/context_helpers.go":                                               "266cae616d24ed9eb9de61018660976ba3930ccc08c1e647b167ea813b3f487c",
	"internal/query/repository/deployment_evidence_store.go":                                     "6aec4c7d57df82f2de10f0767152490565a82fc7b2081fcbed202bab53b729b5",
	"internal/query/repository/infrastructure.go":                                                "7ee440201af5c5933451c56538bc8bf62a45b8cccff16e55c8bbf00c0532b882",
	"internal/query/repository_deployment_evidence_read_model.go":                                "a8516b536ed96f95320c746b3b734603e6f2cafe0c37a0cfe81581efc95af427",
	"internal/query/repository_read_model_summary.go":                                            "8ae0ec7525fca8a33ab14d038fcc4d36dffb0068776b7561c6eb455e10760d01",
	"internal/query/repositoryartifacts/repository_config_artifacts_stats.go":                    "f5208c3db88dc99656c14fc28d1cf8e9755490f7847cc5ef868803e43bc213a2",
	"internal/query/repositoryartifacts/repository_deployment_artifacts_loader.go":               "842debd8f1766b681ddf614c5c071f77551d0b8e5448eceda2bfa925764be40e",
	"internal/query/service/deployment_evidence.go":                                              "c5ad61a0869393ee63f79733238e3e9be787aa268ecff851ca41ab9fc15673e6",
	"internal/query/service/query_enrichment.go":                                                 "84f2e279518e8110b3b0bfcc437cbdd39c4824e4c96120889f74c542aac3a2d5",
	"internal/query/service/query_evidence.go":                                                   "87e0ec064ec285182f4520d01a4bdeaed749d0661357cd867e0d3a1244511f89",
	"internal/query/service/story_target_support_reads.go":                                       "f8ad298facc74a9c7eb4bb29c240f88bd1cae8e355fc6e0bf188abbe818743b8",
	"internal/query/service_alias.go":                                                            "a162760dfc2b8a52d8120e473ae1c3674c5d1305140722d21106f4b40700078b",
	"internal/storage/postgres/migrations/010_relationship_tables.sql":                           "be371c26ed9c8d07d25b528f727b781edd1b3b1c536434b73e636182abe290a3",
	"internal/query/kubernetes/enrich.go":                                                        "1c6ee74ea240a88970c87850a74fe6d8996dcc558623ba4acb18ce665fc5c12e",
	"internal/query/kubernetes/enrich_target.go":                                                 "8d8ab4fde5135ddc08ac89ddc3c2bbb951c2c16efc93cf6dc1d75b3954a60c52",
	"internal/query/kubernetes/graph_grant.go":                                                   "ebbe2f840e2fad5c1366b08ccaa1f6d26a16a6b224bf0ae96691c9febd5f4561",
	"internal/query/kubernetes/resources_sql.go":                                                 "bafa3c37fb373407ea03d95a2def2ba53feb2927232602f3a2062bb85f6a3550",
	"internal/query/kubernetes/resources_store.go":                                               "8779744b4253f2753e2167a06c1b3918b867f9c9d02c9810aff4c3fe224e7fbf",
	"internal/query/impact/resource_investigation.go":                                            "5c3d3e6de4770f72b74203f27952b05d266c40d00d07635af82ac65df1941ccd",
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
	"internal/query/security/cloudtrail/handler.go":                                              "f07bde6ec4a55cb8ffdb778e9b856f264737dfed542d603aeb57f6f5b61a56db",
	"internal/query/security/findings_coverage.go":                                               "db16dbb9f2b03cb80562498ecd08414b74c6cc6c3cf01e0d2e6c20bf7d9e9d6d",
	"internal/query/security/handler.go":                                                         "9d07ad3958a01ce5eebb5d76e1d1c21e4e5d899f66fc9b5fb7961c862283d115",
	"internal/storage/postgres/security/cloudtrail/queries.go":                                   "dda7afb918f0852e23e98a9800c32d34dc16db0762bfa2cd04cdbd954a784c4d",
	"internal/storage/postgres/security/cloudtrail/store.go":                                     "31ba3843a3b5159cbecc292e24e639182a937c83f5a9f0a3675a7c3305cf46b5",
	"internal/storage/postgres/security/coverage/matrix.go":                                      "4b3e73008c6cad43af37ac7bdc8b723a9da67c2abf44361b08fdb7b04fe4182c",
	"internal/storage/postgres/security/coverage/matrix_sql.go":                                  "ebb0da48ce8e2c0ce708fab15933610bda6c080fa93ab902fd2c59fc9d803773",
	"internal/storage/postgres/security/coverage/store.go":                                       "b31a3c699a9ecc870ae973eba846e4c2a45667942c19857167e159c5b22741ea",
}

// legDispatchSources is the subset of pinnedCensusSources that
// decides WHICH Postgres legs run, as opposed to the SQL those legs
// execute: the read-admission port, the change-surface and
// exposure handlers that fan out to ContentReader methods, the
// entity resolution the deployment trace rehydrates through, every
// non-test trace_deployment source (the trace leg ladder), and the
// service-not-found reference leg. A dispatch edit can route a
// served handler to an uncensused store method without touching
// any censused SQL file, so these files are pinned too: any edit,
// a comment included, fails TestPinnedCensusSource until the leg
// set is re-censused. What this proves is exactly that — byte
// identity of the dispatch code against the censused parent. It
// does not prove the census complete for dispatch code outside
// this list; the live proof (column proof now; every
// PG-legged route served over shaped rows at L8) is the guard for that.
var legDispatchSources = []string{
	"internal/query/family_impact_change_surface_code.go",
	"internal/query/family_impact_trace_deployment.go",
	"internal/query/impact/change_surface_code.go",
	"internal/query/impact/deployment/service_not_found.go",
	"internal/query/impact/exposure_path.go",
	"internal/query/impact/read_admission.go",
	"internal/query/impact/trace_deployment.go",
	"internal/query/impact/trace_deployment_controllers.go",
	"internal/query/impact/trace_deployment_ecs_count.go",
	"internal/query/impact/trace_deployment_k8s_select.go",
	"internal/query/impact/trace_deployment_live_evidence.go",
	"internal/query/impact/trace_deployment_live_evidence_count.go",
	"internal/query/impact/trace_deployment_oci.go",
	"internal/query/impact/trace_deployment_resources.go",
	"internal/query/impact/trace_deployment_sources.go",
	"internal/query/querycontract/entity/resolution.go",
}

// factTableMigrations is the subset of pinnedCensusSources holding
// the fact-table definitions the L7 grant rows rest on.
var factTableMigrations = []string{
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql",
	"internal/storage/postgres/migrations/002_scope_generations.sql",
	"internal/storage/postgres/migrations/003_fact_records.sql",
}

// pinnedParentVersion and pinnedCoreserveVersion are the module
// versions the census was taken against. The digest loop alone
// cannot distinguish "same bytes at a new pin" from "the censused
// pin"; the version assertions make every bump fail here by name,
// so re-pinning is always a reviewed census act.
const (
	pinnedParentVersion    = "v0.0.0-20261216223517-e4362cc6812f"
	pinnedCoreserveVersion = "v0.9.22"
)

// TestPinnedDispatchSourcesPresent pins that every leg-dispatch
// file and fact-table migration named above is actually in the
// digest map TestPinnedCensusSource judges. A file listed here but
// missing from the map would make the dispatch claim in doc.go
// false while every digest still passed.
func TestPinnedDispatchSourcesPresent(t *testing.T) {
	for _, rel := range append(slices.Clone(legDispatchSources), factTableMigrations...) {
		if _, ok := pinnedCensusSources[rel]; !ok {
			t.Errorf("%s is a leg-dispatch or L7-census source but has no digest pin", rel)
		}
	}
}

// TestPinnedCensusSource fails when the linked core module's impact
// SQL differs from the source the grant census was taken against.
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

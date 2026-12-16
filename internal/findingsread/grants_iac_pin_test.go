// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedIaCSources pins, by sha256, the core files the IaC grant
// census rests on at the linked parent module
// (docs/decisions/iac-census.md "SQL bodies: tables and columns"):
// every non-test Go file of internal/query/iac (the handlers, the
// inventory and management stores, and the statements they render),
// the read-model fence and list SQL with its not-installed rule and
// label map (storage/postgres/infra/inventory backfill.go, fence.go,
// labels.go, list.go), the AWS runtime drift finding SQL builder, the
// instrumented queryer the management store wraps the pool in, the
// read store adapter, the serve wiring that builds the stores from
// CoreServeDeps.DB, and the four migrations defining the censused
// tables. coreserve exports no IaC read manifest, so grants_iac.go
// rests on having read exactly this code; any edit to a pinned file, a
// comment included, needs a reviewed re-census and a re-pin here. The
// live proof (cmd/eshu-api TestIaCResourcesCombinedLive) is the second
// guard. The module and coreserve versions are asserted by
// linkedCoreModule (grants_secretsiam_pin_test.go).
var pinnedIaCSources = map[string]string{
	"internal/query/iac/aws_runtime_drift.go":                                     "b206c79f2ae1d84753b87e4fae6c974d6f4cee96137b2de71bbc01c153153edd",
	"internal/query/iac/capabilities.go":                                          "d69e9599229f362da0bab78903b0af04903090e7349e70bf6ac553e6b99439a3",
	"internal/query/iac/config_shape_hints.go":                                    "d3914b02d9276d2b9809d91d0a1bdd41678b04b6acb5ebeaa4c7851edd72ef58",
	"internal/query/iac/dead_content_admission.go":                                "3f4d1bb0ff0f3b1779476292985d96d9af043a1b3085b76fe8fdfccf3c0cb92f",
	"internal/query/iac/dead_bounds.go":                                           "91281c9cd24b9a434a76b44087baaed028037a97282eeb40c4df5e70426044b7",
	"internal/query/iac/doc.go":                                                   "dd61654871e7b7f5e7223714ec7f6d7fde3b8b3a79f844a3e24998f5d22841f6",
	"internal/query/iac/drifted_attributes.go":                                    "f5f9a62b2a60c212e278d96aa9cbfc47d8e1f2cca574d58b745a406844e99903",
	"internal/query/iac/handler.go":                                               "64817ef7546fee99235da956365b671a6d2076902a128d144259cdc6a27d554e",
	"internal/query/iac/handler_tracing.go":                                       "9c93cdd901e3619c388e54fa2e1e9a7b9d3914f4cd9b30ac2f773e9a24d143fe",
	"internal/query/iac/import_mappings.go":                                       "a340a834f29385d3ad8d6ee01a5633f230a73cb08ab4afb10b6c673a601be2fe",
	"internal/query/iac/import_plan.go":                                           "6b0d922d03d03685edef7c3b3cc07669a55bcb88f8b6eda504b7d03257393e87",
	"internal/query/iac/inventory.go":                                             "c21dcc28259ce2a96505f6b3a24e28b5f350a95c517fc262840485269464b03a",
	"internal/query/iac/inventory_extended.go":                                    "61b88ade5e63caa97855532de5aa2818141708784f1a8978497d8145ffe468c6",
	"internal/query/iac/inventory_postgres.go":                                    "05e830e422156d0b32e22db9f66b8436beea3f76095ed23578436fd31a58b1f6",
	"internal/query/iac/inventory_summary_extended.go":                            "fec5f64eb86f22bc0cce2840c4d7c1ad93c583a2fcb665fef529570bd9d8ad46",
	"internal/query/iac/management.go":                                            "7c61066b82d9344791ecff8ff283174a927569de7c65c0e01bff827bc50eb9ef",
	"internal/query/iac/management_access.go":                                     "bb7c99b9181489ba63dd076858874fd38eb85d245096f31a17b39ad98dbb49b3",
	"internal/query/iac/management_safety.go":                                     "9a1b550fa9858e8f241c421e0673724dd18af41b3b4aa9c74e403c878ee55fee",
	"internal/query/iac/management_status.go":                                     "2b6adfc3c522c17516959746ef2bbeb1644628b36d2d3d26d279dbfd745ed2c7",
	"internal/query/iac/management_surface.go":                                    "558a1404f15459236dae58b1b1836cd7ba6d9dd78533c38cba10188208368f80",
	"internal/query/iac/management_transform.go":                                  "6efbc58cd06b9a1d58e08d57636a2f6143e4384e2f3b500021136d6bbc6169dd",
	"internal/query/iac/reachability_store.go":                                    "56f66079a90515c42b2290aa1a19fefa2349d6d8177011e34745e0a128026fff",
	"internal/query/iac/read_admission.go":                                        "02cdc6a095352e552c378fa96ea85a14d7e2874dcb384dccca0e9616670cc7b3",
	"internal/query/iac/replatforming_ownership.go":                               "fcc6d122144994f166e97be6dfc9c03b956fb7082f21d097d0122a3e2878855c",
	"internal/query/iac/replatforming_ownership_handler.go":                       "ff199479247d3b81b23be322551f1bce61445569fcda79e81a5b5bf02fb1936d",
	"internal/query/iac/replatforming_plan_compose.go":                            "c0e408c909927b1c08098966ff0d4d839399a6aa82878fbcd260f3a81cb5a83a",
	"internal/query/iac/replatforming_plan_contract.go":                           "d66b886179c0c546978a6c96191efd0ce883b01a15e7ee54e1d735341137bcce",
	"internal/query/iac/replatforming_plan_contract_validate.go":                  "66ea6510b4f6894e5159dee6c73e639b0b4dbceabe42f1235af3bc313dfe9363",
	"internal/query/iac/replatforming_plan_handler.go":                            "fa8d7d607d50bdfc1f47b508456047bf8389624846f3578d68416d55c09e943c",
	"internal/query/iac/replatforming_posture.go":                                 "d0bd92842130b53d7b1e066e9954541a846513e8a8c119ab76d752a1a96af8e2",
	"internal/query/iac/replatforming_posture_graph.go":                           "ead5d09810c21d7e0e3da48cd36463a9e571bd145c83b0a005b037c60281a4e8",
	"internal/query/iac/replatforming_rollups.go":                                 "bbba97344f827f6c939f2e921e5c9abab35c4c859d78b7d8d09f29866049b31e",
	"internal/query/iac/replatforming_rollups_handler.go":                         "397860ed20f0f0258d4b39cdcf5abb7e6e3985bd18eb0fc60a60a466effdf82a",
	"internal/query/iac/replatforming_selectors_handler.go":                       "0f3a19c06efee0b15c8a8dcf27a6b13b11941d0caacb86dd033a0b47a41dc3f2",
	"internal/query/iac/replatforming_source_state.go":                            "2a78cd1c31bdd5bf11a3b7d7ec9fe949ec05380100e9c712ab268e2554bd4517",
	"internal/query/iac/replatforming_waves.go":                                   "350c15d830772655c9a1c29b376037148937f272565fd2a53aa08514f9f907a5",
	"internal/query/iac/resources.go":                                             "027cbd1971186225777d319751730aa5f441de988ed31bea031d2c84b279a7a3",
	"internal/query/iac/resources_metrics.go":                                     "e9cf5634a781f7219489cbfed1b1071689988dc9a4ccabeb9aacc8c645eb1f4c",
	"internal/query/iac/resources_scope.go":                                       "7e0f0b180b7247306cff4291c5c76e1811bf4a0a803faecf98de41bece76137c",
	"internal/query/iac/search_admission.go":                                      "2b7ca06b58ba515067a4bc62cf6b6b11dd0c4a5230583b87a674418319235524",
	"internal/storage/postgres/infra/inventory/backfill.go":                       "fda7f2637ba71e0819fd2b645af32d75c3eee4325ba34d334b5206b0afe1d0fa",
	"internal/storage/postgres/infra/inventory/fence.go":                          "c4233ecb68a367334e18b4cf395cdef49ed6514d6f4ec92a3e8bc7ff23c243fd",
	"internal/storage/postgres/infra/inventory/labels.go":                         "d928922e18c58e453009699a1b097b47222f26e9e04aeeba5802313cf3552788",
	"internal/storage/postgres/infra/inventory/list.go":                           "b4e9a1e9689835101e4ccd267e863b591fbd58b6964bdf4ca8fccf31df5809d8",
	"internal/storage/postgres/aws_cloud_runtime_drift_findings.go":               "ab4dc370e8ca3adc500876c1da1314e8a335505e8de34780f69a8cb97c0a7ef7",
	"internal/storage/postgres/iac/reachability.go":                               "7b64d4f3787d164e6488ac99956acd8c725a5b08724f1ecb41900d3430792b66",
	"internal/storage/postgres/instrumented.go":                                   "430ea6b32c3b0424931255f5213c52e97b8e848b6ba7e29b420e6a58811a6fa5",
	"internal/storage/postgres/adapters.go":                                       "fc02d43b41c8442b97f19faacae0d96ad7d4adb4028dfbf03b1522d8711ab4b6",
	"internal/content/artifacts/statements.go":                                    "2b64a3c43e4e19fb4663ac593bec2ca8d23fd2d8fde534106fa25f7322371762",
	"internal/query/content_reader_language.go":                                   "91b12b9a5e9e5b4be09909704a55a5a8d3a71d350adb67b66dc6ea839c9fd690",
	"internal/query/content_reader_repository_catalog.go":                         "fb0e26b878a95f247b8574344b5d8bb7f0558d58b63942bb268054161a67ac4e",
	"internal/query/serve_router.go":                                              "d82e853f17dd173327c9dd0774edca56d27563ecdcc3e3b899c521cd29226487",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":               "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":              "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                   "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/004_content_store.sql":                  "236862da7ff45760fad77bd97d7bb82d323f0f3509e52032def81da77476b1cc",
	"internal/storage/postgres/migrations/016_iac_reachability.sql":               "2fe477986c80c08349ce740974359f958eedcf6165c8534438b52e87be24ab11",
	"internal/storage/postgres/migrations/109_infra_resource_entities.sql":        "c5c9d5f338eca77a594d38faabf9d9855069656931199421bd90d838212767e0",
	"internal/query/terraform/catalog/handler.go":                                 "8ed9ba9b3f1a2a3ef291c4663920cfca6c4ce0f1bdbbdd62e38e17781835999b",
	"internal/storage/postgres/terraform/catalog/reader_providers.go":             "908e524474cebd26afde3bd258ec6755f69537329c77c71364009ad101fbacbd",
	"internal/storage/postgres/terraform/catalog/reader_modules.go":               "7e34933b970cefc27e2ee589ba6f9c8b64134efc921ad73fae46a7731f822618",
	"internal/storage/postgres/terraform/catalog/reader_modules_grouped.go":       "ccb711d8d63c561bd16ea1ce350a22b36f3053415e4aff9f0a04d55769be39d4",
	"internal/storage/postgres/terraform/catalog/sql_helpers.go":                  "bcbddc22381f7af9db29cb791e2c24028f364c721a60e0e48fee9f207dede23f",
	"internal/storage/postgres/migrations/452_terraform_catalog_declarations.sql": "c74701f053c6a9c459e68da3149f9d8a9db72d25a78cf9fa0d74b9d171ce5fa1",
}

// pinnedIaCDir is the handler package the census pins whole: a new
// non-test file there could add a statement without touching any
// pinned file, so TestPinnedIaCSources also fails on any unpinned
// file in it.
const pinnedIaCDir = "internal/query/iac"

// TestPinnedIaCSources fails when the linked core module's IaC source
// differs from what the census read.
func TestPinnedIaCSources(t *testing.T) {
	dir := linkedCoreModule(t)
	for rel, want := range pinnedIaCSources {
		src, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		sum := sha256.Sum256(src)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s = %s, pinned %s: re-census grants_iac.go against the new source", rel, got, want)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(pinnedIaCDir)))
	if err != nil {
		t.Fatalf("list %s: %v", pinnedIaCDir, err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if _, ok := pinnedIaCSources[pinnedIaCDir+"/"+name]; !ok {
			t.Errorf("%s/%s is not pinned: the census pins every non-test file of the handler package", pinnedIaCDir, name)
		}
	}
}

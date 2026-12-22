// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package replatformingread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, every core file the Grants census
// and replatforming route dispatch rest on at
// github.com/eshu-hq/eshu/go v0.0.0-20261222012913-410c937a7830
// (coreserve v0.9.27), including all 40 non-test .go files in
// internal/query/iac/ guarded by the whole-package glob check below.
var pinnedCensusSources = map[string]string{
	"internal/query/iac/aws_runtime_drift.go":                        "b206c79f2ae1d84753b87e4fae6c974d6f4cee96137b2de71bbc01c153153edd",
	"internal/query/iac/capabilities.go":                             "d69e9599229f362da0bab78903b0af04903090e7349e70bf6ac553e6b99439a3",
	"internal/query/iac/config_shape_hints.go":                       "d3914b02d9276d2b9809d91d0a1bdd41678b04b6acb5ebeaa4c7851edd72ef58",
	"internal/query/iac/dead_bounds.go":                              "91281c9cd24b9a434a76b44087baaed028037a97282eeb40c4df5e70426044b7",
	"internal/query/iac/dead_content_admission.go":                   "3f4d1bb0ff0f3b1779476292985d96d9af043a1b3085b76fe8fdfccf3c0cb92f",
	"internal/query/iac/doc.go":                                      "dd61654871e7b7f5e7223714ec7f6d7fde3b8b3a79f844a3e24998f5d22841f6",
	"internal/query/iac/drifted_attributes.go":                       "f5f9a62b2a60c212e278d96aa9cbfc47d8e1f2cca574d58b745a406844e99903",
	"internal/query/iac/handler.go":                                  "64817ef7546fee99235da956365b671a6d2076902a128d144259cdc6a27d554e",
	"internal/query/iac/handler_tracing.go":                          "9c93cdd901e3619c388e54fa2e1e9a7b9d3914f4cd9b30ac2f773e9a24d143fe",
	"internal/query/iac/import_mappings.go":                          "a340a834f29385d3ad8d6ee01a5633f230a73cb08ab4afb10b6c673a601be2fe",
	"internal/query/iac/import_plan.go":                              "6b0d922d03d03685edef7c3b3cc07669a55bcb88f8b6eda504b7d03257393e87",
	"internal/query/iac/inventory.go":                                "c21dcc28259ce2a96505f6b3a24e28b5f350a95c517fc262840485269464b03a",
	"internal/query/iac/inventory_extended.go":                       "c61b5b39e609093c11ef6852f9f7fc6eb69ba5d7afec7996c4f943bd34c670db",
	"internal/query/iac/inventory_postgres.go":                       "05e830e422156d0b32e22db9f66b8436beea3f76095ed23578436fd31a58b1f6",
	"internal/query/iac/inventory_summary_extended.go":               "952f7a8dc31f834ecbd3611531c00c96a28c22899c57dc75373868968f10699c",
	"internal/query/iac/management.go":                               "7c61066b82d9344791ecff8ff283174a927569de7c65c0e01bff827bc50eb9ef",
	"internal/query/iac/management_access.go":                        "bb7c99b9181489ba63dd076858874fd38eb85d245096f31a17b39ad98dbb49b3",
	"internal/query/iac/management_safety.go":                        "9a1b550fa9858e8f241c421e0673724dd18af41b3b4aa9c74e403c878ee55fee",
	"internal/query/iac/management_status.go":                        "2b6adfc3c522c17516959746ef2bbeb1644628b36d2d3d26d279dbfd745ed2c7",
	"internal/query/iac/management_surface.go":                       "558a1404f15459236dae58b1b1836cd7ba6d9dd78533c38cba10188208368f80",
	"internal/query/iac/management_transform.go":                     "6efbc58cd06b9a1d58e08d57636a2f6143e4384e2f3b500021136d6bbc6169dd",
	"internal/query/iac/reachability_store.go":                       "56f66079a90515c42b2290aa1a19fefa2349d6d8177011e34745e0a128026fff",
	"internal/query/iac/read_admission.go":                           "02cdc6a095352e552c378fa96ea85a14d7e2874dcb384dccca0e9616670cc7b3",
	"internal/query/iac/replatforming_ownership.go":                  "fcc6d122144994f166e97be6dfc9c03b956fb7082f21d097d0122a3e2878855c",
	"internal/query/iac/replatforming_ownership_handler.go":          "ff199479247d3b81b23be322551f1bce61445569fcda79e81a5b5bf02fb1936d",
	"internal/query/iac/replatforming_plan_compose.go":               "c0e408c909927b1c08098966ff0d4d839399a6aa82878fbcd260f3a81cb5a83a",
	"internal/query/iac/replatforming_plan_contract.go":              "d66b886179c0c546978a6c96191efd0ce883b01a15e7ee54e1d735341137bcce",
	"internal/query/iac/replatforming_plan_contract_validate.go":     "66ea6510b4f6894e5159dee6c73e639b0b4dbceabe42f1235af3bc313dfe9363",
	"internal/query/iac/replatforming_plan_handler.go":               "fa8d7d607d50bdfc1f47b508456047bf8389624846f3578d68416d55c09e943c",
	"internal/query/iac/replatforming_posture.go":                    "d0bd92842130b53d7b1e066e9954541a846513e8a8c119ab76d752a1a96af8e2",
	"internal/query/iac/replatforming_posture_graph.go":              "ead5d09810c21d7e0e3da48cd36463a9e571bd145c83b0a005b037c60281a4e8",
	"internal/query/iac/replatforming_rollups.go":                    "bbba97344f827f6c939f2e921e5c9abab35c4c859d78b7d8d09f29866049b31e",
	"internal/query/iac/replatforming_rollups_handler.go":            "397860ed20f0f0258d4b39cdcf5abb7e6e3985bd18eb0fc60a60a466effdf82a",
	"internal/query/iac/replatforming_selectors_handler.go":          "0f3a19c06efee0b15c8a8dcf27a6b13b11941d0caacb86dd033a0b47a41dc3f2",
	"internal/query/iac/replatforming_source_state.go":               "2a78cd1c31bdd5bf11a3b7d7ec9fe949ec05380100e9c712ab268e2554bd4517",
	"internal/query/iac/replatforming_waves.go":                      "350c15d830772655c9a1c29b376037148937f272565fd2a53aa08514f9f907a5",
	"internal/query/iac/resources.go":                                "027cbd1971186225777d319751730aa5f441de988ed31bea031d2c84b279a7a3",
	"internal/query/iac/resources_metrics.go":                        "e9cf5634a781f7219489cbfed1b1071689988dc9a4ccabeb9aacc8c645eb1f4c",
	"internal/query/iac/resources_scope.go":                          "7e0f0b180b7247306cff4291c5c76e1811bf4a0a803faecf98de41bece76137c",
	"internal/query/iac/search_admission.go":                         "2b7ca06b58ba515067a4bc62cf6b6b11dd0c4a5230583b87a674418319235524",
	"internal/storage/postgres/aws_cloud_runtime_drift_selectors.go": "13d225c19f5c510ed525ef429d49742d8f5b4fd319c9fcbfe6c0d45635c2b8f3",
	"internal/storage/postgres/aws_cloud_runtime_drift_findings.go":  "ab4dc370e8ca3adc500876c1da1314e8a335505e8de34780f69a8cb97c0a7ef7",
	"internal/storage/postgres/instrumented.go":                      "430ea6b32c3b0424931255f5213c52e97b8e848b6ba7e29b420e6a58811a6fa5",
	"internal/storage/postgres/adapters.go":                          "fc02d43b41c8442b97f19faacae0d96ad7d4adb4028dfbf03b1522d8711ab4b6",
	"internal/storage/postgres/array/array.go":                       "c74392211d8867ed4e9869f9e71119bb2caf2e2b7c0a8e1cfc3aaf876fba6214",
	"internal/query/serve_router.go":                                 "35f56446b70861f9f02502dd76d579db4198bb60dc26493b8a8484a8966b8d31",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":  "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/003_fact_records.sql":      "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
}

var legDispatchSources = []string{
	"internal/query/iac/replatforming_selectors_handler.go",
	"internal/query/iac/replatforming_ownership_handler.go",
	"internal/query/iac/replatforming_plan_handler.go",
	"internal/query/iac/replatforming_rollups_handler.go",
	"internal/query/iac/management.go",
	"internal/query/serve_router.go",
	"internal/storage/postgres/aws_cloud_runtime_drift_selectors.go",
	"internal/storage/postgres/aws_cloud_runtime_drift_findings.go",
	"internal/storage/postgres/instrumented.go",
	"internal/storage/postgres/adapters.go",
	"internal/storage/postgres/array/array.go",
}

const (
	pinnedParentVersion    = "v0.0.0-20261222012913-410c937a7830"
	pinnedCoreserveVersion = "v0.9.27"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 48 {
		t.Errorf("pinnedCensusSources has %d files, want 48 (40 internal/query/iac + 8 storage/router/migrations)", len(pinnedCensusSources))
	}
	for _, rel := range legDispatchSources {
		if _, ok := pinnedCensusSources[rel]; !ok {
			t.Errorf("%s is a leg-dispatch source but has no digest pin", rel)
		}
	}
}

func TestPinnedCensusSource(t *testing.T) {
	t.Parallel()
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

	iacFiles, err := filepath.Glob(filepath.Join(dir, "internal", "query", "iac", "*.go"))
	if err != nil {
		t.Fatalf("glob internal/query/iac: %v", err)
	}
	iacNonTest := 0
	for _, abs := range iacFiles {
		base := filepath.Base(abs)
		if strings.HasSuffix(base, "_test.go") {
			continue
		}
		iacNonTest++
		rel := "internal/query/iac/" + base
		if _, ok := pinnedCensusSources[rel]; !ok {
			t.Errorf("unpinned internal/query/iac source %s at %s: audit and pin its digest", rel, version)
		}
	}
	if iacNonTest != 40 {
		t.Errorf("internal/query/iac non-test .go file count = %d, want 40", iacNonTest)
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

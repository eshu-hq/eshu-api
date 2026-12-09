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
// github.com/eshu-hq/eshu/go v0.0.0-20261208233242-9759df51a618
// (coreserve v0.9.13), including all 38 non-test .go files in
// internal/query/iac/ guarded by the whole-package glob check below.
var pinnedCensusSources = map[string]string{
	"internal/query/iac/aws_runtime_drift.go":                        "fe71e5b574889aa3f98ffd6e76f004ff2d5d2d5e11a275e2b49d3bcee74baede",
	"internal/query/iac/capabilities.go":                             "d69e9599229f362da0bab78903b0af04903090e7349e70bf6ac553e6b99439a3",
	"internal/query/iac/config_shape_hints.go":                       "d3914b02d9276d2b9809d91d0a1bdd41678b04b6acb5ebeaa4c7851edd72ef58",
	"internal/query/iac/dead_bounds.go":                              "4e90e630db7a9e904ffaf3cc1a196e693e06604bb55e676b24c89cc16b027ca7",
	"internal/query/iac/dead_content_admission.go":                   "3f4d1bb0ff0f3b1779476292985d96d9af043a1b3085b76fe8fdfccf3c0cb92f",
	"internal/query/iac/doc.go":                                      "db773a2b7d63f93b04a032e906463496a50b9d881fde1e5b24d2617d751184f5",
	"internal/query/iac/drifted_attributes.go":                       "f5f9a62b2a60c212e278d96aa9cbfc47d8e1f2cca574d58b745a406844e99903",
	"internal/query/iac/handler.go":                                  "17d61598694b54c000563084be84dbaa0c9cd5c522d60a7dd94837b25452f0b9",
	"internal/query/iac/handler_tracing.go":                          "9c93cdd901e3619c388e54fa2e1e9a7b9d3914f4cd9b30ac2f773e9a24d143fe",
	"internal/query/iac/import_mappings.go":                          "a340a834f29385d3ad8d6ee01a5633f230a73cb08ab4afb10b6c673a601be2fe",
	"internal/query/iac/import_plan.go":                              "2d7a4a4796085488d339aebfe89211028d691af25b6442e022f9955713da528e",
	"internal/query/iac/inventory.go":                                "c21dcc28259ce2a96505f6b3a24e28b5f350a95c517fc262840485269464b03a",
	"internal/query/iac/inventory_extended.go":                       "61b88ade5e63caa97855532de5aa2818141708784f1a8978497d8145ffe468c6",
	"internal/query/iac/inventory_postgres.go":                       "05e830e422156d0b32e22db9f66b8436beea3f76095ed23578436fd31a58b1f6",
	"internal/query/iac/inventory_summary_extended.go":               "fec5f64eb86f22bc0cce2840c4d7c1ad93c583a2fcb665fef529570bd9d8ad46",
	"internal/query/iac/management.go":                               "bf56ea39ee73c4d34ebac5817ef7575e950ddd473f4ee1fe802f0478fa67c186",
	"internal/query/iac/management_access.go":                        "bb7c99b9181489ba63dd076858874fd38eb85d245096f31a17b39ad98dbb49b3",
	"internal/query/iac/management_safety.go":                        "9a1b550fa9858e8f241c421e0673724dd18af41b3b4aa9c74e403c878ee55fee",
	"internal/query/iac/management_status.go":                        "2b6adfc3c522c17516959746ef2bbeb1644628b36d2d3d26d279dbfd745ed2c7",
	"internal/query/iac/management_surface.go":                       "99fdbe9c48172426f94d0a05e8f791e76e562a653d37a2fdaa33c3ed1744d6ad",
	"internal/query/iac/management_transform.go":                     "6efbc58cd06b9a1d58e08d57636a2f6143e4384e2f3b500021136d6bbc6169dd",
	"internal/query/iac/reachability_store.go":                       "56f66079a90515c42b2290aa1a19fefa2349d6d8177011e34745e0a128026fff",
	"internal/query/iac/read_admission.go":                           "02cdc6a095352e552c378fa96ea85a14d7e2874dcb384dccca0e9616670cc7b3",
	"internal/query/iac/replatforming_ownership.go":                  "fcc6d122144994f166e97be6dfc9c03b956fb7082f21d097d0122a3e2878855c",
	"internal/query/iac/replatforming_ownership_handler.go":          "5bdeebfa3da0b0691ac12f418d5c003b69d850bcfbf6091badfff578c263a690",
	"internal/query/iac/replatforming_plan_compose.go":               "c0e408c909927b1c08098966ff0d4d839399a6aa82878fbcd260f3a81cb5a83a",
	"internal/query/iac/replatforming_plan_contract.go":              "d66b886179c0c546978a6c96191efd0ce883b01a15e7ee54e1d735341137bcce",
	"internal/query/iac/replatforming_plan_contract_validate.go":     "66ea6510b4f6894e5159dee6c73e639b0b4dbceabe42f1235af3bc313dfe9363",
	"internal/query/iac/replatforming_plan_handler.go":               "7780860aad362f60f499d684dd1defbe80150be367894c84f727dad184b4db6d",
	"internal/query/iac/replatforming_rollups.go":                    "bbba97344f827f6c939f2e921e5c9abab35c4c859d78b7d8d09f29866049b31e",
	"internal/query/iac/replatforming_rollups_handler.go":            "18efd7dc4c13da2a36005d3084d94545136914db49a9facc6e4ce7680568306a",
	"internal/query/iac/replatforming_selectors_handler.go":          "34488b512ece7cd96c3e561aafea0cded84c78b3670d15b8d8d262ae7d560b92",
	"internal/query/iac/replatforming_source_state.go":               "2a78cd1c31bdd5bf11a3b7d7ec9fe949ec05380100e9c712ab268e2554bd4517",
	"internal/query/iac/replatforming_waves.go":                      "350c15d830772655c9a1c29b376037148937f272565fd2a53aa08514f9f907a5",
	"internal/query/iac/resources.go":                                "ec6c2349066ac745e8ff8751f997ee2851fb71ef2beb8da8071ca4143e0fa669",
	"internal/query/iac/resources_metrics.go":                        "e9cf5634a781f7219489cbfed1b1071689988dc9a4ccabeb9aacc8c645eb1f4c",
	"internal/query/iac/resources_scope.go":                          "2c3db530f44200894658eb4aa734898ff808973d0fd282184d0355d008d37fda",
	"internal/query/iac/search_admission.go":                         "2b7ca06b58ba515067a4bc62cf6b6b11dd0c4a5230583b87a674418319235524",
	"internal/storage/postgres/aws_cloud_runtime_drift_selectors.go": "80bbdb07a94030680415826545b3a79c94be479d4e9b6c801cf7eb229100d3cc",
	"internal/storage/postgres/aws_cloud_runtime_drift_findings.go":  "ab4dc370e8ca3adc500876c1da1314e8a335505e8de34780f69a8cb97c0a7ef7",
	"internal/storage/postgres/instrumented.go":                      "430ea6b32c3b0424931255f5213c52e97b8e848b6ba7e29b420e6a58811a6fa5",
	"internal/storage/postgres/adapters.go":                          "fc02d43b41c8442b97f19faacae0d96ad7d4adb4028dfbf03b1522d8711ab4b6",
	"internal/storage/postgres/array/array.go":                       "c74392211d8867ed4e9869f9e71119bb2caf2e2b7c0a8e1cfc3aaf876fba6214",
	"internal/query/serve_router.go":                                 "522c9204cf7545208dd0e5eca5e9967f1afc06e15f9d7aa544e591e86243670a",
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
	pinnedParentVersion    = "v0.0.0-20261208233242-9759df51a618"
	pinnedCoreserveVersion = "v0.9.13"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 46 {
		t.Errorf("pinnedCensusSources has %d files, want 46 (38 internal/query/iac + 8 storage/router/migrations)", len(pinnedCensusSources))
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
	if iacNonTest != 38 {
		t.Errorf("internal/query/iac non-test .go file count = %d, want 38", iacNonTest)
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

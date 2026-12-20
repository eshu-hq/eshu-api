// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cicdread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, every core file the Grants
// census and the CI/CD run-correlations (#199, #200, #201) execution
// paths rest on at the linked parent module
// (github.com/eshu-hq/eshu/go v0.0.0-20261220140249-2d6bff996b37,
// coreserve v0.9.24 — both versions asserted in TestPinnedCensusSource):
// all 14 non-test sources in internal/query/cicd/, the 7 router/reader/
// artifact statement files, the 4 repositoryartifacts loader files, the 4
// selector/querycontract files, and the 6 Postgres migrations defining
// collector_instances, content_files, fact_records, ingestion_scopes,
// scope_generations, and the migration 497 cicd_runs_current and
// cicd_deployments_current read models (GET /api/v0/ci-cd/runs and
// GET /api/v0/ci-cd/deployments).
var pinnedCensusSources = map[string]string{
	"internal/query/cicd/capability.go":                                          "740b447f418c017b0f72b5df35784970e1978f4f8d56004c0cbc4b6fe74d9b91",
	"internal/query/cicd/collector_readiness.go":                                 "b1edaffc8d9579588303a841afec2f558fc60dc0d55ce7782eb4bd203aed45c2",
	"internal/query/cicd/deployment_coverage.go":                                 "6bc9127e64bfb95a38eb15de907b53fef72ee3a323f4d6d481cbe3679e5db0b6",
	"internal/query/cicd/doc.go":                                                 "c0512aee22ccc2f1d9e6060b0b0aee50bd15c32cdb73b43116420026eee66ff8",
	"internal/query/cicd/evidence_summary.go":                                    "64c60c983ce2ce3834f744e5e229d0f8bfa1d0dc4c368d3159d539088188b703",
	"internal/query/cicd/handler.go":                                             "a4cb8f5accfe00fde77e94b27eadf50e2565b9a59898682f8a4bd54e91c9633c",
	"internal/query/cicd/handler_tracing.go":                                     "49048e173a98cfc3b2c43368b456467f5e22f35c0b70dcaca4b3700f53906cbc",
	"internal/query/cicd/read_admission.go":                                      "e7286c6d23d5871084a55a5039df0597f3d5df5ee5e1435edde11d286b14da33",
	"internal/query/cicd/run_correlation_aggregates.go":                          "dbaee88810ba136f1454871273d7aef254f40f5fb8abedd42efc9f34d33763f6",
	"internal/query/cicd/run_correlation_aggregates_handler.go":                  "0486f530445383366c1dca3b781046775f57cbf4aed06024eecc8276022d2f6c",
	"internal/query/cicd/run_correlations.go":                                    "7074de6d69a9bef0d7881252817330d11224670fb510de94d8e793896b785c2a",
	"internal/query/serve.go":                                                    "5886a97e8a98bba0622f455cdcd547cefe3277d4bc7924031020082953f66c23",
	"internal/query/serve_router.go":                                             "35f56446b70861f9f02502dd76d579db4198bb60dc26493b8a8484a8966b8d31",
	"internal/query/collector_list_readiness_postgres.go":                        "00ba666deed7d5a542bfdf53c4114f61708664d82400ab401204d9f607c091ae",
	"internal/query/content_reader.go":                                           "598b571bc1a060808203ce77e9607d0e6e0207b5aa34855dd5f324a6d139a89f",
	"internal/query/content_reader_language.go":                                  "91b12b9a5e9e5b4be09909704a55a5a8d3a71d350adb67b66dc6ea839c9fd690",
	"internal/query/content_reader_repository_catalog.go":                        "ff9a073c7275e287e7ddeebd0b70aa6e6e3ff42544e706df1f495a1f4300446e",
	"internal/content/artifacts/statements.go":                                   "2b64a3c43e4e19fb4663ac593bec2ca8d23fd2d8fde534106fa25f7322371762",
	"internal/query/repositoryartifacts/cicd_evidence.go":                        "f3ad69fb6ff571efe8ba96e1fdd06b335ccab48f3595ccb725cd8cebb03afd14",
	"internal/query/repositoryartifacts/repository_artifact_hydration.go":        "c1154c30831efc1c68695eb90653e8f7587a04b159484d4abc4b25584658e2f6",
	"internal/query/repositoryartifacts/repository_workflow_artifacts_loader.go": "251bd1f7785dca0bad3c2c94e84a46347e7dff843cadc598a29823091108cc8e",
	"internal/query/repositoryartifacts/workflow_evidence.go":                    "136340475e0a73381d420b0124a5a8b2dfa0fa540e9b9c0559a1383b0b9ed926",
	"internal/query/selector/selector.go":                                        "e4030c13af1294670a1502bf9efe91d7ff2f7821fd094fde50188a5272d29371",
	"internal/query/querycontract/cicd_run_correlations.go":                      "8683af098fd2599461ea161674a82e9d77a7f4f7db8310c4d45e914a8e5dffc3",
	"internal/query/querycontract/collector_readiness.go":                        "3c370e247b9b47578287b23e16fddf712ad864a50196d64a0975bf5a85297cf5",
	"internal/query/querycontract/repository_authz_context.go":                   "ab9716e1ff47db74d7a6584f736dac102bbd09763972ce0ac3d5fabedcc04354",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":              "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":             "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                  "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/004_content_store.sql":                 "236862da7ff45760fad77bd97d7bb82d323f0f3509e52032def81da77476b1cc",
	"internal/storage/postgres/migrations/015_workflow_coordinator_state.sql":    "5037e9419c854f9e78d7e29d7cfc30d56b8f00996ae16843cdd43c8be9eb2a01",
	"internal/query/cicd/runs_handler.go":                                        "9af8863530ad436429aba866ae5a9ebd97556cef7cc5f18b1eab31ac9c5d7de5",
	"internal/query/cicd/runs_sql.go":                                            "f36d76f7dbcd4305ba4c762e15f924cf9a3d8c38704746f49bdf0d6506b3aa46",
	"internal/query/cicd/runs_types.go":                                          "dd912997f624a7a5630f42011dede430783660673d5f2595f072a354f688cd7f",
	"internal/storage/postgres/migrations/497_supply_chain_read_models.sql":      "2bafb9aa97a06dc282950b37974b8158b342fda488c9243967e730851d7dee5f",
}

const (
	pinnedParentVersion    = "v0.0.0-20261220140249-2d6bff996b37"
	pinnedCoreserveVersion = "v0.9.24"
)

func TestPinnedCensusSource(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 35 {
		t.Fatalf("pinnedCensusSources has %d files, want 35", len(pinnedCensusSources))
	}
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
			t.Errorf("%s at %s = %s, pinned %s: re-census grants.go against the new source", rel, version, got, want)
		}
	}
}

func TestPinnedCensusCoversHandlerPackage(t *testing.T) {
	t.Parallel()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	dir := strings.TrimSpace(string(out))
	const pkg = "internal/query/cicd"
	files, err := filepath.Glob(filepath.Join(dir, filepath.FromSlash(pkg), "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("list %s: %v (%d files)", pkg, err, len(files))
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		rel := pkg + "/" + filepath.Base(f)
		if _, ok := pinnedCensusSources[rel]; !ok {
			t.Errorf("%s has no digest pin: re-census grants.go", rel)
		}
	}
}

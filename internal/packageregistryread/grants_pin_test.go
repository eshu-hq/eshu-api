// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package packageregistryread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, the 36 core files the Grants
// census rests on (one map entry per file) at the linked parent
// module (github.com/eshu-hq/eshu/go
// v0.0.0-20261214190529-527a1f832f68, coreserve v0.9.22 — both
// versions asserted in TestPinnedCensusSource): every non-test
// source of the package registry family
// (internal/query/package/registry — the correlation and
// vulnerability-hint stores whose SQL the Grants rows come from, the
// collector-readiness
// consumer, and the handler, admission, and scoping files that
// decide which store legs a route runs), the collector-list
// readiness query over collector_instances, the serve wiring that
// builds the package registry handler and its Content store from
// CoreServeDeps.DB (serve_router.go), the repository selector the
// correlations route resolves through (selector/selector.go, the
// Content store constructor content_reader.go, the catalog SQL
// content_reader_repository_catalog.go, and the access filter that
// makes the shared key all-scopes, querycontract/repository_authz.go
// and repository_authz_context.go — added by the #248 leaf), and the
// four migrations defining the censused tables. coreserve exports no
// package-registry-read manifest, so the dest manifest rests on
// having read exactly this code; any edit to a pinned file, a
// comment included, needs a reviewed re-census of grants.go and a
// re-pin of this file. Alongside this static pin, live least-privilege
// proofs run in CI via TestPackageRegistryReadProbeLive (live-postgres)
// and TestPackageRegistryCombinedLive (live-impact).
var pinnedCensusSources = map[string]string{
	"internal/query/package/registry/aggregates.go":                                   "35ffea063279844b3dcfd6acaafed463729c74cc9a9efb8e1d310cc572443262",
	"internal/query/package/registry/aggregates_handler.go":                           "5630679b60bee6e33ef017c5457e1c895c7e1f2332619a1be0abd275382f3d2d",
	"internal/query/package/registry/collector_readiness.go":                          "33fd9a93e7a4504cd16c4c245ee7e8cc748370710f315e6a8dde71162ce4c165",
	"internal/query/package/registry/correlation_deref.go":                            "2be2057f4383f47ca858fb8c900e194ee08a06276a1882fa19510ef87a3662e7",
	"internal/query/package/registry/correlation_handler.go":                          "0f3271c01c17c1cfd6a8c8c6be869372b2a8da45538bc617c49a240307dc7033",
	"internal/query/package/registry/correlation_page.go":                             "9e3a91acd487e58a6022be87326f3ef72aa52f7dfe5e942ac206d5272b3cfe17",
	"internal/query/package/registry/correlations.go":                                 "76c83cf3bfdb9efa55ffac39d2d573feed5c19ab81d4cf45dd78bac6b578f793",
	"internal/query/package/registry/cursors.go":                                      "615812b2bd18702e5ac584c60dd43a3688031dbd0e404be093187ad350ffb671",
	"internal/query/package/registry/cypher.go":                                       "0a84474e1bee61513a90a95dcfb594c9159420f7400af38e4870eb43bfd6b574",
	"internal/query/package/registry/dependencies_handler.go":                         "37c0c92ec7b18040929c696dca101cb0e891c93930e427a89d4bb18fc44f8d6e",
	"internal/query/package/registry/dependency_chains.go":                            "47bbf2330f364bea77ab9d913591c3e4628d3b24a5f5f9734c79c55e47dbf37b",
	"internal/query/package/registry/dependency_chains_handler.go":                    "bb0261daebf6dfb49ec1506032a9a44ab04b37a78e7a12a2122ec93c1e5db001",
	"internal/query/package/registry/doc.go":                                          "7f4952c11f0824b3c375587a7b525f214f2d8d45c6c1f253232d9a2c5e4c565d",
	"internal/query/package/registry/factschema_decode_package_correlations.go":       "924bdef5a38e294a073bcb56e2b17afacfd35c9864ae0473a1179b2e16cb9765",
	"internal/query/package/registry/factschema_decode_package_vulnerability_hint.go": "40b6f46a1b00ed62f2a7a7680efaf469c4ec166b82b3d2f606ca6af22e8baa6b",
	"internal/query/package/registry/handler.go":                                      "567f36784d48fce9ef46f69c7572a80906a820adedf5d80ad3a67de4b637d30a",
	"internal/query/package/registry/handler_tracing.go":                              "0c0d192cdf9fb1ac6488eafbc7848d1525e641135159ecb88d26e70de844e607",
	"internal/query/package/registry/identity.go":                                     "3dd1aa7a0b61fe797da43b2a75f40af1b40c7000869f89cc5274ce1eee49b778",
	"internal/query/package/registry/read_admission.go":                               "40bdfa2575d821b76cc4507238a3a2d73bf7729f9af941257e1b5a36c517813c",
	"internal/query/package/registry/scoped_access.go":                                "ffeb31237f306dc72a74fd3897502485195cf733a71aabf0ae00caba482eb32d",
	"internal/query/package/registry/scoped_gates.go":                                 "bb260115de43645a1c907ba6c2cf081fe87aaad3a762be4b73b8461bde852159",
	"internal/query/package/registry/version_counts.go":                               "a544471f00dd5a10237151ed8d212b50c1a17deff1d94a1ac567c18ee54adfa9",
	"internal/query/package/registry/vulnerability_hints.go":                          "d8bb98ad9ec056ef15688034c7e4d10914f0185c4ad70bc8fc2d2d730a812338",
	"internal/query/package/registry/vulnerability_hints_store.go":                    "f4414c3dfcc84d9b315a097ee693521b3db713753abb50d0eb5d589e6aeffd81",
	"internal/query/collector_list_readiness.go":                                      "73e8f80fe8e638da64f26bd305af76fa9d57b460c5e0ffeb56abe621e47968d7",
	"internal/query/collector_list_readiness_postgres.go":                             "00ba666deed7d5a542bfdf53c4114f61708664d82400ab401204d9f607c091ae",
	"internal/query/serve_router.go":                                                  "3d32cebe7966fc1a7718306681e6bbef42cf806642fd201a0ff313a7c1e50ca3",
	"internal/query/content_reader.go":                                                "598b571bc1a060808203ce77e9607d0e6e0207b5aa34855dd5f324a6d139a89f",
	"internal/query/content_reader_repository_catalog.go":                             "fb0e26b878a95f247b8574344b5d8bb7f0558d58b63942bb268054161a67ac4e",
	"internal/query/selector/selector.go":                                             "e4030c13af1294670a1502bf9efe91d7ff2f7821fd094fde50188a5272d29371",
	"internal/query/querycontract/repository_authz.go":                                "550c587af0bd797bc10f995b8c4e06a43475c20e11c1fb4ba066697a93d0e338",
	"internal/query/querycontract/repository_authz_context.go":                        "ab9716e1ff47db74d7a6584f736dac102bbd09763972ce0ac3d5fabedcc04354",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                   "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":                  "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                       "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/015_workflow_coordinator_state.sql":         "5037e9419c854f9e78d7e29d7cfc30d56b8f00996ae16843cdd43c8be9eb2a01",
}

// legDispatchSources is the subset of pinnedCensusSources that
// decides WHICH Postgres legs run, as opposed to the SQL those legs
// execute: the handlers that fan out to the correlation and
// collector-readiness stores, the read-admission and scoping files,
// the serve wiring, the selector that picks the catalog or graph
// leg, and the access filter that decides the shared key is
// all-scopes. A dispatch edit can route a handler to an uncensused
// store method without touching the censused SQL file, so these
// files are pinned too. What this proves is exactly
// byte identity of the dispatch code against the censused parent;
// completeness against a live role is additionally verified in CI by
// TestPackageRegistryReadProbeLive and TestPackageRegistryCombinedLive.
var legDispatchSources = []string{
	"internal/query/package/registry/handler.go",
	"internal/query/package/registry/read_admission.go",
	"internal/query/package/registry/scoped_access.go",
	"internal/query/package/registry/scoped_gates.go",
	"internal/query/package/registry/collector_readiness.go",
	"internal/query/package/registry/aggregates_handler.go",
	"internal/query/package/registry/correlation_handler.go",
	"internal/query/package/registry/dependencies_handler.go",
	"internal/query/package/registry/dependency_chains_handler.go",
	"internal/query/package/registry/vulnerability_hints.go",
	"internal/query/serve_router.go",
	"internal/query/selector/selector.go",
	"internal/query/querycontract/repository_authz_context.go",
}

// pinnedParentVersion and pinnedCoreserveVersion are the module
// versions the census was taken against. The digest loop alone
// cannot distinguish "same bytes at a new pin" from "the censused
// pin"; the version assertions make every bump fail here by name,
// so re-pinning is always a reviewed census act.
const (
	pinnedParentVersion    = "v0.0.0-20261214190529-527a1f832f68"
	pinnedCoreserveVersion = "v0.9.22"
)

// TestPinnedDispatchSourcesPresent pins that every leg-dispatch
// file named above is actually in the digest map
// TestPinnedCensusSource judges. A file listed here but missing
// from the map would make the dispatch claim in doc.go false
// while every digest still passed.
func TestPinnedDispatchSourcesPresent(t *testing.T) {
	if len(pinnedCensusSources) != 36 {
		t.Errorf("pinnedCensusSources has %d files, the census names 36", len(pinnedCensusSources))
	}
	for _, rel := range legDispatchSources {
		if _, ok := pinnedCensusSources[rel]; !ok {
			t.Errorf("%s is a leg-dispatch source but has no digest pin", rel)
		}
	}
}

// TestPinnedCensusSource fails when the linked core module's
// package registry SQL differs from the source the grant census was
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

// TestPinnedCensusCoversTheFamilyPackage pins that every non-test Go
// file of the package registry family has a digest: a new file core
// adds there (the #12729 vulnerability-hint store was one) could
// reach an uncensused Postgres leg without touching any pinned file.
func TestPinnedCensusCoversTheFamilyPackage(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	const pkg = "internal/query/package/registry"
	files, err := filepath.Glob(filepath.Join(strings.TrimSpace(string(out)), filepath.FromSlash(pkg), "*.go"))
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

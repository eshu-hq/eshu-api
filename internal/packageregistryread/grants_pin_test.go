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

// pinnedCensusSources pins, by sha256, the 32 core files the Grants
// census rests on (one map entry per file) at the linked parent
// module (github.com/eshu-hq/eshu/go
// v0.0.0-20261203190035-6c4ebd579a0a, coreserve v0.8.1 — both
// versions asserted in TestPinnedCensusSource): every non-test
// source of the package registry family
// (internal/query/package/registry — the correlation store whose
// SQL the Grants rows come from, the collector-readiness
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
// re-pin of this file. A live lane serving each PG-legged route as a
// role holding only Grants would be a second guard, but it is
// outstanding (see "Deferred live proof" in the package-registry
// census), so until it exists this pin is the only guard.
var pinnedCensusSources = map[string]string{
	"internal/query/package/registry/aggregates.go":                             "35ffea063279844b3dcfd6acaafed463729c74cc9a9efb8e1d310cc572443262",
	"internal/query/package/registry/aggregates_handler.go":                     "9086e0ab5000adbce05b1d6c29bb726eb721b589b61e7986103a07815c82da5f",
	"internal/query/package/registry/collector_readiness.go":                    "33fd9a93e7a4504cd16c4c245ee7e8cc748370710f315e6a8dde71162ce4c165",
	"internal/query/package/registry/correlation_deref.go":                      "2be2057f4383f47ca858fb8c900e194ee08a06276a1882fa19510ef87a3662e7",
	"internal/query/package/registry/correlation_handler.go":                    "73c4e169e49cdd7faec8878a8968816df27f1f3088fc757b8bf14245b97c8155",
	"internal/query/package/registry/correlation_page.go":                       "9e3a91acd487e58a6022be87326f3ef72aa52f7dfe5e942ac206d5272b3cfe17",
	"internal/query/package/registry/correlations.go":                           "76c83cf3bfdb9efa55ffac39d2d573feed5c19ab81d4cf45dd78bac6b578f793",
	"internal/query/package/registry/cypher.go":                                 "ca596c68e6aa7681a6fb08b33c4c9004b42a9c43a83b0ae39ea5f99d8918712d",
	"internal/query/package/registry/dependencies_handler.go":                   "98f66d5baf42719306b6bb61c0a20ead6b4ebbaf5fde1b571778954c5d2f629b",
	"internal/query/package/registry/dependency_chains.go":                      "47bbf2330f364bea77ab9d913591c3e4628d3b24a5f5f9734c79c55e47dbf37b",
	"internal/query/package/registry/dependency_chains_handler.go":              "2c4cf754e5bf53146b209fe64ce21d5df6ab59d8c0c1cf666fb4c1c918c8d74b",
	"internal/query/package/registry/doc.go":                                    "d5f5e7f828df0141ce9310b446fe7dd3cad46ad8ad340416589ab1e159035f15",
	"internal/query/package/registry/factschema_decode_package_correlations.go": "924bdef5a38e294a073bcb56e2b17afacfd35c9864ae0473a1179b2e16cb9765",
	"internal/query/package/registry/handler.go":                                "d2c2dee1640424dd73155964d714c957c88659762219f6d59c38abc6e374bedc",
	"internal/query/package/registry/handler_tracing.go":                        "87c70cc0e364486589ec82ee18ba235598389b91cbcd6ffbb079522ed31c903f",
	"internal/query/package/registry/identity.go":                               "3dd1aa7a0b61fe797da43b2a75f40af1b40c7000869f89cc5274ce1eee49b778",
	"internal/query/package/registry/read_admission.go":                         "40bdfa2575d821b76cc4507238a3a2d73bf7729f9af941257e1b5a36c517813c",
	"internal/query/package/registry/scoped_access.go":                          "79cde72d6d014a496d8781bbddd36f85cb0658b25b5bc9c09d796784e3c02e38",
	"internal/query/package/registry/scoped_gates.go":                           "10a30e8b13957bb7d5dab3620ce46a4c603bf550f5c87f159d0c521180d0e109",
	"internal/query/package/registry/version_counts.go":                         "a544471f00dd5a10237151ed8d212b50c1a17deff1d94a1ac567c18ee54adfa9",
	"internal/query/collector_list_readiness.go":                                "73e8f80fe8e638da64f26bd305af76fa9d57b460c5e0ffeb56abe621e47968d7",
	"internal/query/collector_list_readiness_postgres.go":                       "00ba666deed7d5a542bfdf53c4114f61708664d82400ab401204d9f607c091ae",
	"internal/query/serve_router.go":                                            "fbeac7dcfe65edddc9a35e5f7c61e1f6a56aeb3df3abafd1094b941769b2147c",
	"internal/query/content_reader.go":                                          "ba470147f8ba3a15e2470afebfc998bc1dfc3ccb907f7f9d648c876dd8e67d87",
	"internal/query/content_reader_repository_catalog.go":                       "062ac9473ac4722390ea660761e277afcae40e334f5ddb011f943e56fa4b0dfb",
	"internal/query/selector/selector.go":                                       "1eafe7331d9095a9300ab3c9c7db9bd7248d4f8c1c6435c811b8add8ce66d7e3",
	"internal/query/querycontract/repository_authz.go":                          "550c587af0bd797bc10f995b8c4e06a43475c20e11c1fb4ba066697a93d0e338",
	"internal/query/querycontract/repository_authz_context.go":                  "ab9716e1ff47db74d7a6584f736dac102bbd09763972ce0ac3d5fabedcc04354",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":             "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":            "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                 "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/015_workflow_coordinator_state.sql":   "5037e9419c854f9e78d7e29d7cfc30d56b8f00996ae16843cdd43c8be9eb2a01",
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
// completeness against a live role is the deferred live proof in the
// package-registry census, which this pin does not substitute for.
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
	pinnedParentVersion    = "v0.0.0-20261203190035-6c4ebd579a0a"
	pinnedCoreserveVersion = "v0.8.1-0.20261204135651-89da78a4ad0a"
)

// TestPinnedDispatchSourcesPresent pins that every leg-dispatch
// file named above is actually in the digest map
// TestPinnedCensusSource judges. A file listed here but missing
// from the map would make the dispatch claim in doc.go false
// while every digest still passed.
func TestPinnedDispatchSourcesPresent(t *testing.T) {
	if len(pinnedCensusSources) != 32 {
		t.Errorf("pinnedCensusSources has %d files, the census names 32", len(pinnedCensusSources))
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

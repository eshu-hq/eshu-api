// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package contentread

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
// and the lane's execution rest on, at the linked parent module
// (github.com/eshu-hq/eshu/go v0.0.0-20261214190529-527a1f832f68,
// coreserve v0.9.22 — both versions asserted in TestPinnedCensusSource):
// the serve wiring that builds the content reader and ContentHandler
// from CoreServeDeps.DB (serve_router.go); every non-test file of the
// content handler package, which decides which store method each of
// the seven routes runs (internal/query/contentread); the ContentReader
// legs those methods reach (file, entity, scoped search pages and
// snippets, dockerfile-installs, php-config, and the repository
// selector catalog); the shared file statement
// (internal/content/artifacts/statements.go); every non-test file of
// the unscoped search walk (internal/query/search/unscoped), which runs
// the readiness functions; and the migrations defining the tables and
// the three readiness functions (001, 004, 057, 135, 176).
//
// The handler's SearchFileContentAnyRepo and SearchEntityContentAnyRepo
// fallbacks (content_reader_names.go) are not pinned: serve_router.go
// passes the concrete *ContentReader, which implements both unscoped
// searchers, so the handler always takes the unscoped seam and the
// fallbacks never run on this mux (pinned through serve_router.go and
// contentread/unscoped_search.go above).
//
// coreserve exports no content-read manifest, so the dest manifest
// rests on having read exactly this code; any edit to a pinned file, a
// comment included, needs a reviewed re-census of grants.go and a
// re-pin of this file. The live proof (TestContentReaderLive,
// cmd/eshu-api) is the second guard: a role built from exactly Grants
// probes compatible, and each withheld column or function fails.
var pinnedCensusSources = map[string]string{
	"internal/content/artifacts/statements.go":                                                      "2b64a3c43e4e19fb4663ac593bec2ca8d23fd2d8fde534106fa25f7322371762",
	"internal/query/content_reader.go":                                                              "598b571bc1a060808203ce77e9607d0e6e0207b5aa34855dd5f324a6d139a89f",
	"internal/query/content_reader_dockerfile_install.go":                                           "10a1c8d561fb03b1c380ffaee748475ac1d42129b84de91ced0ecd58f0fbeeec",
	"internal/query/content_reader_entity.go":                                                       "c244c9eae69b72e661b0dd272f6ea91ab7ce6da330d90f2f9922067eef4de102",
	"internal/query/content_reader_entity_search.go":                                                "93ae1d605080a13b7e617f2ee070ee81a20c83d0b73feaf471debe4ef71a5c17",
	"internal/query/content_reader_entity_search_page.go":                                           "38b604c8b04a9b207f0d22414e62c97ba113eadd073ebf02735f40f36ae9774c",
	"internal/query/content_reader_php_config.go":                                                   "94d8a536bcae0bacde58daf6a68c5fcbb6ba6f1c2655264cb4e4d0cafb8e9b63",
	"internal/query/content_reader_repository_catalog.go":                                           "fb0e26b878a95f247b8574344b5d8bb7f0558d58b63942bb268054161a67ac4e",
	"internal/query/content_reader_search_page.go":                                                  "fa2466ceb3bada28ddcad403a84683ef4fc12390f71df1b10c03aaf93f78617b",
	"internal/query/content_reader_search_snippets.go":                                              "1eb263096b5047bb10b7e51eab0d5495ba71e16a56f321d631f3afb844017312",
	"internal/query/contentread/content_entity_authz.go":                                            "7968deb4808b178004d1c5de6b109ca50241f081a3c04c08a5a5ec7a967e1257",
	"internal/query/contentread/content_handler.go":                                                 "b882efa63c6149772a61151dde53d5eb4051413d50da708699f87d91edde7931",
	"internal/query/contentread/content_handler_rerank.go":                                          "a0725b16247589d784f3c09259e1ec301b470b66bf47633245cc1532fe857911",
	"internal/query/contentread/content_hybrid_rerank.go":                                           "e0decae2290998a43fbef4100d944145352ec34ebd97d7efd44e43f02f316674",
	"internal/query/contentread/content_types.go":                                                   "6b0b3ebe1f1920f3c963801546fa5838dbc405723642f6f6d9397f80a14ac78c",
	"internal/query/contentread/doc.go":                                                             "ad78b04688b38f3c09554c0e0971c0173fc47fc439e30926c96dbea06487d0ca",
	"internal/query/contentread/dockerfile_install_search.go":                                       "d1289ef8761d8665263bc4da3bc588be5765afc5f58611256e50849075327bb7",
	"internal/query/contentread/failure.go":                                                         "b09708e667b63bcd2fe6702652a901e099791cde275ddf7156f874d02aa3c6f5",
	"internal/query/contentread/php_config.go":                                                      "ae62271dbf49ab640aec8485aa6f6faf4e3ef785cfd0653880244991e2fcced8",
	"internal/query/contentread/rank_walk.go":                                                       "ff80a00e6b05e39eecf991e63fd799e64f1128496cc69695d49eb0b009fe743e",
	"internal/query/contentread/read_bounds.go":                                                     "321991a45e7bc0158bc3d9fe570a32bc4aaa2714768748c8f6f22279b1c8eb0e",
	"internal/query/contentread/search_request.go":                                                  "757a3624cac785858871b10d4b0f3faf703f11c035f4c940b4cc2ce41ba47d9a",
	"internal/query/contentread/selector_error.go":                                                  "efb819ea3d66593e59a5dd964811e016346d927f19940bd61b2e8a864155e8dd",
	"internal/query/contentread/unscoped_search.go":                                                 "77b0bfef0385c1aa030683d64a5155237290bb5c043977a89abbcd1965ba21e3",
	"internal/query/search/unscoped/budget.go":                                                      "b9036691a799415df81c5f0feb389b10ad84b606b2f3af56c3c913f14b56fa7b",
	"internal/query/search/unscoped/doc.go":                                                         "42dbe38c53b749d091f5371ddf6c263d0ab7ce1ff3d7522833d3a16276aa5872",
	"internal/query/search/unscoped/entities.go":                                                    "75e3bf1562b8ebf139dfa8460255c33c62739b88a767199e9ee1094442635c22",
	"internal/query/search/unscoped/entity_searcher.go":                                             "213020c4dd5d075aedfc08bce7ef8b20bb24e06968823e13cde6b03cea575423",
	"internal/query/search/unscoped/entity_statements.go":                                           "f69028e9f6b1076d8324add1223debb76ebf47618281d80a03750259af04e0c2",
	"internal/query/search/unscoped/extension.go":                                                   "c61e64eab9ec9ee196cf3b0ece054e485d918e90b70120a40fbf6b2a7ad993e0",
	"internal/query/search/unscoped/files.go":                                                       "64451308d061f650a4df504b472a36977de68f47688f49ac3a9b821bf87cb2c4",
	"internal/query/search/unscoped/files_fastpath.go":                                              "8ce6ba567d265fc23ad7e6a2986bc2640e5ab5167e667e763de8029fd09ca57d",
	"internal/query/search/unscoped/searcher.go":                                                    "3a8a6a85c0a199ea6ae713c3ad658df9e72f5e62681e557c78d4aee584d65423",
	"internal/query/search/unscoped/shape.go":                                                       "80b705320dd3e84233d9d48c4e93e4ae63225d8dc1b82c4c2406b84b9bdfd461",
	"internal/query/search/unscoped/statements.go":                                                  "a4bb7eb19bee1a8a5241dd729d587f4fbdc5f789446f15207870b47401bd3578",
	"internal/query/search/unscoped/telemetry.go":                                                   "4b6231664e835ee22cfe6eecaeb881eefa7da663c5bff750ca2875334d27c923",
	"internal/query/search/unscoped/trigram.go":                                                     "daf5665d8fbabd025bd5793e1229c1f62cfe8259f0f60c8f8a96421f530dff62",
	"internal/query/search/unscoped/walk.go":                                                        "ceedee54f064527b764ead431a2b76be17526daa7b338635bcac0a4d73d54b0e",
	"internal/query/serve_router.go":                                                                "3d32cebe7966fc1a7718306681e6bbef42cf806642fd201a0ff313a7c1e50ca3",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":                                 "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/004_content_store.sql":                                    "236862da7ff45760fad77bd97d7bb82d323f0f3509e52032def81da77476b1cc",
	"internal/storage/postgres/migrations/057_content_substring_index_state.sql":                    "f0d10012b0bd3f727fe3a3af20cc58866dac6b22337ca0f43d85f6e2bd25d642",
	"internal/storage/postgres/migrations/135_content_files_relative_path_trgm_index_lifecycle.sql": "c98cc20840bda7de6df8b7745b1f2ce93a8323469265c6b51043dd7764f8c268",
	"internal/storage/postgres/migrations/176_content_files_content_lower.sql":                      "339ef82a041efb0db7ba973f4115b620b7a67ea9c8eaa490cf4ebb1d177ba06d",
}

// pinnedParentVersion and pinnedCoreserveVersion are the module
// versions the census was taken against. The digest loop alone cannot
// distinguish "same bytes at a new pin" from "the censused pin"; the
// version assertions make every bump fail here by name, so re-pinning
// is always a reviewed census act.
const (
	pinnedParentVersion    = "v0.0.0-20261214190529-527a1f832f68"
	pinnedCoreserveVersion = "v0.9.22"
)

// TestPinnedCensusSource fails when the linked core module's content
// SQL or dispatch differs from the source the grant census was taken
// against.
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
			t.Errorf("%s at %s = %s, pinned %s: re-census grants.go against the new source", rel, version, got, want)
		}
	}
}

// TestPinnedCensusCoversTheHandlerPackages pins that every non-test Go
// file of the two dispatch packages has a digest: a new file core adds
// to the content handler or the unscoped walk could reach an
// uncensused leg without touching any pinned file.
func TestPinnedCensusCoversTheHandlerPackages(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	dir := strings.TrimSpace(string(out))
	for _, pkg := range []string{"internal/query/contentread", "internal/query/search/unscoped"} {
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
}

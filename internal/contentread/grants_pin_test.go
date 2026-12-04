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
// (github.com/eshu-hq/eshu/go v0.0.0-20261204204624-96d23482bb2d,
// coreserve v0.8.2 — both versions asserted in TestPinnedCensusSource):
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
	"internal/content/artifacts/statements.go":                                                      "59d10cba54c7873ecd00fbe4d57936844417f309c10619821cc9261de0938d99",
	"internal/query/content_reader.go":                                                              "ba470147f8ba3a15e2470afebfc998bc1dfc3ccb907f7f9d648c876dd8e67d87",
	"internal/query/content_reader_dockerfile_install.go":                                           "10a1c8d561fb03b1c380ffaee748475ac1d42129b84de91ced0ecd58f0fbeeec",
	"internal/query/content_reader_entity.go":                                                       "c244c9eae69b72e661b0dd272f6ea91ab7ce6da330d90f2f9922067eef4de102",
	"internal/query/content_reader_entity_search.go":                                                "93ae1d605080a13b7e617f2ee070ee81a20c83d0b73feaf471debe4ef71a5c17",
	"internal/query/content_reader_entity_search_page.go":                                           "76849d6a9404ef5ec968e88d78de95a20e044bab1700b2439500f486b73e8bac",
	"internal/query/content_reader_php_config.go":                                                   "94d8a536bcae0bacde58daf6a68c5fcbb6ba6f1c2655264cb4e4d0cafb8e9b63",
	"internal/query/content_reader_repository_catalog.go":                                           "062ac9473ac4722390ea660761e277afcae40e334f5ddb011f943e56fa4b0dfb",
	"internal/query/content_reader_search_page.go":                                                  "2ca3b131e5bb05fe1ebbe3ed27ef3ffa45855a92ec557290fc77433d68439c66",
	"internal/query/content_reader_search_snippets.go":                                              "0bed7a19ec64d5158a5a312ed1206e600162683accb0ff2c7ddadb908116ed2e",
	"internal/query/contentread/content_entity_authz.go":                                            "7968deb4808b178004d1c5de6b109ca50241f081a3c04c08a5a5ec7a967e1257",
	"internal/query/contentread/content_handler.go":                                                 "d609db1b44a07a4cd4b825f183c85d0a324876085095725e429fd9ca8316b96d",
	"internal/query/contentread/content_handler_rerank.go":                                          "a0725b16247589d784f3c09259e1ec301b470b66bf47633245cc1532fe857911",
	"internal/query/contentread/content_hybrid_rerank.go":                                           "e0decae2290998a43fbef4100d944145352ec34ebd97d7efd44e43f02f316674",
	"internal/query/contentread/content_types.go":                                                   "6b0b3ebe1f1920f3c963801546fa5838dbc405723642f6f6d9397f80a14ac78c",
	"internal/query/contentread/doc.go":                                                             "ad78b04688b38f3c09554c0e0971c0173fc47fc439e30926c96dbea06487d0ca",
	"internal/query/contentread/dockerfile_install_search.go":                                       "2835251db00fad2b27da32748d9dee0e27f8f6b720be7bed73ee561afff817aa",
	"internal/query/contentread/failure.go":                                                         "b09708e667b63bcd2fe6702652a901e099791cde275ddf7156f874d02aa3c6f5",
	"internal/query/contentread/php_config.go":                                                      "ad7a481b7dcf62dd029cabc53186fb3da4ac57b6f70bbf4a1b388da7e132bb49",
	"internal/query/contentread/rank_walk.go":                                                       "df8811e8dbe7fe76d225e012e171d619bcfcd4343446b54d8d2b4c754afeb315",
	"internal/query/contentread/search_request.go":                                                  "54caaab9e43a9f4d9232144b6adeafdfcb2ec2213eed80d5d50c0ce04129440e",
	"internal/query/contentread/selector_error.go":                                                  "efb819ea3d66593e59a5dd964811e016346d927f19940bd61b2e8a864155e8dd",
	"internal/query/contentread/unscoped_search.go":                                                 "50c37f1380337575d35dbaff595dd89fd47e55f68f91b23a298dcd8792c35826",
	"internal/query/search/unscoped/budget.go":                                                      "b9036691a799415df81c5f0feb389b10ad84b606b2f3af56c3c913f14b56fa7b",
	"internal/query/search/unscoped/doc.go":                                                         "2f757bfbd65f47c6b1848ae10036a9a3b83ecb5daedf58b2211058b2e2bcf82c",
	"internal/query/search/unscoped/entities.go":                                                    "75e3bf1562b8ebf139dfa8460255c33c62739b88a767199e9ee1094442635c22",
	"internal/query/search/unscoped/entity_searcher.go":                                             "213020c4dd5d075aedfc08bce7ef8b20bb24e06968823e13cde6b03cea575423",
	"internal/query/search/unscoped/entity_statements.go":                                           "f69028e9f6b1076d8324add1223debb76ebf47618281d80a03750259af04e0c2",
	"internal/query/search/unscoped/extension.go":                                                   "ce455b9d14afc15dc76b559f17f95ae8d96b0e02fda067addac219472ca3c6bc",
	"internal/query/search/unscoped/files.go":                                                       "08f405972e127b4dbc8203e53764ed59c107b93090c6dd218f59350b082ce603",
	"internal/query/search/unscoped/searcher.go":                                                    "3a8a6a85c0a199ea6ae713c3ad658df9e72f5e62681e557c78d4aee584d65423",
	"internal/query/search/unscoped/shape.go":                                                       "5aaf523b199d4dafef8107f6e639ec0f6b99a50fb75b351bec9f63bf92e7674c",
	"internal/query/search/unscoped/statements.go":                                                  "a4bb7eb19bee1a8a5241dd729d587f4fbdc5f789446f15207870b47401bd3578",
	"internal/query/search/unscoped/telemetry.go":                                                   "4b6231664e835ee22cfe6eecaeb881eefa7da663c5bff750ca2875334d27c923",
	"internal/query/search/unscoped/trigram.go":                                                     "daf5665d8fbabd025bd5793e1229c1f62cfe8259f0f60c8f8a96421f530dff62",
	"internal/query/search/unscoped/walk.go":                                                        "f8e2e2a13e5d814d8e0f15a8b7f71466d188bcb6ae82e4d06fad57c19fd1d31a",
	"internal/query/serve_router.go":                                                                "fbeac7dcfe65edddc9a35e5f7c61e1f6a56aeb3df3abafd1094b941769b2147c",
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
	pinnedParentVersion    = "v0.0.0-20261204204624-96d23482bb2d"
	pinnedCoreserveVersion = "v0.8.2-0.20261204222833-7f408abfe3bd"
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

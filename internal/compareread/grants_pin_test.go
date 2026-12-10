// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package compareread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, the 14 core files the Grants
// census rests on at the linked parent module
// (github.com/eshu-hq/eshu/go v0.0.0-20261210041316-9aec6fe87b03,
// coreserve v0.9.15): every non-test source of internal/query/compare,
// the service evidence loader (query_evidence.go,
// query_evidence_types.go), ContentReader (content_reader.go),
// ListStatement/GetFileStatement (content/artifacts/statements.go),
// router wiring (serve_router.go), and migration 004_content_store.sql
// defining public.content_files. Any edit to a pinned file or any
// module bump fails this test until the census is retaken.
var pinnedCensusSources = map[string]string{
	"internal/query/compare/capability.go":                       "a182b6cc387eaa16e08cf0f7590042bca1c486502977440f634e30ce4df1ddff",
	"internal/query/compare/doc.go":                              "d075b20c14f11f0c2309524ed057ba0c1ac5e97f9a2698b0de108102ddfaeb7e",
	"internal/query/compare/evidence.go":                         "728d076a27038aa0d00e57aa064a907bf2b4b911b51f39be0ce6222a3272cb41",
	"internal/query/compare/failure.go":                          "f8741b542ca4adf1087ebd99767186208c38394252a6ff9f491b89cf6d8e512c",
	"internal/query/compare/handler.go":                          "d119cbfaaae3a4727f4064bad352b2988c81cbdd8c9e8b7ced516a4a68008264",
	"internal/query/compare/read_admission.go":                   "9c9c2f350d4fe18f056435b8a8bca82b58ed03175ef8bbb79633d58f89fcce6a",
	"internal/query/compare/story.go":                            "5da8c7cfce4961280b1c4e297a885646ab07031fbab0a14e2cf9cfdacc9c9c0e",
	"internal/query/compare/workload_lookup.go":                  "24ddc34e3ec91039f806e6686f79d8157b36f73a858fab864e8b502e03cb3eb2",
	"internal/query/service/query_evidence.go":                   "87e0ec064ec285182f4520d01a4bdeaed749d0661357cd867e0d3a1244511f89",
	"internal/query/service/query_evidence_types.go":             "4226fb3b2ae7730e894bea66a922240bf1abc7a602e3c6d2dca49334eac36c79",
	"internal/query/content_reader.go":                           "1dfff89fb09658d366664c5a020156ea017483544445578cb6a717d9d0fa3d73",
	"internal/content/artifacts/statements.go":                   "2b64a3c43e4e19fb4663ac593bec2ca8d23fd2d8fde534106fa25f7322371762",
	"internal/query/serve_router.go":                             "f07fe7c4e6376e5114a95c8ffe7e7b3a53308077a82dcbd65c7b1f464c16ce57",
	"internal/storage/postgres/migrations/004_content_store.sql": "236862da7ff45760fad77bd97d7bb82d323f0f3509e52032def81da77476b1cc",
}

var legDispatchSources = []string{
	"internal/query/compare/handler.go",
	"internal/query/compare/workload_lookup.go",
	"internal/query/compare/evidence.go",
	"internal/query/compare/failure.go",
	"internal/query/compare/story.go",
	"internal/query/service/query_evidence.go",
	"internal/query/service/query_evidence_types.go",
	"internal/query/content_reader.go",
	"internal/content/artifacts/statements.go",
	"internal/query/serve_router.go",
}

const (
	pinnedParentVersion    = "v0.0.0-20261210041316-9aec6fe87b03"
	pinnedCoreserveVersion = "v0.9.15"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 14 {
		t.Errorf("pinnedCensusSources has %d files, want 14", len(pinnedCensusSources))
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

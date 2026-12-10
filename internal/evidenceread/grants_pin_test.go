// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package evidenceread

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
// and evidence/deployable-unit route dispatch rest on at
// github.com/eshu-hq/eshu/go v0.0.0-20261210190937-ea3186af0e61
// (coreserve v0.9.18).
var pinnedCensusSources = map[string]string{
	"internal/query/evidence/admission_decision_store.go":               "e377f46d0d4111ad4f0050e0da9b7dd501d5e848811ab31fb0e901bc6c8f42fe",
	"internal/query/evidence/admission_decision_types.go":               "7ddcdfa054d63ab3cefc2deb0d25eae6c9daf2c1a4688d2d77020e23447071c2",
	"internal/query/evidence/admission_decisions.go":                    "3de42fae9b0b0c88564ea1ef1867741093a99a3fd557bbed7e926cceffc5de5f",
	"internal/query/evidence/bundle_live.go":                            "e896d09701db26a87ad2ba4c3de77fe5ec15376a0912921523196050d446ab9d",
	"internal/query/evidence/capabilities.go":                           "8e64f21a1842cc05c8c9db9d2169de3af324d147e0f584f18c84226bb5473689",
	"internal/query/evidence/citation.go":                               "2debb1100be11dd6da64824157e9049c6bfd77f0c8996096e0542cfc173052e4",
	"internal/query/evidence/citation_public.go":                        "c9b617a2defe2c52922d1190081e4e21164e07517b50693117e1bc90d0dac361",
	"internal/query/evidence/citation_unified.go":                       "04bd2bed91baa9ab338364229502fc58079b31396dce20e9ff8e8fe0e0885816",
	"internal/query/evidence/content_entity_access_batch.go":            "d982e7fb410aa043c305dc7bc924c0a4c148b68bcac78396181e36333361fc54",
	"internal/query/evidence/deployable_unit_packet.go":                 "59fbc3594cb83a35d5a69ef39d832c967584aa06ad1c545be839a2cbab4745ff",
	"internal/query/evidence/handler.go":                                "ae3333bee83958fcfe1931bf888618a066814e0a3223e536bbcf0d61feb0c9c8",
	"internal/query/evidence/read_admission.go":                         "4169afaa74a2d405ec67d43eec6c60d59c34a9aa21ec1cc94cc8db47592e067e",
	"internal/query/evidence_read_model.go":                             "1831bb1b05a582bb0fff6eb7b923393a38f32b547aa44a1f1290249ea4a09981",
	"internal/query/content_reader.go":                                  "1dfff89fb09658d366664c5a020156ea017483544445578cb6a717d9d0fa3d73",
	"internal/query/content_reader_entity.go":                           "c244c9eae69b72e661b0dd272f6ea91ab7ce6da330d90f2f9922067eef4de102",
	"internal/query/content_reader_evidence_citation.go":                "c0ea4295811cd856a86ffc2d84c7558ae2552e74014196a817e561584e76e238",
	"internal/query/serve_router.go":                                    "2f4dcf5789684a7c44764abe5b2b302e12df19a28a8d9687fb795515ed6cfa73",
	"internal/query/serve_adapters_data.go":                             "03dfc957eb9e1f78fbb47b007ce3fe245a78fef04f892eadc2480a2fb6195ed7",
	"internal/storage/postgres/admission/decisions.go":                  "53130a04578e3915a6cb4d989682b8cce13a88416b83ccb8169a661a956c907f",
	"internal/storage/postgres/admission/reader.go":                     "13f371bf82de6e5ada11b73f2dc83f49dfc48bcd598aaaf99d1c858a9b7b9728",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":     "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/004_content_store.sql":        "236862da7ff45760fad77bd97d7bb82d323f0f3509e52032def81da77476b1cc",
	"internal/storage/postgres/migrations/007a_admission_decisions.sql": "d2004bb1953ce8a94576020708658f5e0248dea05d8defde9cb3e284bdccfb4e",
	"internal/storage/postgres/migrations/010_relationship_tables.sql":  "be371c26ed9c8d07d25b528f727b781edd1b3b1c536434b73e636182abe290a3",
}

var legDispatchSources = []string{
	"internal/query/evidence/admission_decisions.go",
	"internal/query/evidence/admission_decision_store.go",
	"internal/query/evidence/citation.go",
	"internal/query/evidence/deployable_unit_packet.go",
	"internal/query/evidence/handler.go",
	"internal/query/evidence_read_model.go",
	"internal/query/content_reader_entity.go",
	"internal/query/content_reader_evidence_citation.go",
	"internal/query/serve_router.go",
	"internal/query/serve_adapters_data.go",
	"internal/storage/postgres/admission/decisions.go",
	"internal/storage/postgres/admission/reader.go",
}

const (
	pinnedParentVersion    = "v0.0.0-20261210190937-ea3186af0e61"
	pinnedCoreserveVersion = "v0.9.18"
)

func TestPinnedDispatchSourcesPresent(t *testing.T) {
	t.Parallel()
	if len(pinnedCensusSources) != 24 {
		t.Errorf("pinnedCensusSources has %d files, want 24", len(pinnedCensusSources))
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

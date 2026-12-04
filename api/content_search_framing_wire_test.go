// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"reflect"
	"slices"
	"testing"
)

// TestContentSearchFlagChangeAltersOnlyFraming is the files and
// entities search (#405, #402) rows of the declared framing delta
// (contracts/content-point-reads-wave.md), over real HTTP/1.1: flag off
// and flag on agree on status, body and every response header except
// Content-Length and Date; off is chunked with no length, on carries
// the body length and no transfer coding. Each route has a served row
// and a subtree row the library never sees.
func TestContentSearchFlagChangeAltersOnlyFraming(t *testing.T) {
	t.Parallel()

	const answer = `{"from":"either side"}`
	sameAnswer := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	}
	stampSunset := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Deprecation", "true")
			w.Header().Set("Sunset", DefaultV0Sunset)
			next(w, r)
		}
	}
	served, notFound := stampSunset(sameAnswer), stampSunset(http.NotFound)

	legs := []struct {
		name        string
		flag, path  string
		core        http.HandlerFunc
		status      int
		libraryHits int
	}{
		{"files search", ContentFilesSearchComputeEnvVar, contentFilesSearchPath, served, http.StatusOK, 1},
		{"entities search", ContentEntitiesSearchComputeEnvVar, contentEntitiesSearchPath, served, http.StatusOK, 1},
		{"files search subtree", ContentFilesSearchComputeEnvVar, contentFilesSearchPath + "/x", notFound, http.StatusNotFound, 0},
		{"entities search subtree", ContentEntitiesSearchComputeEnvVar, contentEntitiesSearchPath + "/x", notFound, http.StatusNotFound, 0},
	}
	for _, leg := range legs {
		t.Run(leg.name, func(t *testing.T) {
			t.Parallel()

			off, offCore, offLibrary := contentWireLeg(t, nil, leg.path, leg.core, sameAnswer)
			on, onCore, onLibrary := contentWireLeg(t, map[string]string{leg.flag: "true"}, leg.path, leg.core, sameAnswer)

			// Each side took its own path, so this is not off against off.
			if offCore != 1 || offLibrary != 0 {
				t.Fatalf("flag off: core %d, library %d, want 1 and 0", offCore, offLibrary)
			}
			if onCore != 0 || onLibrary != leg.libraryHits {
				t.Fatalf("flag on: core %d, library %d, want 0 and %d", onCore, onLibrary, leg.libraryHits)
			}
			if off.status != leg.status || on.status != off.status {
				t.Errorf("status off %d, on %d, want %d on both", off.status, on.status, leg.status)
			}
			if on.body != off.body {
				t.Errorf("body off %q, on %q, want equal", off.body, on.body)
			}
			if got, want := withoutFramingAndDate(on.header), withoutFramingAndDate(off.header); !reflect.DeepEqual(got, want) {
				t.Errorf("headers apart from framing and Date differ:\n off %v\n on  %v", want, got)
			}
			if !slices.Equal(off.transferEncoding, []string{"chunked"}) || off.contentLength != -1 {
				t.Errorf("flag off framing: TransferEncoding %q, ContentLength %d, want [chunked] and -1", off.transferEncoding, off.contentLength)
			}
			if len(on.transferEncoding) != 0 || on.contentLength != int64(len(on.body)) {
				t.Errorf("flag on framing: TransferEncoding %q, ContentLength %d, want none and %d", on.transferEncoding, on.contentLength, len(on.body))
			}
		})
	}
}

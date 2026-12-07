// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"testing"
)

// TestContentSearchFlagChangeAltersStatusBodyAndPinsSmallAnswerFraming is the files and
// entities search (#405, #402) small-answer rows of the declared framing
// delta (contracts/content-point-reads-wave.md), over real HTTP/1.1:
// flag off fails closed with a locally written 503 and flag on serves the
// local answer, and both small legs carry the body length with no transfer
// coding (post-P8 there is no chunked relay leg; large flag-on answers
// chunk above 2048 bytes, pinned by TestContentLargeAnswerFramingChunked
// and TestContentBoundaryAnswerFramingCutover). Each route has a served
// row and a subtree row the library never sees.
func TestContentSearchFlagChangeAltersStatusBodyAndPinsSmallAnswerFraming(t *testing.T) {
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

			if offCore != 0 || offLibrary != 0 || off.status != http.StatusServiceUnavailable {
				t.Fatalf("flag off: core %d, library %d, status %d, want 0/0/503", offCore, offLibrary, off.status)
			}
			if len(off.transferEncoding) != 0 || off.contentLength != int64(len(off.body)) {
				t.Errorf("flag off framing: TransferEncoding %q, ContentLength %d, want none and %d", off.transferEncoding, off.contentLength, len(off.body))
			}
			if onCore != 0 || onLibrary != leg.libraryHits {
				t.Fatalf("flag on: core %d, library %d, want 0 and %d", onCore, onLibrary, leg.libraryHits)
			}
			if on.status != leg.status {
				t.Errorf("status on %d, want %d", on.status, leg.status)
			}
			if leg.libraryHits == 1 && on.body != answer {
				t.Errorf("body on %q, want %q", on.body, answer)
			}
			if len(on.transferEncoding) != 0 || on.contentLength != int64(len(on.body)) {
				t.Errorf("flag on framing: TransferEncoding %q, ContentLength %d, want none and %d", on.transferEncoding, on.contentLength, len(on.body))
			}
		})
	}
}

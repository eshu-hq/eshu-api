// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"testing"
)

// TestContentEntityPageSearchesAlterStatusBodyAndPinSmallAnswerFraming is the small-answer framing
// row of the dockerfile-installs and php-config searches (#400, #406):
// over real HTTP/1.1, flag off fails closed with a locally written 503
// and flag on serves the local answer, and both small legs carry the body
// length with no transfer coding (post-P8 there is no chunked relay leg;
// large flag-on answers chunk above 2048 bytes, pinned by
// TestContentLargeAnswerFramingChunked and
// TestContentBoundaryAnswerFramingCutover), on each route and on one
// subtree spelling of each.
func TestContentEntityPageSearchesAlterStatusBodyAndPinSmallAnswerFraming(t *testing.T) {
	t.Parallel()

	const answer = `{"from":"either side"}`
	sameAnswer := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	}
	coreHeaders := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Deprecation", "true")
			w.Header().Set("Sunset", DefaultV0Sunset)
			next(w, r)
		}
	}
	routes := []struct{ name, path string }{
		{"dockerfile installs", contentDockerfileInstallsSearchPath},
		{"php config", contentPHPConfigSearchPath},
	}
	for _, route := range routes {
		legs := []struct {
			name, path  string
			core        http.HandlerFunc
			status      int
			libraryHits int
		}{
			{route.name, route.path, coreHeaders(sameAnswer), http.StatusOK, 1},
			{route.name + " subtree", route.path + "/x", coreHeaders(http.NotFound), http.StatusNotFound, 0},
		}
		for _, leg := range legs {
			t.Run(leg.name, func(t *testing.T) {
				t.Parallel()

				off, offCore, offLibrary := contentWireLeg(t, false, leg.path, leg.core, sameAnswer)
				on, onCore, onLibrary := contentWireLeg(t, true, leg.path, leg.core, sameAnswer)
				wantOffStatus := http.StatusServiceUnavailable
				if leg.status == http.StatusNotFound {
					wantOffStatus = http.StatusNotFound
				}
				if offCore != 0 || offLibrary != 0 || off.status != wantOffStatus {
					t.Fatalf("off core %d library %d status %d, want 0, 0, %d", offCore, offLibrary, off.status, wantOffStatus)
				}
				if len(off.transferEncoding) != 0 || off.contentLength != int64(len(off.body)) {
					t.Errorf("off framing: TransferEncoding %q, ContentLength %d, want none and %d", off.transferEncoding, off.contentLength, len(off.body))
				}
				if onCore != 0 || onLibrary != leg.libraryHits {
					t.Fatalf("on core %d library %d; want 0, %d", onCore, onLibrary, leg.libraryHits)
				}
				if on.status != leg.status {
					t.Errorf("on status %d, want %d", on.status, leg.status)
				}
				if leg.libraryHits == 1 && on.body != answer {
					t.Errorf("on body %q, want %q", on.body, answer)
				}
				if len(on.transferEncoding) != 0 || on.contentLength != int64(len(on.body)) {
					t.Errorf("flag on framing: TransferEncoding %q, ContentLength %d, want none and %d", on.transferEncoding, on.contentLength, len(on.body))
				}
			})
		}
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// contentWireAnswer is one response as a real HTTP/1.1 client saw it,
// framing included. A ResponseRecorder cannot show framing.
type contentWireAnswer struct {
	status           int
	header           http.Header
	body             string
	contentLength    int64
	transferEncoding []string
}

// contentWireLeg posts one shared-key request over a real listener to a
// production server whose core is coreHandler and whose library is
// libraryHandler, with the content flags read from flags. It returns
// the answer and how often the core and the library were reached.
func contentWireLeg(t *testing.T, flags map[string]string, path string, coreHandler, libraryHandler http.HandlerFunc) (contentWireAnswer, int64, int) {
	t.Helper()

	var coreHits atomic.Int64
	_ = newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		coreHandler(w, r)
	}))
	library := &contentLibraryRecorder{serve: libraryHandler}
	srv := NewServer(skeletonTestKey).WithTelemetry(NewTelemetry(nil))
	srv.WithContentComputeFlags(contentEnvOf(flags)).WithContentLibrary(library)
	edge := newLingerServer(t, srv.Handler(DefaultV0Sunset))

	req, err := http.NewRequest(http.MethodPost, edge.URL+path, strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Correlation-ID", "content-framing-1")
	resp, err := edge.Client().Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.ProtoMajor != 1 || resp.ProtoMinor != 1 {
		t.Fatalf("POST %s answered %s, want HTTP/1.1", path, resp.Proto)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("POST %s read body: %v", path, err)
	}
	return contentWireAnswer{
		status:           resp.StatusCode,
		header:           resp.Header,
		body:             string(body),
		contentLength:    resp.ContentLength,
		transferEncoding: resp.TransferEncoding,
	}, coreHits.Load(), len(library.hits())
}

// withoutFramingAndDate drops Content-Length and Date for framing-neutral comparisons.
func withoutFramingAndDate(h http.Header) http.Header {
	out := h.Clone()
	out.Del("Content-Length")
	out.Del("Date")
	return out
}

// TestContentFlagChangeAltersStatusBodyAndPinsSmallAnswerFraming pins
// standalone P8 behavior over real HTTP/1.1 for small answers: flag off
// fails closed locally with 503 unconfigured (zero core and zero library
// contact), while flag on serves the locally buffered answer
// (Content-Length set, no chunked Transfer-Encoding). Large flag-on
// answers (at or above net/http's 2048-byte write buffer) go out chunked
// instead; that half of the delta is pinned by
// TestContentLargeAnswerFramingChunked.
func TestContentFlagChangeAltersStatusBodyAndPinsSmallAnswerFraming(t *testing.T) {
	t.Parallel()

	const answer = `{"from":"either side"}`
	sameAnswer := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	}
	_ = withoutFramingAndDate(http.Header{})

	legs := []struct {
		name        string
		flag, path  string
		core        http.HandlerFunc
		status      int
		libraryHits int
	}{
		{"files read", ContentFilesReadComputeEnvVar, contentFilesReadPath, sameAnswer, http.StatusOK, 1},
		{"files lines", ContentFilesLinesComputeEnvVar, contentFilesLinesPath, sameAnswer, http.StatusOK, 1},
		{"entities read", ContentEntitiesReadComputeEnvVar, contentEntitiesReadPath, sameAnswer, http.StatusOK, 1},
		{"files read subtree", ContentFilesReadComputeEnvVar, contentFilesReadPath + "/x", sameAnswer, http.StatusNotFound, 0},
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

// TestContentLargeAnswerFramingChunked pins the large-answer half of the
// declared framing delta over real HTTP/1.1: a flag-on local answer well
// above net/http's 2048-byte write buffer goes out Transfer-Encoding:
// chunked (ContentLength -1), while the small flag-off 503 on the same
// route keeps Content-Length. The body is comfortably above the buffer so
// this test does not depend on the exact cutover point.
func TestContentLargeAnswerFramingChunked(t *testing.T) {
	t.Parallel()

	large := `{"pad":"` + strings.Repeat("x", 8192) + `"}`
	largeAnswer := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, large)
	}

	legs := []struct {
		name string
		flag string
		path string
		core http.HandlerFunc
	}{
		{"files read", ContentFilesReadComputeEnvVar, contentFilesReadPath, largeAnswer},
		{"files lines", ContentFilesLinesComputeEnvVar, contentFilesLinesPath, largeAnswer},
		{"entities read", ContentEntitiesReadComputeEnvVar, contentEntitiesReadPath, largeAnswer},
		{"files search", ContentFilesSearchComputeEnvVar, contentFilesSearchPath, largeAnswer},
		{"entities search", ContentEntitiesSearchComputeEnvVar, contentEntitiesSearchPath, largeAnswer},
		{"dockerfile installs", ContentDockerfileInstallsSearchComputeEnvVar, contentDockerfileInstallsSearchPath, largeAnswer},
		{"php config", ContentPHPConfigSearchComputeEnvVar, contentPHPConfigSearchPath, largeAnswer},
	}
	for _, leg := range legs {
		t.Run(leg.name, func(t *testing.T) {
			t.Parallel()

			off, offCore, offLibrary := contentWireLeg(t, nil, leg.path, leg.core, largeAnswer)
			on, onCore, onLibrary := contentWireLeg(t, map[string]string{leg.flag: "true"}, leg.path, leg.core, largeAnswer)

			if offCore != 0 || offLibrary != 0 || off.status != http.StatusServiceUnavailable {
				t.Fatalf("flag off: core %d, library %d, status %d, want 0/0/503", offCore, offLibrary, off.status)
			}
			if len(off.transferEncoding) != 0 || off.contentLength != int64(len(off.body)) {
				t.Errorf("flag off framing: TransferEncoding %q, ContentLength %d, want none and %d", off.transferEncoding, off.contentLength, len(off.body))
			}
			if onCore != 0 || onLibrary != 1 {
				t.Fatalf("flag on: core %d, library %d, want 0 and 1", onCore, onLibrary)
			}
			if on.status != http.StatusOK {
				t.Errorf("flag on status %d, want 200", on.status)
			}
			if on.body != large {
				t.Errorf("flag on body %d B, want %d B large answer", len(on.body), len(large))
			}
			if on.contentLength != -1 || len(on.transferEncoding) == 0 {
				t.Errorf("flag on large framing: TransferEncoding %q, ContentLength %d, want chunked and -1", on.transferEncoding, on.contentLength)
			}
		})
	}
}

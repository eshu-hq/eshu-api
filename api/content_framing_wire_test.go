// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"reflect"
	"slices"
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
	core := newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		coreHandler(w, r)
	}))
	library := &contentLibraryRecorder{serve: libraryHandler}
	srv := NewServer(core.URL, skeletonTestKey).WithTelemetry(NewTelemetry(nil))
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

// withoutFramingAndDate drops the only two header fields the
// comparison ignores. Transfer-Encoding never appears in a client
// response header map: net/http moves it to Response.TransferEncoding.
func withoutFramingAndDate(h http.Header) http.Header {
	out := h.Clone()
	out.Del("Content-Length")
	out.Del("Date")
	return out
}

// TestContentFlagChangeAltersOnlyFraming pins the declared framing
// delta over real HTTP/1.1 for every flipped route and one subtree
// spelling. Flag off (the forward, which flushes as it relays) and flag
// on (the local lane, which does not flush) agree on status, body and
// every response header except Content-Length and Date; off is chunked
// with no length, on carries the body length and no transfer coding.
// The core stamps the same Sunset as the edge, the equal-Sunset
// condition the contract names.
func TestContentFlagChangeAltersOnlyFraming(t *testing.T) {
	t.Parallel()

	const answer = `{"from":"either side"}`
	sameAnswer := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answer)
	}
	coreAnswer := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Deprecation", "true")
		w.Header().Set("Sunset", DefaultV0Sunset)
		sameAnswer(w, r)
	}
	coreNotFound := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Deprecation", "true")
		w.Header().Set("Sunset", DefaultV0Sunset)
		http.NotFound(w, r)
	}

	legs := []struct {
		name        string
		flag, path  string
		core        http.HandlerFunc
		status      int
		libraryHits int
	}{
		{"files read", ContentFilesReadComputeEnvVar, contentFilesReadPath, coreAnswer, http.StatusOK, 1},
		{"files lines", ContentFilesLinesComputeEnvVar, contentFilesLinesPath, coreAnswer, http.StatusOK, 1},
		{"entities read", ContentEntitiesReadComputeEnvVar, contentEntitiesReadPath, coreAnswer, http.StatusOK, 1},
		{"files read subtree", ContentFilesReadComputeEnvVar, contentFilesReadPath + "/x", coreNotFound, http.StatusNotFound, 0},
	}
	for _, leg := range legs {
		t.Run(leg.name, func(t *testing.T) {
			t.Parallel()

			off, offCore, offLibrary := contentWireLeg(t, nil, leg.path, leg.core, sameAnswer)
			on, onCore, onLibrary := contentWireLeg(t, map[string]string{leg.flag: "true"}, leg.path, leg.core, sameAnswer)

			// Prove each side took its own path, so the comparison is
			// not off against off.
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

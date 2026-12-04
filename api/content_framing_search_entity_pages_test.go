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

// TestContentEntityPageSearchesAlterOnlyFraming is the framing row of
// the dockerfile-installs and php-config searches (#400, #406): over
// real HTTP/1.1, flag off (the forward, which flushes as it relays) and
// flag on (the local lane, which does not) agree on status, body and
// every response header except Content-Length and Date, on each route
// and on one subtree spelling of each.
func TestContentEntityPageSearchesAlterOnlyFraming(t *testing.T) {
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
	routes := []struct{ name, flag, path string }{
		{"dockerfile installs", ContentDockerfileInstallsSearchComputeEnvVar, contentDockerfileInstallsSearchPath},
		{"php config", ContentPHPConfigSearchComputeEnvVar, contentPHPConfigSearchPath},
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

				off, offCore, offLibrary := contentWireLeg(t, nil, leg.path, leg.core, sameAnswer)
				on, onCore, onLibrary := contentWireLeg(t, map[string]string{route.flag: "true"}, leg.path, leg.core, sameAnswer)
				if offCore != 1 || offLibrary != 0 || onCore != 0 || onLibrary != leg.libraryHits {
					t.Fatalf("off core %d library %d, on core %d library %d; want 1, 0, 0, %d", offCore, offLibrary, onCore, onLibrary, leg.libraryHits)
				}
				if off.status != leg.status || on.status != off.status || on.body != off.body {
					t.Errorf("off %d %q, on %d %q, want %d and equal bodies", off.status, off.body, on.status, on.body, leg.status)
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
}

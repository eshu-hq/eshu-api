// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestDispatchFallbackFramingIsContentLength pins the wire framing of the
// /api/ fallback (api/dispatch.go) over real HTTP/1.1 with no compute
// flags set. A ResponseRecorder cannot show framing, so this test serves
// the production handler and reads the answer as an HTTP/1.1 client saw
// it, the same technique as contentWireLeg.
func TestDispatchFallbackFramingIsContentLength(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey).WithTelemetry(NewTelemetry(nil))
	edge := newLingerServer(t, srv.Handler(DefaultV0Sunset))

	req, err := http.NewRequest(http.MethodGet, edge.URL+"/api/v0/no-such-route", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Accept", "application/json")
	resp, err := edge.Client().Do(req)
	if err != nil {
		t.Fatalf("GET unmounted route: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.ProtoMajor != 1 || resp.ProtoMinor != 1 {
		t.Fatalf("GET answered %s, want HTTP/1.1", resp.Proto)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", resp.StatusCode)
	}
	// Live remainder of eshu-hq/eshu-api#716 after ADR-0002 Phase P8
	// (#818): no relay flushes as it copies, so the fallback's framing
	// follows the single-write size rule. The ordinary unconfigured 503
	// is locally written (writeBackendUnavailable via writeJSON, one
	// buffered write), so net/http frames it with Content-Length and no
	// transfer coding — the same framing a small local compute answer
	// gets. (A local answer larger than 2048 bytes goes out chunked
	// instead — pinned exactly, with the oversized-correlation-id 503,
	// by TestDispatchFallbackFramingFollowsSizeRule.) A flag change
	// changes status and body on these routes, and framing on large
	// answers only.
	if len(resp.TransferEncoding) != 0 || resp.ContentLength != int64(len(body)) {
		t.Errorf("fallback framing: TransferEncoding %q, ContentLength %d, want none and %d", resp.TransferEncoding, resp.ContentLength, len(body))
	}
}

// fallbackWireLeg issues one request with the given method and
// correlation id against the production /api/ fallback over real
// HTTP/1.1 and returns what an HTTP/1.1 client saw. An empty correlation
// id leaves the header unset so the server mints one. A ResponseRecorder
// cannot show framing, so this serves the production handler like
// contentWireLeg does.
func fallbackWireLeg(t *testing.T, client *http.Client, url, method, correlation string) (body string, status int, contentLength int64, transferEncoding []string) {
	t.Helper()

	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Accept", "application/json")
	if correlation != "" {
		req.Header.Set("X-Correlation-ID", correlation)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.ProtoMajor != 1 || resp.ProtoMinor != 1 {
		t.Fatalf("%s answered %s, want HTTP/1.1", method, resp.Proto)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s read body: %v", method, err)
	}
	return string(raw), resp.StatusCode, resp.ContentLength, resp.TransferEncoding
}

// TestDispatchFallbackFramingFollowsSizeRule pins that the flag-off 503
// obeys the same single-write size rule as every local answer: it echoes
// the caller's X-Correlation-ID verbatim, so an oversized id pushes it
// past net/http's 2048-byte write buffer into chunked framing. The
// boundary rows land on exact body sizes by calibrating the fixed JSON
// envelope overhead with a 1-byte correlation id first.
func TestDispatchFallbackFramingFollowsSizeRule(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey).WithTelemetry(NewTelemetry(nil))
	edge := newLingerServer(t, srv.Handler(DefaultV0Sunset))
	url := edge.URL + "/api/v0/no-such-route"

	calBody, calStatus, _, _ := fallbackWireLeg(t, edge.Client(), url, http.MethodGet, "c")
	if calStatus != http.StatusServiceUnavailable {
		t.Fatalf("calibration status %d, want 503", calStatus)
	}
	overhead := len(calBody) - 1

	for _, tc := range []struct {
		name        string
		correlation string
		wantBody    int
		wantLength  int64
		wantChunked bool
	}{
		{"ordinary correlation id carries Content-Length", "fallback-probe", 0, -2, false},
		{"exactly 2047 carries Content-Length", strings.Repeat("c", 2047-overhead), 2047, 2047, false},
		{"exactly 2048 carries Content-Length", strings.Repeat("c", 2048-overhead), 2048, 2048, false},
		{"2049 goes out chunked", strings.Repeat("c", 2049-overhead), 2049, -1, true},
		{"giant correlation id chunks the 503", strings.Repeat("c", 3000), 0, -1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			body, status, contentLength, transferEncoding := fallbackWireLeg(t, edge.Client(), url, http.MethodGet, tc.correlation)
			if status != http.StatusServiceUnavailable {
				t.Fatalf("status %d, want 503", status)
			}
			if tc.wantBody != 0 && len(body) != tc.wantBody {
				t.Fatalf("body %d B, want %d B", len(body), tc.wantBody)
			}
			if tc.wantLength != -2 && contentLength != tc.wantLength {
				t.Errorf("framing: ContentLength %d, want %d (body %d B)", contentLength, tc.wantLength, len(body))
			}
			if !tc.wantChunked && (len(transferEncoding) != 0 || contentLength != int64(len(body))) {
				t.Errorf("framing: TransferEncoding %q, ContentLength %d, want none and %d", transferEncoding, contentLength, len(body))
			}
			if tc.wantChunked && (len(transferEncoding) == 0 || contentLength != -1) {
				t.Errorf("framing: TransferEncoding %q, ContentLength %d, want chunked and -1", transferEncoding, contentLength)
			}
		})
	}
}

// TestDispatchFallbackHeadFramingCarriesNoTransferCoding pins the HEAD
// half of the framing rule on the production fallback path over real
// HTTP/1.1: a HEAD answer has no body and net/http never applies chunked
// coding to it, so it keeps the Content-Length the GET-equivalent
// buffered write produced while that body fits 2048 bytes, and carries
// neither Content-Length nor Transfer-Encoding above it.
func TestDispatchFallbackHeadFramingCarriesNoTransferCoding(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey).WithTelemetry(NewTelemetry(nil))
	edge := newLingerServer(t, srv.Handler(DefaultV0Sunset))
	url := edge.URL + "/api/v0/no-such-route"

	t.Run("small HEAD keeps Content-Length", func(t *testing.T) {
		t.Parallel()

		getBody, getStatus, _, _ := fallbackWireLeg(t, edge.Client(), url, http.MethodGet, "head-small-1")
		if getStatus != http.StatusServiceUnavailable {
			t.Fatalf("GET status %d, want 503", getStatus)
		}
		headBody, headStatus, headLength, headTE := fallbackWireLeg(t, edge.Client(), url, http.MethodHead, "head-small-1")
		if headStatus != http.StatusServiceUnavailable {
			t.Errorf("HEAD status %d, want 503", headStatus)
		}
		if headBody != "" {
			t.Errorf("HEAD body %q, want empty", headBody)
		}
		if headLength != int64(len(getBody)) {
			t.Errorf("HEAD ContentLength %d, want GET-equivalent %d", headLength, len(getBody))
		}
		if len(headTE) != 0 {
			t.Errorf("HEAD TransferEncoding %q, want none", headTE)
		}
	})

	t.Run("large HEAD carries neither header", func(t *testing.T) {
		t.Parallel()

		giant := strings.Repeat("h", 4000)
		_, getStatus, getLength, getTE := fallbackWireLeg(t, edge.Client(), url, http.MethodGet, giant)
		if getStatus != http.StatusServiceUnavailable || getLength != -1 || len(getTE) == 0 {
			t.Fatalf("GET precondition: status %d, ContentLength %d, TE %q; want 503, -1, chunked", getStatus, getLength, getTE)
		}
		headBody, headStatus, headLength, headTE := fallbackWireLeg(t, edge.Client(), url, http.MethodHead, giant)
		if headStatus != http.StatusServiceUnavailable {
			t.Errorf("HEAD status %d, want 503", headStatus)
		}
		if headBody != "" {
			t.Errorf("HEAD body %q, want empty", headBody)
		}
		if headLength != -1 {
			t.Errorf("HEAD ContentLength %d, want -1 (no Content-Length)", headLength)
		}
		if len(headTE) != 0 {
			t.Errorf("HEAD TransferEncoding %q, want none (never chunked)", headTE)
		}
	})
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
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
	// (#818): no relay flushes as it copies, so the fallback cannot
	// answer Transfer-Encoding: chunked with no Content-Length. The
	// unconfigured 503 is small and locally written
	// (writeBackendUnavailable via writeJSON, one buffered write), so
	// net/http frames it with Content-Length and no transfer coding —
	// the same framing a small local compute answer gets. (A large local
	// answer, at or above net/http's 2048-byte write buffer, goes out
	// chunked instead.) A flag change alters status and body on these
	// routes always, and framing on large answers only.
	if len(resp.TransferEncoding) != 0 || resp.ContentLength != int64(len(body)) {
		t.Errorf("fallback framing: TransferEncoding %q, ContentLength %d, want none and %d", resp.TransferEncoding, resp.ContentLength, len(body))
	}
}

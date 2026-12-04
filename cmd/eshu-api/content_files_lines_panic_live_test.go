// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// contentFilesLinesPanicRows are files lines requests inside the
// declared carve-out (rulings on eshu-hq/eshu-api#403, comments
// 7397397770 and 7397558548): 1 <= end_line <= start_line - 2 with
// start_line within the file, where the pinned library's GetFileLines
// slices lines[start-1:end] and panics (eshu-hq/eshu#12041).
var contentFilesLinesPanicRows = []string{
	// The census reproduction.
	`{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":5,"end_line":2}`,
	// start_line = stored line_count + 1 on the newline-terminated file:
	// inside the file (split count 8), so inside the panic set.
	`{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":8,"end_line":6}`,
	`{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":8,"end_line":1}`,
	// start_line = split count on the unterminated file.
	`{"repo_id":"repo-alpha","relative_path":"notes/plain.txt","start_line":3,"end_line":1}`,
}

// contentLibraryPanicBody is the fixed local 500 message
// (api/content_panic.go): it names no store, input, or panic text.
const contentLibraryPanicBody = "eshu-api: the content compute library failed to answer"

// TestContentFilesLinesPanicLive pins the files/lines panic carve-out
// on the live corpus. The reference library mux panics on every row (a
// pin that carries the upstream fix fails here, which ends the
// carve-out: move the rows into the parity corpus). With the flag on,
// the local lane answers the fixed 500 from the library with zero core
// contact, one route-labeled counter increment, one error log, and one
// span error per row, and no panic value text anywhere. With the flag
// off, the relay answers eshu-api's 503 "core is unavailable" (core's
// net/http aborts the connection). Neither is a served result. It needs
// ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres-content CI job selects it by name and fails on a skip.
func TestContentFilesLinesPanicLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the files lines panic carve-out needs a live database")
	}
	canary := recordCanarySpans(t)
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	const route = "/api/v0/content/files/lines"

	t.Run("the reference library panics on every carve-out row", func(t *testing.T) {
		for _, body := range contentFilesLinesPanicRows {
			if !contentReferencePanics(h, route, body) {
				t.Errorf("POST %s %s: the reference answered instead of panicking; the pin carries the fix (eshu-hq/eshu#12041), so the carve-out ends", route, body)
			}
		}
	})

	t.Run("flag on answers the fixed local 500 with zero core contact", func(t *testing.T) {
		on := h.dest(t, contentDestOptions{env: onlyContentFlag(route, "true"), coreDown: true})
		for _, body := range contentFilesLinesPanicRows {
			got, core, library := on.serve(contentLivePost(route, body))
			if got.status != http.StatusInternalServerError || core != 0 || library != 1 || !strings.Contains(got.body, contentLibraryPanicBody) {
				t.Errorf("ON POST %s: %d (core %d library %d) %s, want the fixed 500 from the library only", body, got.status, core, library, got.body)
			}
		}
		rows := strconv.Itoa(len(contentFilesLinesPanicRows))
		if want := `eshu_api_content_library_panics_total{route="` + route + `"} ` + rows; !strings.Contains(on.metrics(t), want) {
			t.Errorf("metrics lack %s\n%s", want, on.metrics(t))
		}
		logs := on.logs.String()
		if n := strings.Count(logs, "content compute library panicked; contained"); n != len(contentFilesLinesPanicRows) {
			t.Errorf("panic log lines = %d, want one per row (%d)\n%s", n, len(contentFilesLinesPanicRows), logs)
		}
		spans := canary.ended(t, on.rt.tel)
		errored := 0
		for _, s := range spans {
			if s.Name == "eshu-api.content.local" && s.Status.Code == codes.Error {
				errored++
			}
		}
		if errored != len(contentFilesLinesPanicRows) {
			t.Errorf("content spans with an error status = %d, want one per row (%d)", errored, len(contentFilesLinesPanicRows))
		}
		for _, leaked := range []string{"slice bounds out of range", "repo-alpha", "src/main.go", "notes/plain.txt"} {
			if strings.Contains(logs, leaked) {
				t.Errorf("the logs carry %q: no panic value text or request value may reach them\n%s", leaked, logs)
			}
			if text := g6aSpanText(contentDestOwnedSpans(spans)); strings.Contains(text, leaked) {
				t.Errorf("a dest-owned span carries %q: no panic value text or request value may reach it\n%s", leaked, text)
			}
		}
		// Open finding, not dest-owned: the pinned library's own
		// postgres.query span (tracer from the otel global) gets the
		// SDK's exception event with the panic value text when its
		// deferred End runs during the panic.
		if text := g6aSpanText(spans); strings.Contains(text, "slice bounds out of range") {
			t.Logf("library-owned span carries the panic value text (open finding): %d spans", strings.Count(text, "exception.message="))
		}
	})

	t.Run("flag off relays and answers the relay's 503", func(t *testing.T) {
		off := h.dest(t, contentDestOptions{env: onlyContentFlag(route, "false")})
		for _, body := range contentFilesLinesPanicRows {
			got, core, library := off.serve(contentLivePost(route, body))
			if got.status != http.StatusServiceUnavailable || core != 1 || library != 0 || !strings.Contains(got.body, "eshu-api: core is unavailable") {
				t.Errorf("OFF POST %s: %d (core %d library %d) %s, want the relay's 503 after one core call", body, got.status, core, library, got.body)
			}
		}
	})
}

// contentReferencePanics serves one request on the reference library
// mux directly and reports whether it panicked.
func contentReferencePanics(h *contentLive, path, body string) (panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	serveContentLive(h.reference, contentLivePost(path, body))
	return false
}

// contentDestOwnedSpanNames are the spans dest itself opens around a
// content library call: the lane span and the reader pool's store span.
var contentDestOwnedSpanNames = map[string]bool{"eshu-api.content.local": true, "content read": true}

// contentDestOwnedSpans keeps the dest-owned spans of spans.
func contentDestOwnedSpans(spans tracetest.SpanStubs) tracetest.SpanStubs {
	var out tracetest.SpanStubs
	for _, s := range spans {
		if contentDestOwnedSpanNames[s.Name] {
			out = append(out, s)
		}
	}
	return out
}

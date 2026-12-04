// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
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
	// Six-digit line numbers on a long file, so the span and log scan
	// can tell a leaked request value (or the panic's [654320:123457])
	// apart from a stack frame's file:line, which never reaches six
	// digits in Go source.
	`{"repo_id":"repo-alpha","relative_path":"notes/long.txt","start_line":654321,"end_line":123457}`,
}

// contentPanicLeakMarkers are texts no exported span or log line may
// carry after a contained panic: the panic value text and the long
// row's request values and slice indices. The panic's Go type
// (runtime.boundsError) is allowed on the lane log and the lane span's
// eshu.panic.type attribute (panic containment ruling on
// eshu-hq/eshu-api#403); any exception event, which is where the SDK
// would put it alongside the value, fails separately.
var contentPanicLeakMarkers = []string{
	"slice bounds out of range", "654321", "654320", "123457", "repo-alpha", "notes/long.txt", "src/main.go",
}

// contentLongFileLines is the long file's line count: above the long
// row's start_line, so that row is inside the file.
const contentLongFileLines = 654400

// contentLogTime matches the slog JSON record timestamp: the leading
// field of each line. It is anchored so a user attribute also named
// "time" keeps its value and stays inside the leak scan.
var contentLogTime = regexp.MustCompile(`(?m)^\{"time":"[^"]*"`)

// contentUntimedLogs returns slog JSON log lines with their record
// timestamps blanked, so the leak scan never matches timestamp digits.
func contentUntimedLogs(logs string) string {
	return contentLogTime.ReplaceAllString(logs, `{"time":""`)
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
// span error per row, and no span exported in that window, the
// library's own included, carries an exception event, the panic value
// text, or the request's line values (eshu-api's tracer provider does
// not record panics). With the flag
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
	var long strings.Builder
	for range contentLongFileLines {
		long.WriteString("r\n")
	}
	h.db.exec(t, `INSERT INTO content_files (repo_id, relative_path, commit_sha, content, content_hash, line_count, language,
    indexed_at, artifact_type)
VALUES ('repo-alpha', 'notes/long.txt', 'c0ffee', $1, md5($1), $2, 'text', now(), NULL)`, long.String(), contentLongFileLines)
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
		earlier := len(canary.ended(t, on.rt.tel))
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
		// Every span exported while the flag-on lane served the panic
		// rows, the library's own postgres.query spans included (the
		// reference's spans before this window are not dest's).
		window := canary.ended(t, on.rt.tel)[earlier:]
		errored, messages := 0, 0
		for _, span := range window {
			if span.Name == "eshu-api.content.local" && span.Status.Code == codes.Error {
				errored++
			}
			for _, ev := range span.Events {
				if ev.Name == "exception" {
					t.Errorf("span %s carries an exception event: a contained panic records no panic value", span.Name)
				}
				for _, kv := range ev.Attributes {
					if kv.Key == "exception.message" {
						messages++
					}
				}
			}
		}
		if errored != len(contentFilesLinesPanicRows) {
			t.Errorf("content spans with an error status = %d, want one per row (%d)", errored, len(contentFilesLinesPanicRows))
		}
		t.Logf("%d spans exported for %d panic rows, %d with exception.message", len(window), len(contentFilesLinesPanicRows), messages)
		text := g6aSpanText(window)
		// Log timestamps carry arbitrary millisecond digits: scan the
		// log lines without them.
		untimed := contentUntimedLogs(logs)
		for _, leaked := range contentPanicLeakMarkers {
			if strings.Contains(untimed, leaked) {
				t.Errorf("the logs carry %q: no panic value text or request value may reach them\n%s", leaked, logs)
			}
			for _, line := range strings.Split(text, "\n") {
				if strings.Contains(line, leaked) {
					t.Errorf("an exported span carries %q: no panic value text or request value may reach spans\n%s", leaked, line)
				}
			}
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

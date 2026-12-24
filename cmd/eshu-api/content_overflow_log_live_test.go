// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/api"
)

// contentOverflowLine is a request integer past int4, and
// contentOverflowExponent the form a float64 of it prints in when it was
// decoded into any before being formatted.
const (
	contentOverflowLine     = "4242424242"
	contentOverflowExponent = "4.242424242e+09"
)

// contentCarriesOverflow reports whether text holds the past-int4
// request integer. Sinks are scanned as raw text, never decoded; logs
// go through contentUntimedLogs first.
func contentCarriesOverflow(text string) bool {
	return strings.Contains(text, contentOverflowLine) || strings.Contains(text, contentOverflowExponent)
}

// TestContentOverflowScanSeesNumbers pins the past-int4 leak scan on
// real slog JSON output: the number is found as an integer, a float, in
// a group or slice, behind a duplicate key, under a user attribute named
// time, and in exponent form. The record timestamp, rewritten here to
// hold the number, is not counted.
func TestContentOverflowScanSeesNumbers(t *testing.T) {
	t.Parallel()

	const n = 4242424242
	stampNumber := &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 && a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime {
			return slog.String(slog.TimeKey, contentOverflowLine)
		}
		return a
	}}
	for _, c := range []struct {
		name  string
		attrs []any
		want  bool
	}{
		{"no number", []any{slog.Int("line", 1)}, false},
		{"integer", []any{slog.Int("cursor_start_line", n)}, true},
		{"float", []any{slog.Float64("cursor_start_line", n)}, true},
		{"nested group", []any{slog.Group("cursor", slog.Group("page", slog.Int("start_line", n)))}, true},
		{"slice", []any{slog.Any("lines", []int{1, n})}, true},
		{"duplicate key", []any{slog.Int("line", n), slog.Int("line", 1)}, true},
		{"user time attribute", []any{slog.String(slog.TimeKey, contentOverflowLine)}, true},
		{"exponent text", []any{slog.String("value", "start_line 4.242424242e+09")}, true},
	} {
		var logs bytes.Buffer
		slog.New(slog.NewJSONHandler(&logs, stampNumber)).Error("m", c.attrs...)
		// The rewritten stamp is the leading field, a string like the
		// real one, so the shared timestamp strip removes it.
		if got := contentCarriesOverflow(contentUntimedLogs(logs.String())); got != c.want {
			t.Errorf("%s: carries = %v, want %v: %s", c.name, got, c.want, logs.String())
		}
	}
}

// contentPointOverflowRequests send a number past int4 to every point
// read: in start_line and end_line where the route takes them (200 from
// the library, executing a postgres.query span) and as an unknown field
// elsewhere (rejected pre-SQL with 400 under strict JSON decoding since
// coreserve v0.9.7 / eshu-hq/eshu#12278, so zero postgres.query spans).
// nul is a body whose NUL byte makes the same route's statement fail.
var contentPointOverflowRequests = []struct {
	route, body, nul string
	wantStatus       int
	wantQuery        bool
}{
	{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242,"end_line":4242424242}`, contentPointNULFile, http.StatusBadRequest, false},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242,"end_line":4242424242}`, contentPointNULFile, http.StatusOK, true},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":1,"end_line":4242424242}`, contentPointNULFile, http.StatusOK, true},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242}`, contentPointNULFile, http.StatusOK, true},
	{"/api/v0/content/entities/read", `{"entity_id":"content-entity-main","start_line":4242424242,"end_line":4242424242}`, `{"entity_id":"content-entity-main\u0000"}`, http.StatusBadRequest, false},
}

// contentPointNULFile is the file point reads' NUL-byte body.
const contentPointNULFile = `{"repo_id":"repo-alpha","relative_path":"src/main.go\u0000"}`

// TestContentPointReadOverflowLive proves the point reads never leak a
// request integer past int4: files/lines answers 200 from the library
// (with a library postgres.query span) while files/read and
// entities/read reject the unknown line fields pre-SQL with 400 (zero
// postgres.query spans), all with core unreachable, no
// postgres.store.error record, and the number reaching no response body,
// dest log line, slog.Default line, metric, or span exported in its
// window. So the absence checks are not blind, the window must hold the
// call's own eshu-api.content.local span (and a library postgres.query
// span on files/lines), the dest log must hold the call's request line,
// a NUL byte must then make the same server write the store-error
// record, and a line written to slog.Default must reach its capture. It
// needs ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres-content CI job selects it by name and fails on a skip.
func TestContentPointReadOverflowLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the point read overflow needs a live database")
	}
	canary := recordCanarySpans(t)
	defaultLog := captureDefaultLog(t)
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))

	const control = "content point read default log control"
	for _, request := range contentPointOverflowRequests {
		on := h.dest(t, contentDestOptions{env: map[string]string{contentEmbedderEnv: "hash"}, coreDown: true})
		before := len(canary.ended(t, on.rt.tel))
		logBefore, defaultBefore := on.logs.Len(), defaultLog.Len()
		got, core, library := on.serve(contentLivePost(request.route, request.body))
		if got.status != request.wantStatus || core != 0 || library != 1 {
			t.Errorf("POST %s %s: %d (core %d library %d) %s, want %d from the library", request.route, request.body, got.status, core, library, got.body, request.wantStatus)
		}
		window := canary.ended(t, on.rt.tel)[before:]
		n := contentSpanCounts(window, request.route)
		if n.local != 1 || (request.wantQuery && n.query == 0) || (!request.wantQuery && n.query != 0) {
			t.Errorf("POST %s %s: %d eshu-api.content.local and %d postgres.query spans in the scanned window, want 1 and wantQuery=%v", request.route, request.body, n.local, n.query, request.wantQuery)
		}
		if lines := on.logs.String()[logBefore:]; !strings.Contains(lines, `"msg":"api request"`) {
			t.Errorf("POST %s %s: the scanned log lacks the call's request line: %q", request.route, request.body, lines)
		}
		sinks := map[string]string{
			"body":        got.body,
			"logs":        contentUntimedLogs(on.logs.String()),
			"default log": contentUntimedLogs(defaultLog.String()[defaultBefore:]),
			"metrics":     on.metrics(t),
			"spans":       g6aSpanText(window),
		}
		for sink, text := range sinks {
			if contentCarriesOverflow(text) || strings.Contains(text, searchStoreErrorEvent) {
				t.Errorf("POST %s %s: %s carry the number or a store-error record\n%s", request.route, request.body, sink, text)
			}
		}

		on.serve(contentLivePost(request.route, request.nul))
		if !strings.Contains(on.logs.String(), searchStoreErrorEvent) {
			t.Errorf("POST %s %s wrote no %s record: the absence checks above prove nothing\n%s", request.route, request.nul, searchStoreErrorEvent, on.logs)
		}
		slog.Default().Info(control)
		if !strings.Contains(defaultLog.String()[defaultBefore:], control) {
			t.Errorf("POST %s %s: slog.Default no longer reaches its capture, so its scan proves nothing", request.route, request.body)
		}
	}
}

// TestContentOverflowStoreRecordLive pins the pre-SQL 400 rejection for a
// cursor start_line past int4 on the dockerfile-installs and php-config
// searches (since coreserve v0.9.0 / eshu-hq/eshu#12168): both routes validate
// cursor.StartLine <= math.MaxInt32 before touching PostgreSQL, so the library
// answers 400 equal to the forward in status, headers and body, writes zero
// postgres.query spans and zero postgres.store.error records, and echoes
// neither the number nor any request string. It needs ESHU_TEST_PG_DSN naming
// a superuser on a throwaway cluster; the live-postgres-content CI job selects
// it by name and fails on a skip.
func TestContentOverflowStoreRecordLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the overflow store record needs a live database")
	}
	canary := recordCanarySpans(t)
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))

	const name, repo, path, entity = "canary-selector-3a7c", "repo-canary-5e1d", "canary/path-9b2f.go", "entity-canary-c4d2"
	const line = 4242424242
	cursor := contentPHPCursor("php_directive:"+name, repo, repo, path, line, entity)
	for _, c := range []struct {
		route, body, message string
		values               []string // request strings the 400 body must not echo
	}{
		{
			contentDockerfileInstallsPath,
			contentDockerfileCursorBody(path, repo, repo, path, line, entity),
			"cursor start_line must be between 1 and 2147483647",
			[]string{path, repo, entity, contentDockerfileBasis(path, repo)},
		},
		{
			contentPHPConfigPath,
			`{"directive":"` + name + `","repo_id":"` + repo + `","limit":2,"cursor":"` + cursor + `"}`,
			"invalid cursor",
			[]string{name, repo, path, entity, cursor},
		},
	} {
		t.Run(c.route, func(t *testing.T) {
			off := h.dest(t, contentDestOptions{env: map[string]string{contentEmbedderEnv: "hash"}, noDSN: true})
			on := h.dest(t, contentDestOptions{env: map[string]string{contentEmbedderEnv: "hash"}, coreDown: true})
			start := len(canary.ended(t, on.rt.tel))
			offGot, forwarded, _ := off.serve(contentLivePost(c.route, c.body))
			before := len(canary.ended(t, on.rt.tel))
			if offGot.status != http.StatusServiceUnavailable || forwarded != 0 {
				t.Errorf("OFF POST %s = %d (forwarded %d), want 503/0", c.route, offGot.status, forwarded)
			}
			if contentQuerySpanHoldsOverflow(canary.ended(t, on.rt.tel)[start:before]) {
				t.Errorf("flag-OFF recorded a postgres.query overflow exception; expected local 503")
			}
			if logs := off.logs.String(); !strings.Contains(logs, `"msg":"api request"`) || strings.Contains(logs, searchStoreErrorEvent) {
				t.Errorf("flag-OFF log lacks the request line or carries a %s record on eshu-api:\n%s", searchStoreErrorEvent, logs)
			}
			want := contentAnswerOf(serveContentLive(coreAPIChain(h.reference, api.DefaultV0Sunset), contentLivePost(c.route, c.body)))
			got, core, library := on.serve(contentLivePost(c.route, c.body))
			assertContentNoQuerySpans(t, canary.ended(t, on.rt.tel)[before:])
			if got.status != http.StatusBadRequest || !strings.Contains(got.body, c.message) || core != 0 || library != 1 {
				t.Fatalf("POST %s: %d (core %d library %d) %s, want 400 %q from the library", c.route, got.status, core, library, got.body, c.message)
			}
			if d := diffContentAnswers(got, want); d != "" {
				t.Errorf("POST %s: ON differs from reference: %s", c.route, d)
			}
			if contentCarriesOverflow(got.body) {
				t.Errorf("response carries the number: %s", got.body)
			}
			for _, value := range c.values {
				if strings.Contains(got.body, value) {
					t.Errorf("response carries the request value %q: %s", value, got.body)
				}
			}
			records := 0
			for raw := range strings.Lines(on.logs.String()) {
				var record map[string]any
				if err := json.Unmarshal([]byte(raw), &record); err != nil {
					t.Fatalf("log line %q: %v", raw, err)
				}
				if record["event_name"] == searchStoreErrorEvent {
					records++
				}
			}
			if records != 0 {
				t.Errorf("%s records = %d, want 0 (rejected pre-SQL)\n%s", searchStoreErrorEvent, records, on.logs)
			}
		})
	}
}

// contentQuerySpanHoldsOverflow reports whether a postgres.query span
// in window records an exception message holding the past-int4 number.
func contentQuerySpanHoldsOverflow(window tracetest.SpanStubs) bool {
	for _, span := range window {
		if span.Name != "postgres.query" {
			continue
		}
		for _, event := range span.Events {
			for _, kv := range event.Attributes {
				if kv.Key == "exception.message" && contentCarriesOverflow(kv.Value.AsString()) {
					return true
				}
			}
		}
	}
	return false
}

// assertContentNoQuerySpans verifies that a pre-SQL 400 rejection neither
// executes a library postgres.query span nor records any span exception.
func assertContentNoQuerySpans(t *testing.T, window tracetest.SpanStubs) {
	t.Helper()
	for _, span := range window {
		if span.Name == "postgres.query" {
			t.Errorf("unexpected postgres.query span on pre-SQL 400 path")
		}
		for _, event := range span.Events {
			for _, kv := range event.Attributes {
				if kv.Key == "exception.message" {
					t.Errorf("unexpected span %s exception.message = %q on pre-SQL 400 path", span.Name, kv.Value.AsString())
				}
			}
		}
	}
}

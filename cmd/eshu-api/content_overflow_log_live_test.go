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
// read, in start_line and end_line where the route takes them and as an
// ignored field elsewhere. nul is a body whose NUL byte makes the same
// route's statement fail.
var contentPointOverflowRequests = []struct{ route, body, nul string }{
	{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242,"end_line":4242424242}`, contentPointNULFile},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242,"end_line":4242424242}`, contentPointNULFile},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":1,"end_line":4242424242}`, contentPointNULFile},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242}`, contentPointNULFile},
	{"/api/v0/content/entities/read", `{"entity_id":"content-entity-main","start_line":4242424242,"end_line":4242424242}`, `{"entity_id":"content-entity-main\u0000"}`},
}

// contentPointNULFile is the file point reads' NUL-byte body.
const contentPointNULFile = `{"repo_id":"repo-alpha","relative_path":"src/main.go\u0000"}`

// TestContentPointReadOverflowLive proves the point reads never leak a
// request integer past int4: each flag-on request answers 200 from the
// library with core unreachable, writes no postgres.store.error record,
// and the number reaches no dest log line, slog.Default line, metric, or
// span exported in its window. So the absence checks are not blind, the
// window must hold the call's own eshu-api.content.local span and a
// library postgres.query span, the dest log must hold the call's request
// line, a NUL byte must then make the same server write the store-error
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
		on := h.dest(t, contentDestOptions{env: onlyContentFlag(request.route, "true"), coreDown: true})
		before := len(canary.ended(t, on.rt.tel))
		logBefore, defaultBefore := on.logs.Len(), defaultLog.Len()
		got, core, library := on.serve(contentLivePost(request.route, request.body))
		if got.status != http.StatusOK || core != 0 || library != 1 {
			t.Errorf("POST %s %s: %d (core %d library %d) %s, want 200 from the library", request.route, request.body, got.status, core, library, got.body)
		}
		window := canary.ended(t, on.rt.tel)[before:]
		if n := contentSpanCounts(window, request.route); n.local != 1 || n.query == 0 {
			t.Errorf("POST %s %s: %d eshu-api.content.local and %d postgres.query spans in the scanned window, want 1 and at least 1", request.route, request.body, n.local, n.query)
		}
		if lines := on.logs.String()[logBefore:]; !strings.Contains(lines, `"msg":"api request"`) {
			t.Errorf("POST %s %s: the scanned log lacks the call's request line: %q", request.route, request.body, lines)
		}
		sinks := map[string]string{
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

// TestContentOverflowStoreRecordLive pins the record a cursor start_line
// past int4 still writes on the dockerfile-installs and php-config
// searches: the fixed 500 from the library, equal to the forward's in
// status, headers and body, and exactly one postgres.store.error record,
// at WARN (the callers must not be able to write ERROR records), with no
// SQLSTATE and the driver text withheld. The 500 body carries neither
// the number nor a string value of the request, and the span errors stay
// the connector's fixed text (assertContentBoundedSpanErrors).
// TestContentFlippedTelemetryLive proves the number reaches no dest log
// line, metric, or span. The flag-off forward writes no store record on
// eshu-api. The harness reference stands for core-api, whose content
// pool at the pin is unbounded: on the forward a postgres.query span
// exception event holds the number. It needs ESHU_TEST_PG_DSN naming a
// superuser on a throwaway cluster; the live-postgres-content CI job
// selects it by name and fails on a skip.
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
		values               []string // request strings the 500 body must not echo
	}{
		{
			contentDockerfileInstallsPath,
			contentDockerfileCursorBody(path, repo, repo, path, line, entity),
			"Dockerfile install search failed",
			[]string{path, repo, entity, contentDockerfileBasis(path, repo)},
		},
		{
			contentPHPConfigPath,
			`{"directive":"` + name + `","repo_id":"` + repo + `","limit":2,"cursor":"` + cursor + `"}`,
			"content entity search failed",
			[]string{name, repo, path, entity, cursor},
		},
	} {
		t.Run(c.route, func(t *testing.T) {
			off := h.dest(t, contentDestOptions{env: onlyContentFlag(c.route, "false")})
			on := h.dest(t, contentDestOptions{env: onlyContentFlag(c.route, "true"), coreDown: true})
			start := len(canary.ended(t, on.rt.tel))
			want, forwarded, _ := off.serve(contentLivePost(c.route, c.body))
			before := len(canary.ended(t, on.rt.tel))
			if !contentQuerySpanHoldsOverflow(canary.ended(t, on.rt.tel)[start:before]) {
				t.Errorf("no postgres.query exception event of the forward holds the number: the declared core-side fact no longer holds")
			}
			if logs := off.logs.String(); !strings.Contains(logs, `"msg":"api request"`) || strings.Contains(logs, searchStoreErrorEvent) {
				t.Errorf("forward log lacks the request line or carries a %s record on eshu-api:\n%s", searchStoreErrorEvent, logs)
			}
			got, core, library := on.serve(contentLivePost(c.route, c.body))
			assertContentBoundedSpanErrors(t, canary.ended(t, on.rt.tel)[before:])
			if got.status != http.StatusInternalServerError || !strings.Contains(got.body, c.message) || core != 0 || library != 1 {
				t.Fatalf("POST %s: %d (core %d library %d) %s, want the fixed 500 %q from the library", c.route, got.status, core, library, got.body, c.message)
			}
			if d := diffContentAnswers(got, want); forwarded != 1 || d != "" {
				t.Errorf("POST %s: %d core hits on the forward, want 1; ON differs from it: %s", c.route, forwarded, d)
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
				if record["event_name"] != searchStoreErrorEvent {
					continue
				}
				records++
				if record["level"] != slog.LevelWarn.String() || record["postgres_store.sqlstate"] != "" {
					t.Errorf("store record level %v sqlstate %q, want WARN and empty: %s", record["level"], record["postgres_store.sqlstate"], raw)
				}
				if text, _ := record["postgres_store.error"].(string); !strings.HasPrefix(text, "driver error text withheld; types=") {
					t.Errorf("postgres_store.error = %q, want the driver text withheld", text)
				}
			}
			if records != 1 {
				t.Errorf("%s records = %d, want exactly 1\n%s", searchStoreErrorEvent, records, on.logs)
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

// contentBoundedStoreText is the bounded connector's fixed error text.
const contentBoundedStoreText = "postgres store statement failed"

// assertContentBoundedSpanErrors requires exactly one library
// postgres.query span in window to record the connector's fixed text,
// and every exception message in window to end with it (the handler
// wraps the error with its own fixed prefix).
func assertContentBoundedSpanErrors(t *testing.T, window tracetest.SpanStubs) {
	t.Helper()
	store := 0
	for _, span := range window {
		for _, event := range span.Events {
			for _, kv := range event.Attributes {
				if kv.Key != "exception.message" {
					continue
				}
				text := kv.Value.AsString()
				if span.Name == "postgres.query" && text == contentBoundedStoreText {
					store++
				}
				if !strings.HasSuffix(text, contentBoundedStoreText) {
					t.Errorf("span %s exception.message = %q, want the fixed %q", span.Name, text, contentBoundedStoreText)
				}
			}
		}
	}
	if store != 1 {
		t.Errorf("postgres.query spans recording %q = %d, want 1", contentBoundedStoreText, store)
	}
}

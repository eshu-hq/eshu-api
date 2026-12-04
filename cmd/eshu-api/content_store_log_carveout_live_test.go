// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// The store-error log carve-out (contracts/content-search-dockerfile-php-compute.md).
const (
	// contentOverflowLine is a cursor start_line past int4.
	contentOverflowLine = "4242424242"
	// contentBoundedStoreText is the bounded connector's fixed error text.
	contentBoundedStoreText = "postgres store statement failed"
	// contentStoreErrorEvent names the bounded connector's log record.
	contentStoreErrorEvent = "postgres.store.error"
	// contentStoreErrorKey is that record's driver-text attribute.
	contentStoreErrorKey = "postgres_store.error"
)

// contentLogRecordTime matches the timestamp slog's JSON handler writes
// first on each record. A later attribute or group named time stays.
var contentLogRecordTime = regexp.MustCompile(`(?m)^\{"time":"[^"]*"`)

// contentOverflowRequest is one carve-out request: body carries
// contentOverflowLine as its cursor start_line and a distinct string
// canary in every other body and cursor field; message is the route's
// fixed 500 text.
type contentOverflowRequest struct {
	route, body, message string
	canaries             []string
}

// contentOverflowRequests are the two exposed routes. The library
// requires a scoped php-config cursor to repeat the body's repo_id, so
// those two fields share one canary.
func contentOverflowRequests() []contentOverflowRequest {
	const pkg, repo, afterRepo = "zz-canary-package", "repo-canary-df-scope", "repo-canary-df-after"
	const path, entity, extra = "canary/df-after-path", "canary-df-after-entity", "canary-df-extra"
	dockerfile := fmt.Sprintf(`{"package":"%s","repo_id":"%s","limit":2,"extra":"%s","cursor":{"basis":"%s","repo_id":"%s","relative_path":"%s","start_line":%s,"entity_id":"%s"}}`,
		pkg, repo, extra, contentDockerfileBasis(pkg, repo), afterRepo, path, contentOverflowLine, entity)

	const directive, phpRepo = "canary-php-directive", "repo-canary-php-scope"
	const phpPath, phpEntity, phpExtra = "canary/php-after-path", "canary-php-after-entity", "canary-php-extra"
	cursor := contentPHPCursor("php_directive:"+directive, phpRepo, phpRepo, phpPath, 4242424242, phpEntity)
	php := fmt.Sprintf(`{"directive":"%s","repo_id":"%s","limit":2,"extra":"%s","cursor":"%s"}`, directive, phpRepo, phpExtra, cursor)

	return []contentOverflowRequest{
		{
			contentDockerfileInstallsPath, dockerfile, "Dockerfile install search failed",
			[]string{pkg, repo, afterRepo, path, entity, extra, contentDockerfileBasis(pkg, repo)},
		},
		{
			contentPHPConfigPath, php, "content entity search failed",
			[]string{directive, phpRepo, phpPath, phpEntity, phpExtra, cursor},
		},
	}
}

// contentPointOverflowRequests send the same number to every point
// read, in start_line and end_line where the route takes them and as an
// ignored field elsewhere.
var contentPointOverflowRequests = []struct{ route, body string }{
	{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242,"end_line":4242424242}`},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242,"end_line":4242424242}`},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":1,"end_line":4242424242}`},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242}`},
	{"/api/v0/content/entities/read", `{"entity_id":"content-entity-main","start_line":4242424242,"end_line":4242424242}`},
}

// TestContentStoreErrorLogCarveOutLive pins the one declared log
// carve-out of the content lane. On the dockerfile-installs and
// php-config searches a cursor start_line past int4 fails in pgx
// argument encoding; the answer is the same fixed 500 as the forward's,
// but eshu-api's bounded connector logs one postgres.store.error record
// at ERROR, with an empty SQLSTATE, whose driver text quotes the number.
// That assertion is positive on purpose: a pin that scrubs the text
// turns this test red, and the carve-out ends then. The number reaches
// no other log attribute or record, no metric, and no exported span;
// every span error text is the connector's fixed one; no string canary
// reaches anything. The point reads do not share the carve-out: the same
// number gives no store record and reaches no log, metric, or span.
// The harness reference stands for core-api, whose content pool at the
// pin is unbounded: on the forward its span carries the number. It needs
// ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres-content CI job selects it by name and fails on a skip.
func TestContentStoreErrorLogCarveOutLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the store-error log carve-out needs a live database")
	}
	canary := recordCanarySpans(t)
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))

	for _, request := range contentOverflowRequests() {
		t.Run(request.route, func(t *testing.T) { assertContentOverflowCarveOut(t, h, canary, request) })
	}

	t.Run("the point reads do not share the carve-out", func(t *testing.T) {
		for _, request := range contentPointOverflowRequests {
			on := h.dest(t, contentDestOptions{env: onlyContentFlag(request.route, "true"), coreDown: true})
			before := len(canary.ended(t, on.rt.tel))
			got, core, library := on.serve(contentLivePost(request.route, request.body))
			if got.status != http.StatusOK || core != 0 || library != 1 {
				t.Errorf("POST %s %s: %d (core %d library %d) %s, want 200 from the library", request.route, request.body, got.status, core, library, got.body)
			}
			spans := g6aSpanText(canary.ended(t, on.rt.tel)[before:])
			for sink, text := range map[string]string{"logs": contentUntimedLogs(on), "metrics": on.metrics(t), "spans": spans} {
				if strings.Contains(text, contentOverflowLine) || strings.Contains(text, contentStoreErrorEvent) {
					t.Errorf("POST %s %s: %s carry the number or a store-error record\n%s", request.route, request.body, sink, text)
				}
			}
		}
	})
}

// assertContentOverflowCarveOut runs the carve-out proof for one route.
func assertContentOverflowCarveOut(t *testing.T, h *contentLive, canary *spanCanary, request contentOverflowRequest) {
	t.Helper()
	off := h.dest(t, contentDestOptions{env: onlyContentFlag(request.route, "false")})
	on := h.dest(t, contentDestOptions{env: onlyContentFlag(request.route, "true"), coreDown: true})

	start := len(canary.ended(t, on.rt.tel))
	want, offCore, _ := off.serve(contentLivePost(request.route, request.body))
	middle := len(canary.ended(t, on.rt.tel))
	got, onCore, onLibrary := on.serve(contentLivePost(request.route, request.body))
	ended := canary.ended(t, on.rt.tel)
	if offCore != 1 || onCore != 0 || onLibrary != 1 {
		t.Fatalf("core hits off %d on %d, library %d; want the forward off and the library on", offCore, onCore, onLibrary)
	}
	if got.status != http.StatusInternalServerError || !strings.Contains(got.body, request.message) {
		t.Errorf("ON = %d %s, want the fixed 500 %q", got.status, got.body, request.message)
	}
	if d := diffContentAnswers(got, want); d != "" {
		t.Errorf("ON differs from the forward: %s", d)
	}

	// Core's side, as the reference stands for it.
	if !strings.Contains(g6aSpanText(ended[start:middle]), contentOverflowLine) {
		t.Errorf("the forward's reference spans lack the number: the declared core-side fact no longer holds")
	}
	if strings.Contains(off.logs.String(), contentStoreErrorEvent) {
		t.Errorf("the forward wrote a store-error record on eshu-api:\n%s", off.logs)
	}

	records := 0
	for _, line := range contentLogLines(t, on.logs.String()) {
		record := line.fields
		if record["event_name"] == contentStoreErrorEvent {
			records++
			if record["level"] != "ERROR" || record["postgres_store.sqlstate"] != "" {
				t.Errorf("store record level %v sqlstate %q, want ERROR and empty", record["level"], record["postgres_store.sqlstate"])
			}
			if text, _ := record[contentStoreErrorKey].(string); !strings.Contains(text, contentOverflowLine) {
				t.Errorf("%s = %q, want the number; if the pin scrubs it, the carve-out ends", contentStoreErrorKey, text)
			}
		}
		if extra := contentLogOverflowCount(line); extra != 0 {
			t.Errorf("log line carries the number %d time(s) outside the declared store error: %s", extra, line.raw)
		}
	}
	if records != 1 {
		t.Errorf("postgres.store.error records = %d, want exactly 1\n%s", records, on.logs)
	}

	window := ended[middle:]
	assertContentBoundedSpanErrors(t, window)
	metrics, spans := on.metrics(t), g6aSpanText(window)
	for sink, text := range map[string]string{"metrics": metrics, "spans": spans} {
		if strings.Contains(text, contentOverflowLine) {
			t.Errorf("%s carry the number\n%s", sink, text)
		}
	}
	for _, value := range request.canaries {
		for sink, text := range map[string]string{"logs": on.logs.String(), "metrics": metrics, "spans": spans, "response": got.body} {
			if strings.Contains(text, value) {
				t.Errorf("%s carry the request value %q\n%s", sink, value, text)
			}
		}
	}
}

// assertContentBoundedSpanErrors requires the library's store span to
// record exactly the fixed connector text, and every other exception
// message in the window to end with it (the handler wraps the error with
// its own fixed prefix).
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

// contentLogLine is one JSON log line: its raw text and its decode. The
// decode keeps only the last of duplicate keys, which slog writes as
// given, so a scan for a value reads raw.
type contentLogLine struct {
	raw    string
	fields map[string]any
}

// contentLogOverflowCount counts the copies of contentOverflowLine on
// line's raw text, less the record timestamp (arbitrary digits) and, on
// the store record, the copies in the declared contentStoreErrorKey.
// slog writes integers and integer-valued floats of this size as plain
// digits, so the text scan sees both.
func contentLogOverflowCount(line contentLogLine) int {
	count := strings.Count(contentLogRecordTime.ReplaceAllString(line.raw, `{"time":""`), contentOverflowLine)
	if line.fields["event_name"] == contentStoreErrorEvent {
		text, _ := line.fields[contentStoreErrorKey].(string)
		count -= strings.Count(text, contentOverflowLine)
	}
	return count
}

// contentLogLines splits logs into its JSON log lines.
func contentLogLines(t *testing.T, logs string) []contentLogLine {
	t.Helper()
	var out []contentLogLine
	scanner := bufio.NewScanner(strings.NewReader(logs))
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for scanner.Scan() {
		line := contentLogLine{raw: scanner.Text()}
		if err := json.Unmarshal(scanner.Bytes(), &line.fields); err != nil {
			t.Fatalf("log line is not JSON: %v: %s", err, line.raw)
		}
		out = append(out, line)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan logs: %v", err)
	}
	return out
}

// contentUntimedLogs is d's log text without the record timestamps,
// whose digits are arbitrary.
func contentUntimedLogs(d *contentDest) string {
	return contentLogRecordTime.ReplaceAllString(d.logs.String(), `{"time":""`)
}

// TestContentLogOverflowCountSeesNumbers pins the carve-out's log scan on
// real slog JSON output: the number is found as an integer, a float, in
// a group or slice, behind a duplicate key or group, and under a user
// attribute or group named time. The record timestamp, rewritten here to
// hold the number, and the declared store error are not counted.
func TestContentLogOverflowCountSeesNumbers(t *testing.T) {
	const n = 4242424242
	stampNumber := &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 && a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime {
			return slog.String(slog.TimeKey, contentOverflowLine)
		}
		return a
	}}
	store := []any{slog.String("event_name", contentStoreErrorEvent), slog.String(contentStoreErrorKey, contentOverflowLine)}
	withStore := func(extra slog.Attr) []any { return append(slices.Clone(store), extra) }
	cases := []struct {
		name  string
		attrs []any
		want  int
	}{
		{"no number", []any{slog.Int("line", 1)}, 0},
		{"integer", []any{slog.Int("cursor_start_line", n)}, 1},
		{"float", []any{slog.Float64("cursor_start_line", n)}, 1},
		{"nested group", []any{slog.Group("cursor", slog.Group("page", slog.Int("start_line", n)))}, 1},
		{"slice", []any{slog.Any("lines", []int{1, n})}, 1},
		{"duplicate key", []any{slog.Int("line", n), slog.Int("line", 1)}, 1},
		{"duplicate group", []any{slog.Group("cursor", slog.Int("start_line", n)), slog.Group("cursor", slog.Int("page", 1))}, 1},
		{"user time attribute", []any{slog.String(slog.TimeKey, contentOverflowLine)}, 1},
		{"time group", []any{slog.Group(slog.TimeKey, slog.Int("start_line", n))}, 1},
		{"store error only", store, 0},
		{"store record with a second copy", withStore(slog.Int("line", n)), 1},
		{"store error hidden by a duplicate", withStore(slog.String(contentStoreErrorKey, "x")), 1},
		{"store error twice", withStore(slog.String(contentStoreErrorKey, contentOverflowLine)), 1},
	}
	for _, tc := range cases {
		var logs bytes.Buffer
		slog.New(slog.NewJSONHandler(&logs, stampNumber)).Error("m", tc.attrs...)
		lines := contentLogLines(t, logs.String())
		if len(lines) != 1 {
			t.Fatalf("%s: lines = %d, want 1", tc.name, len(lines))
		}
		if got := contentLogOverflowCount(lines[0]); got != tc.want {
			t.Errorf("%s: count = %d, want %d: %s", tc.name, got, tc.want, lines[0].raw)
		}
	}
}

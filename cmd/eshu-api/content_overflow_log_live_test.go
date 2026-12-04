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
// ignored field elsewhere.
var contentPointOverflowRequests = []struct{ route, body string }{
	{"/api/v0/content/files/read", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242,"end_line":4242424242}`},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242,"end_line":4242424242}`},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":1,"end_line":4242424242}`},
	{"/api/v0/content/files/lines", `{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":4242424242}`},
	{"/api/v0/content/entities/read", `{"entity_id":"content-entity-main","start_line":4242424242,"end_line":4242424242}`},
}

// TestContentPointReadOverflowLive proves the point reads never leak a
// request integer past int4: each flag-on request answers 200 from the
// library with core unreachable, writes no postgres.store.error record,
// and the number reaches no dest log line, metric, or span exported in
// its window, which must hold the call's own eshu-api.content.local
// span. It needs ESHU_TEST_PG_DSN naming a superuser on a throwaway
// cluster; the live-postgres-content CI job selects it by name and fails
// on a skip.
func TestContentPointReadOverflowLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the point read overflow needs a live database")
	}
	canary := recordCanarySpans(t)
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))

	for _, request := range contentPointOverflowRequests {
		on := h.dest(t, contentDestOptions{env: onlyContentFlag(request.route, "true"), coreDown: true})
		before := len(canary.ended(t, on.rt.tel))
		got, core, library := on.serve(contentLivePost(request.route, request.body))
		if got.status != http.StatusOK || core != 0 || library != 1 {
			t.Errorf("POST %s %s: %d (core %d library %d) %s, want 200 from the library", request.route, request.body, got.status, core, library, got.body)
		}
		window := canary.ended(t, on.rt.tel)[before:]
		if n := contentSpanCounts(window, request.route).local; n != 1 {
			t.Errorf("POST %s %s: %d eshu-api.content.local spans in the scanned window, want 1", request.route, request.body, n)
		}
		sinks := map[string]string{
			"logs": contentUntimedLogs(on.logs.String()), "metrics": on.metrics(t), "spans": g6aSpanText(window),
		}
		for sink, text := range sinks {
			if contentCarriesOverflow(text) || strings.Contains(text, searchStoreErrorEvent) {
				t.Errorf("POST %s %s: %s carry the number or a store-error record\n%s", request.route, request.body, sink, text)
			}
		}
	}
}

// TestContentOverflowStoreRecordLive pins the record a cursor start_line
// past int4 still writes on the dockerfile-installs and php-config
// searches: the fixed 500 from the library, equal to the forward's in
// status, headers and body, and exactly one postgres.store.error record, at WARN (the callers must not be able to
// write ERROR records), with no SQLSTATE and the driver text withheld.
// TestContentFlippedTelemetryLive proves the number reaches no sink. It
// needs ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres-content CI job selects it by name and fails on a skip.
func TestContentOverflowStoreRecordLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the overflow store record needs a live database")
	}
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))

	const name, repo, path, entity = "canary-selector-3a7c", "repo-canary-5e1d", "canary/path-9b2f.go", "entity-canary-c4d2"
	const line = 4242424242
	for _, c := range []struct{ route, body, message string }{
		{
			contentDockerfileInstallsPath,
			contentDockerfileCursorBody(path, repo, repo, path, line, entity),
			"Dockerfile install search failed",
		},
		{
			contentPHPConfigPath,
			`{"directive":"` + name + `","repo_id":"` + repo + `","limit":2,"cursor":"` +
				contentPHPCursor("php_directive:"+name, repo, repo, path, line, entity) + `"}`,
			"content entity search failed",
		},
	} {
		t.Run(c.route, func(t *testing.T) {
			off := h.dest(t, contentDestOptions{env: onlyContentFlag(c.route, "false")})
			on := h.dest(t, contentDestOptions{env: onlyContentFlag(c.route, "true"), coreDown: true})
			want, forwarded, _ := off.serve(contentLivePost(c.route, c.body))
			got, core, library := on.serve(contentLivePost(c.route, c.body))
			if got.status != http.StatusInternalServerError || !strings.Contains(got.body, c.message) || core != 0 || library != 1 {
				t.Fatalf("POST %s: %d (core %d library %d) %s, want the fixed 500 %q from the library", c.route, got.status, core, library, got.body, c.message)
			}
			if d := diffContentAnswers(got, want); forwarded != 1 || d != "" {
				t.Errorf("POST %s: %d core hits on the forward, want 1; ON differs from it: %s", c.route, forwarded, d)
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

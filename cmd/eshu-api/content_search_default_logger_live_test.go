// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// The library content search log lines routed to the injected logger
// the content mux is built with, with zero leaks to slog.Default
// (fixed in coreserve v0.9.1 / eshu-hq/eshu#12171, #12169).

import (
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/contentread"
)

// TestCaptureDefaultLogRestoresLogOutput guards the helper's cleanup:
// slog.SetDefault with the original default handler does not point the
// log package back, so later slog.Default lines would vanish.
func TestCaptureDefaultLogRestoresLogOutput(t *testing.T) {
	writer, flags := log.Writer(), log.Flags()
	t.Run("captured", func(t *testing.T) { captureDefaultLog(t) })
	if log.Writer() != writer || log.Flags() != flags {
		t.Errorf("after the capture the log package writes to %T with flags %d, want %T with %d", log.Writer(), log.Flags(), writer, flags)
	}
}

// jsonLogLines returns the JSON records of text carrying message msg.
func jsonLogLines(t *testing.T, text, msg string) []map[string]any {
	t.Helper()
	var found []map[string]any
	for line := range strings.Lines(text) {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if record["msg"] == msg {
			found = append(found, record)
		}
	}
	return found
}

// assertInjectedLine fails unless injected (the mux's own logger) holds
// exactly one record with msg, at level, with exactly the attribute
// keys, and defaultText (slog.Default) holds none. It also proves the
// search canary leaks to neither sink. It returns the record.
func assertInjectedLine(t *testing.T, defaultText, injected, msg string, level slog.Level, keys ...string) map[string]any {
	t.Helper()
	if leaked := jsonLogLines(t, defaultText, msg); len(leaked) != 0 {
		t.Errorf("default logger has %d %q records, want 0:\n%s", len(leaked), msg, defaultText)
	}
	found := jsonLogLines(t, injected, msg)
	if len(found) != 1 {
		t.Fatalf("injected logger has %d %q records, want 1:\n%s", len(found), msg, injected)
	}
	record := found[0]
	if record["level"] != level.String() {
		t.Errorf("%q level = %v, want %v", msg, record["level"], level)
	}
	got := slices.DeleteFunc(slices.Sorted(maps.Keys(record)), func(k string) bool {
		return k == "time" || k == "level" || k == "msg"
	})
	if want := slices.Sorted(slices.Values(keys)); !slices.Equal(got, want) {
		t.Errorf("%q attribute keys = %v, want %v", msg, got, want)
	}
	if strings.Contains(injected, contentSearchCanary) {
		t.Errorf("injected logger carries the search pattern:\n%s", injected)
	}
	if strings.Contains(defaultText, contentSearchCanary) {
		t.Errorf("default logger carries the search pattern:\n%s", defaultText)
	}
	return record
}

// TestContentSearchDefaultLoggerLive pins, through the flag-on local
// mux, that each content search line from the pinned library lands on
// the injected logger with its closed attribute set and never leaks to
// slog.Default (since coreserve v0.9.1 / eshu-hq/eshu#12171, #12169:
// telemetry.go in internal/query/search/unscoped, and
// content_reader_search_snippets.go and content_reader_search_page.go
// in internal/query). It swaps the process default logger, so it must
// not run in parallel. It needs ESHU_TEST_PG_DSN naming a superuser on
// a throwaway cluster; the live-postgres-content CI job selects it by
// name and fails on a skip.
func TestContentSearchDefaultLoggerLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the default logger lines need a live database")
	}
	defaultLog := captureDefaultLog(t)
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	partialKeys := []string{
		"event_name", "reason", "budget_ms", "elapsed_ms", "overrun_ms", "rows_scanned_in_order",
		"rows_matched", "tail_ran", "tail_cancelled", "progressed", "steps_cancelled", "ended_in",
	}
	unscoped := `{"query":"` + contentSearchCanary + `"}`
	scoped := `{"repo_id":"repo-search","query":"` + contentSearchCanary + `"}`

	// locked serves body while an ACCESS EXCLUSIVE lock holds table and
	// returns what each logger gained. A positive deadline bounds the
	// request context below the lane's own budget.
	locked := func(t *testing.T, route, table, body string, deadline time.Duration) (string, string) {
		t.Helper()
		on := h.dest(t, contentDestOptions{env: onlyContentFlag(route, "true"), coreDown: true})
		tx, err := h.db.admin.Begin(h.db.ctx)
		if err != nil {
			t.Fatalf("begin lock: %v", err)
		}
		defer func() { _ = tx.Rollback(h.db.ctx) }()
		if _, err := tx.Exec(h.db.ctx, "LOCK TABLE public."+table+" IN ACCESS EXCLUSIVE MODE"); err != nil {
			t.Fatalf("lock %s: %v", table, err)
		}
		req := contentLivePost(route, body)
		if deadline > 0 {
			ctx, cancel := context.WithTimeout(req.Context(), deadline)
			defer cancel()
			req = req.WithContext(ctx)
		}
		from := defaultLog.Len()
		on.serve(req)
		return defaultLog.String()[from:], on.logs.String()
	}

	t.Run("files partial", func(t *testing.T) {
		got, injected := locked(t, contentFilesSearchPrefix, "content_files", unscoped, 0)
		record := assertInjectedLine(t, got, injected, "unscoped content search returned a partial result", slog.LevelInfo,
			append(slices.Clone(partialKeys), "documents_not_searched")...)
		if record["event_name"] != "content_search.unscoped_partial" {
			t.Errorf("event_name = %v", record["event_name"])
		}
	})
	t.Run("entities partial", func(t *testing.T) {
		got, injected := locked(t, contentEntitiesSearchPrefix, "content_entities", unscoped, 0)
		record := assertInjectedLine(t, got, injected, "unscoped entity search returned a partial result", slog.LevelInfo, partialKeys...)
		if record["event_name"] != "content_search.unscoped_entity_partial" {
			t.Errorf("event_name = %v", record["event_name"])
		}
	})
	t.Run("scoped deadline", func(t *testing.T) {
		got, injected := locked(t, contentFilesSearchPrefix, "content_files", scoped, 500*time.Millisecond)
		assertInjectedLine(t, got, injected, "scoped_search_context_deadline", slog.LevelWarn,
			"operation", "pattern_class", "elapsed_ms", "limit", "offset")
	})
	// Last: the role it revokes from is its own.
	t.Run("snippet degraded", func(t *testing.T) {
		own := *h
		own.role = h.db.createLoginRole(t, "csdl", contentread.Grants())
		on := own.dest(t, contentDestOptions{env: onlyContentFlag(contentFilesSearchPrefix, "true"), coreDown: true})
		h.db.exec(t, "REVOKE SELECT (content) ON public.content_files FROM "+own.role.name)
		from := defaultLog.Len()
		on.serve(contentLivePost(contentFilesSearchPrefix, unscoped))
		// Since coreserve v0.9.1 / eshu-hq/eshu#12169, the degradation warning
		// emits only the closed redacted fields (counts, error_class, and
		// optional validated 5-character sqlstate), never a raw "error" field.
		record := assertInjectedLine(t, defaultLog.String()[from:], on.logs.String(), "search snippet enrichment degraded to omission",
			slog.LevelWarn, "snippet_rows", "snippet_enriched", "error_class", "sqlstate")
		if _, hasRawError := record["error"]; hasRawError {
			t.Errorf("snippet line unexpectedly carries raw error attribute: %v", record["error"])
		}
		if record["snippet_rows"] != float64(1) || record["snippet_enriched"] != float64(0) {
			t.Errorf("snippet counts = (rows=%v, enriched=%v), want (1, 0)", record["snippet_rows"], record["snippet_enriched"])
		}
		if record["error_class"] != "postgres_error" || record["sqlstate"] != "42501" {
			t.Errorf("snippet classification = (error_class=%v, sqlstate=%v), want (postgres_error, 42501)",
				record["error_class"], record["sqlstate"])
		}
		// The injected logger is wired into the library's pool. This
		// failure is a server error outside SQLSTATE class 22, so its
		// record keeps the server's severity, message and SQLSTATE. At the
		// pin the record withholds driver text for class 22 and for a
		// failure that is neither a server nor a connect error
		// (TestContentOverflowStoreRecordLive pins the latter).
		var stores []map[string]any
		for _, line := range jsonLogLines(t, on.logs.String(), "postgres store call failed") {
			if line["event_name"] == searchStoreErrorEvent {
				stores = append(stores, line)
			}
		}
		if len(stores) != 1 {
			t.Fatalf("injected logger has %d %s records, want 1:\n%s", len(stores), searchStoreErrorEvent, on.logs)
		}
		const detail = "ERROR: permission denied for table content_files (SQLSTATE 42501)"
		if stores[0]["postgres_store.sqlstate"] != "42501" || stores[0]["postgres_store.error"] != detail {
			t.Errorf("store record sqlstate %v error %q, want 42501 and %q",
				stores[0]["postgres_store.sqlstate"], stores[0]["postgres_store.error"], detail)
		}
	})
}

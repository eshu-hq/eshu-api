// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Degraded and deterministic-partial answers of the two flipped content
// searches (#405, #402), which the static corpus cannot express: they
// need the database to change under a booted server.

import (
	"bytes"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/contentread"
)

// contentSearchEnvelopeAccept negotiates core's data/truth envelope.
const contentSearchEnvelopeAccept = "application/eshu.envelope+json"

// contentSearchCanary is the request-body value the degraded paths
// search for; search/note.txt and search-entity-note carry it, so
// the searches match rows and reach every later statement.
const contentSearchCanary = "canary-selector-3a7c"

// contentSearchSides is one harness with a flag-off and a flag-on dest
// server per search route; the flag-on core origin is unreachable.
type contentSearchSides struct {
	h       *contentLive
	off, on map[string]*contentDest
}

// newContentSearchSides builds both sides of both search routes with the
// local embedder value embedder ("" is rerank off).
func newContentSearchSides(t *testing.T, h *contentLive, embedder string) *contentSearchSides {
	t.Helper()
	s := &contentSearchSides{h: h, off: map[string]*contentDest{}, on: map[string]*contentDest{}}
	for _, route := range []string{contentFilesSearchPrefix, contentEntitiesSearchPrefix} {
		s.off[route] = h.dest(t, contentDestOptions{env: map[string]string{contentEmbedderEnv: embedder, contentFlagOf(route): "false"}})
		s.on[route] = h.dest(t, contentDestOptions{env: map[string]string{contentEmbedderEnv: embedder, contentFlagOf(route): "true"}, coreDown: true})
	}
	return s
}

// same sends body to route flag off, flag on, and to the reference, with
// accept when non-empty, and fails unless all three answer status want
// with equal bodies and the two dest answers are equal header for
// header. The flag-on call must make no core call.
func (s *contentSearchSides) same(t *testing.T, route, body, accept string, want int) contentAnswer {
	t.Helper()
	request := func() *http.Request {
		req := contentLivePost(route, body)
		req.Header.Set("X-Correlation-ID", contentDestCorrelationID)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		return req
	}
	reference := contentAnswerOf(serveContentLive(coreAPIChain(s.h.reference, api.DefaultV0Sunset), request()))
	off, offCore, offLibrary := s.off[route].serve(request())
	on, onCore, onLibrary := s.on[route].serve(request())
	if offCore != 0 || offLibrary != 0 || onCore != 0 || onLibrary != 1 {
		t.Errorf("POST %s %s: OFF core %d library %d, ON core %d library %d; want 0/0 OFF and 0/1 ON", route, body, offCore, offLibrary, onCore, onLibrary)
	}
	if off.status != http.StatusServiceUnavailable {
		t.Errorf("POST %s %s: OFF = %d %q, want fail-closed 503", route, body, off.status, off.body)
	}
	if d := diffContentAnswers(on, reference); d != "" {
		t.Errorf("POST %s %s: ON differs from reference: %s", route, body, d)
	}
	if on.status != want || reference.status != want || on.body != reference.body {
		t.Errorf("POST %s %s: ON %d %q, reference %d %q, want %d and equal bodies", route, body, on.status, on.body, reference.status, reference.body, want)
	}
	return on
}

// sameSpanned is same, and also fails unless the calls exported exactly
// one eshu-api.content.local span for route, so a later scan of the
// exported spans covers the flag-on call: a lane span taken from a shut
// down otel global is dropped, and the scan would pass blind.
func (s *contentSearchSides) sameSpanned(t *testing.T, canary *spanCanary, route, body, accept string, want int) contentAnswer {
	t.Helper()
	before := len(s.ended(t, canary))
	got := s.same(t, route, body, accept, want)
	if n := contentSpanCounts(s.ended(t, canary)[before:], route).local; n != 1 {
		t.Errorf("POST %s %s (accept %q): %d eshu-api.content.local spans in the scanned window, want 1", route, body, accept, n)
	}
	return got
}

// captureDefaultLog replaces slog.Default for the test so the live
// proofs can assert that no library search warning or partial line
// leaks past the injected logger and that no request canary reaches
// slog.Default.
func captureDefaultLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	logger, buf := jsonBootLog()
	previous, writer, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(logger)
	t.Cleanup(func() {
		slog.SetDefault(previous)
		// SetDefault pointed the log package at logger, and restoring the
		// original default handler does not point it back.
		log.SetOutput(writer)
		log.SetFlags(flags)
	})
	return buf
}

// TestContentSearchDegradedLive proves the flipped searches against the
// forward when the database degrades under a booted server:
//
//   - a lock on the content table makes the unscoped walk spend its
//     budget: 200 with truncated and partial (and, for files,
//     documents_not_searched), at budget_ms=100 for files and the
//     default for entities, plain and enveloped;
//   - substring indexes not ready answer 503 on the unscoped searches
//     and leave the scoped ones serving; the files-only lowercase index
//     check answers 503 on the unscoped files search alone;
//   - with content SELECT revoked after boot, the unscoped files search
//     answers 200 without snippets and logs one warning on the injected
//     logger (and nothing on slog.Default); with source_cache revoked
//     the entity search answers 500;
//   - none of the contentCanaryValues strings reaches a dest log line,
//     slog.Default, the metrics, or an exported span. Other request
//     values are not asserted absent: the library's partial line
//     carries budget_ms. Each flag-on call's span window must hold its
//     own eshu-api.content.local span, so the span scan is not blind.
//
// It needs ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster;
// the live-postgres-content CI job selects it by name and fails on a
// skip.
func TestContentSearchDegradedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the degraded content searches need a live database")
	}
	canary := recordCanarySpans(t)
	defaultLog := captureDefaultLog(t)
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	sides := newContentSearchSides(t, h, "hash")

	t.Run("budget spent under a table lock answers the same 200 partial", func(t *testing.T) {
		assertContentSearchBudgetPartial(t, sides, canary)
	})
	t.Run("grants revoked after boot degrade as the library does", func(t *testing.T) {
		assertContentSearchRevoked(t, h, canary, defaultLog)
	})
	// Last: it leaves the substring indexes broken.
	t.Run("substring indexes not ready answer the same 503", func(t *testing.T) {
		assertContentSearchIndexNotReady(t, sides, canary)
	})

	// The canary scan below covers the library's own partial lines only
	// if they landed on the injected loggers (and never leaked to
	// slog.Default).
	if logs := sides.on[contentFilesSearchPrefix].logs.String(); !strings.Contains(logs, "content_search.unscoped_partial") {
		t.Errorf("files injected log %q lacks the unscoped partial line", logs)
	}
	if logs := sides.on[contentEntitiesSearchPrefix].logs.String(); !strings.Contains(logs, "content_search.unscoped_entity_partial") {
		t.Errorf("entities injected log %q lacks the unscoped entity partial line", logs)
	}
	for _, msg := range []string{"content_search.unscoped_partial", "content_search.unscoped_entity_partial"} {
		if strings.Contains(defaultLog.String(), msg) {
			t.Errorf("default log unexpectedly carries %q:\n%s", msg, defaultLog.String())
		}
	}
	for _, route := range []string{contentFilesSearchPrefix, contentEntitiesSearchPrefix} {
		assertContentSearchCanaryFree(t, route, sides.on[route], canary, defaultLog)
	}
}

// assertContentSearchCanaryFree fails when a request-body canary value
// is in on's log or metrics, in slog.Default, or in any span exported
// so far.
func assertContentSearchCanaryFree(t *testing.T, route string, on *contentDest, canary *spanCanary, defaultLog *bytes.Buffer) {
	t.Helper()
	sinks := map[string]string{
		"dest log": on.logs.String(), "default log": defaultLog.String(),
		"metrics": on.metrics(t), "spans": g6aSpanText(canary.ended(t, on.rt.tel)),
	}
	for sink, text := range sinks {
		for _, value := range contentCanaryValues {
			if strings.Contains(text, value) {
				t.Errorf("%s: %s carries the request-body value %q\n%s", route, sink, value, text)
			}
		}
	}
}

// assertContentSearchBudgetPartial holds an ACCESS EXCLUSIVE lock on
// each content table while the unscoped search reads it, so every walk
// statement ends on its statement_timeout and the page is partial on
// every side.
func assertContentSearchBudgetPartial(t *testing.T, sides *contentSearchSides, canary *spanCanary) {
	t.Helper()
	for _, c := range []struct {
		route, table, body string
		want               []string
	}{
		{
			contentFilesSearchPrefix, "content_files", `{"query":"` + contentSearchCanary + `","budget_ms":100}`,
			[]string{`"truncated":true`, `"partial":{`, `"documents_not_searched":`, `"budget_ms":100`},
		},
		{
			contentEntitiesSearchPrefix, "content_entities", `{"query":"` + contentSearchCanary + `"}`,
			[]string{`"truncated":true`, `"partial":{`, `"budget_ms":2000`},
		},
	} {
		tx, err := sides.h.db.admin.Begin(sides.h.db.ctx)
		if err != nil {
			t.Fatalf("begin lock: %v", err)
		}
		if _, err := tx.Exec(sides.h.db.ctx, "LOCK TABLE public."+c.table+" IN ACCESS EXCLUSIVE MODE"); err != nil {
			t.Fatalf("lock %s: %v", c.table, err)
		}
		for _, accept := range []string{"", contentSearchEnvelopeAccept} {
			got := sides.sameSpanned(t, canary, c.route, c.body, accept, http.StatusOK)
			for _, want := range c.want {
				if !strings.Contains(got.body, want) {
					t.Errorf("POST %s %s (accept %q) under lock = %s, want %s", c.route, c.body, accept, got.body, want)
				}
			}
			if accept != "" && !strings.Contains(got.body, `"level":"partial"`) {
				t.Errorf("POST %s %s enveloped = %s, want truth level partial", c.route, c.body, got.body)
			}
		}
		if err := tx.Rollback(sides.h.db.ctx); err != nil {
			t.Fatalf("release lock: %v", err)
		}
	}
}

// assertContentSearchIndexNotReady drives both readiness checks.
func assertContentSearchIndexNotReady(t *testing.T, sides *contentSearchSides, canary *spanCanary) {
	t.Helper()
	unscoped := `{"query":"` + contentSearchCanary + `"}`
	scoped := `{"repo_id":"repo-search","query":"` + contentSearchCanary + `"}`
	check := func(entities int) {
		t.Helper()
		plain := ""
		for _, accept := range []string{"", contentSearchEnvelopeAccept} {
			got := sides.sameSpanned(t, canary, contentFilesSearchPrefix, unscoped, accept, http.StatusServiceUnavailable)
			if accept == "" {
				plain = got.body
			} else if got.body != plain {
				t.Errorf("enveloped index-not-ready 503 = %s, want the plain %s: it never negotiates", got.body, plain)
			}
			if !strings.Contains(got.body, "content substring indexes are not ready") {
				t.Errorf("unscoped files search = %s, want the index-not-ready text", got.body)
			}
			sides.sameSpanned(t, canary, contentEntitiesSearchPrefix, unscoped, accept, entities)
		}
		sides.sameSpanned(t, canary, contentFilesSearchPrefix, scoped, "", http.StatusOK)
		sides.sameSpanned(t, canary, contentEntitiesSearchPrefix, scoped, "", http.StatusOK)
	}
	sides.h.db.exec(t, `UPDATE content_substring_index_state SET state = 'building'`)
	check(http.StatusServiceUnavailable)
	sides.h.db.exec(t, `UPDATE content_substring_index_state SET state = 'ready'`)
	// The lowercase index belongs to the files walk alone.
	sides.h.db.exec(t, `DROP INDEX public.content_files_content_lower_trgm_idx`)
	check(http.StatusOK)
}

// assertContentSearchRevoked boots a flag-on server over its own
// manifest role, then revokes one column: the boot probe has passed, so
// the failure surfaces at request time. Each boot points the otel global
// tracer at its own provider, which the subtest cleanup shuts down;
// cleanup points the global back at the provider live before, so later
// lane spans are still exported.
func assertContentSearchRevoked(t *testing.T, h *contentLive, canary *spanCanary, defaultLog *bytes.Buffer) {
	t.Helper()
	live := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(live) })
	for i, c := range []struct {
		route, table, column, body string
		status                     int
	}{
		{contentFilesSearchPrefix, "content_files", "content", `{"query":"` + contentSearchCanary + `"}`, http.StatusOK},
		{contentEntitiesSearchPrefix, "content_entities", "source_cache", `{"query":"` + contentSearchCanary + `"}`, http.StatusInternalServerError},
	} {
		own := *h
		own.role = h.db.createLoginRole(t, "cs"+strconv.Itoa(i), contentread.Grants())
		on := own.dest(t, contentDestOptions{env: onlyContentFlag(c.route, "true"), coreDown: true})
		before, _, _ := on.serve(contentLivePost(c.route, c.body))
		if before.status != http.StatusOK {
			t.Fatalf("POST %s before the revoke = %d %s", c.route, before.status, before.body)
		}
		h.db.exec(t, "REVOKE SELECT ("+c.column+") ON public."+c.table+" FROM "+own.role.name)
		spansBefore := len(canary.ended(t, on.rt.tel))
		logBefore := on.logs.Len()
		defaultBefore := defaultLog.Len()
		got, core, library := on.serve(contentLivePost(c.route, c.body))
		if core != 0 || library != 1 || got.status != c.status {
			t.Fatalf("POST %s without %s.%s = %d %s (core %d library %d), want %d from the library", c.route, c.table, c.column, got.status, got.body, core, library, c.status)
		}
		short := contentAnswerOf(serveContentLive(libraryOver(t, own.rolePool(t, own.role), "hash"), contentLivePost(c.route, c.body)))
		if short.status != got.status || short.body != got.body {
			t.Errorf("POST %s: server %d %q, bare library over the same role %d %q", c.route, got.status, got.body, short.status, short.body)
		}
		window := canary.ended(t, on.rt.tel)[spansBefore:]
		if n := contentSpanCounts(window, c.route).local; n != 1 {
			t.Errorf("POST %s without %s.%s: %d eshu-api.content.local spans in the scanned window, want 1", c.route, c.table, c.column, n)
		}
		if !strings.Contains(g6aSpanText(window), "exception.message=") {
			t.Errorf("POST %s without %s.%s recorded no span error", c.route, c.table, c.column)
		}
		assertContentSearchCanaryFree(t, c.route, on, canary, defaultLog)
		if c.status != http.StatusOK {
			continue
		}
		if !snippetsOmitted(got.body, before.body) {
			t.Errorf("POST %s: %s, want %s minus match_snippet and match_line", c.route, got.body, before.body)
		}
		if line := on.logs.String()[logBefore:]; !strings.Contains(line, "search snippet enrichment degraded to omission") {
			t.Errorf("POST %s: injected log %q lacks the omission warning", c.route, line)
		}
		if leaked := defaultLog.String()[defaultBefore:]; strings.Contains(leaked, "search snippet enrichment degraded to omission") {
			t.Errorf("POST %s: default log unexpectedly carries the omission warning:\n%s", c.route, leaked)
		}
	}
}

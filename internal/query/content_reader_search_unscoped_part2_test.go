// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

func TestContentReaderSearchFilesGroupedDegradesWithTelemetryOnRepoNameEnrichError(t *testing.T) {
	t.Parallel()

	const secretSentinel = "S3cr3t-Catalog-Driver-Error-12314"

	cases := []struct {
		name      string
		err       error
		wantClass string
	}{
		{
			name:      "deadline exceeded",
			err:       fmt.Errorf("catalog query %s: %w", secretSentinel, context.DeadlineExceeded),
			wantClass: "deadline",
		},
		{
			name:      "context canceled",
			err:       fmt.Errorf("catalog query %s: %w", secretSentinel, context.Canceled),
			wantClass: "canceled",
		},
		{
			name:      "generic catalog read error",
			err:       fmt.Errorf("pgx driver failure: %s", secretSentinel),
			wantClass: "catalog_read_error",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			exporter := tracetest.NewInMemoryExporter()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
			t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))

			tx := &unscopedSnapshotTx{
				groupRows: [][]any{
					{"repo-1", int64(9)},
					{"repo-2", int64(4)},
				},
			}
			store := &groupedEnrichStore{
				unscopedSnapshotStore: unscopedSnapshotStore{tx: tx},
				scopeErr:              tc.err,
			}
			reader := NewContentReaderWithReadStore(store).WithUnscopedSearch(0, logger)

			ctx, parentSpan := tp.Tracer("grouped-enrich-test").Start(context.Background(), "test.grouped_search")
			page, err := reader.SearchFilesGrouped(ctx, nil, "terraform", 50, 0, 0, false, "", "")
			parentSpan.End()

			if err != nil {
				t.Fatalf("SearchFilesGrouped() must degrade best-effort, got error = %v", err)
			}
			if len(page.Groups) != 2 || page.Groups[0].RepoID != "repo-1" || page.Groups[0].MatchCount != 9 || page.Groups[0].RepoName != "" || page.Groups[1].RepoID != "repo-2" || page.Groups[1].RepoName != "" {
				t.Fatalf("groups = %+v, want both buckets preserved with empty repo_name", page.Groups)
			}

			var parentEnded *tracetest.SpanStub
			spans := exporter.GetSpans()
			for i := range spans {
				if spans[i].Name == "test.grouped_search" {
					parentEnded = &spans[i]
					break
				}
			}
			if parentEnded == nil {
				t.Fatalf("parent span test.grouped_search not recorded in %d spans", len(spans))
			}
			if strings.Contains(parentEnded.Status.Description, secretSentinel) {
				t.Fatalf("span status description leaked raw error: %q", parentEnded.Status.Description)
			}

			spanAttrs := make(map[string]any, len(parentEnded.Attributes))
			for _, kv := range parentEnded.Attributes {
				key := string(kv.Key)
				valStr := kv.Value.String()
				if strings.Contains(key, secretSentinel) || strings.Contains(valStr, secretSentinel) {
					t.Fatalf("span attribute %q leaked raw error: %q", key, valStr)
				}
				spanAttrs[key] = kv.Value.AsInterface()
			}
			if degraded, ok := spanAttrs["eshu.content_search.repo_name_enrich_degraded"].(bool); !ok || !degraded {
				t.Errorf("span attribute eshu.content_search.repo_name_enrich_degraded = %#v, want true", spanAttrs["eshu.content_search.repo_name_enrich_degraded"])
			}
			if gotClass, ok := spanAttrs["eshu.content_search.repo_name_enrich_error_class"].(string); !ok || gotClass != tc.wantClass {
				t.Errorf("span attribute eshu.content_search.repo_name_enrich_error_class = %#v, want %q", spanAttrs["eshu.content_search.repo_name_enrich_error_class"], tc.wantClass)
			}

			var foundEvent bool
			for _, ev := range parentEnded.Events {
				if strings.Contains(ev.Name, secretSentinel) {
					t.Fatalf("span event name leaked raw error: %q", ev.Name)
				}
				if ev.Name != "query.content_search.repo_name_enrich_degraded" {
					continue
				}
				foundEvent = true
				evAttrs := make(map[string]any, len(ev.Attributes))
				for _, kv := range ev.Attributes {
					if strings.Contains(kv.Value.String(), secretSentinel) {
						t.Fatalf("span event attribute %q leaked raw error: %q", kv.Key, kv.Value.String())
					}
					evAttrs[string(kv.Key)] = kv.Value.AsInterface()
				}
				if got := evAttrs["error_class"]; got != tc.wantClass {
					t.Errorf("event error_class = %#v, want %q", got, tc.wantClass)
				}
				if got := evAttrs["group_count"]; got != int64(2) {
					t.Errorf("event group_count = %#v, want 2", got)
				}
				if got := evAttrs["repo_id_count"]; got != int64(2) {
					t.Errorf("event repo_id_count = %#v, want 2", got)
				}
			}
			if !foundEvent {
				t.Errorf("parent span missing query.content_search.repo_name_enrich_degraded event")
			}

			rawLog := strings.TrimSpace(logs.String())
			if rawLog == "" {
				t.Fatalf("expected structured warning log on repo_name enrichment error, got empty log")
			}
			if strings.Contains(rawLog, secretSentinel) {
				t.Fatalf("warning log leaked raw driver error: %s", rawLog)
			}
			var record map[string]any
			if err := json.Unmarshal([]byte(rawLog), &record); err != nil {
				t.Fatalf("decode warning log %q: %v", rawLog, err)
			}
			if record["level"] != "WARN" {
				t.Errorf("log level = %v, want WARN (log: %s)", record["level"], rawLog)
			}
			if record["error_class"] != tc.wantClass {
				t.Errorf("log error_class = %v, want %q (log: %s)", record["error_class"], tc.wantClass, rawLog)
			}
			if _, hasRawErr := record["error"]; hasRawErr {
				t.Errorf("log must not carry raw error field: %s", rawLog)
			}
		})
	}
}

func TestContentReaderSearchFilesUnorderedWiresToFastPath(t *testing.T) {
	t.Parallel()

	tx := &unscopedSnapshotTx{hitKeys: []string{"z.go", "a.go"}}
	reader := NewContentReaderWithReadStore(&unscopedSnapshotStore{tx: tx})
	page, err := reader.SearchFilesUnordered(context.Background(), "terraform", 50, 0, false, "", "")
	if err != nil {
		t.Fatalf("SearchFilesUnordered() error = %v", err)
	}
	if len(page.Files) != 2 || page.DocumentsNotSearched != 0 || page.Partial != nil {
		t.Fatalf("page = %+v, want 2 rows with 0 not searched", page)
	}
	for _, stmt := range tx.log {
		if strings.Contains(strings.ToUpper(stmt), "ORDER BY") && strings.Contains(stmt, "FROM content_files") {
			t.Fatalf("unordered fast path issued ORDER BY: %v", tx.log)
		}
	}
}

type singleScopedDispatchRecordingDB struct {
	unscopedSnapshotStore
	queries []string
}

func (s *singleScopedDispatchRecordingDB) QueryContext(_ context.Context, query string, _ ...any) (db.Rows, error) {
	s.queries = append(s.queries, query)
	return &scriptedRows{pos: -1}, nil
}

func TestContentReaderSearchFilesAndEntitiesSingleElementRepoIDsStayScoped(t *testing.T) {
	t.Parallel()

	t.Run("SearchFiles routes repoID==empty len(repoIDs)==1 to scoped query", func(t *testing.T) {
		t.Parallel()
		tx := &unscopedSnapshotTx{hitKeys: []string{"leak.go"}}
		store := &singleScopedDispatchRecordingDB{unscopedSnapshotStore: unscopedSnapshotStore{tx: tx}}
		reader := NewContentReaderWithReadStore(store)

		_, err := reader.SearchFiles(context.Background(), "", []string{"repo-a"}, "render", 10, 0)
		if err != nil {
			t.Fatalf("SearchFiles() error = %v", err)
		}
		if len(tx.log) != 0 {
			t.Fatalf("single-element repoIDs fell through to unscoped snapshot walk: %v", tx.log)
		}
		if len(store.queries) != 1 || !strings.Contains(store.queries[0], "repo_id = $1") {
			t.Fatalf("queries = %v, want single-repo scoped query", store.queries)
		}
	})

	t.Run("SearchEntities routes repoID==empty len(repoIDs)==1 to scoped query", func(t *testing.T) {
		t.Parallel()
		tx := &unscopedSnapshotTx{hitKeys: []string{"leak.go"}}
		store := &singleScopedDispatchRecordingDB{unscopedSnapshotStore: unscopedSnapshotStore{tx: tx}}
		reader := NewContentReaderWithReadStore(store)

		_, err := reader.SearchEntities(context.Background(), "", []string{"repo-a"}, "render", 10, 0)
		if err != nil {
			t.Fatalf("SearchEntities() error = %v", err)
		}
		if len(tx.log) != 0 {
			t.Fatalf("single-element repoIDs fell through to unscoped snapshot walk: %v", tx.log)
		}
		if len(store.queries) != 1 || !strings.Contains(store.queries[0], "repo_id = $1") {
			t.Fatalf("queries = %v, want single-repo scoped query", store.queries)
		}
	})
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package artifacts

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// TestChunkedReadAssignsRowsByPathNotByPosition feeds a store that answers in
// reverse and with an unrequested extra row: every list row still receives its
// own stored row, and a row nobody asked for is ignored.
func TestChunkedReadAssignsRowsByPathNotByPosition(t *testing.T) {
	t.Parallel()

	store := &reversingBatchStore{}
	files := []File{
		fileRow("a.tf", ""), fileRow("b.tf", ""), fileRow("a.tf", ""), fileRow("c.tf", ""),
	}
	indexes := []int{0, 1, 2, 3}
	var stats ReadStats
	if err := productionChunkedRead.fetch(context.Background(), store, "repo", files, indexes, &stats); err != nil {
		t.Fatalf("fetch error = %v", err)
	}
	want := []string{"content-of-a.tf", "content-of-b.tf", "content-of-a.tf", "content-of-c.tf"}
	for i, file := range files {
		if file.Content != want[i] {
			t.Fatalf("files[%d].Content = %q, want %q", i, file.Content, want[i])
		}
	}
	if len(store.requested) != 1 || strings.Join(store.requested[0], ",") != "a.tf,b.tf,c.tf" {
		t.Fatalf("requested = %v, want one chunk of the distinct paths in list order", store.requested)
	}
}

type reversingBatchStore struct {
	Reader
	mu        sync.Mutex
	requested [][]string
	calls     atomic.Int64
}

func (s *reversingBatchStore) ReadFiles(_ context.Context, repoID string, paths []string) ([]File, error) {
	s.mu.Lock()
	s.requested = append(s.requested, append([]string(nil), paths...))
	s.mu.Unlock()
	s.calls.Add(1)
	rows := make([]File, 0, len(paths)+1)
	sorted := append([]string(nil), paths...)
	sort.Sort(sort.Reverse(sort.StringSlice(sorted)))
	for _, path := range sorted {
		rows = append(rows, File{RepoID: repoID, RelativePath: path, Content: "content-of-" + path})
	}
	rows = append(rows, File{RepoID: repoID, RelativePath: "unrequested.tf", Content: "stray"})
	return rows, nil
}

// cancelAfterFirstReadStore cancels the context after its first read finishes
// successfully. Every read it answers succeeds, so a pass that stopped on the
// context has no chunk error to report and must still not claim success.
type cancelAfterFirstReadStore struct {
	Reader
	cancel context.CancelFunc
	once   sync.Once
	calls  atomic.Int64
}

func (s *cancelAfterFirstReadStore) ReadFiles(_ context.Context, repoID string, paths []string) ([]File, error) {
	s.calls.Add(1)
	rows := make([]File, 0, len(paths))
	for _, path := range paths {
		rows = append(rows, File{RepoID: repoID, RelativePath: path, Content: "k = 1\n"})
	}
	s.once.Do(s.cancel)
	return rows, nil
}

// TestChunkedReadCancelledBetweenChunksIsNotSuccess covers the stop that no
// read error reports: the context ends while every read that ran succeeded,
// and chunks remain undispatched. The pass returns the context error and
// leaves the rows alone, so a partial hydration is never read as complete.
func TestChunkedReadCancelledBetweenChunksIsNotSuccess(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &cancelAfterFirstReadStore{cancel: cancel}
	files, indexes := gatedFixture(200)
	before := append([]File(nil), files...)
	var stats ReadStats
	err := chunkedRead{chunkSize: 10, inFlight: 1}.fetch(ctx, store, "repo", files, indexes, &stats)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if got := store.calls.Load(); got != 1 {
		t.Fatalf("%d chunks issued, want exactly the one that ended the context", got)
	}
	for i := range files {
		if files[i] != before[i] {
			t.Fatalf("file %d changed although the pass did not complete", i)
		}
	}
}

// readShapeViolation reports why a load did not read through ReadFiles
// chunks, or "" when it did: no GetFileContent statement, and every chunk of
// at most fifty paths (#7009).
func readShapeViolation(store *hydrationStore) string {
	if store.singleCalls != 0 {
		return fmt.Sprintf("%d GetFileContent statements; the config-artifact read must use ReadFiles chunks", store.singleCalls)
	}
	for _, call := range store.batchCalls {
		if len(call) > 50 {
			return fmt.Sprintf("a ReadFiles chunk of %d paths, want at most 50", len(call))
		}
	}
	if len(store.batchCalls) == 0 {
		return "no ReadFiles statement was issued"
	}
	return ""
}

// TestChunkedReadShapeGuardSeededPair is the seeded-violation RED/GREEN pair
// for the statement-shape guard. GREEN: the production loader passes it. RED:
// the same load through the per-file reader of the earlier change, which
// issues one GetFileContent statement per file, is reported.
func TestChunkedReadShapeGuardSeededPair(t *testing.T) {
	t.Parallel()

	files := tfFiles(25)
	green := newHydrationStore(files...)
	if got := runConfigLoad(t, green, green.listed(t), productionLoadPasses); got.err != nil {
		t.Fatalf("green load error = %v", got.err)
	}
	if violation := readShapeViolation(green); violation != "" {
		t.Fatalf("green leg: guard flagged the production loader: %s", violation)
	}

	red := newHydrationStore(files...)
	if got := runConfigLoad(t, red, red.listed(t), perFilePasses); got.err != nil {
		t.Fatalf("red load error = %v", got.err)
	}
	if violation := readShapeViolation(red); !strings.Contains(violation, "GetFileContent statements") {
		t.Fatalf("red leg: guard did not flag the per-file reader (violation = %q)", violation)
	}
}

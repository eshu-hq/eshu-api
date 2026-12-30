// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

// contentFilesLinesPanicRows are the inverted-range files/lines requests
// (1 <= end_line <= start_line - 2 with start_line within the file) that
// previously panicked before coreserve v0.9.5 (eshu-hq/eshu#12041) and
// now return 200 OK with empty content and line_count 0.
var contentFilesLinesPanicRows = []string{
	// The census reproduction.
	`{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":5,"end_line":2}`,
	// start_line = stored line_count + 1 on the newline-terminated file.
	`{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":8,"end_line":6}`,
	`{"repo_id":"repo-alpha","relative_path":"src/main.go","start_line":8,"end_line":1}`,
	// start_line = split count on the unterminated file.
	`{"repo_id":"repo-alpha","relative_path":"notes/plain.txt","start_line":3,"end_line":1}`,
	// Six-digit inverted range on a long file.
	`{"repo_id":"repo-alpha","relative_path":"notes/long.txt","start_line":654321,"end_line":123457}`,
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

// TestContentFilesLinesPanicLive pins the #12041 fix under coreserve
// v0.9.5 on the live corpus: every previously-panicking inverted range
// (1 <= end_line <= start_line - 2 inside the file, including the
// six-digit long-file row) answers 200 OK with empty content and
// line_count 0 on both the reference library mux and the flag-on local
// lane, byte-identical, with zero core contact and zero panic counter
// increments. With the flag off, the relay answers the identical 200 OK
// from core. Panic containment itself remains pinned by
// api/content_panic_test.go. It needs ESHU_TEST_PG_DSN naming a superuser
// on a throwaway cluster; the live-postgres-content CI job selects it by
// name and fails on a skip.
func TestContentFilesLinesPanicLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the files lines panic carve-out needs a live database")
	}
	h := newContentLive(t, base, contentBootEnv(map[string]string{contentEmbedderEnv: "hash"}))
	var long strings.Builder
	for range contentLongFileLines {
		long.WriteString("r\n")
	}
	h.db.exec(t, `INSERT INTO content_files (repo_id, relative_path, commit_sha, content, content_hash, line_count, language,
    indexed_at, artifact_type)
VALUES ('repo-alpha', 'notes/long.txt', 'c0ffee', $1, md5($1), $2, 'text', now(), NULL)`, long.String(), contentLongFileLines)
	const route = "/api/v0/content/files/lines"

	wantByRow := make([]contentAnswer, len(contentFilesLinesPanicRows))
	onByRow := make([]contentAnswer, len(contentFilesLinesPanicRows))
	t.Run("reference and library return empty 200 without panicking", func(t *testing.T) {
		for i, body := range contentFilesLinesPanicRows {
			ans := h.libraryDifferential(t, route, body)
			if ans.status != http.StatusOK {
				t.Errorf("reference POST %s %s = %d %s, want 200", route, body, ans.status, ans.body)
			}
			assertEmptyFileLinesJSON(t, "reference "+body, ans.body)
			wantByRow[i] = ans
		}
	})

	t.Run("flag on matches reference with zero core contact and zero panics", func(t *testing.T) {
		on := h.dest(t, contentDestOptions{env: map[string]string{contentEmbedderEnv: "hash"}, coreDown: true})
		for i, body := range contentFilesLinesPanicRows {
			got, core, library := on.serve(contentLivePost(route, body))
			if got.status != http.StatusOK || core != 0 || library != 1 {
				t.Errorf("ON POST %s: %d (core %d library %d) %s, want 200 from library only", body, got.status, core, library, got.body)
			}
			if got.body != wantByRow[i].body {
				t.Errorf("ON POST %s body = %s, want %s", body, got.body, wantByRow[i].body)
			}
			assertEmptyFileLinesJSON(t, "ON "+body, got.body)
			onByRow[i] = got
		}
		if strings.Contains(on.metrics(t), `eshu_api_content_library_panics_total{route="`+route+`"}`) {
			t.Errorf("unexpected content panic counter increment:\n%s", on.metrics(t))
		}
		if strings.Contains(on.logs.String(), "content compute library panicked") {
			t.Errorf("unexpected panic log:\n%s", on.logs.String())
		}
	})

	t.Run("flag off fails closed locally and flag on matches reference 200", func(t *testing.T) {
		off := h.dest(t, contentDestOptions{env: map[string]string{contentEmbedderEnv: "hash"}, noDSN: true})
		for i, body := range contentFilesLinesPanicRows {
			got, core, library := off.serve(contentLivePost(route, body))
			if got.status != http.StatusServiceUnavailable || !strings.Contains(got.body, "unconfigured") || core != 0 || library != 0 {
				t.Errorf("OFF POST %s: %d (core %d library %d) %s, want 503 unconfigured / 0 / 0", body, got.status, core, library, got.body)
			}
			want := contentAnswerOf(serveContentLive(h.reference, contentLivePost(route, body)))
			if onByRow[i].status != want.status || onByRow[i].body != want.body {
				t.Errorf("ON vs reference POST %s: %d %s vs %d %s", body, onByRow[i].status, onByRow[i].body, want.status, want.body)
			}
		}
	})
}

func assertEmptyFileLinesJSON(t *testing.T, label, raw string) {
	t.Helper()
	var parsed struct {
		Content   string `json:"content"`
		LineCount int    `json:"line_count"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("%s: decode JSON: %v (raw=%s)", label, err, raw)
	}
	if parsed.Content != "" || parsed.LineCount != 0 {
		t.Errorf("%s: got content=%q line_count=%d, want empty content and line_count 0", label, parsed.Content, parsed.LineCount)
	}
}

// singleContentFileDB is a minimal driver.Connector returning one fixed
// content_files row for the single-file read (GetFileStatement columns plus
// indexed_at, #941) so non-live unit tests can pin
// coreserve's GetFileLines behavior without a live PostgreSQL server.
type singleContentFileDB struct {
	repoID, relPath, content string
	lineCount                int64
}

func (s *singleContentFileDB) Connect(context.Context) (driver.Conn, error) { return s, nil }
func (s *singleContentFileDB) Driver() driver.Driver                        { return nil }
func (s *singleContentFileDB) Prepare(string) (driver.Stmt, error)          { return nil, nil }
func (s *singleContentFileDB) Close() error                                 { return nil }
func (s *singleContentFileDB) Begin() (driver.Tx, error)                    { return nil, nil }

func (s *singleContentFileDB) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	return &singleContentFileRows{
		values: []driver.Value{
			s.repoID, s.relPath, "c0ffee", s.content, "hash1", s.lineCount, "go", "", nil,
		},
	}, nil
}

type singleContentFileRows struct {
	values []driver.Value
	done   bool
}

func (r *singleContentFileRows) Columns() []string {
	return []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type", "indexed_at"}
}
func (r *singleContentFileRows) Close() error { return nil }
func (r *singleContentFileRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	copy(dest, r.values)
	return nil
}

// TestContentFilesLinesInvertedRangeReturnsEmpty200 is the non-live unit
// proof of eshu#12041 under coreserve v0.9.5: inverted ranges
// (1 <= end_line <= start_line - 2) return 200 OK with empty content and
// line_count 0 instead of panicking.
func TestContentFilesLinesInvertedRangeReturnsEmpty200(t *testing.T) {
	t.Parallel()
	db := sql.OpenDB(&singleContentFileDB{
		repoID:    "repository:r_1",
		relPath:   "src/main.go",
		content:   "l1\nl2\nl3\nl4\nl5\nl6\nl7\n",
		lineCount: 7,
	})
	t.Cleanup(func() { _ = db.Close() })

	const key = "content-inverted-range-key"
	mux, err := buildContentMux(func(string) string { return "" }, key, db, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("buildContentMux: %v", err)
	}

	for _, body := range []string{
		`{"repo_id":"repository:r_1","relative_path":"src/main.go","start_line":5,"end_line":2}`,
		`{"repo_id":"repository:r_1","relative_path":"src/main.go","start_line":8,"end_line":6}`,
		`{"repo_id":"repository:r_1","relative_path":"src/main.go","start_line":8,"end_line":1}`,
		`{"repo_id":"repository:r_1","relative_path":"src/main.go","start_line":5,"end_line":4}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/content/files/lines", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s = %d %s, want 200", body, rec.Code, rec.Body.String())
		}
		assertEmptyFileLinesJSON(t, body, rec.Body.String())
	}

	// Positive control: a valid range returns the requested lines.
	req := httptest.NewRequest(http.MethodPost, "/api/v0/content/files/lines",
		strings.NewReader(`{"repo_id":"repository:r_1","relative_path":"src/main.go","start_line":2,"end_line":4}`))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("positive control = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var got struct {
		Content   string `json:"content"`
		LineCount int    `json:"line_count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode positive control: %v", err)
	}
	if got.Content != "l2\nl3\nl4" || got.LineCount != 3 {
		t.Fatalf("positive control = %+v, want l2\\nl3\\nl4 (line_count 3)", got)
	}
}

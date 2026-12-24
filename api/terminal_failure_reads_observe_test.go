// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"

	"github.com/eshu-hq/eshu-api/internal/failureread"
)

// readLogLines returns the terminal-failure read lines of buf.
func readLogLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if strings.HasPrefix(entry["msg"].(string), "terminal-failure read") {
			out = append(out, entry)
		}
	}
	return out
}

// TestTerminalFailureReadsTelemetry drives the ON lane through every
// closed result and pins the counter, the dispatch outcome, the log
// level and fields, and that no scope id, work item id, cursor,
// unmatched selector, or backend text reaches the log.
func TestTerminalFailureReadsTelemetry(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
	matchedPage := apilibadmin.TerminalFailureListPage{
		Items:     []apilibadmin.TerminalFailureListItem{{ScopeID: "scope-zzz", FailureClass: "deleted", FailureOperation: "fetch_page", FailedAt: at, WorkItemID: "wi-zzz"}},
		Truncated: true, NextCursor: "scope-zzz",
	}
	grant := &failureread.ReadError{Step: failureread.StepStore, SQLStateCode: "42501", Err: &pgconn.PgError{Code: "42501", Message: "permission denied hunter2"}}
	schema := &failureread.ReadError{Step: failureread.StepStore, SQLStateCode: "42703", Err: &pgconn.PgError{Code: "42703"}}
	notCurrent := &failureread.ReadError{Step: failureread.StepStore, Err: &failureread.ProjectionNotCurrentError{Kind: "jira", InstanceID: "inst-1"}}
	replica := &failureread.ReadError{Step: failureread.StepPrimary, Err: failureread.ErrReplica}
	family := classifyFamily(adminCollectorFailuresQueryPath)
	if family != "terminal_failure" {
		t.Fatalf("family = %q, want terminal_failure", family)
	}
	matchedBody := `{"collector_kind":"jira","instance_id":"inst-1","cursor":"cursor-zzz"}`
	unmatchedBody := `{"collector_kind":"kind-unmatched-zzz","instance_id":"instance-unmatched-zzz"}`

	for _, tc := range []struct {
		name                    string
		store                   apilibadmin.CollectorFailureStore
		body                    string
		allowed                 bool
		result, stage, reason   string
		sqlstate, level, via    string
		logsSelectors, wantItem bool
	}{
		{"ok matched", &fakeCollectorFailureStore{page: matchedPage}, matchedBody, true, "ok", "", "", "", "INFO", outcomeLocalOK, true, true},
		{"ok unmatched", &fakeCollectorFailureStore{}, unmatchedBody, true, "ok", "", "", "", "INFO", outcomeLocalOK, false, false},
		{"bad request", &fakeCollectorFailureStore{}, `{}`, true, "bad_request", "validate", "invalid_request", "", "WARN", outcomeLocalOK, false, false},
		{"denied", &fakeCollectorFailureStore{}, matchedBody, false, "denied", "authorize", "not_all_scopes", "", "WARN", outcomeDenied, false, false},
		{"unconfigured", nil, matchedBody, true, "unconfigured", "validate", "store_unset", "", "ERROR", outcomeLocal503, false, false},
		{"standby", &fakeCollectorFailureStore{err: replica}, matchedBody, true, "unconfigured", "primary_check", "replica", "", "ERROR", outcomeLocal503, false, false},
		{"not current", &fakeCollectorFailureStore{err: notCurrent}, matchedBody, true, "projection_not_current", "store", "projection_not_current", "", "ERROR", outcomeLocalError, true, false},
		{"grant missing", &fakeCollectorFailureStore{err: grant}, matchedBody, true, "failed", "store", "grant_missing", "42501", "ERROR", outcomeLocalError, false, false},
		{"schema missing", &fakeCollectorFailureStore{err: schema}, unmatchedBody, true, "failed", "store", "schema_missing", "42703", "ERROR", outcomeLocalError, false, false},
	} {
		var buf bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&buf, nil)))
		srv, _, _ := collectorFailuresServer(t, tc.store, tel)
		rec := httptest.NewRecorder()
		srv.serveAdminCollectorFailuresLocalAs(rec, collectorFailuresRequest(adminCollectorFailuresQueryPath, tc.body, ""), tc.allowed)

		lines := readLogLines(t, &buf)
		if len(lines) != 1 {
			t.Fatalf("%s: %d read lines, want 1: %s", tc.name, len(lines), buf.String())
		}
		line := lines[0]
		if line["level"] != tc.level || line["result"] != tc.result || line["operation"] != "collector_failures_query" || line["correlation_id"] == "" {
			t.Errorf("%s: line %v, want level %s result %s", tc.name, line, tc.level, tc.result)
		}
		if tc.result != "ok" && (line["stage"] != tc.stage || line["reason"] != tc.reason || line["sqlstate"] != tc.sqlstate) {
			t.Errorf("%s: stage %v reason %v sqlstate %v, want %s %s %q", tc.name, line["stage"], line["reason"], line["sqlstate"], tc.stage, tc.reason, tc.sqlstate)
		}
		_, hasKind := line["collector_kind"]
		if hasKind != tc.logsSelectors {
			t.Errorf("%s: collector_kind logged %v, want %v", tc.name, hasKind, tc.logsSelectors)
		}
		if tc.wantItem && (line["items"] != float64(1) || line["truncated"] != true) {
			t.Errorf("%s: items %v truncated %v", tc.name, line["items"], line["truncated"])
		}
		for _, leak := range []string{"scope-zzz", "wi-zzz", "cursor-zzz", "kind-unmatched-zzz", "instance-unmatched-zzz", "hunter2"} {
			if strings.Contains(buf.String(), leak) {
				t.Errorf("%s: log carries %q", tc.name, leak)
			}
		}
		snap := tel.snapshot()
		if got := snap.terminalFailureReads["collector_failures_query"][tc.result]; got != 1 {
			t.Errorf("%s: counter = %v", tc.name, snap.terminalFailureReads)
		}
		if snap.dispatches[family][viaNative][tc.via] != 1 {
			t.Errorf("%s: dispatch = %v, want %s", tc.name, snap.dispatches[family], tc.via)
		}
		if tc.allowed != (snap.authorizer[family][decisionAllow] == 1) {
			t.Errorf("%s: authorizer = %v", tc.name, snap.authorizer)
		}
	}
}

// TestTerminalFailureReadsExposition pins the counter in /metrics with
// its closed operation and result labels: an unknown result files
// under failed, and an unknown operation is not counted.
func TestTerminalFailureReadsExposition(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	tel.countTerminalFailureRead(terminalFailureOpCollectorFailuresQuery, terminalFailureResultOK)
	tel.countTerminalFailureRead(terminalFailureOpCollectorFailuresQuery, "not-a-result")
	tel.countTerminalFailureRead("not-an-operation", terminalFailureResultOK)
	rec := httptest.NewRecorder()
	(&Server{telemetry: tel}).metrics(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, want := range []string{
		"# TYPE eshu_api_terminal_failure_reads_total counter",
		`eshu_api_terminal_failure_reads_total{operation="collector_failures_query",result="ok"} 1`,
		`eshu_api_terminal_failure_reads_total{operation="collector_failures_query",result="failed"} 1`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("/metrics lacks %q:\n%s", want, rec.Body.String())
		}
	}
	if strings.Contains(rec.Body.String(), "not-an") {
		t.Error("an unknown label value reached /metrics")
	}
	var nilTel *Telemetry
	nilTel.observeTerminalFailureRead(nil, nil, nil, "", 0)
}

// TestTerminalFailureStoreStepsAreTheReaders pins the stage allowlist to
// the step labels the served store emits (internal/failureread), so a
// label no store sends cannot linger and a new one cannot slip in unlisted.
func TestTerminalFailureStoreStepsAreTheReaders(t *testing.T) {
	t.Parallel()

	if got, want := strings.Join(terminalFailureStoreSteps, ","), failureread.StepPrimary+","+failureread.StepStore; got != want {
		t.Fatalf("store steps = %s, want %s", got, want)
	}
}

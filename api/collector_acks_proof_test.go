// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/adminread"
)

// acksProofPool answers the acknowledgements statements by shape: a
// primary, one acknowledgement of class, and one projected hosted
// instance. A hosted-sensitive class makes the production reader issue
// the instance read; any other class does not. It emits no spans by
// design.
type acksProofPool struct{ class string }

func (p acksProofPool) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	at := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
	switch {
	case strings.Contains(sql, "pg_is_in_recovery"):
		return &failuresProofRows{records: [][]any{{false}}}, nil
	case strings.Contains(sql, "FROM collector_instances"):
		return &failuresProofRows{records: [][]any{{"inst-1", "jira", true, true}}}, nil
	default:
		return &failuresProofRows{records: [][]any{{"jira", "inst-1", "s1", p.class, at, "w1", "r", "shared_token", "", at}}}, nil
	}
}

func (acksProofPool) Close() {}

// acksProofHandler wires the lane ON over the production reader on a
// proof pool with class.
func acksProofHandler(class string) (http.Handler, *CoreCallCounter, *RecordingStoreSpans) {
	srv := NewServer("http://core.invalid", skeletonTestKey).WithCollectorAcksCompute(true).
		WithCollectorAckStore(adminread.NewStoreFromPool(acksProofPool{class: class}))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	return withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset)), counter, rec
}

// TestCollectorAcksProofRead is the P-READ proof: a shared-key ON
// success emits the reader's postgresql/read spans from the production
// store path (two for a hosted-insensitive record, three when the
// record needs its instance), the credential-less denial stays
// span-silent, and every leg has zero core-origin calls.
func TestCollectorAcksProofRead(t *testing.T) {
	t.Parallel()

	for class, spans := range map[string]int{"permission_hidden": 2, "vendor.custom-fault": 3} {
		handler, counter, rec := acksProofHandler(class)
		RunProof(t, handler, counter, rec, []ProofCase{
			{
				Name: "collector-acks local success " + class, Kind: ProofRead,
				Requests:     []ProofRequest{{Method: http.MethodPost, Path: adminCollectorAcksQueryPath, Credential: "valid", Body: collectorAcksBody}},
				WantStatuses: []int{http.StatusOK},
				WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: spans, Max: spans}},
			},
			{
				Name: "collector-acks denial silence " + class, Kind: ProofRead,
				Requests:     []ProofRequest{{Method: http.MethodPost, Path: adminCollectorAcksQueryPath, Credential: "missing", Body: collectorAcksBody}},
				WantStatuses: []int{http.StatusUnauthorized},
			},
		})
	}
}

// TestCollectorAcksProofFlow is the P-FLOW proof: an ordered shared-key
// flow (bad JSON 400, success, v1-alias success) with zero core calls
// and the six store spans of the two sensitive reads, plus the denial.
func TestCollectorAcksProofFlow(t *testing.T) {
	t.Parallel()

	handler, counter, rec := acksProofHandler("vendor.custom-fault")
	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "collector-acks ordered flow", Kind: ProofFlow,
			Requests: []ProofRequest{
				{Method: http.MethodPost, Path: adminCollectorAcksQueryPath, Credential: "valid", Body: `{"limit":`},
				{Method: http.MethodPost, Path: adminCollectorAcksQueryPath, Credential: "valid", Body: collectorAcksBody},
				{Method: http.MethodPost, Path: "/api/v1/admin/collector-failures/acknowledgements/query", Credential: "valid", Body: `{}`},
			},
			WantStatuses: []int{http.StatusBadRequest, http.StatusOK, http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 6, Max: 6}},
		},
		{
			Name: "collector-acks flow denial", Kind: ProofFlow,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: adminCollectorAcksQueryPath + "/", Credential: "missing", Body: collectorAcksBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCollectorAcksTelemetry drives the ON lane through every closed
// result and pins the counter, the dispatch outcome, the log level and
// fields, that collector_kind and instance_id are logged only for a
// not-current refusal (taken from the error), and that no reason, scope,
// work item, stored correlation id, caller selector, or backend text
// reaches the log.
func TestCollectorAcksTelemetry(t *testing.T) {
	t.Parallel()

	grant := &adminread.TerminalFailureReadError{Step: adminread.TerminalFailureStepAcks, SQLStateCode: "42501", Err: &pgconn.PgError{Code: "42501", Message: "permission denied hunter2"}}
	schema := &adminread.TerminalFailureReadError{Step: adminread.TerminalFailureStepAckInstances, SQLStateCode: "42703", Err: &pgconn.PgError{Code: "42703"}}
	notCurrent := &adminread.TerminalFailureReadError{Step: adminread.TerminalFailureStepAckInstances, Err: &adminread.AckInstanceProjectionNotCurrentError{Kind: "nc-kind", InstanceID: "nc-instance"}}
	replica := &adminread.TerminalFailureReadError{Step: adminread.TerminalFailureStepPrimary, Err: adminread.ErrTerminalFailureReplica}
	family := classifyFamily(adminCollectorAcksQueryPath)
	if family != "terminal_failure" {
		t.Fatalf("family = %q, want terminal_failure", family)
	}

	for _, tc := range []struct {
		name                  string
		store                 apilibadmin.TerminalFailureAckReader
		body                  string
		allowed               bool
		result, stage, reason string
		sqlstate, level, via  string
		logsInstance          bool
		items                 float64
	}{
		{"ok", &fakeCollectorAckStore{records: collectorAcksTestRecords()}, collectorAcksBody, true, "ok", "", "", "", "INFO", outcomeLocalOK, false, 2},
		{"ok empty", &fakeCollectorAckStore{}, collectorAcksBody, true, "ok", "", "", "", "INFO", outcomeLocalOK, false, 0},
		{"bad request", &fakeCollectorAckStore{}, `[`, true, "bad_request", "validate", "invalid_request", "", "WARN", outcomeLocalOK, false, 0},
		{"denied", &fakeCollectorAckStore{}, collectorAcksBody, false, "denied", "authorize", "not_all_scopes", "", "WARN", outcomeDenied, false, 0},
		{"unconfigured", nil, collectorAcksBody, true, "unconfigured", "validate", "store_unset", "", "ERROR", outcomeLocal503, false, 0},
		{"standby", &fakeCollectorAckStore{err: replica}, collectorAcksBody, true, "unconfigured", "primary_check", "replica", "", "ERROR", outcomeLocal503, false, 0},
		{"not current", &fakeCollectorAckStore{err: notCurrent}, collectorAcksBody, true, "projection_not_current", "ack_instances_read", "projection_not_current", "", "ERROR", outcomeLocalOK, true, 0},
		{"grant missing", &fakeCollectorAckStore{err: grant}, collectorAcksBody, true, "failed", "acks_read", "grant_missing", "42501", "ERROR", outcomeLocalOK, false, 0},
		{"schema missing", &fakeCollectorAckStore{err: schema}, collectorAcksBody, true, "failed", "ack_instances_read", "schema_missing", "42703", "ERROR", outcomeLocalOK, false, 0},
	} {
		var buf bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&buf, nil)))
		srv, _, _, _ := collectorAcksServer(t, tc.store, tel)
		rec := httptest.NewRecorder()
		srv.serveAdminCollectorAcksLocalAs(rec, collectorFailuresRequest(adminCollectorAcksQueryPath, tc.body, ""), tc.allowed)

		lines := readLogLines(t, &buf)
		if len(lines) != 1 {
			t.Fatalf("%s: %d read lines, want 1: %s", tc.name, len(lines), buf.String())
		}
		line := lines[0]
		if line["level"] != tc.level || line["result"] != tc.result || line["operation"] != "acknowledgements_query" || line["correlation_id"] == "" {
			t.Errorf("%s: line %v, want level %s result %s", tc.name, line, tc.level, tc.result)
		}
		if line["items"] != tc.items || line["truncated"] != false {
			t.Errorf("%s: items %v truncated %v, want %v false", tc.name, line["items"], line["truncated"], tc.items)
		}
		if tc.result != "ok" && (line["stage"] != tc.stage || line["reason"] != tc.reason || line["sqlstate"] != tc.sqlstate) {
			t.Errorf("%s: stage %v reason %v sqlstate %v, want %s %s %q", tc.name, line["stage"], line["reason"], line["sqlstate"], tc.stage, tc.reason, tc.sqlstate)
		}
		_, hasKind := line["collector_kind"]
		if hasKind != tc.logsInstance {
			t.Errorf("%s: collector_kind logged %v, want %v", tc.name, hasKind, tc.logsInstance)
		}
		if tc.logsInstance && (line["collector_kind"] != "nc-kind" || line["instance_id"] != "nc-instance") {
			t.Errorf("%s: kind %v instance %v, want the refused instance", tc.name, line["collector_kind"], line["instance_id"])
		}
		for _, leak := range []string{"scope-zzz", "wi-zzz", "reason-zzz", "stored-corr-zzz", "sel-inst-zzz", "sel-scope-zzz", "jira", "hunter2"} {
			if strings.Contains(buf.String(), leak) {
				t.Errorf("%s: log carries %q", tc.name, leak)
			}
		}
		snap := tel.snapshot()
		if got := snap.terminalFailureReads["acknowledgements_query"][tc.result]; got != 1 {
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

// TestCollectorAcksExposition pins the acknowledgements operation on the
// shared counter in /metrics, beside the collector-failures one.
func TestCollectorAcksExposition(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	tel.countTerminalFailureRead(terminalFailureOpAcknowledgementsQuery, terminalFailureResultOK)
	tel.countTerminalFailureRead(terminalFailureOpAcknowledgementsQuery, terminalFailureResultNotCurrent)
	tel.countTerminalFailureRead(terminalFailureOpCollectorFailuresQuery, terminalFailureResultOK)
	rec := httptest.NewRecorder()
	(&Server{telemetry: tel}).metrics(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, want := range []string{
		`eshu_api_terminal_failure_reads_total{operation="collector_failures_query",result="ok"} 1`,
		`eshu_api_terminal_failure_reads_total{operation="acknowledgements_query",result="ok"} 1`,
		`eshu_api_terminal_failure_reads_total{operation="acknowledgements_query",result="projection_not_current"} 1`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("/metrics lacks %q:\n%s", want, rec.Body.String())
		}
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/failureread"
)

// acksProofHandler wires the lane ON over the production adapter and
// core's real reader on a scripted database with class.
func acksProofHandler(t *testing.T, class string) (http.Handler, *CoreCallCounter, *RecordingStoreSpans, *readerProofDB) {
	t.Helper()
	store, db := readerProofStore(t, class)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithCollectorAcksCompute(true).WithCollectorAckStore(store)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	return withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset)), counter, rec, db
}

// TestCollectorAcksProofRead is the P-READ proof: a shared-key ON
// success emits internal/failureread's two postgresql/read spans (the
// primary check and core's read) from the production store path, core's
// reader runs one statement for a hosted-insensitive record and two when
// the record needs its instance, the credential-less denial stays
// span-silent, and every leg has zero core-origin calls.
func TestCollectorAcksProofRead(t *testing.T) {
	t.Parallel()

	for class, statements := range map[string]int32{"permission_hidden": 2, "vendor.custom-fault": 3} {
		const spans = 2
		handler, counter, rec, db := acksProofHandler(t, class)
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
		if got := db.queries.Load(); got != statements {
			t.Errorf("%s: %d statements, want %d", class, got, statements)
		}
	}
}

// TestCollectorAcksProofFlow is the P-FLOW proof: an ordered shared-key
// flow (bad JSON 400, success, v1-alias success) with zero core calls
// and the four store spans of the two sensitive reads, plus the denial.
func TestCollectorAcksProofFlow(t *testing.T) {
	t.Parallel()

	handler, counter, rec, _ := acksProofHandler(t, "vendor.custom-fault")
	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "collector-acks ordered flow", Kind: ProofFlow,
			Requests: []ProofRequest{
				{Method: http.MethodPost, Path: adminCollectorAcksQueryPath, Credential: "valid", Body: `{"limit":`},
				{Method: http.MethodPost, Path: adminCollectorAcksQueryPath, Credential: "valid", Body: collectorAcksBody},
				{Method: http.MethodPost, Path: "/api/v1/admin/collector-failures/acknowledgements/query", Credential: "valid", Body: `{}`},
			},
			WantStatuses: []int{http.StatusBadRequest, http.StatusOK, http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 4, Max: 4}},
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
// not-current refusal (taken from the error, so empty when the filter
// pinned neither), and that no reason, scope,
// work item, stored correlation id, caller selector, or backend text
// reaches the log.
func TestCollectorAcksTelemetry(t *testing.T) {
	t.Parallel()

	grant := &failureread.ReadError{Step: failureread.StepStore, SQLStateCode: "42501", Err: &pgconn.PgError{Code: "42501", Message: "permission denied hunter2"}}
	schema := &failureread.ReadError{Step: failureread.StepStore, SQLStateCode: "42703", Err: &pgconn.PgError{Code: "42703"}}
	notCurrent := &failureread.ReadError{Step: failureread.StepStore, Err: &failureread.ProjectionNotCurrentError{Kind: "nc-kind", InstanceID: "nc-instance"}}
	notCurrentUnpinned := &failureread.ReadError{Step: failureread.StepStore, Err: &failureread.ProjectionNotCurrentError{}}
	replica := &failureread.ReadError{Step: failureread.StepPrimary, Err: failureread.ErrReplica}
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
		logged                []string // kind and instance, nil when not logged
		items                 float64
	}{
		{"ok", &fakeCollectorAckStore{records: collectorAcksTestRecords()}, collectorAcksBody, true, "ok", "", "", "", "INFO", outcomeLocalOK, nil, 2},
		{"ok empty", &fakeCollectorAckStore{}, collectorAcksBody, true, "ok", "", "", "", "INFO", outcomeLocalOK, nil, 0},
		{"bad request", &fakeCollectorAckStore{}, `[`, true, "bad_request", "validate", "invalid_request", "", "WARN", outcomeLocalOK, nil, 0},
		{"denied", &fakeCollectorAckStore{}, collectorAcksBody, false, "denied", "authorize", "not_all_scopes", "", "WARN", outcomeDenied, nil, 0},
		{"unconfigured", nil, collectorAcksBody, true, "unconfigured", "validate", "store_unset", "", "ERROR", outcomeLocal503, nil, 0},
		{"standby", &fakeCollectorAckStore{err: replica}, collectorAcksBody, true, "unconfigured", "primary_check", "replica", "", "ERROR", outcomeLocal503, nil, 0},
		{"not current", &fakeCollectorAckStore{err: notCurrent}, collectorAcksBody, true, "projection_not_current", "store", "projection_not_current", "", "ERROR", outcomeLocalError, []string{"nc-kind", "nc-instance"}, 0},
		{"not current unpinned", &fakeCollectorAckStore{err: notCurrentUnpinned}, collectorAcksBody, true, "projection_not_current", "store", "projection_not_current", "", "ERROR", outcomeLocalError, []string{"", ""}, 0},
		{"grant missing", &fakeCollectorAckStore{err: grant}, collectorAcksBody, true, "failed", "store", "grant_missing", "42501", "ERROR", outcomeLocalError, nil, 0},
		{"schema missing", &fakeCollectorAckStore{err: schema}, collectorAcksBody, true, "failed", "store", "schema_missing", "42703", "ERROR", outcomeLocalError, nil, 0},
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
		if hasKind != (tc.logged != nil) {
			t.Errorf("%s: collector_kind logged %v, want %v", tc.name, hasKind, tc.logged != nil)
		}
		if tc.logged != nil && (line["collector_kind"] != tc.logged[0] || line["instance_id"] != tc.logged[1]) {
			t.Errorf("%s: kind %v instance %v, want %q", tc.name, line["collector_kind"], line["instance_id"], tc.logged)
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

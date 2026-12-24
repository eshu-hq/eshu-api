// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// smallConfig returns a valid Config with a one-slot semaphore.
func smallConfig(t *testing.T) Config {
	t.Helper()
	env := validEnv()
	env[EnvMaxConns] = "1"
	cfg, enabled, err := LoadConfig(envMap(env), "neo4j")
	if err != nil || !enabled {
		t.Fatalf("LoadConfig: (%v, %v)", enabled, err)
	}
	return cfg
}

func newTestQueryRunner(t *testing.T, fake *fakeFactory) *QueryRunner {
	t.Helper()
	q, err := NewQueryRunner(fake, testConfig(t))
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	q.retryDelay = time.Millisecond
	return q
}

// TestQueryRunner_ScannerRefusesWritesBeforeSessions proves every
// write construct is refused with zero sessions opened on the
// counting fake (ruling Q1.6 / Required proof 3).
func TestQueryRunner_ScannerRefusesWritesBeforeSessions(t *testing.T) {
	t.Parallel()

	writes := []string{
		"CREATE (n:Repository {id: 'x'})",
		"MERGE (n:Repository {id: 'x'})",
		"MATCH (n) SET n.x = 1",
		"MATCH (n) DELETE n",
		"MATCH (n) DETACH DELETE n",
		"MATCH (n) REMOVE n.x",
		"FOREACH (x IN [1] | CREATE ())",
		"CALL db.labels()",
		"CALL apoc.cypher.run('MATCH (n) RETURN n', {})",
		"RETURN apoc.text.join([], ',')",
		"RETURN dbms.components()",
		"LOAD CSV FROM 'file:///x.csv' AS row RETURN row",
		"load csv from 'file:///x.csv' as row return row",
		"DROP INDEX repo_id_idx",
		"USE neo4j MATCH (n) RETURN n",
		"GRANT ROLE admin TO bob",
		"ALTER USER bob SET PASSWORD 'x'",
		"START DATABASE neo4j",
		"STOP DATABASE neo4j",
		"TERMINATE TRANSACTIONS 'x'",
		"MATCH/**/ (n) SET n.x = 1",
		"CALL { CREATE (n) } RETURN n",
		"",
		"   ",
	}
	for _, stmt := range writes {
		fake := &fakeFactory{}
		q := newTestQueryRunner(t, fake)
		_, err := q.Run(context.Background(), stmt, nil)
		if err == nil {
			t.Errorf("Run(%q): nil error, want the bridged failed face", stmt)
			continue
		}
		if err.Error() != coreTextFailed {
			t.Errorf("Run(%q) error = %q, want %q", stmt, err.Error(), coreTextFailed)
		}
		if got := fake.sessionsOpened(); got != 0 {
			t.Errorf("Run(%q) opened %d sessions, want 0", stmt, got)
		}
	}
}

// TestQueryRunner_AllowsSubqueryAndStartVar proves the two scanner
// corrections end to end: the statements reach the fake driver.
func TestQueryRunner_AllowsSubqueryAndStartVar(t *testing.T) {
	t.Parallel()

	reads := []string{
		"CALL { MATCH (a) RETURN a UNION MATCH (b) RETURN b } RETURN a",
		"MATCH (start:Repository)-[:DEPENDS_ON*1..3]->(dep) RETURN dep.name AS repo",
		"MATCH (n) RETURN n.offset AS offset, n.set AS s",
	}
	for _, stmt := range reads {
		fake := &fakeFactory{rows: []map[string]any{{"repo": "api"}}}
		q := newTestQueryRunner(t, fake)
		rows, err := q.Run(context.Background(), stmt, nil)
		if err != nil {
			t.Errorf("Run(%q): %v", stmt, err)
			continue
		}
		if len(rows) != 1 || rows[0]["repo"] != "api" {
			t.Errorf("Run(%q) rows = %v", stmt, rows)
		}
		if got := fake.sessionsOpened(); got != 1 {
			t.Errorf("Run(%q) opened %d sessions, want 1", stmt, got)
		}
	}
}

// TestQueryRunner_RunSingleTable pins core's RunSingle semantics:
// zero rows is nil, nil; two or more rows yields the first; driver
// values pass through by identity.
func TestQueryRunner_RunSingleTable(t *testing.T) {
	t.Parallel()

	t.Run("zero rows", func(t *testing.T) {
		t.Parallel()
		q := newTestQueryRunner(t, &fakeFactory{})
		row, err := q.RunSingle(context.Background(), "MATCH (n) RETURN n", nil)
		if row != nil || err != nil {
			t.Fatalf("RunSingle = (%v, %v), want (nil, nil)", row, err)
		}
	})

	t.Run("first of many with value identity", func(t *testing.T) {
		t.Parallel()
		sentinel := &struct{ id string }{"node-1"}
		fake := &fakeFactory{rows: []map[string]any{
			{"node": sentinel},
			{"node": &struct{ id string }{"node-2"}},
		}}
		q := newTestQueryRunner(t, fake)
		row, err := q.RunSingle(context.Background(), "MATCH (n) RETURN n", nil)
		if err != nil {
			t.Fatalf("RunSingle: %v", err)
		}
		if row["node"] != any(sentinel) {
			t.Fatalf("RunSingle row value = %v, want the identical driver value", row["node"])
		}
	})

	t.Run("error passes through", func(t *testing.T) {
		t.Parallel()
		fake := &fakeFactory{runErr: errors.New("boom with host bolt://secret")}
		q := newTestQueryRunner(t, fake)
		_, err := q.RunSingle(context.Background(), "MATCH (n) RETURN n", nil)
		if err == nil || err.Error() != coreTextFailed {
			t.Fatalf("RunSingle error = %v, want the bridged failed face", err)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatalf("driver text leaked into the bridged face: %q", err.Error())
		}
	})
}

// TestQueryRunner_NoCallerDeadlineSucceeds pins the deliberate
// divergence from the delta Runner: a bare request context is
// served under the runner's own bound.
func TestQueryRunner_NoCallerDeadlineSucceeds(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{rows: []map[string]any{{"n": int64(1)}}}
	q := newTestQueryRunner(t, fake)
	rows, err := q.Run(context.Background(), "MATCH (n) RETURN n", nil)
	if err != nil {
		t.Fatalf("Run without caller deadline: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
	if len(fake.timeouts) != 1 || fake.timeouts[0] <= 0 || fake.timeouts[0] > ReadTimeout {
		t.Fatalf("tx timeouts = %v, want one bound within ReadTimeout", fake.timeouts)
	}
}

// TestCoreGraphError_Bridge proves the text bridge: a bridged
// verdict matches (via errors.Is) a distinct sentinel carrying
// the same core text — exactly how the pinned handlers compare
// against querycontract — and never the sibling verdict.
func TestCoreGraphError_Bridge(t *testing.T) {
	t.Parallel()

	coreUnavailable := errors.New(coreTextUnavailable)
	coreDeadline := errors.New(coreTextDeadline)
	coreFailed := errors.New(coreTextFailed)

	unavailable := &CoreGraphError{text: coreTextUnavailable, Reason: reasonConnectivity}
	if !errors.Is(unavailable, coreUnavailable) {
		t.Error("bridged unavailable does not match the same-text sentinel")
	}
	if errors.Is(unavailable, coreDeadline) {
		t.Error("bridged unavailable matched the deadline sentinel")
	}
	deadline := &CoreGraphError{text: coreTextDeadline, Reason: reasonDeadline, Code: "Neo.X"}
	if !errors.Is(deadline, coreDeadline) {
		t.Error("bridged deadline does not match the same-text sentinel")
	}
	if errors.Is(deadline, coreUnavailable) {
		t.Error("bridged deadline matched the unavailable sentinel")
	}
	failed := &CoreGraphError{text: coreTextFailed, Reason: reasonServer}
	if errors.Is(failed, coreFailed) || errors.Is(failed, coreUnavailable) || errors.Is(failed, coreDeadline) {
		t.Error("the failed face matched a sentinel; handlers must fall through to 500")
	}
	if unavailable.Error() != coreTextUnavailable || deadline.Error() != coreTextDeadline || failed.Error() != coreTextFailed {
		t.Error("Error() must render exactly the core public text")
	}
	if deadline.GraphReason() != reasonDeadline || deadline.GraphStatusCode() != "Neo.X" {
		t.Error("reason/code must ride the accessors, not Error()")
	}
	if strings.Contains(deadline.Error(), "Neo.X") {
		t.Error("status code leaked into Error()")
	}
}

// TestQueryRunner_BridgedVerdicts drives the neutral session-layer
// verdicts through Run and pins the re-facing: connectivity and
// transient become the unavailable text (retried once), server
// failures the failed text (never retried), deadline the deadline
// text (never retried).
func TestQueryRunner_BridgedVerdicts(t *testing.T) {
	t.Parallel()

	t.Run("unavailable retries once then bridges", func(t *testing.T) {
		t.Parallel()
		verdict := &ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: reasonConnectivity}
		fake := &fakeFactory{runErrs: []error{verdict, verdict}}
		q := newTestQueryRunner(t, fake)
		_, err := q.Run(context.Background(), "MATCH (n) RETURN n", nil)
		if err == nil || err.Error() != coreTextUnavailable {
			t.Fatalf("error = %v, want the bridged unavailable face", err)
		}
		if !errors.Is(err, errors.New(coreTextUnavailable)) {
			t.Fatal("bridged unavailable does not satisfy the handler-side Is check")
		}
		if got := fake.runCalls(); got != 2 {
			t.Fatalf("run calls = %d, want 2 (one retry)", got)
		}
		var bridged *CoreGraphError
		if !errors.As(err, &bridged) || bridged.GraphReason() != reasonConnectivity {
			t.Fatalf("reason lost in the bridge: %v", err)
		}
	})

	t.Run("unavailable then success", func(t *testing.T) {
		t.Parallel()
		verdict := &ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: reasonTransient, Code: "Neo.TransientError.General"}
		fake := &fakeFactory{rows: []map[string]any{{"n": int64(1)}}, runErrs: []error{verdict, nil}}
		q := newTestQueryRunner(t, fake)
		rows, err := q.Run(context.Background(), "MATCH (n) RETURN n", nil)
		if err != nil || len(rows) != 1 {
			t.Fatalf("Run = (%v, %v), want the retried success", rows, err)
		}
	})

	t.Run("server failure bridges to failed without retry", func(t *testing.T) {
		t.Parallel()
		verdict := &ReadError{Sentinel: ErrGraphReadFailed, Reason: reasonServer, Code: "Neo.ClientError.Statement.SyntaxError"}
		fake := &fakeFactory{runErr: verdict}
		q := newTestQueryRunner(t, fake)
		_, err := q.Run(context.Background(), "MATCH (n) RETURN n", nil)
		if err == nil || err.Error() != coreTextFailed {
			t.Fatalf("error = %v, want the bridged failed face", err)
		}
		if got := fake.runCalls(); got != 1 {
			t.Fatalf("run calls = %d, want 1 (no retry)", got)
		}
		var bridged *CoreGraphError
		if !errors.As(err, &bridged) || bridged.GraphStatusCode() != "Neo.ClientError.Statement.SyntaxError" {
			t.Fatalf("status code lost in the bridge: %v", err)
		}
	})

	t.Run("deadline from the read context", func(t *testing.T) {
		t.Parallel()
		fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 2)}
		q := newTestQueryRunner(t, fake)
		q.readTimeout = 20 * time.Millisecond
		_, err := q.Run(context.Background(), "MATCH (n) RETURN n", nil)
		if err == nil || err.Error() != coreTextDeadline {
			t.Fatalf("error = %v, want the bridged deadline face", err)
		}
		if !errors.Is(err, errors.New(coreTextDeadline)) {
			t.Fatal("bridged deadline does not satisfy the handler-side Is check")
		}
		if got := fake.runCalls(); got != 1 {
			t.Fatalf("run calls = %d, want 1 (no retry)", got)
		}
	})

	t.Run("canceled context opens no session", func(t *testing.T) {
		t.Parallel()
		fake := &fakeFactory{}
		q := newTestQueryRunner(t, fake)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := q.Run(ctx, "MATCH (n) RETURN n", nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want a cancel", err)
		}
		if got := fake.sessionsOpened(); got != 0 {
			t.Fatalf("opened %d sessions, want 0", got)
		}
	})

	t.Run("nil session is the failed face", func(t *testing.T) {
		t.Parallel()
		fake := &fakeFactory{nilSess: true}
		q := newTestQueryRunner(t, fake)
		_, err := q.Run(context.Background(), "MATCH (n) RETURN n", nil)
		if err == nil || err.Error() != coreTextFailed {
			t.Fatalf("error = %v, want the bridged failed face", err)
		}
	})
}

// TestQueryRunner_FullCapWaitsAndServes fills the one slot and
// proves the next call waits inside its statement budget (the
// #424 bounded wait, arbiter ruling (c): the L1 fail-fast
// overflow face is superseded for QueryRunner only) and serves
// once the holder releases — opening its session only then.
func TestQueryRunner_FullCapWaitsAndServes(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 2)}
	q, err := NewQueryRunner(fake, smallConfig(t))
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	q.retryDelay = time.Millisecond
	done := make(chan error, 1)
	go func() {
		_, runErr := q.Run(context.Background(), "MATCH (n) RETURN n", nil)
		done <- runErr
	}()
	<-fake.entered
	waited := make(chan error, 1)
	go func() {
		_, runErr := q.Run(context.Background(), "MATCH (n) RETURN n", nil)
		waited <- runErr
	}()
	time.Sleep(40 * time.Millisecond)
	select {
	case runErr := <-waited:
		t.Fatalf("full-cap call returned %v before release, want it waiting on the slot", runErr)
	default:
	}
	if got := fake.sessionsOpened(); got != 1 {
		t.Fatalf("sessions opened = %d, want 1 while the second call waits", got)
	}
	close(fake.block)
	if runErr := <-done; runErr != nil {
		t.Fatalf("blocked run: %v", runErr)
	}
	if runErr := <-waited; runErr != nil {
		t.Fatalf("waited run after release: %v, want served", runErr)
	}
	if got := fake.sessionsOpened(); got != 2 {
		t.Fatalf("sessions opened = %d, want 2 (holder, then the waited call)", got)
	}
}

// TestQueryRunner_RecordsImpactSpan pins the fixed span name and
// the neo4j/read labels, with no statement text anywhere.
func TestQueryRunner_RecordsImpactSpan(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{rows: []map[string]any{{"n": int64(1)}}}
	q := newTestQueryRunner(t, fake)
	ctx, rec := withRecorder(context.Background())
	if _, err := q.Run(ctx, "MATCH (n) RETURN n.name", nil); err != nil {
		t.Fatalf("Run: %v", err)
	}
	spans := rec.Snapshot()
	if len(spans) != 1 {
		t.Fatalf("spans = %v, want exactly one", spans)
	}
	if spans[0].Name != ImpactSpanName || spans[0].System != "neo4j" || spans[0].Operation != "read" {
		t.Fatalf("span = %+v, want the fixed impact span", spans[0])
	}
	if ImpactSpanName != "graphread.impact_graph_query" {
		t.Fatalf("ImpactSpanName = %q", ImpactSpanName)
	}
}

// TestQueryRunner_RecordsSpanPerAttempt pins the ruling's
// one-span-per-driver-statement granularity (Q1.5): a Run
// that retries on unavailability records one span per
// attempt, each on its own fresh session, not one per Run.
func TestQueryRunner_RecordsSpanPerAttempt(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{
		rows:    []map[string]any{{"n": int64(1)}},
		runErrs: []error{&ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: reasonConnectivity}},
	}
	q := newTestQueryRunner(t, fake)
	ctx, rec := withRecorder(context.Background())
	if _, err := q.Run(ctx, "MATCH (n) RETURN n.name", nil); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := fake.sessionsOpened(); got != 2 {
		t.Fatalf("sessions opened = %d, want 2 (one per attempt)", got)
	}
	spans := rec.Snapshot()
	if len(spans) != 2 {
		t.Fatalf("spans = %v, want one per attempt (2)", spans)
	}
	for _, span := range spans {
		if span.Name != ImpactSpanName {
			t.Fatalf("span = %+v, want the fixed impact span", span)
		}
	}
}

// TestSource_SharesOneSemaphore proves the delta Runner and the
// QueryRunner contend for the same slots: a delta statement
// holding the only slot makes the impact call wait on that same
// semaphore (bounded wait), and it serves after the release.
func TestSource_SharesOneSemaphore(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 2)}
	src, err := NewSource(fake, smallConfig(t))
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	if src.DeltaRunner() == nil || src.QueryRunner() == nil {
		t.Fatal("source runners must both be built")
	}
	if src.Config().ConcurrencyCap != 1 {
		t.Fatalf("config cap = %d, want 1", src.Config().ConcurrencyCap)
	}
	done := make(chan error, 1)
	go func() {
		_, runErr := src.DeltaRunner().Run(deadlineCtx(t, 5*time.Second), AllowedStatement, okParams)
		done <- runErr
	}()
	<-fake.entered
	waited := make(chan error, 1)
	go func() {
		_, runErr := src.QueryRunner().Run(context.Background(), "MATCH (n) RETURN n", nil)
		waited <- runErr
	}()
	time.Sleep(40 * time.Millisecond)
	select {
	case runErr := <-waited:
		t.Fatalf("impact call returned %v while the delta run holds the shared slot, want it waiting", runErr)
	default:
	}
	close(fake.block)
	if runErr := <-done; runErr != nil {
		t.Fatalf("delta run: %v", runErr)
	}
	if runErr := <-waited; runErr != nil {
		t.Fatalf("impact run after release: %v, want served on the shared slot", runErr)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	var nilSource *Source
	if err := nilSource.Close(context.Background()); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

// TestQueryRunner_ConstructorsRefuseBadInput pins the fail-closed
// constructors.
func TestQueryRunner_ConstructorsRefuseBadInput(t *testing.T) {
	t.Parallel()

	if _, err := NewQueryRunner(nil, testConfig(t)); err == nil {
		t.Error("NewQueryRunner(nil factory): want an error")
	}
	if _, err := NewSource(nil, testConfig(t)); err == nil {
		t.Error("NewSource(nil factory): want an error")
	}
	if _, err := NewQueryRunner(&fakeFactory{}, Config{}); err == nil {
		t.Error("NewQueryRunner with an invalid config: want an error")
	}
	if _, err := NewSource(&fakeFactory{}, Config{}); err == nil {
		t.Error("NewSource with an invalid config: want an error")
	}
	var nilRunner *QueryRunner
	if _, err := nilRunner.Run(context.Background(), "MATCH (n) RETURN n", nil); err == nil {
		t.Error("nil QueryRunner Run: want an error")
	}
}

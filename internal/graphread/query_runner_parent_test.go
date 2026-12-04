// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

// Parent-first parity for the core caller-deadline policy, past the
// failure paths query_runner_deadline_test.go pins: pinned core's
// graphReadResult consults the parent context before it looks at the
// attempt's error, so rows that arrive after the parent ended are
// dropped (pin neo4j_read_policy_test.go
// TestNeo4jReaderParentDeadlineWinsIfBackendReturnsRowsAfterCancellation)
// and a parent cancel surfaces unchanged
// (TestNeo4jReaderParentCancellationWinsWithoutOpeningRetry).

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// lateFactory is a SessionFactory whose every statement waits for its
// context to end and then returns rows with no error, modelling a
// backend that answers after the caller has gone. onRun, when set, runs
// once the statement is inside the driver (a deterministic mid-statement
// cancel).
type lateFactory struct {
	opened chan struct{}
	onRun  func()
}

func (f *lateFactory) NewReadSession(context.Context) Session {
	f.opened <- struct{}{}
	return lateSession{onRun: f.onRun}
}

func (f *lateFactory) Close(context.Context) error { return nil }

type lateSession struct{ onRun func() }

func (s lateSession) Run(ctx context.Context, _ string, _ map[string]any, _ time.Duration) ([]map[string]any, error) {
	if s.onRun != nil {
		s.onRun()
	}
	<-ctx.Done()
	return []map[string]any{{"late": true}}, nil
}

func (lateSession) Close(context.Context) error { return nil }

// wantRawCancel fails unless err is the parent's own context.Canceled,
// unwrapped, as core returns it.
func wantRawCancel(t *testing.T, err error) {
	t.Helper()
	if err != context.Canceled { //nolint:errorlint // identity is the contract: core returns parentCtx.Err() unchanged.
		t.Fatalf("err = %v (%T), want the parent's raw context.Canceled", err, err)
	}
}

// TestQueryRunner_CoreParentWinsOverLateRows pins the success path:
// under the policy an attempt that returns rows after the parent ended
// answers the parent's verdict with no rows; the default runner keeps
// returning the rows.
func TestQueryRunner_CoreParentWinsOverLateRows(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		policy bool
		// ctx builds the caller context; cancelOnRun cancels it once the
		// statement is inside the driver.
		ctx         func() (context.Context, context.CancelFunc)
		cancelOnRun bool
		wantRows    bool
		check       func(*testing.T, error)
	}{
		{
			name:   "policy runner drops rows after a plain caller deadline",
			policy: true,
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 200*time.Millisecond)
			},
			check: wantRawDeadline,
		},
		{
			name:        "policy runner drops rows after a parent cancel",
			policy:      true,
			ctx:         func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) },
			cancelOnRun: true,
			check:       wantRawCancel,
		},
		{
			name:   "policy runner bridges rows after core's bounded budget",
			policy: true,
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeoutCause(context.Background(), 200*time.Millisecond, errors.New(coreTextBoundedBudget))
			},
			check: wantDeadlineFace,
		},
		{
			name: "default runner keeps rows after a plain caller deadline",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 200*time.Millisecond)
			},
			wantRows: true,
			check: func(t *testing.T, err error) {
				t.Helper()
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := tc.ctx()
			defer cancel()
			fake := &lateFactory{opened: make(chan struct{}, 2)}
			if tc.cancelOnRun {
				fake.onRun = cancel
			}
			q, err := NewQueryRunner(fake, testConfig(t))
			if err != nil {
				t.Fatalf("NewQueryRunner: %v", err)
			}
			if tc.policy {
				q = q.WithCoreCallerDeadline()
			}
			rows, err := q.Run(ctx, "MATCH (n) RETURN n", nil)
			tc.check(t, err)
			if gotRows := rows != nil; gotRows != tc.wantRows {
				t.Fatalf("rows = %v, want rows %v", rows, tc.wantRows)
			}
			if got := len(fake.opened); got != 1 {
				t.Fatalf("sessions opened = %d, want 1 (no retry)", got)
			}
		})
	}
}

// TestQueryRunner_CoreParentCancelIsRaw pins the failure paths: a
// parent cancel, before any session or mid-statement, is the parent's
// raw context.Canceled under the policy, as core returns it.
func TestQueryRunner_CoreParentCancelIsRaw(t *testing.T) {
	t.Parallel()

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	q, fake := stalledRunner(t, true, 0)
	_, err := q.Run(canceled, "MATCH (n) RETURN n", nil)
	wantRawCancel(t, err)
	if got := fake.sessionsOpened(); got != 0 {
		t.Fatalf("sessions opened = %d, want 0", got)
	}

	ctx, cancelMid := context.WithCancel(context.Background())
	defer cancelMid()
	mid := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	q = newTestQueryRunner(t, mid).WithCoreCallerDeadline()
	go func() {
		<-mid.entered
		cancelMid()
	}()
	_, err = q.Run(ctx, "MATCH (n) RETURN n", nil)
	wantRawCancel(t, err)
	if got := mid.sessionsOpened(); got != 1 {
		t.Fatalf("sessions opened = %d, want 1 (canceled mid-statement, no retry)", got)
	}
}

// TestQueryRunner_CoreBudgetExpiresDuringSlotWait pins the policy
// runner's own budget on the wait path: with the only slot held past
// the waiter's statement budget and no caller deadline, the queued leg
// answers the bridged deadline face (504), not a raw deadline, and
// opens no session.
func TestQueryRunner_CoreBudgetExpiresDuringSlotWait(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	holder, waiter := waitPair(t, fake)
	waiter = waiter.WithCoreCallerDeadline()
	waiter.readTimeout = 40 * time.Millisecond
	held := holdSlot(t, fake, holder)

	_, err := waiter.Run(context.Background(), "MATCH (n) RETURN n", nil)
	wantDeadlineFace(t, err)
	if got := fake.sessionsOpened(); got != 1 {
		t.Fatalf("sessions opened = %d, want 1 (holder only)", got)
	}
	close(fake.block)
	if runErr := <-held; runErr != nil {
		t.Fatalf("holder run: %v", runErr)
	}
}

// TestCoreTextBoundedBudgetMatchesPin guards the text bridge for core's
// bounded graph-read budget: the linked core module must still create
// errBoundedGraphReadBudget with exactly coreTextBoundedBudget, or the
// policy runner would turn core's 504 budget verdict into a raw 500.
func TestCoreTextBoundedBudgetMatchesPin(t *testing.T) {
	t.Parallel()

	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		t.Fatal("linked core module has no directory; run go mod download")
	}
	src, err := os.ReadFile(filepath.Join(dir, "internal", "query", "querycontract", "graph_query_name.go"))
	if err != nil {
		t.Fatalf("read pinned graph_query_name.go: %v", err)
	}
	want := `var errBoundedGraphReadBudget = errors.New("` + coreTextBoundedBudget + `")`
	if !strings.Contains(string(src), want) {
		t.Fatalf("pinned graph_query_name.go no longer declares %s; re-derive coreTextBoundedBudget", want)
	}
}

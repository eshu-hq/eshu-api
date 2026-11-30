// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// ctxStore is a governance audit store whose Append records the context it
// was handed and whose Summary answers a fixed value.
type ctxStore struct {
	appends   int
	err       error
	ctxErr    error
	deadline  time.Duration
	hadCancel bool
	summaries int
}

func (s *ctxStore) Summary(context.Context) (coreserve.GovernanceAuditSummary, error) {
	s.summaries++
	return coreserve.GovernanceAuditSummary{}, nil
}

func (s *ctxStore) Append(ctx context.Context, _ []coreserve.GovernanceAuditEvent) error {
	s.appends++
	s.ctxErr = ctx.Err()
	if d, ok := ctx.Deadline(); ok {
		s.deadline = time.Until(d)
		s.hadCancel = true
	}
	return s.err
}

// TestAuthG4AuditAppendSurvivesExpiredRequest pins the G4 wiring audit
// decorator (ruling section 5): the token routes append through it with
// the raw request context, which the lane budget may already have ended;
// the append still runs on a live context bounded by core's own 500ms,
// forwards the inner error, counts every event on the shared
// eshu_api_auth_audit_events_total series by result, and Summary reaches
// the audit-pool store.
func TestAuthG4AuditAppendSurvivesExpiredRequest(t *testing.T) {
	p, err := otelsdk.New(context.Background(), otelsdk.Config{})
	if err != nil {
		t.Fatalf("otelsdk.New: %v", err)
	}
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	shared, err := newCountingAuditAppender(&fakeAppender{}, p.MeterProvider(), log)
	if err != nil {
		t.Fatalf("newCountingAuditAppender: %v", err)
	}
	store := &ctxStore{}
	g4, err := newAuthG4AuditStore(store, shared)
	if err != nil {
		t.Fatalf("newAuthG4AuditStore: %v", err)
	}
	expired, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-expired.Done()
	events := make([]coreserve.GovernanceAuditEvent, 2)
	if err := g4.Append(expired, events); err != nil {
		t.Fatalf("Append on an expired request = %v", err)
	}
	if store.appends != 1 || store.ctxErr != nil {
		t.Fatalf("store appends = %d ctx err = %v, want one append on a live context", store.appends, store.ctxErr)
	}
	if !store.hadCancel || store.deadline <= 0 || store.deadline > authG4AuditAppendTimeout {
		t.Fatalf("append deadline in %s (set %v), want within %s", store.deadline, store.hadCancel, authG4AuditAppendTimeout)
	}
	if authG4AuditAppendTimeout != 500*time.Millisecond {
		t.Fatalf("authG4AuditAppendTimeout = %s, want core's own 500ms", authG4AuditAppendTimeout)
	}
	driverErr := errors.New("dial tcp secret-host.internal:5432: refused for role eshu_api_authlib_audit")
	store.err = driverErr
	if err := g4.Append(expired, events[:1]); !errors.Is(err, driverErr) {
		t.Fatalf("failed append = %v, want the inner error", err)
	}
	if _, err := g4.Summary(context.Background()); err != nil || store.summaries != 1 {
		t.Fatalf("Summary = %v (store summaries %d), want the audit-pool store's", err, store.summaries)
	}
	var b bytes.Buffer
	p.WriteMetrics(&b)
	line := func(result string, n int) string {
		return fmt.Sprintf(`%s{otel_scope_name="eshu-api/otelsdk",otel_scope_schema_url="",otel_scope_version="",result="%s",service_name="eshu-api",service_namespace="eshu"} %d`,
			authAuditEventsMetric, result, n)
	}
	if body := b.String(); !strings.Contains(body, line("ok", 2)) || !strings.Contains(body, line("error", 1)) {
		t.Fatalf("shared counter wrong, want ok=2 error=1:\n%s", body)
	}
	if strings.Contains(logs.String(), "secret-host") || strings.Contains(logs.String(), "eshu_api_authlib_audit") {
		t.Fatalf("WARN leaks the driver text: %s", logs.String())
	}
	if _, err := newAuthG4AuditStore(nil, shared); err == nil {
		t.Fatal("newAuthG4AuditStore(nil) = nil error, want a refusal")
	}
	if _, err := newAuthG4AuditStore(store, nil); err == nil {
		t.Fatal("newAuthG4AuditStore without the shared counter = nil error, want a refusal")
	}
}

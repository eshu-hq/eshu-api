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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// fakeAppender records batches and answers err.
type fakeAppender struct {
	batches int
	err     error
}

func (f *fakeAppender) Append(_ context.Context, _ []coreserve.GovernanceAuditEvent) error {
	f.batches++
	return f.err
}

// TestCountingAuditAppenderCountsByResult pins the decorator: batches
// forward unchanged, the inner error returns unchanged, events count by
// result from a zero baseline, and a failure logs one WARN with a closed
// reason and never the driver text.
func TestCountingAuditAppenderCountsByResult(t *testing.T) {
	p, err := otelsdk.New(context.Background(), otelsdk.Config{})
	if err != nil {
		t.Fatalf("otelsdk.New: %v", err)
	}
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	var logs bytes.Buffer
	inner := &fakeAppender{}
	a, err := newCountingAuditAppender(inner, p.MeterProvider(), slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("newCountingAuditAppender: %v", err)
	}
	scrape := func() string {
		var b bytes.Buffer
		p.WriteMetrics(&b)
		return b.String()
	}
	line := func(result string, n int) string {
		return fmt.Sprintf(`%s{otel_scope_name="eshu-api/otelsdk",otel_scope_schema_url="",otel_scope_version="",result="%s",service_name="eshu-api",service_namespace="eshu"} %d`,
			authAuditEventsMetric, result, n)
	}
	if body := scrape(); !strings.Contains(body, line("ok", 0)) || !strings.Contains(body, line("error", 0)) {
		t.Fatalf("baseline missing:\n%s", body)
	}
	events := make([]coreserve.GovernanceAuditEvent, 3)
	if err := a.Append(context.Background(), events); err != nil {
		t.Fatalf("ok append = %v", err)
	}
	driverErr := errors.New("dial tcp secret-host.internal:5432: connection refused for role eshu_api_authlib_audit")
	inner.err = driverErr
	if err := a.Append(context.Background(), events[:2]); !errors.Is(err, driverErr) {
		t.Fatalf("failed append = %v, want the inner error unchanged", err)
	}
	inner.err = fmt.Errorf("wrapped: %w", context.Canceled)
	_ = a.Append(context.Background(), events[:1])
	if inner.batches != 3 {
		t.Fatalf("inner batches = %d, want 3", inner.batches)
	}
	if body := scrape(); !strings.Contains(body, line("ok", 3)) || !strings.Contains(body, line("error", 3)) {
		t.Fatalf("counts wrong:\n%s", body)
	}
	if got := strings.Count(logs.String(), "eshu-api auth audit append failed"); got != 2 {
		t.Fatalf("WARN lines = %d, want 2: %s", got, logs.String())
	}
	for _, want := range []string{`"reason":"other"`, `"reason":"canceled"`, `"events":2`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs lack %s: %s", want, logs.String())
		}
	}
	if strings.Contains(logs.String(), "secret-host") || strings.Contains(logs.String(), "eshu_api_authlib_audit") {
		t.Fatalf("WARN carried driver text: %s", logs.String())
	}
	if _, err := newCountingAuditAppender(nil, p.MeterProvider(), slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("nil inner appender must refuse")
	}
}

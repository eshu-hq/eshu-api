// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/eshu-hq/eshu-api/internal/authhttp"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

// authAuditEventsMetric counts governance audit events the G2 library
// handed to the audit pool, by result. The library discards every append
// error (its middleware calls `_ = audit.Append(...)`), so this counter
// and the WARN line are the only operator signal for lost audit rows.
const authAuditEventsMetric = "eshu_api_auth_audit_events_total"

// Closed result labels of authAuditEventsMetric.
const (
	auditResultOK    = "ok"
	auditResultError = "error"
)

// countingAuditAppender decorates the library's governance audit
// appender: it forwards every batch unchanged, returns the inner error
// unchanged, and counts the events by result. A failed append also logs
// one WARN with the event count and a closed reason, never the driver
// text (which can carry a host or role name).
type countingAuditAppender struct {
	next    authhttp.GovernanceAuditAppender
	counter metric.Int64Counter
	ok      metric.AddOption
	failed  metric.AddOption
	log     *slog.Logger
}

// newCountingAuditAppender registers the counter on provider's eshu-api
// meter, exports a zero baseline for both results, and wraps next.
func newCountingAuditAppender(next authhttp.GovernanceAuditAppender, provider metric.MeterProvider, log *slog.Logger) (*countingAuditAppender, error) {
	if next == nil {
		return nil, errors.New("audit appender is nil")
	}
	counter, err := provider.Meter(otelsdk.MeterScope).Int64Counter(authAuditEventsMetric,
		metric.WithDescription("Governance audit events the auth-G2 library appended through the audit pool, by result. The library drops append errors; a rising error rate is lost audit rows."))
	if err != nil {
		return nil, fmt.Errorf("register %s: %w", authAuditEventsMetric, err)
	}
	a := &countingAuditAppender{
		next:    next,
		counter: counter,
		ok:      metric.WithAttributeSet(attribute.NewSet(attribute.String("result", auditResultOK))),
		failed:  metric.WithAttributeSet(attribute.NewSet(attribute.String("result", auditResultError))),
		log:     log,
	}
	counter.Add(context.Background(), 0, a.ok)
	counter.Add(context.Background(), 0, a.failed)
	return a, nil
}

// Append implements authhttp.GovernanceAuditAppender.
func (a *countingAuditAppender) Append(ctx context.Context, events []governanceaudit.Event) error {
	err := a.next.Append(ctx, events)
	n := int64(len(events))
	if err == nil {
		a.counter.Add(ctx, n, a.ok)
		return nil
	}
	a.counter.Add(ctx, n, a.failed)
	reason := "other"
	switch {
	case errors.Is(err, context.Canceled):
		reason = "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "deadline"
	}
	a.log.WarnContext(ctx, "eshu-api auth audit append failed; the library dropped the events",
		"events", n, "reason", reason)
	return err
}

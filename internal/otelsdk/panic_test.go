// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

// TestSpanEndUnderPanicRecordsNoPanicValue pins that a span ended by a
// deferred End while a panic is in flight exports no exception event and
// no panic text, and that the panic still reaches the caller. A panic
// value can echo request values, and library spans use this provider.
func TestSpanEndUnderPanicRecordsNoPanicValue(t *testing.T) {
	const canary = "canary-request-value-4f1c"
	exp := newRecordingExporter()
	p, _ := newTestProviders(t, nil, exp)
	tracer := p.TracerProvider().Tracer("otelsdk-test")

	recovered := func() (got any) {
		defer func() { got = recover() }()
		_, span := tracer.Start(context.Background(), "panicking")
		defer span.End(trace.WithStackTrace(true))
		panic("bad input " + canary)
	}()
	if recovered != "bad input "+canary {
		t.Fatalf("recovered = %v, want the original panic to reach the caller", recovered)
	}

	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown() = %v", err)
	}
	spans := exp.GetSpans()
	if len(spans) != 1 || spans[0].Name != "panicking" {
		t.Fatalf("exported spans = %v, want the one ended span", spans)
	}
	if got := spans[0].Events; len(got) != 0 {
		t.Errorf("span events = %v, want none", got)
	}
	if got := fmt.Sprintf("%+v", spans[0]); strings.Contains(got, canary) {
		t.Errorf("exported span carries the panic value:\n%s", got)
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	"context"
	"slices"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// TestInstallTextMapPropagatorSetsW3CGlobal pins issue #943: the boot
// installs the eshu-sdk/otel composite W3C TraceContext + Baggage
// propagator as the otel global, so inbound traceparent, tracestate,
// and baggage headers extract into the request context and the same
// fields inject back out.
func TestInstallTextMapPropagatorSetsW3CGlobal(t *testing.T) {
	prev := otel.GetTextMapPropagator()
	t.Cleanup(func() { otel.SetTextMapPropagator(prev) })

	InstallTextMapPropagator()

	prop := otel.GetTextMapPropagator()
	fields := prop.Fields()
	for _, want := range []string{"traceparent", "tracestate", "baggage"} {
		if !slices.Contains(fields, want) {
			t.Fatalf("global propagator fields = %v, want %q present", fields, want)
		}
	}

	carrier := propagation.MapCarrier{
		"traceparent": "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"tracestate":  "eshu=abc",
		"baggage":     "tenant=acme",
	}
	ctx := prop.Extract(context.Background(), carrier)
	sc := trace.SpanContextFromContext(ctx)
	if got := sc.TraceID().String(); got != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("extracted trace ID = %q, want the inbound traceparent trace", got)
	}
	if got := sc.SpanID().String(); got != "00f067aa0ba902b7" {
		t.Fatalf("extracted span ID = %q, want the inbound traceparent span", got)
	}
	if !sc.IsRemote() {
		t.Fatalf("extracted span context is not remote: %+v", sc)
	}
	if got := sc.TraceState().Get("eshu"); got != "abc" {
		t.Fatalf("extracted tracestate eshu = %q, want abc", got)
	}
	if got := baggage.FromContext(ctx).Member("tenant").Value(); got != "acme" {
		t.Fatalf("extracted baggage tenant = %q, want acme", got)
	}

	out := propagation.MapCarrier{}
	prop.Inject(ctx, out)
	if got := out.Get("traceparent"); got != carrier["traceparent"] {
		t.Fatalf("injected traceparent = %q, want %q", got, carrier["traceparent"])
	}
	if got := out.Get("baggage"); got != "tenant=acme" {
		t.Fatalf("injected baggage = %q, want tenant=acme", got)
	}
}

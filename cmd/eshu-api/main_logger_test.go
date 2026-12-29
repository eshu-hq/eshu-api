// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

// TestInitDefaultLoggerSetsJSONDefault pins #718 and #943: initializing
// the process logger installs the canonical telemetrycontract JSON
// logger as slog.Default, so libraries calling slog.Default emit
// canonical records (timestamp, severity_text, message, service_name,
// service_namespace, component, runtime_role) instead of the stock
// slog time/level/msg shape, and a record logged with an active span
// context carries that span's trace_id and span_id.
func TestInitDefaultLoggerSetsJSONDefault(t *testing.T) {
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })

	var buf bytes.Buffer
	got := initDefaultLogger(&buf)
	if got == nil {
		t.Fatal("initDefaultLogger() returned nil")
	}
	decode := func() map[string]any {
		t.Helper()
		var decoded map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &decoded); err != nil {
			t.Fatalf("slog.Default output is not valid JSON (%q): %v", buf.String(), err)
		}
		return decoded
	}
	slog.Default().Info("default json check", "probe", "test")
	decoded := decode()
	want := map[string]string{
		"message": "default json check", "probe": "test", "severity_text": "INFO",
		"service_name": "eshu-api", "service_namespace": "eshu", "component": "api", "runtime_role": "api",
	}
	for key, wantValue := range want {
		if decoded[key] != wantValue {
			t.Fatalf("decoded JSON log = %#v, want %s=%q", decoded, key, wantValue)
		}
	}
	if ts, _ := decoded["timestamp"].(string); ts == "" {
		t.Fatalf("decoded JSON log = %#v, want a non-empty timestamp", decoded)
	}
	for _, legacy := range []string{"msg", "level", "time", "trace_id", "span_id"} {
		if _, ok := decoded[legacy]; ok {
			t.Fatalf("decoded JSON log = %#v, key %q must be absent without an active span", decoded, legacy)
		}
	}

	buf.Reset()
	traceID, err := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	if err != nil {
		t.Fatalf("TraceIDFromHex: %v", err)
	}
	spanID, err := trace.SpanIDFromHex("00f067aa0ba902b7")
	if err != nil {
		t.Fatalf("SpanIDFromHex: %v", err)
	}
	spanCtx := trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled})
	slog.Default().InfoContext(trace.ContextWithSpanContext(context.Background(), spanCtx), "traced json check")
	decoded = decode()
	if decoded["trace_id"] != traceID.String() || decoded["span_id"] != spanID.String() || decoded["message"] != "traced json check" {
		t.Fatalf("traced JSON log = %#v, want trace_id %s, span_id %s, and the traced message", decoded, traceID, spanID)
	}
}

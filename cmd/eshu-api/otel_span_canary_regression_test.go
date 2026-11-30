// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// TestSpanCanaryRecordsEveryBootInOneProcess is the issue #618 regression:
// two canary-style sections run back to back in one process, each booting
// the telemetry the production way. The library captures its tracers from
// the otel global while its wiring is built (core BuildAuthWiring calls
// otel.Tracer), which is before installGlobals (buildLibraryAuthWith), so
// the tracer is taken here before installGlobals too. Each section's span
// must reach that section's canary sink: a sink that still depends on
// which provider the process set first fails the later sections.
func TestSpanCanaryRecordsEveryBootInOneProcess(t *testing.T) {
	// Polluter phase first, mirroring the issue order: a base-G6b-style
	// boot sets a recorder provider as the otel global and captures a
	// tracer from it before any canary boots. A helper that only feeds
	// the boot's own providers leaves these spans in the polluter's sink.
	prevGlobal := otel.GetTracerProvider()
	polluter := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(polluter)))
	t.Cleanup(func() { otel.SetTracerProvider(prevGlobal) })
	_, polluterSpan := otel.Tracer("eshu-api/canary-regression").Start(context.Background(), "canary-polluter-setup")
	polluterSpan.End()

	for _, section := range []string{"first", "second"} {
		t.Run(section, func(t *testing.T) {
			canary := recordCanarySpans(t)
			tel, err := telemetryBuilder(func(string) string { return "" }, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatalf("telemetryBuilder: %v", err)
			}
			t.Cleanup(func() { tel.shutdown(context.Background()) })
			tracer := otel.Tracer("eshu-api/canary-regression")
			tel.installGlobals()
			_, span := tracer.Start(context.Background(), "canary-section-"+section)
			span.End()
			// A call-time tracer (taken after installGlobals) must land too.
			_, late := otel.Tracer("eshu-api/canary-regression").Start(context.Background(), "canary-late-"+section)
			late.End()
			got := map[string]bool{}
			for _, s := range canary.ended(t, tel) {
				got[s.Name] = true
			}
			for _, want := range []string{"canary-section-" + section, "canary-late-" + section} {
				if !got[want] {
					t.Errorf("span %q not recorded in this section's sink (got %v)", want, got)
				}
			}
			// Negative isolation: no other section's span and no
			// polluter span may reach this section's sink.
			other := "first"
			if section == "first" {
				other = "second"
			}
			for _, forbidden := range []string{"canary-section-" + other, "canary-late-" + other, "canary-polluter-setup"} {
				if got[forbidden] {
					t.Errorf("span %q leaked into section %q's sink (got %v)", forbidden, section, got)
				}
			}
		})
	}

	// The polluter's sink must not have absorbed any canary span: that
	// leak is the issue #618 failure mode the shared sink removes.
	for _, s := range polluter.Ended() {
		if strings.HasPrefix(s.Name(), "canary-section-") || strings.HasPrefix(s.Name(), "canary-late-") {
			t.Errorf("span %q leaked into the pre-canary provider's sink", s.Name())
		}
	}
}

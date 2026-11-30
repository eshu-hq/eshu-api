// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"log/slog"
	"testing"

	"go.opentelemetry.io/otel"
)

// TestSpanCanaryRecordsEveryBootInOneProcess is the issue #618 regression:
// two canary-style sections run back to back in one process, each booting
// the telemetry the production way. The library captures its tracers from
// the otel global while its wiring is built (core BuildAuthWiring calls
// otel.Tracer), which is before installGlobals (buildLibraryAuthWith), so
// the tracer is taken here before installGlobals too. Each section's span
// must reach that section's canary sink: a sink that still depends on
// which provider the process set first fails the second section.
func TestSpanCanaryRecordsEveryBootInOneProcess(t *testing.T) {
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
		})
	}
}

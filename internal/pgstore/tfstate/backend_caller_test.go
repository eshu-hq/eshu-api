// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package tfstate

import (
	"context"
	"errors"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	coretfstate "github.com/eshu-hq/eshu-api/internal/tfstate"
)

// TestNormalizeTerraformBackendCaller pins the closed caller vocabulary for
// eshu_dp_terraform_backend_canonical_read_duration_seconds (issue #10102):
// every closed constant round-trips verbatim while "" and arbitrary
// (unbounded, attacker-influenced) strings collapse to unknown, so raw
// caller strings can never reach the histogram as a label.
func TestNormalizeTerraformBackendCaller(t *testing.T) {
	t.Parallel()

	for _, want := range []string{
		TerraformBackendCallerAPI,
		TerraformBackendCallerWorkflowCoordinator,
		TerraformBackendCallerReducer,
		TerraformBackendCallerIngester,
		TerraformBackendCallerBootstrapIndex,
		TerraformBackendCallerProjector,
		TerraformBackendCallerUnknown,
	} {
		if got := normalizeTerraformBackendCaller(want); got != want {
			t.Fatalf("normalizeTerraformBackendCaller(%q) = %q, want verbatim %q", want, got, want)
		}
	}

	for _, raw := range []string{
		"",
		"   ",
		"API",
		"workflow_coordinator",
		"some-arbitrary-service",
		"repo-infra",
		"scope:1234",
		"s3://bucket/key",
	} {
		if got := normalizeTerraformBackendCaller(raw); got != TerraformBackendCallerUnknown {
			t.Fatalf("normalizeTerraformBackendCaller(%q) = %q, want %q", raw, got, TerraformBackendCallerUnknown)
		}
	}

	// Leading/trailing whitespace is trimmed like the locator-key
	// normalization, so padded closed values still resolve.
	for _, raw := range []string{"api ", " api", "\treducer\n"} {
		want := map[string]string{"api ": "api", " api": "api", "\treducer\n": "reducer"}[raw]
		if got := normalizeTerraformBackendCaller(raw); got != want {
			t.Fatalf("normalizeTerraformBackendCaller(%q) = %q, want %q", raw, got, want)
		}
	}
}

// callerTuple reads the single expected datapoint and checks the exact
// (read, caller, outcome) tuple.
func callerTuple(t *testing.T, ctx context.Context, reader *sdkmetric.ManualReader, wantRead, wantCaller, wantOutcome string) {
	t.Helper()
	points := sensorPoints(t, ctx, reader)
	if len(points) != 1 {
		t.Fatalf("datapoints = %d, want exactly one sample per call", len(points))
	}
	if got := sensorAttr(points[0], "read"); got != wantRead {
		t.Fatalf("read = %q, want %q", got, wantRead)
	}
	if got := sensorAttr(points[0], "caller"); got != wantCaller {
		t.Fatalf("caller = %q, want %q", got, wantCaller)
	}
	if got := sensorAttr(points[0], "outcome"); got != wantOutcome {
		t.Fatalf("outcome = %q, want %q", got, wantOutcome)
	}
}

func TestBackendCanonicalReadEmitsCallerTuple(t *testing.T) {
	t.Parallel()

	t.Run("canonical success carries api", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		reader := sdkmetric.NewManualReader()
		query := PostgresTerraformBackendQuery{
			DB:          &fakeExecQueryer{queryResponses: []queueFakeRows{{}}},
			Instruments: sensorInstruments(t, reader),
			Caller:      TerraformBackendCallerAPI,
		}
		if _, err := query.ListTerraformBackendsByLocator(ctx, "s3", "any-hash"); err != nil {
			t.Fatalf("ListTerraformBackendsByLocator() error = %v, want nil", err)
		}
		callerTuple(t, ctx, reader, "canonical", "api", "success")
	})

	t.Run("canonical error carries workflow-coordinator", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		reader := sdkmetric.NewManualReader()
		query := PostgresTerraformBackendQuery{
			DB:          &fakeExecQueryer{queryResponses: []queueFakeRows{{err: errors.New("boom")}}},
			Instruments: sensorInstruments(t, reader),
			Caller:      TerraformBackendCallerWorkflowCoordinator,
		}
		if _, err := query.ListTerraformBackendsByLocator(ctx, "s3", "any-hash"); err == nil {
			t.Fatal("ListTerraformBackendsByLocator() error = nil, want query failure")
		}
		callerTuple(t, ctx, reader, "canonical", "workflow-coordinator", "error")
	})

	t.Run("canonical defaults to unknown", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		reader := sdkmetric.NewManualReader()
		query := PostgresTerraformBackendQuery{
			DB:          &fakeExecQueryer{queryResponses: []queueFakeRows{{}}},
			Instruments: sensorInstruments(t, reader),
		}
		if _, err := query.ListTerraformBackendsByLocator(ctx, "s3", "any-hash"); err != nil {
			t.Fatalf("ListTerraformBackendsByLocator() error = %v, want nil", err)
		}
		callerTuple(t, ctx, reader, "canonical", "unknown", "success")
	})

	t.Run("state-key read carries reducer", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		reader := sdkmetric.NewManualReader()
		query := PostgresTerraformBackendQuery{
			DB:          &fakeExecQueryer{queryResponses: []queueFakeRows{{}}},
			Instruments: sensorInstruments(t, reader),
			Caller:      TerraformBackendCallerReducer,
		}
		if _, err := query.ListTerraformBackendsByStateKeys(ctx, sensorStateKeys); err != nil {
			t.Fatalf("ListTerraformBackendsByStateKeys() error = %v, want nil", err)
		}
		callerTuple(t, ctx, reader, "canonical", "reducer", "success")
	})

	t.Run("filtered success carries ingester", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		reader := sdkmetric.NewManualReader()
		store := TerraformStateBackendFactReader{
			DB:          &fakeExecQueryer{queryResponses: []queueFakeRows{{}, {}}},
			Instruments: sensorInstruments(t, reader),
			Caller:      TerraformBackendCallerIngester,
		}
		_, err := store.TerraformStateCandidates(ctx, coretfstate.DiscoveryQuery{
			BackendFilters: []coretfstate.DiscoveryBackendFilter{{BackendKind: coretfstate.BackendS3}},
		})
		if err != nil {
			t.Fatalf("TerraformStateCandidates() error = %v, want nil", err)
		}
		callerTuple(t, ctx, reader, "filtered", "ingester", "success")
	})

	t.Run("filtered error carries bootstrap-index", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		reader := sdkmetric.NewManualReader()
		store := TerraformStateBackendFactReader{
			DB:          &fakeExecQueryer{queryResponses: []queueFakeRows{{err: errors.New("boom")}}},
			Instruments: sensorInstruments(t, reader),
			Caller:      TerraformBackendCallerBootstrapIndex,
		}
		_, err := store.TerraformStateCandidates(ctx, coretfstate.DiscoveryQuery{
			BackendFilters: []coretfstate.DiscoveryBackendFilter{{BackendKind: coretfstate.BackendS3}},
		})
		if err == nil {
			t.Fatal("TerraformStateCandidates() error = nil, want query failure")
		}
		callerTuple(t, ctx, reader, "filtered", "bootstrap-index", "error")
	})
}

// TestEveryCallerConstantReachesEmission proves each production caller
// constant survives field threading to the emitted sample on both the
// canonical query and the filtered reader.
func TestEveryCallerConstantReachesEmission(t *testing.T) {
	t.Parallel()

	callers := []string{
		TerraformBackendCallerAPI,
		TerraformBackendCallerWorkflowCoordinator,
		TerraformBackendCallerReducer,
		TerraformBackendCallerIngester,
		TerraformBackendCallerBootstrapIndex,
		TerraformBackendCallerProjector,
		TerraformBackendCallerUnknown,
	}
	for _, caller := range callers {
		t.Run("canonical/"+caller, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			reader := sdkmetric.NewManualReader()
			query := PostgresTerraformBackendQuery{
				DB:          &fakeExecQueryer{queryResponses: []queueFakeRows{{}}},
				Instruments: sensorInstruments(t, reader),
				Caller:      caller,
			}
			if _, err := query.ListTerraformBackendsByLocator(ctx, "s3", "any-hash"); err != nil {
				t.Fatalf("ListTerraformBackendsByLocator() error = %v, want nil", err)
			}
			callerTuple(t, ctx, reader, "canonical", caller, "success")
		})
		t.Run("filtered/"+caller, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			reader := sdkmetric.NewManualReader()
			store := TerraformStateBackendFactReader{
				DB:          &fakeExecQueryer{queryResponses: []queueFakeRows{{}, {}}},
				Instruments: sensorInstruments(t, reader),
				Caller:      caller,
			}
			_, err := store.TerraformStateCandidates(ctx, coretfstate.DiscoveryQuery{
				BackendFilters: []coretfstate.DiscoveryBackendFilter{{BackendKind: coretfstate.BackendS3}},
			})
			if err != nil {
				t.Fatalf("TerraformStateCandidates() error = %v, want nil", err)
			}
			callerTuple(t, ctx, reader, "filtered", caller, "success")
		})
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Supply-chain reader runtime seams (eshu-hq/eshu-api#295, #296,
// #310): the nil-logger default, the closed probe-reason vocabulary,
// the telemetry reuse order (auth library, then mutation runtime),
// and the boot refusals — telemetry build, connect-failure
// registration, pool open, and DB-stats registration. Mirrors the
// collector-failure reader seam suite
// (TestCollectorFailureReaderBootFailures,
// TestCollectorFailureReaderReusesBootTelemetry).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// errSupplySeamBoom is the fixed seam failure the boot-refusal legs feed.
var errSupplySeamBoom = errors.New("supply seam refused")

// TestSupplyChainReaderRuntimeDefaultsNilLog pins the logger default:
// a nil log still wires the production seams and the pool opens.
func TestSupplyChainReaderRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newSupplyChainReaderRuntime(b, srv, supplyReaderEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	if rt.probe == nil || rt.open == nil || rt.buildTelemetry == nil {
		t.Fatal("the runtime must wire the production probe, open, and telemetry seams")
	}
	rt.probe = (&supplyProbeCalls{report: supplyread.Report{Verdict: supplyread.VerdictCompatible}}).probe
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	reader, missing, err := rt.source()
	if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
		t.Fatalf("source = (%v, %v, %v), want a reader with a pool", reader, missing, err)
	}
}

// TestSupplyChainReaderProbeClosedReasons pins the closed reason
// vocabulary through the source: a connect failure and a canceled
// probe each leave one missing piece naming the closed reason while
// the pool still opens for the drain.
func TestSupplyChainReaderProbeClosedReasons(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"connect failure": {fmt.Errorf("probe: %w", reasonErr{"not_primary"}), "reason=connect_not_primary"},
		"canceled":        {context.Canceled, "reason=canceled"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestSupplyReaderRuntime(t, supplyReaderEnv(nil))
			rt.probe = (&supplyProbeCalls{err: tc.err}).probe
			reader, missing, err := rt.source()
			if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], tc.want) {
				t.Fatalf("source = (%v, %v, %v), want one missing piece naming %q", reader, missing, err, tc.want)
			}
			if rt.db == nil {
				t.Fatal("the pool must still open and record its closer on a failed probe")
			}
			if got := strings.Join(closerNames(b), ","); !strings.Contains(got, supplyChainReadPoolCloser) {
				t.Fatalf("closers = %s, want the opened pool recorded for the drain", got)
			}
		})
	}
}

// TestSupplyChainReaderReusesBootTelemetry pins the telemetry order:
// the auth library's providers, else the mutation runtime's, else the
// collector-failure reader's (the delta-union reader owns no providers
// to reuse); reuse records no telemetry closer of its own and never
// builds a second owned set.
func TestSupplyChainReaderReusesBootTelemetry(t *testing.T) {
	t.Parallel()

	for name, attach := range map[string]func(*boot, *telemetry){
		"auth library":     func(b *boot, tel *telemetry) { b.libraryAuth = &libraryAuth{telemetry: tel} },
		"mutation writer":  func(b *boot, tel *telemetry) { b.adminMutation = &adminMutationRuntime{tel: tel} },
		"collector reader": func(b *boot, tel *telemetry) { b.collectorFailureReader = &collectorFailureReaderRuntime{tel: tel} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestSupplyReaderRuntime(t, supplyReaderEnv(nil))
			tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { tel.shutdown(context.Background()) })
			attach(b, tel)
			built := false
			rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
				built = true
				return nil, errors.New("must not build owned telemetry on reuse")
			}
			reader, missing, err := rt.source()
			if err != nil || reader == nil || len(missing) != 0 || built {
				t.Fatalf("source = (%v, %v, %v), built %v: want reuse of the attached telemetry", reader, missing, err, built)
			}
			for _, c := range b.pools {
				if c.name == otelProvidersCloser {
					t.Fatal("reused telemetry must not record its own closer")
				}
			}
		})
	}
}

// TestSupplyChainReaderBootRefusals pins that seam failures refuse
// the boot before any pool opens: a telemetry build error (wrapping
// the otel providers failure), a duplicate connect-failure
// registration, and a pool open error.
func TestSupplyChainReaderBootRefusals(t *testing.T) {
	t.Parallel()

	t.Run("telemetry", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, opens := newTestSupplyReaderRuntime(t, supplyReaderEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errSupplySeamBoom }
		_, _, err := rt.source()
		if !errors.Is(err, errSupplySeamBoom) || !strings.Contains(err.Error(), "otel providers") || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want the wrapped telemetry error before any open", err, opens.Load())
		}
	})

	t.Run("open", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestSupplyReaderRuntime(t, supplyReaderEnv(nil))
		rt.open = func(supplyread.Config, supplyread.OpenOptions) (*sql.DB, error) { return nil, errSupplySeamBoom }
		if _, _, err := rt.source(); !errors.Is(err, errSupplySeamBoom) {
			t.Fatalf("err = %v, want the open error", err)
		}
	})

	t.Run("connect failures registered twice", func(t *testing.T) {
		t.Parallel()

		rt, b, _, _, opens := newTestSupplyReaderRuntime(t, supplyReaderEnv(nil))
		tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tel.shutdown(context.Background()) })
		if _, err := tel.providers.RegisterConnectFailures(supplyread.PoolName, supplyread.ConnectReasons()); err != nil {
			t.Fatal(err)
		}
		b.adminMutation = &adminMutationRuntime{tel: tel}
		if _, _, err := rt.source(); err == nil || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want a duplicate connect-failure registration to refuse the boot", err, opens.Load())
		}
	})

	t.Run("db stats registered twice", func(t *testing.T) {
		t.Parallel()

		rt, b, _, _, _ := newTestSupplyReaderRuntime(t, supplyReaderEnv(nil))
		tel, err := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tel.shutdown(context.Background()) })
		cfg, err := supplyread.LoadConfig(supplyReaderEnv(nil))
		if err != nil {
			t.Fatal(err)
		}
		db, err := supplyread.Open(cfg, supplyread.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := tel.providers.RegisterDBStats(supplyread.PoolName, db); err != nil {
			t.Fatal(err)
		}
		b.adminMutation = &adminMutationRuntime{tel: tel}
		if _, _, err := rt.source(); err == nil {
			t.Fatal("a duplicate db-stats registration must refuse the boot")
		}
	})
}

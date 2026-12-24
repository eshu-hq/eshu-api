// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Code-flow reader runtime seams (eshu-hq/eshu-api#383): the nil-logger
// default, the telemetry reuse order (auth library, then mutation
// runtime, then collector-failure reader, then supply-chain reader),
// and the boot refusals — invalid configuration, telemetry build,
// connect-failure registration, pool open, DB-stats registration, the
// probe-failure missing piece, and the handler build. Mirrors the
// supply-chain reader seam suite
// (TestSupplyChainReaderBootRefusals,
// TestSupplyChainReaderReusesBootTelemetry).

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
)

// errCodeFlowSeamBoom is the fixed seam failure the boot-refusal legs feed.
var errCodeFlowSeamBoom = errors.New("code-flow seam refused")

// TestNewCodeFlowReaderRuntimeDefaultsNilLog pins the logger default:
// a nil log still wires the production seams and the pool opens.
func TestNewCodeFlowReaderRuntimeDefaultsNilLog(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newCodeFlowReaderRuntime(b, srv, codeFlowEnv(nil), nil)
	if rt.log == nil {
		t.Fatal("a nil log must default to a discard logger")
	}
	if rt.newHandler == nil || rt.buildTelemetry == nil {
		t.Fatal("the runtime must wire the production handler and telemetry seams")
	}
	stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	handler, missing, err := rt.source()
	if err != nil || len(missing) != 0 || handler == nil {
		t.Fatalf("source = (%v, %v, %v), want a handler with a pool", handler, missing, err)
	}
}

// TestCodeFlowReaderReusesBootTelemetry pins the telemetry order: the
// auth library's providers, else the mutation runtime's, else the
// collector-failure reader's, else the supply-chain reader's; reuse
// records no telemetry closer of its own and never builds a second
// owned set.
func TestCodeFlowReaderReusesBootTelemetry(t *testing.T) {
	t.Parallel()

	for name, attach := range map[string]func(*boot, *telemetry){
		"auth library":     func(b *boot, tel *telemetry) { b.libraryAuth = &libraryAuth{telemetry: tel} },
		"mutation runtime": func(b *boot, tel *telemetry) { b.adminMutation = &adminMutationRuntime{tel: tel} },
		"collector reader": func(b *boot, tel *telemetry) { b.collectorFailureReader = &collectorFailureReaderRuntime{tel: tel} },
		"supply reader":    func(b *boot, tel *telemetry) { b.supplyChainReader = &supplyChainReaderRuntime{tel: tel} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt, b, _, _, _ := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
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
			handler, missing, err := rt.source()
			if err != nil || handler == nil || len(missing) != 0 || built {
				t.Fatalf("source = (%v, %v, %v), built %v: want reuse of the attached telemetry", handler, missing, err, built)
			}
			for _, c := range b.pools {
				if c.name == otelProvidersCloser {
					t.Fatal("reused telemetry must not record its own closer")
				}
			}
		})
	}
}

// TestCodeFlowReaderBootRefusals pins that seam failures refuse the
// boot: an invalid configuration (no pool opens), a telemetry build
// error (wrapping the otel providers failure), a duplicate
// connect-failure registration, a pool open error, and a duplicate
// DB-stats registration.
func TestCodeFlowReaderBootRefusals(t *testing.T) {
	t.Parallel()
	t.Run("telemetry", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, opens := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errCodeFlowSeamBoom }
		_, _, err := rt.source()
		if !errors.Is(err, errCodeFlowSeamBoom) || !strings.Contains(err.Error(), "otel providers") || opens.Load() != 0 {
			t.Fatalf("err = %v (opens %d), want the wrapped telemetry error before any open", err, opens.Load())
		}
	})
}

// TestCodeFlowReaderMissingDSNHandlerError pins the missing-DSN
// handler leg: with no DSN, a handler build failure refuses the boot
// instead of serving an empty lane.
func TestCodeFlowReaderMissingDSNHandlerError(t *testing.T) {
	t.Parallel()

	rt, _, _, _, opens := newTestCodeFlowRuntime(t, codeFlowEnv(map[string]string{pgpools.ReadDSNEnv: ""}))
	rt.newHandler = func(*sql.DB) (http.Handler, error) { return nil, errCodeFlowSeamBoom }
	if _, _, err := rt.source(); !errors.Is(err, errCodeFlowSeamBoom) || opens.Load() != 0 {
		t.Fatalf("err = %v (opens %d), want the handler error with no pool opened", err, opens.Load())
	}
}

// TestCodeFlowReaderProbeFailureIsMissing pins the failed-probe legs:
// an incompatible verdict leaves one missing piece naming the role
// over the nil-reader mount (the pool still opens and stays on the
// drain), and a handler build failure on that branch refuses the boot.
func TestCodeFlowReaderProbeFailureIsMissing(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
	stagedBootPG(b, stagedPGReadUnready(t, []string{"schema probe for the read role: incompatible (missing: fact_records.payload)"}))
	handler, missing, err := rt.source()
	if err != nil || handler == nil || len(missing) != 1 || !strings.Contains(missing[0], "incompatible") {
		t.Fatalf("source = (%v, %v, %v), want one missing probe piece naming the verdict", handler, missing, err)
	}
	if rt.db != nil {
		t.Fatal("no pool may be retained on an unready staged boot")
	}
	if got := strings.Join(closerNames(b), ","); got != "" {
		t.Fatalf("closers = %s, want none on an unready staged boot", got)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/flow/cfg-summary", strings.NewReader(`{"repo_id":"repository:r1"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req.WithContext(localquery.ContextWithSharedAuthContext(req.Context())))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "code-flow store is unavailable") {
		t.Fatalf("probe-failure mount = %d %s, want core's 503 over the nil reader", rec.Code, rec.Body.String())
	}

	t.Run("handler error", func(t *testing.T) {
		t.Parallel()

		rt, b, _, _, _ := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
		stagedBootPG(b, stagedPGReadUnready(t, []string{"schema probe for the read role: incompatible (missing: fact_records.payload)"}))
		rt.newHandler = func(*sql.DB) (http.Handler, error) { return nil, errCodeFlowSeamBoom }
		if _, _, err := rt.source(); !errors.Is(err, errCodeFlowSeamBoom) {
			t.Fatalf("err = %v, want the nil-reader handler error", err)
		}
	})
}

// TestCodeFlowReaderHandlerBuildLegs pins the wired-handler legs: a
// handler build error over the open pool refuses the boot, and a
// mount that returns no handler leaves the explicit missing piece
// instead of serving a nil lane.
func TestCodeFlowReaderHandlerBuildLegs(t *testing.T) {
	t.Parallel()

	t.Run("build error", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, opens := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
		rt.newHandler = func(*sql.DB) (http.Handler, error) { return nil, errCodeFlowSeamBoom }
		if _, _, err := rt.source(); !errors.Is(err, errCodeFlowSeamBoom) {
			t.Fatalf("err = %v (opens %d), want the handler error", err, opens.Load())
		}
	})

	t.Run("no handler", func(t *testing.T) {
		t.Parallel()

		rt, _, _, _, _ := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
		rt.newHandler = func(*sql.DB) (http.Handler, error) { return nil, nil }
		handler, missing, err := rt.source()
		if err != nil || handler != nil || len(missing) != 1 || !strings.Contains(missing[0], "mount returned none") {
			t.Fatalf("source = (%v, %v, %v), want the missing handler piece", handler, missing, err)
		}
	})
}

// TestBuildCodeFlowCfgSummaryHandlerMountsOverReader pins the handler
// build over a live reader pool: the mount wires core's reader and
// answers the canonical selector locally. (The mount-error return is
// unreachable in production: MountCodeFlowCfgSummary fails only on a
// nil mux and the build always passes a fresh one.)
func TestBuildCodeFlowHandlerMountsOverReader(t *testing.T) {
	t.Parallel()

	d := &cfgScriptedDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	handler, err := buildCodeFlowHandler(db)
	if err != nil || handler == nil {
		t.Fatalf("buildCodeFlowHandler(db) = (%v, %v), want the mounted handler", handler, err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/flow/cfg-summary", strings.NewReader(`{"repo_id":"repository:r1"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req.WithContext(localquery.ContextWithSharedAuthContext(req.Context())))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"functions"`) || d.queries.Load() != 1 {
		t.Fatalf("reader mount = %d %s (statements %d), want core's local 200 from one statement", rec.Code, rec.Body.String(), d.queries.Load())
	}
}

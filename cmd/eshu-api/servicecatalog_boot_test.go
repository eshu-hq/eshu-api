// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/servicecatalogread"
)

func TestServiceCatalogBoot_ApplyComputeBranches(t *testing.T) {
	t.Parallel()

	t.Run("flag OFF skips source, chains, and mux builder", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://core.internal:8080", "k")
		err := applyServiceCatalogCompute(
			srv,
			envMap(map[string]string{contentQueryProfileEnv: "invalid-profile"}),
			"k",
			func() (*serviceCatalogReader, []string, error) {
				t.Fatal("source should not be called when flag is OFF")
				return nil, nil, nil
			},
			&supplyChainChainSource{},
			func(*coreserve.ScopedTokenAuth, func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger, string) (http.Handler, error) {
				t.Fatal("mux builder should not be called when flag is OFF")
				return nil, nil
			},
			slog.New(slog.DiscardHandler),
		)
		if err != nil {
			t.Fatalf("flag OFF error = %v, want nil", err)
		}
	})

	t.Run("non-production ESHU_QUERY_PROFILE refuses boot", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://core.internal:8080", "k")
		err := applyServiceCatalogCompute(
			srv,
			envMap(map[string]string{
				api.ServiceCatalogComputeEnvVar: "true",
				contentQueryProfileEnv:          "staging",
			}),
			"k",
			func() (*serviceCatalogReader, []string, error) {
				t.Fatal("source should not be called on refused profile")
				return nil, nil, nil
			},
			&supplyChainChainSource{},
			buildServiceCatalogMuxForFlag,
			slog.New(slog.DiscardHandler),
		)
		if err == nil || !strings.Contains(err.Error(), contentQueryProfileEnv) {
			t.Fatalf("err = %v, want profile refusal", err)
		}
	})

	t.Run("missing reader leaves handler nil and never invokes mux builder", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://core.internal:8080", "k")
		err := applyServiceCatalogCompute(
			srv,
			envMap(map[string]string{api.ServiceCatalogComputeEnvVar: "1"}),
			"k",
			func() (*serviceCatalogReader, []string, error) {
				return nil, []string{"reader pool (ESHU_API_SERVICE_CATALOG_READ_DSN)"}, nil
			},
			&supplyChainChainSource{},
			func(*coreserve.ScopedTokenAuth, func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger, string) (http.Handler, error) {
				t.Fatal("mux builder must not run with missing reader")
				return nil, nil
			},
			slog.New(slog.DiscardHandler),
		)
		if err != nil {
			t.Fatalf("missing reader refused boot: %v", err)
		}
	})

	t.Run("compatible source builds coreserve mux with Graph nil and empty Getenv", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://core.internal:8080", "k")
		db := newStubSQLDB(t, 2)
		tel, err := telemetryBuilder(envMap(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		defer tel.shutdown(context.Background())

		var built bool
		err = applyServiceCatalogCompute(
			srv,
			envMap(map[string]string{
				api.ServiceCatalogComputeEnvVar: "1",
				contentQueryProfileEnv:          "",
			}),
			"test-api-key",
			func() (*serviceCatalogReader, []string, error) {
				return &serviceCatalogReader{DB: db, Instruments: tel.instruments}, nil, nil
			},
			&supplyChainChainSource{},
			func(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, gotDB *sql.DB, inst *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
				built = true
				return buildServiceCatalogMuxForFlag(scoped, getenv, apiKey, gotDB, inst, log, flag)
			},
			slog.New(slog.DiscardHandler),
		)
		if err != nil {
			t.Fatalf("compatible apply failed: %v", err)
		}
		if !built {
			t.Fatal("mux builder was not called")
		}
	})
}

func TestServiceCatalogReaderRuntime_BudgetProbeAndTelemetryReuse(t *testing.T) {
	t.Parallel()

	t.Run("primary line budget sums workItemReader and overflows cleanly", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			workItemReader: &workItemReaderRuntime{
				db: newStubSQLDB(t, 123),
			},
		}
		srv := api.NewServer("http://core.internal:8080", "k")
		rt := newServiceCatalogReaderRuntime(b, srv, envMap(map[string]string{
			servicecatalogread.DSNEnv: "postgres://u:p@127.0.0.1:5432/db?sslmode=disable",
		}), slog.New(slog.DiscardHandler))
		_, _, err := rt.source()
		if err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
			t.Fatalf("err = %v, want primary-line pool budget refusal", err)
		}
	})

	t.Run("incompatible probe missing source_uri fails cleanly and registers closer", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		srv := api.NewServer("http://core.internal:8080", "k")
		rt := newServiceCatalogReaderRuntime(b, srv, envMap(map[string]string{
			servicecatalogread.DSNEnv: "postgres://u:p@127.0.0.1:5432/db?sslmode=disable",
		}), slog.New(slog.DiscardHandler))
		rt.open = func(cfg servicecatalogread.Config, opts servicecatalogread.OpenOptions) (*sql.DB, error) {
			return newStubSQLDB(t, cfg.MaxConns()), nil
		}
		rt.probe = func(context.Context, *sql.DB) (servicecatalogread.Report, error) {
			return servicecatalogread.Report{
				Verdict: servicecatalogread.VerdictIncompatible,
				Missing: []string{"fact_records.source_uri"},
			}, nil
		}
		reader, missing, err := rt.source()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if reader != nil || len(missing) != 1 || !strings.Contains(missing[0], "fact_records.source_uri") {
			t.Fatalf("got reader=%v missing=%v, want nil with fact_records.source_uri missing", reader, missing)
		}
		if len(b.closers()) == 0 {
			t.Fatal("expected opened pool closer even when probe fails")
		}
		for _, cl := range b.closers() {
			cl.close(context.Background())
		}
	})

	t.Run("reuses workItemReader telemetry providers and registers service_catalog_read stats", func(t *testing.T) {
		t.Parallel()
		priorTel, err := telemetryBuilder(envMap(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		defer priorTel.shutdown(context.Background())

		b := &boot{
			workItemReader: &workItemReaderRuntime{
				tel: priorTel,
				db:  newStubSQLDB(t, 2),
			},
		}
		srv := api.NewServer("http://core.internal:8080", "k")
		rt := newServiceCatalogReaderRuntime(b, srv, envMap(map[string]string{
			servicecatalogread.DSNEnv: "postgres://u:p@127.0.0.1:5432/db?sslmode=disable",
		}), slog.New(slog.DiscardHandler))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			t.Fatal("buildTelemetry should not be called when workItemReader holds telemetry")
			return nil, nil
		}
		rt.open = func(cfg servicecatalogread.Config, opts servicecatalogread.OpenOptions) (*sql.DB, error) {
			return newStubSQLDB(t, cfg.MaxConns()), nil
		}
		rt.probe = func(context.Context, *sql.DB) (servicecatalogread.Report, error) {
			return servicecatalogread.Report{Verdict: servicecatalogread.VerdictCompatible}, nil
		}
		reader, missing, err := rt.source()
		if err != nil || len(missing) != 0 || reader == nil {
			t.Fatalf("got reader=%v missing=%v err=%v, want valid reader", reader, missing, err)
		}
		var out strings.Builder
		priorTel.writeMetrics(&out)
		if !strings.Contains(out.String(), servicecatalogread.PoolName) {
			t.Fatalf("metrics output missing %q: %s", servicecatalogread.PoolName, out.String())
		}
	})
}

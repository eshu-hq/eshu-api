// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/workitemread"
)

type stubBootConnector struct{}

func (stubBootConnector) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("unused")
}
func (stubBootConnector) Driver() driver.Driver { return stubBootDriver{} }

type stubBootDriver struct{}

func (stubBootDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

func newStubSQLDB(t *testing.T, maxConns int) *sql.DB {
	t.Helper()
	db := sql.OpenDB(stubBootConnector{})
	db.SetMaxOpenConns(maxConns)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestWorkItemBoot_ApplyComputeBranches(t *testing.T) {
	t.Parallel()

	t.Run("flag OFF skips source, chains, and mux builder", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://core.internal:8080", "k")
		err := applyWorkItemEvidenceCompute(
			srv,
			envMap(map[string]string{contentQueryProfileEnv: "invalid-profile"}),
			"k",
			func() (*workItemReader, []string, error) {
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
		err := applyWorkItemEvidenceCompute(
			srv,
			envMap(map[string]string{
				api.WorkItemEvidenceComputeEnvVar: "1",
				contentQueryProfileEnv:            "development",
			}),
			"k",
			func() (*workItemReader, []string, error) {
				t.Fatal("source should not be called on refused profile")
				return nil, nil, nil
			},
			&supplyChainChainSource{},
			buildWorkItemMuxForFlag,
			slog.New(slog.DiscardHandler),
		)
		if err == nil || !strings.Contains(err.Error(), contentQueryProfileEnv) {
			t.Fatalf("err = %v, want profile refusal", err)
		}
	})

	t.Run("missing reader leaves handler nil and never invokes mux builder", func(t *testing.T) {
		t.Parallel()
		srv := api.NewServer("http://core.internal:8080", "k")
		err := applyWorkItemEvidenceCompute(
			srv,
			envMap(map[string]string{api.WorkItemEvidenceComputeEnvVar: "true"}),
			"k",
			func() (*workItemReader, []string, error) {
				return nil, []string{"reader pool (ESHU_API_WORK_ITEMS_READ_DSN)"}, nil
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

	t.Run("no auth enforcement leaves reader unopened and handler nil", func(t *testing.T) {
		t.Parallel()
		log, logs := jsonBootLog()
		srv := api.NewServer("http://core.internal:8080", "")
		err := applyWorkItemEvidenceCompute(
			srv,
			envMap(map[string]string{api.WorkItemEvidenceComputeEnvVar: "1"}),
			"",
			func() (*workItemReader, []string, error) {
				t.Fatal("reader source must not open when auth enforcement is unconfigured")
				return nil, nil, nil
			},
			&supplyChainChainSource{},
			buildWorkItemMuxForFlag,
			log,
		)
		if err != nil {
			t.Fatalf("unconfigured auth refused boot: %v", err)
		}
		if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "shared key") {
			t.Fatalf("logs = %s, want ERROR naming missing shared key", logs.String())
		}
	})

	t.Run("empty apiKey even with scoped tokens file skips pool and mux and serves 401", func(t *testing.T) {
		t.Parallel()
		tokenFile := g2TokenFile(t)
		log, logs := jsonBootLog()
		srv := api.NewServer("http://core.internal:8080", "")
		err := applyWorkItemEvidenceCompute(
			srv,
			envMap(map[string]string{
				api.WorkItemEvidenceComputeEnvVar: "1",
				scopedTokensFileEnv:               tokenFile,
			}),
			"",
			func() (*workItemReader, []string, error) {
				t.Fatal("reader source must not open when apiKey is empty even with scoped tokens configured")
				return nil, nil, nil
			},
			&supplyChainChainSource{},
			func(*coreserve.ScopedTokenAuth, func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger, string) (http.Handler, error) {
				t.Fatal("mux builder must not run when apiKey is empty")
				return nil, nil
			},
			log,
		)
		if err != nil {
			t.Fatalf("empty apiKey refused boot: %v", err)
		}
		if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "shared key") {
			t.Fatalf("logs = %s, want ERROR naming shared key", logs.String())
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v0/work-items/evidence?scope_id=s1&limit=10", nil)
		req.Header.Set("Authorization", "Bearer g2-boot-registry-token")
		rec := httptest.NewRecorder()
		srv.Handler("").ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("empty apiKey status = %d, want 401", rec.Code)
		}
	})

	t.Run("source and buildMux errors propagate cleanly", func(t *testing.T) {
		t.Parallel()
		errSourceBoom := errors.New("source boom")
		errMuxBoom := errors.New("mux boom")
		db := newStubSQLDB(t, 2)

		srv1 := api.NewServer("http://core.internal:8080", "k")
		err := applyWorkItemEvidenceCompute(
			srv1,
			envMap(map[string]string{api.WorkItemEvidenceComputeEnvVar: "1"}),
			"k",
			func() (*workItemReader, []string, error) { return nil, nil, errSourceBoom },
			&supplyChainChainSource{},
			func(*coreserve.ScopedTokenAuth, func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger, string) (http.Handler, error) {
				t.Fatal("buildMux must not run on source error")
				return nil, nil
			},
			nil,
		)
		if !errors.Is(err, errSourceBoom) {
			t.Fatalf("source err = %v, want %v", err, errSourceBoom)
		}

		srv2 := api.NewServer("http://core.internal:8080", "k")
		err = applyWorkItemEvidenceCompute(
			srv2,
			envMap(map[string]string{api.WorkItemEvidenceComputeEnvVar: "1"}),
			"k",
			func() (*workItemReader, []string, error) { return &workItemReader{DB: db}, nil, nil },
			&supplyChainChainSource{},
			func(*coreserve.ScopedTokenAuth, func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger, string) (http.Handler, error) {
				return nil, errMuxBoom
			},
			nil,
		)
		if !errors.Is(err, errMuxBoom) {
			t.Fatalf("buildMux err = %v, want %v", err, errMuxBoom)
		}
	})

	t.Run("compatible source builds coreserve mux and srv.Handler serves locally end-to-end", func(t *testing.T) {
		t.Parallel()
		var coreHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer core.Close()

		srv := api.NewServer(core.URL, "test-api-key")
		db := sql.OpenDB(&emptyRowsDB{})
		defer func() { _ = db.Close() }()
		tel, err := telemetryBuilder(envMap(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		defer tel.shutdown(context.Background())

		var built bool
		err = applyWorkItemEvidenceCompute(
			srv,
			envMap(map[string]string{
				api.WorkItemEvidenceComputeEnvVar: "1",
				contentQueryProfileEnv:            "production",
			}),
			"test-api-key",
			func() (*workItemReader, []string, error) {
				return &workItemReader{DB: db, Instruments: tel.instruments}, nil, nil
			},
			&supplyChainChainSource{},
			func(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, gotDB *sql.DB, inst *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
				built = true
				return buildWorkItemMuxForFlag(scoped, getenv, apiKey, gotDB, inst, log, flag)
			},
			slog.New(slog.DiscardHandler),
		)
		if err != nil {
			t.Fatalf("compatible apply failed: %v", err)
		}
		if !built {
			t.Fatal("mux builder was not called")
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v0/work-items/evidence?scope_id=s1&limit=10", nil)
		req.Header.Set("Authorization", "Bearer test-api-key")
		rec := httptest.NewRecorder()
		srv.Handler("").ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || coreHits.Load() != 0 {
			t.Fatalf("srv.Handler = %d (body=%s) coreHits=%d, want 200/0", rec.Code, rec.Body.String(), coreHits.Load())
		}
	})
}

func TestWorkItemReaderRuntime_BudgetProbeAndCloser(t *testing.T) {
	t.Parallel()

	t.Run("primary line budget sums contentReader and overflows cleanly", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			contentReader: &contentReaderRuntime{
				db: newStubSQLDB(t, 123),
			},
		}
		srv := api.NewServer("http://core.internal:8080", "k")
		rt := newWorkItemReaderRuntime(b, srv, envMap(map[string]string{
			workitemread.DSNEnv: "postgres://u:p@127.0.0.1:5432/db?sslmode=disable",
		}), slog.New(slog.DiscardHandler))
		_, _, err := rt.source()
		if err == nil || !strings.Contains(err.Error(), "primary-line pool budget") {
			t.Fatalf("err = %v, want primary-line pool budget refusal", err)
		}
	})

	t.Run("incompatible probe returns missing and still registers closer", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		srv := api.NewServer("http://core.internal:8080", "k")
		rt := newWorkItemReaderRuntime(b, srv, envMap(map[string]string{
			workitemread.DSNEnv: "postgres://u:p@127.0.0.1:5432/db?sslmode=disable",
		}), slog.New(slog.DiscardHandler))
		rt.open = func(cfg workitemread.Config, opts workitemread.OpenOptions) (*sql.DB, error) {
			return newStubSQLDB(t, cfg.MaxConns()), nil
		}
		rt.probe = func(context.Context, *sql.DB) (workitemread.Report, error) {
			return workitemread.Report{
				Verdict: workitemread.VerdictIncompatible,
				Missing: []string{"fact_records.payload"},
			}, nil
		}
		reader, missing, err := rt.source()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if reader != nil || len(missing) != 1 || !strings.Contains(missing[0], "fact_records.payload") {
			t.Fatalf("got reader=%v missing=%v, want nil with fact_records.payload missing", reader, missing)
		}
		if len(b.closers()) == 0 {
			t.Fatal("expected opened pool closer even when probe fails")
		}
		for _, cl := range b.closers() {
			cl.close(context.Background())
		}
	})

	t.Run("reuses prior telemetry providers without overwriting metrics appender", func(t *testing.T) {
		t.Parallel()
		priorTel, err := telemetryBuilder(envMap(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		defer priorTel.shutdown(context.Background())

		b := &boot{
			contentReader: &contentReaderRuntime{
				tel: priorTel,
				db:  newStubSQLDB(t, 2),
			},
		}
		srv := api.NewServer("http://core.internal:8080", "k")
		rt := newWorkItemReaderRuntime(b, srv, envMap(map[string]string{
			workitemread.DSNEnv: "postgres://u:p@127.0.0.1:5432/db?sslmode=disable",
		}), slog.New(slog.DiscardHandler))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) {
			t.Fatal("buildTelemetry should not be called when prior lane holds telemetry")
			return nil, nil
		}
		rt.open = func(cfg workitemread.Config, opts workitemread.OpenOptions) (*sql.DB, error) {
			return newStubSQLDB(t, cfg.MaxConns()), nil
		}
		rt.probe = func(context.Context, *sql.DB) (workitemread.Report, error) {
			return workitemread.Report{Verdict: workitemread.VerdictCompatible}, nil
		}
		reader, missing, err := rt.source()
		if err != nil || len(missing) != 0 || reader == nil {
			t.Fatalf("got reader=%v missing=%v err=%v, want valid reader", reader, missing, err)
		}
		var out strings.Builder
		priorTel.writeMetrics(&out)
		if !strings.Contains(out.String(), workitemread.PoolName) {
			t.Fatalf("metrics output missing %q: %s", workitemread.PoolName, out.String())
		}
		_ = io.Discard
	})
}

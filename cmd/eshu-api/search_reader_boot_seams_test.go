// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
	"github.com/eshu-hq/eshu-api/internal/searchread"
)

const searchReaderTestDSN = "postgres://search_role:secret_pw@127.0.0.1:1/eshu?sslmode=disable"

type searchProbeCalls struct {
	count  atomic.Int32
	report searchread.Report
	err    error
}

func (p *searchProbeCalls) probe(context.Context, *sql.DB) (searchread.Report, error) {
	p.count.Add(1)
	return p.report, p.err
}

func newTestSearchReaderRuntime(t *testing.T, getenv func(string) string) (*searchReaderRuntime, *boot, *bytes.Buffer, *searchProbeCalls, *atomic.Int32) {
	t.Helper()
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	srv := api.NewServer("http://core.invalid", "k")
	b := &boot{api: srv}
	rt := newSearchReaderRuntime(b, srv, getenv, log)
	calls := &searchProbeCalls{report: searchread.Report{Verdict: searchread.VerdictCompatible}}
	rt.probe = calls.probe
	opens := &atomic.Int32{}
	origOpen := rt.open
	rt.open = func(cfg searchread.Config, opts searchread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return origOpen(cfg, opts)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, &buf, calls, opens
}

func searchReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{searchread.DSNEnv: searchReaderTestDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

func TestSearchReaderRuntimeDefaultsAndMemoization(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "k")
	rtNilLog := newSearchReaderRuntime(&boot{api: srv}, srv, searchReaderEnv(nil), nil)
	if rtNilLog.log == nil {
		t.Fatalf("nil log did not default")
	}

	rt, b, _, calls, opens := newTestSearchReaderRuntime(t, searchReaderEnv(nil))
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reader, missing, err := rt.source()
			if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
				t.Errorf("source = (%v, %v, %v)", reader, missing, err)
			}
		}()
	}
	wg.Wait()
	if calls.count.Load() != 1 || opens.Load() != 1 {
		t.Fatalf("memoization counts calls=%d opens=%d; want 1/1", calls.count.Load(), opens.Load())
	}
	if len(b.closers()) != 2 {
		t.Fatalf("closers = %d; want 2 (search_read_pool + otel_providers)", len(b.closers()))
	}
}

func TestSearchReaderRuntimeMissingDSNAndInvalidConfig(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestSearchReaderRuntime(t, func(string) string { return "" })
	_, missing, err := rt.source()
	if err != nil || len(missing) != 1 || !strings.Contains(missing[0], searchread.DSNEnv) {
		t.Fatalf("unset DSN = (%v, %v); want missing %s", missing, err, searchread.DSNEnv)
	}
	if calls.count.Load() != 0 || opens.Load() != 0 {
		t.Fatalf("calls=%d opens=%d; want 0/0", calls.count.Load(), opens.Load())
	}

	rtBad, _, _, _, opensBad := newTestSearchReaderRuntime(t, searchReaderEnv(map[string]string{searchread.MaxConnsEnv: "1"}))
	if _, _, err := rtBad.source(); err == nil {
		t.Fatalf("max_conns=1 succeeded; want error")
	}
	if opensBad.Load() != 0 {
		t.Fatalf("opened pool on invalid config")
	}
}

func TestSearchReaderRuntimePrimaryLineBudgetCheck(t *testing.T) {
	t.Parallel()

	// Share is 124. Configure prior terms totaling 122, so own=2 passes and own=3 refuses.
	fillPriorTerms := func(t *testing.T, b *boot) {
		t.Helper()
		b.deltaUnionPerReplicaConns = 120
		b.contentReader = &contentReaderRuntime{db: statusFakePool(t, 2)}
	}

	rtOK, bOK, _, _, opensOK := newTestSearchReaderRuntime(t, searchReaderEnv(map[string]string{searchread.MaxConnsEnv: "2"}))
	fillPriorTerms(t, bOK)
	reader, missing, err := rtOK.source()
	if err != nil || len(missing) != 0 || reader == nil {
		t.Fatalf("122+2 should fit %d share: reader=%v missing=%v err=%v", poolbudget.PrimaryPerReplicaShare(), reader, missing, err)
	}
	if opensOK.Load() != 1 {
		t.Fatalf("opensOK = %d; want 1", opensOK.Load())
	}

	rtOver, bOver, _, _, opensOver := newTestSearchReaderRuntime(t, searchReaderEnv(map[string]string{searchread.MaxConnsEnv: "3"}))
	fillPriorTerms(t, bOver)
	if _, _, err := rtOver.source(); err == nil || !strings.Contains(err.Error(), "search reader 3") {
		t.Fatalf("122+3 err = %v; want search reader budget refusal", err)
	}
	if opensOver.Load() != 0 {
		t.Fatalf("opened pool on budget overflow")
	}
}

func TestSearchReaderRuntimeMetricsAndTelemetryReuse(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestSearchReaderRuntime(t, searchReaderEnv(nil))
	if _, _, err := rt.source(); err != nil {
		t.Fatalf("source: %v", err)
	}
	rec := httptest.NewRecorder()
	b.api.Handler(api.DefaultV0Sunset).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`eshu_api_db_pool_max_open_connections{`,
		`pool="search_read"`,
		`eshu_api_db_pool_connect_failures_total{`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/metrics missing %q:\n%s", want, body)
		}
	}

	// Verify reuse of earlier lane's telemetry without creating new otel providers closer.
	rtReuse, bReuse, _, _, _ := newTestSearchReaderRuntime(t, searchReaderEnv(nil))
	existingTel, err := telemetryBuilder(func(string) string { return "" }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("newTelemetry: %v", err)
	}
	t.Cleanup(func() { existingTel.shutdown(context.Background()) })
	bReuse.contentReader = &contentReaderRuntime{tel: existingTel}
	if _, _, err := rtReuse.source(); err != nil {
		t.Fatalf("reuse source: %v", err)
	}
	if len(bReuse.closers()) != 1 {
		t.Fatalf("reuse closers = %d; want 1 (pool only, reusing existing otel providers)", len(bReuse.closers()))
	}
}

func TestSearchReaderRuntimeProbeFailurePolicies(t *testing.T) {
	t.Parallel()

	t.Run("absent or incompatible leaves missing pieces", func(t *testing.T) {
		for _, rep := range []searchread.Report{
			{Verdict: searchread.VerdictAbsent, Missing: []string{"table eshu_search_index_terms"}},
			{Verdict: searchread.VerdictIncompatible, Missing: []string{"schema public", "fact_records.payload"}},
		} {
			rt, _, _, calls, _ := newTestSearchReaderRuntime(t, searchReaderEnv(nil))
			calls.report = rep
			_, missing, err := rt.source()
			if err != nil {
				t.Fatalf("probe verdict %s returned err=%v; want missing piece", rep.Verdict, err)
			}
			if len(missing) != 1 || !strings.Contains(missing[0], string(rep.Verdict)) {
				t.Fatalf("missing = %v; want verdict %s", missing, rep.Verdict)
			}
		}
	})

	t.Run("probe error classifies closed reason and redacts dsn", func(t *testing.T) {
		rt, _, buf, calls, _ := newTestSearchReaderRuntime(t, searchReaderEnv(nil))
		calls.err = errors.New("connection refused")
		_, missing, err := rt.source()
		if err != nil {
			t.Fatalf("probe error returned boot err=%v; want missing", err)
		}
		if len(missing) != 1 || !strings.Contains(missing[0], "failed (reason=") {
			t.Fatalf("missing = %v; want failed reason", missing)
		}
		if strings.Contains(buf.String(), "secret_pw") {
			t.Fatalf("logs leaked DSN password: %s", buf.String())
		}
	})

	t.Run("searchLaneReader guards nil source and nil db", func(t *testing.T) {
		if _, missing, err := searchLaneReader(nil); err != nil || len(missing) != 1 {
			t.Fatalf("nil source = (%v, %v)", missing, err)
		}
		if _, missing, err := searchLaneReader(func() (*searchReader, []string, error) { return &searchReader{}, nil, nil }); err != nil || len(missing) != 1 {
			t.Fatalf("nil DB = (%v, %v)", missing, err)
		}
	})
}

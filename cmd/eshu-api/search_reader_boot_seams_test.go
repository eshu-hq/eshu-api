// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

const searchReaderTestDSN = "postgres://search_role:secret_pw@127.0.0.1:1/eshu?sslmode=disable"

type searchProbeCalls struct {
	count  atomic.Int32
	report pgpools.Report
	err    error
}

func (p *searchProbeCalls) probe(context.Context, *sql.DB) (pgpools.Report, error) {
	p.count.Add(1)
	return p.report, p.err
}

func newTestSearchReaderRuntime(t *testing.T, getenv func(string) string) (*searchReaderRuntime, *boot, *bytes.Buffer, *searchProbeCalls, *atomic.Int32) {
	t.Helper()
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	srv := api.NewServer("k")
	b := &boot{api: srv}
	rt := newSearchReaderRuntime(b, srv, getenv, log)
	calls := &searchProbeCalls{report: pgpools.Report{Verdict: pgpools.VerdictCompatible}}
	opens := &atomic.Int32{}
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, &buf, calls, opens
}

func searchReaderEnv(extra map[string]string) func(string) string {
	vars := map[string]string{pgpools.ReadDSNEnv: searchReaderTestDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

func TestSearchReaderRuntimeDefaultsAndMemoization(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("k")
	rtNilLog := newSearchReaderRuntime(&boot{api: srv}, srv, searchReaderEnv(nil), nil)
	if rtNilLog.log == nil {
		t.Fatalf("nil log did not default")
	}

	rt, b, _, _, _ := newTestSearchReaderRuntime(t, searchReaderEnv(nil))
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
	if len(b.closers()) != 1 {
		t.Fatalf("closers = %d; want 1 (otel_providers only on a staged boot)", len(b.closers()))
	}
}

func TestSearchReaderRuntimeMissingDSNAndInvalidConfig(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestSearchReaderRuntime(t, func(string) string { return "" })
	_, missing, err := rt.source()
	if err != nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.ReadDSNEnv) {
		t.Fatalf("unset DSN = (%v, %v); want missing %s", missing, err, pgpools.ReadDSNEnv)
	}
	if calls.count.Load() != 0 || opens.Load() != 0 {
		t.Fatalf("calls=%d opens=%d; want 0/0", calls.count.Load(), opens.Load())
	}
}

func TestSearchReaderRuntimeMetricsAndTelemetryReuse(t *testing.T) {
	t.Parallel()

	rt, _, _, _, _ := newTestSearchReaderRuntime(t, searchReaderEnv(nil))
	if _, _, err := rt.source(); err != nil {
		t.Fatalf("source: %v", err)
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
	if len(bReuse.closers()) != 0 {
		t.Fatalf("reuse closers = %d; want 0 (staged pool, reusing existing otel providers)", len(bReuse.closers()))
	}
}

func TestSearchReaderRuntimeProbeFailurePolicies(t *testing.T) {
	t.Parallel()

	t.Run("absent or incompatible leaves missing pieces", func(t *testing.T) {
		for _, rep := range []pgpools.Report{
			{Verdict: pgpools.VerdictAbsent, Missing: []string{"table eshu_search_index_terms"}},
			{Verdict: pgpools.VerdictIncompatible, Missing: []string{"schema public", "fact_records.payload"}},
		} {
			rt, b, _, _, _ := newTestSearchReaderRuntime(t, searchReaderEnv(nil))
			stagedBootPG(b, stagedPGReadUnready(t, []string{"schema probe for the read role: " + string(rep.Verdict)}))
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
		rt, b, buf, _, _ := newTestSearchReaderRuntime(t, searchReaderEnv(nil))
		stagedBootPG(b, stagedPGReadUnready(t, []string{"schema probe for the read role: failed (reason=failed)"}))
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

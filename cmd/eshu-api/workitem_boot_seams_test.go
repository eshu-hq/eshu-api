// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/workitemread"
)

func TestWorkItemBoot_ReuseOrBuildLaneTelemetryAllLanes(t *testing.T) {
	t.Parallel()

	priorTel, err := telemetryBuilder(envMap(nil), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { priorTel.shutdown(context.Background()) })

	failBuild := func(func(string) string, *slog.Logger) (*telemetry, error) {
		t.Fatal("buildFn must not run when a prior lane already holds telemetry")
		return nil, nil
	}

	cases := []struct {
		name string
		boot func() *boot
	}{
		{"libraryAuth", func() *boot { return &boot{libraryAuth: &libraryAuth{telemetry: priorTel}} }},
		{"adminMutation", func() *boot { return &boot{adminMutation: &adminMutationRuntime{tel: priorTel}} }},
		{"collectorFailureReader", func() *boot { return &boot{collectorFailureReader: &collectorFailureReaderRuntime{tel: priorTel}} }},
		{"supplyChainReader", func() *boot { return &boot{supplyChainReader: &supplyChainReaderRuntime{tel: priorTel}} }},
		{"supplyChainSuppressionWriter", func() *boot {
			return &boot{supplyChainSuppressionWriter: &supplyChainSuppressionWriterRuntime{tel: priorTel}}
		}},
		{"codeFlowReader", func() *boot { return &boot{codeFlowReader: &codeFlowReaderRuntime{tel: priorTel}} }},
		{"codeStores", func() *boot { return &boot{codeStores: &codeStoresRuntime{tel: priorTel}} }},
		{"statusReader", func() *boot { return &boot{statusReader: &statusReaderRuntime{tel: priorTel}} }},
		{"impactReader", func() *boot { return &boot{impactReader: &impactReaderRuntime{tel: priorTel}} }},
		{"repositoriesReader", func() *boot { return &boot{repositoriesReader: &repositoriesReaderRuntime{tel: priorTel}} }},
		{"findingsReader", func() *boot { return &boot{findingsReader: &findingsReaderRuntime{tel: priorTel}} }},
		{"packageRegistryReader", func() *boot { return &boot{packageRegistryReader: &packageRegistryReaderRuntime{tel: priorTel}} }},
		{"contentReader", func() *boot { return &boot{contentReader: &contentReaderRuntime{tel: priorTel}} }},
		{"searchReader", func() *boot { return &boot{searchReader: &searchReaderRuntime{tel: priorTel}} }},
		{"workItemReader_other", func() *boot { return &boot{workItemReader: &workItemReaderRuntime{tel: priorTel}} }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, owned, err := reuseOrBuildLaneTelemetry(tc.boot(), &workItemReaderRuntime{}, envMap(nil), slog.New(slog.DiscardHandler), failBuild)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if owned {
				t.Fatal("owned = true, want false when reusing prior lane telemetry")
			}
			if got != priorTel {
				t.Fatal("returned telemetry did not match prior lane telemetry")
			}
		})
	}

	t.Run("skips self workItemReader and builds owned telemetry", func(t *testing.T) {
		t.Parallel()
		self := &workItemReaderRuntime{tel: priorTel}
		b := &boot{workItemReader: self}
		builtTel, err := telemetryBuilder(envMap(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { builtTel.shutdown(context.Background()) })

		var called bool
		got, owned, err := reuseOrBuildLaneTelemetry(b, self, envMap(nil), slog.New(slog.DiscardHandler), func(func(string) string, *slog.Logger) (*telemetry, error) {
			called = true
			return builtTel, nil
		})
		if err != nil || !called || !owned || got != builtTel {
			t.Fatalf("got=(%v, owned=%v, err=%v) called=%v, want built owned telemetry", got, owned, err, called)
		}
		if len(b.closers()) != 1 {
			t.Fatalf("closers = %d, want 1 otel closer", len(b.closers()))
		}
	})

	t.Run("buildFn error propagates wrapped", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("otel init failed")
		got, owned, err := reuseOrBuildLaneTelemetry(&boot{}, nil, envMap(nil), slog.New(slog.DiscardHandler), func(func(string) string, *slog.Logger) (*telemetry, error) {
			return nil, sentinel
		})
		if !errors.Is(err, sentinel) || !strings.Contains(err.Error(), "otel providers:") {
			t.Fatalf("err = %v, want wrapped otel providers error", err)
		}
		if got != nil || owned {
			t.Fatalf("got=(%v, owned=%v), want (nil, false)", got, owned)
		}
	})
}

func TestWorkItemBoot_RuntimeSeamErrorsAndPrimaryLine(t *testing.T) {
	t.Parallel()

	const validDSN = "postgres://u:p@127.0.0.1:5432/db?sslmode=disable"

	t.Run("nil logger and empty env returns missing DSN without panicking", func(t *testing.T) {
		t.Parallel()
		rt := newWorkItemReaderRuntime(&boot{}, api.NewServer("http://core.internal:8080", "k"), envMap(nil), nil)
		reader, missing, err := rt.source()
		if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], workitemread.DSNEnv) {
			t.Fatalf("got reader=%v missing=%v err=%v, want missing DSN", reader, missing, err)
		}
	})

	t.Run("invalid config returns LoadConfig error", func(t *testing.T) {
		t.Parallel()
		rt := newWorkItemReaderRuntime(&boot{}, api.NewServer("http://core.internal:8080", "k"), envMap(map[string]string{
			workitemread.MaxConnsEnv: "2",
		}), slog.New(slog.DiscardHandler))
		if _, _, err := rt.source(); err == nil {
			t.Fatal("expected LoadConfig error for MaxConns without DSN")
		}
	})

	t.Run("telemetry build error refuses build", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("telemetry boom")
		rt := newWorkItemReaderRuntime(&boot{}, api.NewServer("http://core.internal:8080", "k"), envMap(map[string]string{
			workitemread.DSNEnv: validDSN,
		}), slog.New(slog.DiscardHandler))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, sentinel }
		if _, _, err := rt.source(); !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want wrapped %v", err, sentinel)
		}
	})

	t.Run("duplicate RegisterConnectFailures refuses build before open", func(t *testing.T) {
		t.Parallel()
		tel, err := telemetryBuilder(envMap(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tel.shutdown(context.Background()) })
		if _, err := tel.providers.RegisterConnectFailures(workitemread.PoolName, workitemread.ConnectReasons()); err != nil {
			t.Fatal(err)
		}
		b := &boot{adminMutation: &adminMutationRuntime{tel: tel}}
		rt := newWorkItemReaderRuntime(b, api.NewServer("http://core.internal:8080", "k"), envMap(map[string]string{
			workitemread.DSNEnv: validDSN,
		}), slog.New(slog.DiscardHandler))
		rt.open = func(workitemread.Config, workitemread.OpenOptions) (*sql.DB, error) {
			t.Fatal("open must not run when RegisterConnectFailures fails")
			return nil, nil
		}
		if _, _, err := rt.source(); err == nil {
			t.Fatal("expected duplicate RegisterConnectFailures error")
		}
	})

	t.Run("open error refuses build without registering pool closer", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("open boom")
		b := &boot{}
		rt := newWorkItemReaderRuntime(b, api.NewServer("http://core.internal:8080", "k"), envMap(map[string]string{
			workitemread.DSNEnv: validDSN,
		}), slog.New(slog.DiscardHandler))
		rt.open = func(workitemread.Config, workitemread.OpenOptions) (*sql.DB, error) { return nil, sentinel }
		if _, _, err := rt.source(); !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want %v", err, sentinel)
		}
		for _, cl := range b.closers() {
			if cl.name == workItemReadPoolCloser {
				t.Fatal("pool closer registered despite open error")
			}
			cl.close(context.Background())
		}
	})

	t.Run("duplicate RegisterDBStats refuses build", func(t *testing.T) {
		t.Parallel()
		tel, err := telemetryBuilder(envMap(nil), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tel.shutdown(context.Background()) })
		if err := tel.providers.RegisterDBStats(workitemread.PoolName, newStubSQLDB(t, 2)); err != nil {
			t.Fatal(err)
		}
		b := &boot{adminMutation: &adminMutationRuntime{tel: tel}}
		rt := newWorkItemReaderRuntime(b, api.NewServer("http://core.internal:8080", "k"), envMap(map[string]string{
			workitemread.DSNEnv: validDSN,
		}), slog.New(slog.DiscardHandler))
		rt.open = func(cfg workitemread.Config, _ workitemread.OpenOptions) (*sql.DB, error) {
			return newStubSQLDB(t, cfg.MaxConns()), nil
		}
		if _, _, err := rt.source(); err == nil {
			t.Fatal("expected duplicate RegisterDBStats error")
		}
	})

	t.Run("real lazy Open exercises bounded connector hook and compatible probe", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		rt := newWorkItemReaderRuntime(b, api.NewServer("http://core.internal:8080", "k"), envMap(map[string]string{
			workitemread.DSNEnv: validDSN,
		}), slog.New(slog.DiscardHandler))
		rt.probe = func(context.Context, *sql.DB) (workitemread.Report, error) {
			return workitemread.Report{Verdict: workitemread.VerdictCompatible}, nil
		}
		reader, missing, err := rt.source()
		t.Cleanup(func() {
			for _, cl := range b.closers() {
				cl.close(context.Background())
			}
		})
		if err != nil || len(missing) != 0 || reader == nil || reader.DB == nil {
			t.Fatalf("got reader=%v missing=%v err=%v, want ready lazy reader", reader, missing, err)
		}
	})

	t.Run("primary line includes adminMutation perReplicaConns", func(t *testing.T) {
		t.Parallel()
		b := &boot{adminMutation: &adminMutationRuntime{perReplicaConns: 6}}
		rt := newWorkItemReaderRuntime(b, api.NewServer("http://core.internal:8080", "k"), envMap(nil), slog.New(slog.DiscardHandler))
		terms := rt.workItemPrimaryLine(2)
		var adminConns int
		for _, term := range terms {
			if term.name == "adminwrite" {
				adminConns = term.conns
			}
		}
		if adminConns != 6 {
			t.Fatalf("adminwrite term = %d, want 6", adminConns)
		}
	})

	t.Run("probe error reports failed reason without panicking", func(t *testing.T) {
		t.Parallel()
		log, logs := jsonBootLog()
		missing := probeWorkItemRole(context.Background(), func(context.Context, *sql.DB) (workitemread.Report, error) {
			return workitemread.Report{}, context.DeadlineExceeded
		}, log, newStubSQLDB(t, 2))
		if len(missing) != 1 || !strings.Contains(missing[0], "failed (reason=timeout)") {
			t.Fatalf("missing = %v, want failed timeout reason", missing)
		}
		if !strings.Contains(logs.String(), `"verdict":"failed"`) {
			t.Fatalf("logs = %s, want failed verdict warning", logs.String())
		}
	})
}

func TestWorkItemBoot_PerReplicaConnsLaneReaderAndApplyGuards(t *testing.T) {
	t.Parallel()

	t.Run("workItemReaderPerReplicaConns covers nil, db, and reader fallback", func(t *testing.T) {
		t.Parallel()
		if got := workItemReaderPerReplicaConns(nil); got != 0 {
			t.Fatalf("nil boot = %d, want 0", got)
		}
		if got := workItemReaderPerReplicaConns(&boot{}); got != 0 {
			t.Fatalf("nil runtime = %d, want 0", got)
		}
		if got := workItemReaderPerReplicaConns(&boot{workItemReader: &workItemReaderRuntime{}}); got != 0 {
			t.Fatalf("nil db and reader = %d, want 0", got)
		}
		if got := workItemReaderPerReplicaConns(&boot{
			workItemReader: &workItemReaderRuntime{db: newStubSQLDB(t, 5)},
		}); got != 5 {
			t.Fatalf("db max conns = %d, want 5", got)
		}
		if got := workItemReaderPerReplicaConns(&boot{
			workItemReader: &workItemReaderRuntime{reader: &workItemReader{DB: newStubSQLDB(t, 7)}},
		}); got != 7 {
			t.Fatalf("reader.DB fallback = %d, want 7", got)
		}
	})

	t.Run("workItemLaneReader handles nil source and empty reader", func(t *testing.T) {
		t.Parallel()
		if r, missing, err := workItemLaneReader(nil); err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], "no source") {
			t.Fatalf("nil source = (%v, %v, %v), want no-source missing", r, missing, err)
		}
		if r, missing, err := workItemLaneReader(func() (*workItemReader, []string, error) {
			return &workItemReader{}, nil, nil
		}); err != nil || r == nil || len(missing) != 1 || !strings.Contains(missing[0], "source returned none") {
			t.Fatalf("nil DB reader = (%v, %v, %v), want source-returned-none missing", r, missing, err)
		}
	})

	t.Run("applyWorkItemEvidenceCompute chain error, unenforced chain, and nil buildMux", func(t *testing.T) {
		t.Parallel()
		chainErr := errors.New("broken chain")
		srv := api.NewServer("http://core.internal:8080", "k")
		err := applyWorkItemEvidenceCompute(
			srv,
			envMap(map[string]string{api.WorkItemEvidenceComputeEnvVar: "1"}),
			"k",
			func() (*workItemReader, []string, error) {
				t.Fatal("source must not run on chain error")
				return nil, nil, nil
			},
			&supplyChainChainSource{built: true, err: chainErr},
			buildWorkItemMuxForFlag,
			slog.New(slog.DiscardHandler),
		)
		if !errors.Is(err, chainErr) {
			t.Fatalf("chain error = %v, want %v", err, chainErr)
		}

		log, logs := jsonBootLog()
		err = applyWorkItemEvidenceCompute(
			api.NewServer("http://core.internal:8080", "k"),
			envMap(map[string]string{api.WorkItemEvidenceComputeEnvVar: "1"}),
			"k",
			func() (*workItemReader, []string, error) {
				t.Fatal("source must not run when scoped chain is unenforced")
				return nil, nil, nil
			},
			&supplyChainChainSource{built: true, scoped: &coreserve.ScopedTokenAuth{EnforcementConfigured: false}},
			buildWorkItemMuxForFlag,
			log,
		)
		if err != nil {
			t.Fatalf("unenforced chain err = %v, want nil", err)
		}
		if !strings.Contains(logs.String(), "without auth enforcement") {
			t.Fatalf("logs = %s, want auth enforcement error log", logs.String())
		}

		err = applyWorkItemEvidenceCompute(
			api.NewServer("http://core.internal:8080", "k"),
			envMap(map[string]string{api.WorkItemEvidenceComputeEnvVar: "1"}),
			"k",
			func() (*workItemReader, []string, error) { return &workItemReader{DB: newStubSQLDB(t, 2)}, nil, nil },
			&supplyChainChainSource{built: true, scoped: &coreserve.ScopedTokenAuth{EnforcementConfigured: true}},
			nil,
			slog.New(slog.DiscardHandler),
		)
		if err == nil || !strings.Contains(err.Error(), "mux builder is nil") {
			t.Fatalf("nil buildMux err = %v, want mux builder is nil", err)
		}
	})

	t.Run("buildWorkItemMuxForFlag refuses nil db and nil scoped chain", func(t *testing.T) {
		t.Parallel()
		scoped := &coreserve.ScopedTokenAuth{EnforcementConfigured: true}
		if _, err := buildWorkItemMuxForFlag(scoped, envMap(nil), "k", nil, nil, nil, api.WorkItemEvidenceComputeEnvVar); err == nil || !strings.Contains(err.Error(), "reader pool is nil") {
			t.Fatalf("nil db err = %v, want reader pool is nil", err)
		}
		if _, err := buildWorkItemMuxForFlag(nil, envMap(nil), "k", newStubSQLDB(t, 2), nil, nil, api.WorkItemEvidenceComputeEnvVar); err == nil || !strings.Contains(err.Error(), "scoped-token chain is nil") {
			t.Fatalf("nil scoped err = %v, want scoped-token chain is nil", err)
		}
	})
}

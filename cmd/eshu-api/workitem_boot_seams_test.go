// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localauth "github.com/eshu-hq/eshu-api/internal/auth"

	"github.com/eshu-hq/eshu-api/api"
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
		rt := newWorkItemReaderRuntime(&boot{}, api.NewServer("k"), envMap(nil), nil)
		reader, missing, err := rt.source()
		if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.ReadDSNEnv) {
			t.Fatalf("got reader=%v missing=%v err=%v, want missing DSN", reader, missing, err)
		}
	})
	t.Run("telemetry build error refuses build", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("telemetry boom")
		rt := newWorkItemReaderRuntime(&boot{}, api.NewServer("k"), envMap(map[string]string{
			pgpools.ReadDSNEnv: validDSN,
		}), slog.New(slog.DiscardHandler))
		stagedBootPG(rt.b, stagedPGRead(stagedDB(t, 2)))
		rt.buildTelemetry = func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, sentinel }
		if _, _, err := rt.source(); !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want wrapped %v", err, sentinel)
		}
	})
	t.Run("real lazy Open exercises bounded connector hook and compatible probe", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		rt := newWorkItemReaderRuntime(b, api.NewServer("k"), envMap(map[string]string{
			pgpools.ReadDSNEnv: validDSN,
		}), slog.New(slog.DiscardHandler))
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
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
}

func TestWorkItemBoot_PerReplicaConnsLaneReaderAndApplyGuards(t *testing.T) {
	t.Parallel()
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
		srv := api.NewServer("k")
		err := applyWorkItemEvidenceCompute(
			srv,
			envMap(map[string]string{pgpools.ReadDSNEnv: "postgres://ro@localhost/eshu"}),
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
			api.NewServer("k"),
			envMap(map[string]string{pgpools.ReadDSNEnv: "postgres://ro@localhost/eshu"}),
			"k",
			func() (*workItemReader, []string, error) {
				t.Fatal("source must not run when scoped chain is unenforced")
				return nil, nil, nil
			},
			&supplyChainChainSource{built: true, scoped: &localauth.ScopedTokenChain{EnforcementConfigured: false}},
			buildWorkItemMuxForFlag,
			log,
		)
		if err != nil {
			t.Fatalf("unenforced chain err = %v, want nil", err)
		}
		if !strings.Contains(logs.String(), "no auth enforcement") {
			t.Fatalf("logs = %s, want auth enforcement error log", logs.String())
		}

		err = applyWorkItemEvidenceCompute(
			api.NewServer("k"),
			envMap(map[string]string{pgpools.ReadDSNEnv: "postgres://ro@localhost/eshu"}),
			"k",
			func() (*workItemReader, []string, error) { return &workItemReader{DB: newStubSQLDB(t, 2)}, nil, nil },
			&supplyChainChainSource{built: true, scoped: &localauth.ScopedTokenChain{EnforcementConfigured: true}},
			nil,
			slog.New(slog.DiscardHandler),
		)
		if err == nil || !strings.Contains(err.Error(), "mux builder is nil") {
			t.Fatalf("nil buildMux err = %v, want mux builder is nil", err)
		}
	})

	t.Run("buildWorkItemMuxForFlag refuses nil db and nil scoped chain", func(t *testing.T) {
		t.Parallel()
		scoped := &localauth.ScopedTokenChain{EnforcementConfigured: true}
		if _, err := buildWorkItemMuxForFlag(scoped, envMap(nil), "k", nil, nil, nil, "work-item-evidence"); err == nil || !strings.Contains(err.Error(), "reader pool is nil") {
			t.Fatalf("nil db err = %v, want reader pool is nil", err)
		}
		if _, err := buildWorkItemMuxForFlag(nil, envMap(nil), "k", newStubSQLDB(t, 2), nil, nil, "work-item-evidence"); err == nil || !strings.Contains(err.Error(), "scoped-token chain is nil") {
			t.Fatalf("nil scoped err = %v, want scoped-token chain is nil", err)
		}
	})
}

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

func TestServiceCatalogBoot_RuntimeSeamErrorsAndPrimaryLine(t *testing.T) {
	t.Parallel()

	const validDSN = "postgres://u:p@127.0.0.1:5432/db?sslmode=disable"

	t.Run("nil logger and empty env returns missing DSN without panicking", func(t *testing.T) {
		t.Parallel()
		rt := newServiceCatalogReaderRuntime(&boot{}, api.NewServer("k"), envMap(nil), nil)
		reader, missing, err := rt.source()
		if err != nil || reader != nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.ReadDSNEnv) {
			t.Fatalf("got reader=%v missing=%v err=%v, want missing DSN", reader, missing, err)
		}
	})
	t.Run("telemetry build error refuses build", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("telemetry boom")
		rt := newServiceCatalogReaderRuntime(&boot{}, api.NewServer("k"), envMap(map[string]string{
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
		rt := newServiceCatalogReaderRuntime(b, api.NewServer("k"), envMap(map[string]string{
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

func TestServiceCatalogBoot_PerReplicaConnsLaneReaderAndApplyGuards(t *testing.T) {
	t.Parallel()
	t.Run("serviceCatalogLaneReader handles nil source and empty reader", func(t *testing.T) {
		t.Parallel()
		if r, missing, err := serviceCatalogLaneReader(nil); err != nil || r != nil || len(missing) != 1 || !strings.Contains(missing[0], "no source") {
			t.Fatalf("nil source = (%v, %v, %v), want no-source missing", r, missing, err)
		}
		if r, missing, err := serviceCatalogLaneReader(func() (*serviceCatalogReader, []string, error) {
			return &serviceCatalogReader{}, nil, nil
		}); err != nil || r == nil || len(missing) != 1 || !strings.Contains(missing[0], "source returned none") {
			t.Fatalf("nil DB reader = (%v, %v, %v), want source-returned-none missing", r, missing, err)
		}
	})

	t.Run("applyServiceCatalogCompute chain error, unenforced chain, and nil buildMux", func(t *testing.T) {
		t.Parallel()
		chainErr := errors.New("broken chain")
		srv := api.NewServer("k")
		err := applyServiceCatalogCompute(
			srv,
			envMap(map[string]string{pgpools.ReadDSNEnv: "postgres://ro@localhost/eshu"}),
			"k",
			func() (*serviceCatalogReader, []string, error) {
				t.Fatal("source must not run on chain error")
				return nil, nil, nil
			},
			&supplyChainChainSource{built: true, err: chainErr},
			buildServiceCatalogMuxForFlag,
			slog.New(slog.DiscardHandler),
		)
		if !errors.Is(err, chainErr) {
			t.Fatalf("chain error = %v, want %v", err, chainErr)
		}

		log, logs := jsonBootLog()
		err = applyServiceCatalogCompute(
			api.NewServer("k"),
			envMap(map[string]string{pgpools.ReadDSNEnv: "postgres://ro@localhost/eshu"}),
			"k",
			func() (*serviceCatalogReader, []string, error) {
				t.Fatal("source must not run when scoped chain is unenforced")
				return nil, nil, nil
			},
			&supplyChainChainSource{built: true, scoped: &localauth.ScopedTokenChain{EnforcementConfigured: false}},
			buildServiceCatalogMuxForFlag,
			log,
		)
		if err != nil {
			t.Fatalf("unenforced chain err = %v, want nil", err)
		}
		if !strings.Contains(logs.String(), "no auth enforcement") {
			t.Fatalf("logs = %s, want auth enforcement error log", logs.String())
		}

		err = applyServiceCatalogCompute(
			api.NewServer("k"),
			envMap(map[string]string{pgpools.ReadDSNEnv: "postgres://ro@localhost/eshu"}),
			"k",
			func() (*serviceCatalogReader, []string, error) {
				return &serviceCatalogReader{DB: newStubSQLDB(t, 2)}, nil, nil
			},
			&supplyChainChainSource{built: true, scoped: &localauth.ScopedTokenChain{EnforcementConfigured: true}},
			nil,
			slog.New(slog.DiscardHandler),
		)
		if err == nil || !strings.Contains(err.Error(), "mux builder is nil") {
			t.Fatalf("nil buildMux err = %v, want mux builder is nil", err)
		}
	})

	t.Run("buildServiceCatalogMuxForFlag refuses nil db and nil scoped chain", func(t *testing.T) {
		t.Parallel()
		scoped := &localauth.ScopedTokenChain{EnforcementConfigured: true}
		if _, err := buildServiceCatalogMuxForFlag(scoped, envMap(nil), "k", nil, nil, nil, "service-catalog"); err == nil || !strings.Contains(err.Error(), "reader pool is nil") {
			t.Fatalf("nil db err = %v, want reader pool is nil", err)
		}
		if _, err := buildServiceCatalogMuxForFlag(nil, envMap(nil), "k", newStubSQLDB(t, 2), nil, nil, "service-catalog"); err == nil || !strings.Contains(err.Error(), "scoped-token chain is nil") {
			t.Fatalf("nil scoped err = %v, want scoped-token chain is nil", err)
		}
	})
}

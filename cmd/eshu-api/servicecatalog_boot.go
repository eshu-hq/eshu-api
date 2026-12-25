// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localauth "github.com/eshu-hq/eshu-api/internal/auth"
	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

type serviceCatalogReader struct {
	DB          *sql.DB
	Instruments *localtelemetry.Instruments
}

type serviceCatalogReaderSource func() (*serviceCatalogReader, []string, error)

type serviceCatalogMuxBuilder func(*localauth.ScopedTokenChain, func(string) string, string, *sql.DB, *localtelemetry.Instruments, *slog.Logger, string) (http.Handler, error)

type serviceCatalogReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *serviceCatalogReader
	missing []string
	err     error
}

func newServiceCatalogReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *serviceCatalogReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &serviceCatalogReaderRuntime{
		b:              b,
		srv:            srv,
		getenv:         getenv,
		log:            log,
		buildTelemetry: telemetryBuilder,
	}
}

func (rt *serviceCatalogReaderRuntime) source() (*serviceCatalogReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func (rt *serviceCatalogReaderRuntime) build() (*serviceCatalogReader, []string, error) {
	db, missing := rt.b.pgRead()
	if len(missing) > 0 {
		return nil, missing, nil
	}
	tel, owned, err := reuseOrBuildLaneTelemetry(rt.b, nil, rt.getenv, rt.log, rt.buildTelemetry)
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	rt.db = db
	if owned {
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	return &serviceCatalogReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func serviceCatalogLaneReader(source serviceCatalogReaderSource) (*serviceCatalogReader, []string, error) {
	if source == nil {
		return nil, []string{"service-catalog reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"service-catalog reader (source returned none)"}
	}
	return reader, missing, nil
}

func applyServiceCatalogCompute(srv *api.Server, getenv func(string) string, apiKey string, source serviceCatalogReaderSource, chains *supplyChainChainSource, buildMux serviceCatalogMuxBuilder, log *slog.Logger) error {
	if !envPresent(getenv, pgpools.ReadDSNEnv) {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !contentQueryProfileValid(getenv(contentQueryProfileEnv)) {
		return fmt.Errorf("service-catalog compute: unsupported %s (want empty or %q)", contentQueryProfileEnv, contentQueryProfile)
	}
	if !laneEnforcementConfigured(chains.unifiedAuth(), apiKey) {
		log.Error("service-catalog compute has no shared key; nothing opens and the route answers 401",
			"missing", "enforcement source (shared key)")
		return nil
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "service-catalog")
	if err != nil {
		return err
	}
	if scoped == nil || !scoped.EnforcementConfigured {
		log.Error("service-catalog compute has no auth enforcement; route answers the local 503")
		return nil
	}
	reader, missing, err := serviceCatalogLaneReader(source)
	if err != nil {
		return err
	}
	if len(missing) > 0 || reader == nil {
		log.Error("service-catalog reader is unconfigured; route answers the local 503",
			"missing", missing)
		return nil
	}
	if buildMux == nil {
		return errors.New("service-catalog compute: mux builder is nil")
	}
	handler, err := buildMux(scoped, getenv, apiKey, reader.DB, reader.Instruments, log, "service-catalog")
	if err != nil {
		return err
	}
	srv.WithServiceCatalogHandler(handler).WithServiceCatalogDBReady(true)
	log.Info("service-catalog compute wired", "route", "GET /api/v0/service-catalog/correlations")
	return nil
}

func buildServiceCatalogMuxForFlag(scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildServiceCatalogMuxForFlagUnified(nil, scoped, getenv, apiKey, db, instruments, log, flag)
}

func serviceCatalogMuxWithUnified(unified *unifiedAuthBoot) func(*localauth.ScopedTokenChain, func(string) string, string, *sql.DB, *localtelemetry.Instruments, *slog.Logger, string) (http.Handler, error) {
	return func(scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
		return buildServiceCatalogMuxForFlagUnified(unified, scoped, getenv, apiKey, db, instruments, log, flag)
	}
}

func buildServiceCatalogMuxForFlagUnified(unified *unifiedAuthBoot, scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, _ *slog.Logger, flag string) (http.Handler, error) {
	if db == nil {
		return nil, fmt.Errorf("%s: service-catalog reader pool is nil", flag)
	}
	if scoped == nil {
		return nil, fmt.Errorf("%s: scoped-token chain is nil", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Profile:                   contentQueryProfile,
		APIKey:                    apiKey,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, scoped.EnforcementConfigured),
		ScopedTokenResolver:       scoped.Resolver,
		BrowserSessionResolver:    nil,
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Getenv:                    func(string) string { return "" },
	})
	if err != nil {
		return nil, fmt.Errorf("%s: coreserve mux: %w", flag, err)
	}
	return mux, nil
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"errors"
	"fmt"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

const (
	workItemReadPoolCloser = "work_items_read_pool"
	workItemProbeRole      = "work-item evidence reader"
)

type workItemReader struct {
	DB          *sql.DB
	Instruments *coreserve.Instruments
}

type workItemReaderSource func() (*workItemReader, []string, error)

type workItemMuxBuilder func(*coreserve.ScopedTokenAuth, func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger, string) (http.Handler, error)

type workItemReaderRuntime struct {
	b      *boot
	srv    *api.Server
	getenv func(string) string
	log    *slog.Logger

	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)

	mu      sync.Mutex
	built   bool
	db      *sql.DB
	tel     *telemetry
	reader  *workItemReader
	missing []string
	err     error
}

func newWorkItemReaderRuntime(b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) *workItemReaderRuntime {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &workItemReaderRuntime{
		b:              b,
		srv:            srv,
		getenv:         getenv,
		log:            log,
		buildTelemetry: telemetryBuilder,
	}
}

func (rt *workItemReaderRuntime) source() (*workItemReader, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.reader, rt.missing, rt.err = rt.build()
	}
	return rt.reader, rt.missing, rt.err
}

func (rt *workItemReaderRuntime) build() (*workItemReader, []string, error) {
	db, missing := rt.b.pgRead()
	if len(missing) > 0 {
		return nil, missing, nil
	}
	tel, owned, err := reuseOrBuildLaneTelemetry(rt.b, rt, rt.getenv, rt.log, rt.buildTelemetry)
	if err != nil {
		return nil, nil, err
	}
	rt.tel = tel
	rt.db = db
	if owned {
		rt.srv.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	return &workItemReader{DB: db, Instruments: tel.instruments}, nil, nil
}

func sumPrimaryLineTerms(terms []primaryLineTerm) (int, string) {
	total := 0
	parts := make([]string, 0, len(terms))
	for _, term := range terms {
		total = poolbudget.SaturatingAdd(total, term.conns)
		parts = append(parts, fmt.Sprintf("%s %d", term.name, term.conns))
	}
	return total, strings.Join(parts, " + ")
}

func reuseOrBuildLaneTelemetry(b *boot, self *workItemReaderRuntime, getenv func(string) string, log *slog.Logger, buildFn func(func(string) string, *slog.Logger) (*telemetry, error)) (*telemetry, bool, error) {
	if b != nil {
		if lib := b.libraryAuth; lib != nil && lib.telemetry != nil {
			return lib.telemetry, false, nil
		}
		if m := b.adminMutation; m != nil && m.tel != nil {
			return m.tel, false, nil
		}
		if c := b.collectorFailureReader; c != nil && c.tel != nil {
			return c.tel, false, nil
		}
		if s := b.supplyChainReader; s != nil && s.tel != nil {
			return s.tel, false, nil
		}
		if w := b.supplyChainSuppressionWriter; w != nil && w.tel != nil {
			return w.tel, false, nil
		}
		if f := b.codeFlowReader; f != nil && f.tel != nil {
			return f.tel, false, nil
		}
		if cs := b.codeStores; cs != nil && cs.tel != nil {
			return cs.tel, false, nil
		}
		if st := b.statusReader; st != nil && st.tel != nil {
			return st.tel, false, nil
		}
		if im := b.impactReader; im != nil && im.tel != nil {
			return im.tel, false, nil
		}
		if r := b.repositoriesReader; r != nil && r.tel != nil {
			return r.tel, false, nil
		}
		if fn := b.findingsReader; fn != nil && fn.tel != nil {
			return fn.tel, false, nil
		}
		if pr := b.packageRegistryReader; pr != nil && pr.tel != nil {
			return pr.tel, false, nil
		}
		if cr := b.contentReader; cr != nil {
			cr.mu.Lock()
			ctel := cr.tel
			cr.mu.Unlock()
			if ctel != nil {
				return ctel, false, nil
			}
		}
		if sr := b.searchReader; sr != nil {
			sr.mu.Lock()
			stel := sr.tel
			sr.mu.Unlock()
			if stel != nil {
				return stel, false, nil
			}
		}
		if wr := b.workItemReader; wr != nil && wr != self {
			wr.mu.Lock()
			wtel := wr.tel
			wr.mu.Unlock()
			if wtel != nil {
				return wtel, false, nil
			}
		}
	}
	tel, err := buildFn(getenv, log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	if b != nil {
		b.opened(otelProvidersCloser, tel.shutdown)
	}
	return tel, true, nil
}

func workItemLaneReader(source workItemReaderSource) (*workItemReader, []string, error) {
	if source == nil {
		return nil, []string{"work-item evidence reader (no source in this build)"}, nil
	}
	reader, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && (reader == nil || reader.DB == nil) {
		missing = []string{"work-item evidence reader (source returned none)"}
	}
	return reader, missing, nil
}

func applyWorkItemEvidenceCompute(srv *api.Server, getenv func(string) string, apiKey string, source workItemReaderSource, chains *supplyChainChainSource, buildMux workItemMuxBuilder, log *slog.Logger) error {
	if !envPresent(getenv, pgpools.ReadDSNEnv) {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if !contentQueryProfileValid(getenv(contentQueryProfileEnv)) {
		return fmt.Errorf("work-item evidence compute: unsupported %s (want empty or %q)", contentQueryProfileEnv, contentQueryProfile)
	}
	if !laneEnforcementConfigured(chains.unifiedAuth(), apiKey) {
		log.Error("work-item evidence compute has no shared key; nothing opens and the route answers 401",
			"missing", "enforcement source (shared key)")
		return nil
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "work-items-evidence")
	if err != nil {
		return err
	}
	if scoped == nil || !scoped.EnforcementConfigured {
		log.Error("work-item evidence compute has no auth enforcement; route answers the local 503")
		return nil
	}
	reader, missing, err := workItemLaneReader(source)
	if err != nil {
		return err
	}
	if len(missing) > 0 || reader == nil {
		log.Error("work-item evidence reader is unconfigured; route answers the local 503",
			"missing", missing)
		return nil
	}
	if buildMux == nil {
		return errors.New("work-item evidence compute: mux builder is nil")
	}
	handler, err := buildMux(scoped, getenv, apiKey, reader.DB, reader.Instruments, log, "work-items-evidence")
	if err != nil {
		return err
	}
	srv.WithWorkItemEvidenceHandler(handler).WithWorkItemEvidenceDBReady(true)
	log.Info("work-item evidence compute wired", "route", "GET /api/v0/work-items/evidence")
	return nil
}

func buildWorkItemMuxForFlag(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildWorkItemMuxForFlagUnified(nil, scoped, getenv, apiKey, db, instruments, log, flag)
}

func workItemMuxWithUnified(unified *unifiedAuthBoot) func(*coreserve.ScopedTokenAuth, func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger, string) (http.Handler, error) {
	return func(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
		return buildWorkItemMuxForFlagUnified(unified, scoped, getenv, apiKey, db, instruments, log, flag)
	}
}

func buildWorkItemMuxForFlagUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, instruments *coreserve.Instruments, _ *slog.Logger, flag string) (http.Handler, error) {
	if db == nil {
		return nil, fmt.Errorf("%s: work-item evidence reader pool is nil", flag)
	}
	if scoped == nil {
		return nil, fmt.Errorf("%s: scoped-token chain is nil", flag)
	}
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		Profile:                   contentQueryProfile,
		APIKey:                    apiKey,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, scoped.EnforcementConfigured),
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

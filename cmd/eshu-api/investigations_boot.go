// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/evidenceread"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// Investigations family boot (epic #69, Wave 2D: #240 deployable-unit packet,
// #241 drift packet, #242 service investigation, #243 supply-chain impact
// packet; census docs/decisions/investigations-census.md).
//
// Zero new PostgreSQL reader packages and zero poolbudget additions:
//   - #240 reuses the shared evidence reader pool (evidenceReaderFor, PG-only).
//   - #241 reuses deps.Boot.findingsReader.source (PG-only).
//   - #242 reuses deps.Boot.impactReader.source + shared deps.Graph (dual-store).
//   - #243 reuses deps.Boot.supplyChainReader.source + shared deps.Graph (dual-store)
//     with supplyChainGateGetenv forwarding ONLY
//     ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ and
//     ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED.
//
// Every lane checks its required stores before calling coreserve.NewCoreServeMux
// (never building a nil-DB or nil-Graph mux) so #240 boxed-nil and #241
// nil-Inner degradation paths are unreachable. Every lane pins GraphDriven=false,
// Profile=production, ScopedTokenResolver=nil, and GovernanceAudit=nil.

const (
	investigationsQueryProfile        = coreserve.QueryProfile("production")
	investigationsGraphBackend        = coreserve.GraphBackendNeo4j
	investigationsServicesSpanName    = "investigations services graph read"
	investigationsSupplyChainSpanName = "investigations supply-chain graph read"
)

func init() {
	registerWaveLaneWirer(api.WaveLaneInvestigationsDeployableUnit, wireInvestigationsDeployableUnitCompute)
	registerWaveLaneWirer(api.WaveLaneInvestigationsDrift, wireInvestigationsDriftCompute)
	registerWaveLaneWirer(api.WaveLaneInvestigationsServices, wireInvestigationsServicesCompute)
	registerWaveLaneWirer(api.WaveLaneInvestigationsSupplyChainImpact, wireInvestigationsSupplyChainImpactCompute)
}

type investigationsMuxBuilder func(coreserve.CoreServeDeps) (http.Handler, error)

type investigationsMuxConfig struct {
	lane         string
	rawGetenv    func(string) string
	muxGetenv    func(string) string
	apiKey       string
	db           *sql.DB
	graph        coreserve.GraphQuery
	graphBackend coreserve.GraphBackend
	instruments  *coreserve.Instruments
	log          *slog.Logger
}

func investigationsEmptyGetenv(string) string { return "" }

func normalizeInvestigationsDeps(deps waveLaneBootDeps) waveLaneBootDeps {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	return deps
}

func checkInvestigationsPrereqs(laneName string, deps waveLaneBootDeps, primaryEnvKeys ...string) ([]string, error) {
	if len(primaryEnvKeys) > 0 {
		anyPresent := false
		for _, key := range primaryEnvKeys {
			if envPresent(deps.Getenv, key) {
				anyPresent = true
				break
			}
		}
		if !anyPresent {
			missing := make([]string, 0, len(primaryEnvKeys))
			for _, key := range primaryEnvKeys {
				if key == graphread.EnvURI {
					missing = append(missing, "graph read ("+key+")")
				} else {
					missing = append(missing, "reader pool ("+key+")")
				}
			}
			return missing, nil
		}
	}
	if profile := deps.Getenv(contentQueryProfileEnv); !contentQueryProfileValid(profile) {
		return nil, fmt.Errorf("%s: %s=%q in eshu-api's environment; the lane answers as the %s profile only (unset it or set %s)",
			laneName, contentQueryProfileEnv, strings.TrimSpace(profile), investigationsQueryProfile, investigationsQueryProfile)
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return []string{"enforcement source (shared key)"}, nil
	}
	return nil, nil
}

func buildInvestigationsMuxWith(cfg investigationsMuxConfig, build investigationsMuxBuilder) (http.Handler, error) {
	mux, err := build(coreserve.CoreServeDeps{
		DB:                        cfg.db,
		Graph:                     cfg.graph,
		GraphBackend:              cfg.graphBackend,
		GraphDriven:               false,
		Getenv:                    cfg.muxGetenv,
		Profile:                   investigationsQueryProfile,
		APIKey:                    cfg.apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: cfg.apiKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(cfg.rawGetenv, cfg.apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               cfg.instruments,
		Logger:                    cfg.log,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: investigations library mux: %w", cfg.lane, err)
	}
	return mux, nil
}

func wireInvestigationsDeployableUnitCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireInvestigationsDeployableUnitWith(deps, evidenceReaderFor, newUnifiedMuxBuilder(deps.unifiedAuth(), coreserve.NewCoreServeMux))
}

func wireInvestigationsDeployableUnitWith(
	deps waveLaneBootDeps,
	loadReader func(waveLaneBootDeps) (*evidenceReader, []string, error),
	build investigationsMuxBuilder,
) (http.Handler, []string, error) {
	deps = normalizeInvestigationsDeps(deps)
	if missing, err := checkInvestigationsPrereqs("investigations deployable-unit compute", deps, evidenceread.DSNEnv); err != nil || len(missing) > 0 {
		return nil, missing, err
	}
	reader, missing, err := loadReader(deps)
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		return nil, missing, nil
	}
	if reader == nil || reader.DB == nil {
		return nil, []string{"evidence reader (source returned none)"}, nil
	}
	mux, err := buildInvestigationsMuxWith(investigationsMuxConfig{
		lane:        string(api.WaveLaneInvestigationsDeployableUnit),
		rawGetenv:   deps.Getenv,
		muxGetenv:   investigationsEmptyGetenv,
		apiKey:      deps.APIKey,
		db:          reader.DB,
		instruments: reader.Instruments,
		log:         deps.Log,
	}, build)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

func wireInvestigationsDriftCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireInvestigationsDriftWith(deps, newUnifiedMuxBuilder(deps.unifiedAuth(), coreserve.NewCoreServeMux))
}

func wireInvestigationsDriftWith(deps waveLaneBootDeps, build investigationsMuxBuilder) (http.Handler, []string, error) {
	deps = normalizeInvestigationsDeps(deps)
	if missing, err := checkInvestigationsPrereqs("investigations drift compute", deps, findingsread.DSNEnv); err != nil || len(missing) > 0 {
		return nil, missing, err
	}
	if deps.Boot == nil || deps.Boot.findingsReader == nil {
		return nil, []string{"findings reader (no runtime in this build)"}, nil
	}
	if !envPresent(deps.Getenv, findingsread.DSNEnv) {
		return nil, []string{"reader pool (" + findingsread.DSNEnv + ")"}, nil
	}
	reader, missing, err := findingsLaneReader(deps.Boot.findingsReader.source)
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		return nil, missing, nil
	}
	mux, err := buildInvestigationsMuxWith(investigationsMuxConfig{
		lane:        string(api.WaveLaneInvestigationsDrift),
		rawGetenv:   deps.Getenv,
		muxGetenv:   investigationsEmptyGetenv,
		apiKey:      deps.APIKey,
		db:          reader.DB,
		instruments: reader.Instruments,
		log:         deps.Log,
	}, build)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

func loadInvestigationsGraphEnabled(getenv func(string) string, graph *graphReadRuntime) ([]string, error) {
	if graph == nil || !envPresent(getenv, graphread.EnvURI) {
		return []string{"graph read (" + graphread.EnvURI + ")"}, nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return nil, err
	}
	if !enabled {
		return []string{"graph read (" + graphread.EnvURI + ")"}, nil
	}
	return nil, nil
}

func openInvestigationsGraphQuery(graph *graphReadRuntime, spanName string) (coreserve.GraphQuery, []string, error) {
	opened, err := graph.open()
	if err != nil {
		return nil, nil, err
	}
	if opened == nil {
		return nil, []string{"graph read (" + graphread.EnvURI + ")"}, nil
	}
	return opened.QueryRunner().WithSpanName(spanName), nil, nil
}

func wireInvestigationsServicesCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireInvestigationsServicesWith(deps, newUnifiedMuxBuilder(deps.unifiedAuth(), coreserve.NewCoreServeMux))
}

func wireInvestigationsServicesWith(deps waveLaneBootDeps, build investigationsMuxBuilder) (http.Handler, []string, error) {
	deps = normalizeInvestigationsDeps(deps)
	if missing, err := checkInvestigationsPrereqs("investigations services compute", deps, graphread.EnvURI, impactread.DSNEnv); err != nil || len(missing) > 0 {
		return nil, missing, err
	}
	if missing, err := loadInvestigationsGraphEnabled(deps.Getenv, deps.Graph); err != nil || len(missing) > 0 {
		return nil, missing, err
	}
	if deps.Boot == nil || deps.Boot.impactReader == nil {
		return nil, []string{"impact reader (no runtime in this build)"}, nil
	}
	if !envPresent(deps.Getenv, impactread.DSNEnv) {
		return nil, []string{"reader pool (" + impactread.DSNEnv + ")"}, nil
	}
	reader, missing, err := impactLaneReader(deps.Boot.impactReader.source)
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		return nil, missing, nil
	}
	query, graphMissing, err := openInvestigationsGraphQuery(deps.Graph, investigationsServicesSpanName)
	if err != nil || len(graphMissing) > 0 {
		return nil, graphMissing, err
	}
	mux, err := buildInvestigationsMuxWith(investigationsMuxConfig{
		lane:         string(api.WaveLaneInvestigationsServices),
		rawGetenv:    deps.Getenv,
		muxGetenv:    investigationsEmptyGetenv,
		apiKey:       deps.APIKey,
		db:           reader.DB,
		graph:        query,
		graphBackend: investigationsGraphBackend,
		instruments:  reader.Instruments,
		log:          deps.Log,
	}, build)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

func wireInvestigationsSupplyChainImpactCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireInvestigationsSupplyChainImpactWith(deps, newUnifiedMuxBuilder(deps.unifiedAuth(), coreserve.NewCoreServeMux))
}

func wireInvestigationsSupplyChainImpactWith(deps waveLaneBootDeps, build investigationsMuxBuilder) (http.Handler, []string, error) {
	deps = normalizeInvestigationsDeps(deps)
	if missing, err := checkInvestigationsPrereqs("investigations supply-chain impact compute", deps, graphread.EnvURI, supplyread.DSNEnv); err != nil || len(missing) > 0 {
		return nil, missing, err
	}
	if missing, err := loadInvestigationsGraphEnabled(deps.Getenv, deps.Graph); err != nil || len(missing) > 0 {
		return nil, missing, err
	}
	if deps.Boot == nil || deps.Boot.supplyChainReader == nil {
		return nil, []string{"supply-chain reader (no runtime in this build)"}, nil
	}
	if !envPresent(deps.Getenv, supplyread.DSNEnv) {
		return nil, []string{"reader pool (" + supplyread.DSNEnv + ")"}, nil
	}
	reader, missing, err := supplyChainLaneReader(deps.Boot.supplyChainReader.source)
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		return nil, missing, nil
	}
	query, graphMissing, err := openInvestigationsGraphQuery(deps.Graph, investigationsSupplyChainSpanName)
	if err != nil || len(graphMissing) > 0 {
		return nil, graphMissing, err
	}
	mux, err := buildInvestigationsMuxWith(investigationsMuxConfig{
		lane:         string(api.WaveLaneInvestigationsSupplyChainImpact),
		rawGetenv:    deps.Getenv,
		muxGetenv:    supplyChainGateGetenv(deps.Getenv),
		apiKey:       deps.APIKey,
		db:           reader.DB,
		graph:        query,
		graphBackend: investigationsGraphBackend,
		instruments:  reader.Instruments,
		log:          deps.Log,
	}, build)
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

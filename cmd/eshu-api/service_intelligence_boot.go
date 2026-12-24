// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// Service intelligence report boot (issue #280, GET /api/v0/services/{service_name}/intelligence-report):
// mounts localquery.MountServiceIntelligenceReport only when ALL three stores
// (servicesReader, supplyChainReader, and Neo4j graph QueryRunner) are ready,
// preventing any silent SupplyChainDB:nil fallback onto services_read.

var serviceIntelligenceReportMounter = localquery.MountServiceIntelligenceReport

// applyServiceIntelligenceReportCompute wires #280 using the boot's shared
// services and supply-chain reader runtimes.
func applyServiceIntelligenceReportCompute(b *boot, srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, log *slog.Logger) error {
	var svcSource servicesReaderSource
	var scSource supplyChainReaderSource
	if b != nil {
		if b.servicesReader != nil {
			svcSource = b.servicesReader.source
		}
		if b.supplyChainReader != nil {
			scSource = b.supplyChainReader.source
		}
	}
	return applyServiceIntelligenceReportComputeWith(b, srv, getenv, apiKey, graph, svcSource, scSource, log)
}

func applyServiceIntelligenceReportComputeWith(
	b *boot,
	srv *api.Server,
	getenv func(string) string,
	apiKey string,
	graph *graphReadRuntime,
	servicesSource servicesReaderSource,
	supplySource supplyChainReaderSource,
	log *slog.Logger,
) error {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	hasGraph := envPresent(getenv, graphread.EnvURI)
	hasSvcDSN := envPresent(getenv, pgpools.ReadDSNEnv)
	hasSCDSN := envPresent(getenv, pgpools.ReadDSNEnv)
	if !hasGraph && !hasSvcDSN && !hasSCDSN {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return fmt.Errorf("eshu-api: service intelligence report compute: %s=%q is unsupported; leave blank or set %q",
			g2PureQueryProfileEnv, strings.TrimSpace(profile), servicesQueryProfile)
	}
	readImpactFromWinners, err := parseServiceIntelWinnersRead(getenv)
	if err != nil {
		return err
	}
	if !laneEnforcementConfigured(b.unifiedAuthBoot(), apiKey) {
		log.Error("service intelligence report compute lane is unconfigured",
			"missing", "enforcement source (shared key)")
		return nil
	}
	var query localquery.GraphQuery
	graphReady := false
	if hasGraph {
		_, enabled, err := graph.load()
		if err != nil {
			return fmt.Errorf("eshu-api: service intelligence report compute: %w", err)
		}
		if enabled {
			opened, err := graph.open()
			if err != nil {
				return fmt.Errorf("eshu-api: service intelligence report compute: %w", err)
			}
			if opened != nil {
				query = opened.QueryRunner()
				graphReady = true
			}
		}
	}
	if !graphReady {
		log.Error("service intelligence report compute graph reads are unconfigured; route answers local 503",
			"missing", "graph read ("+graphread.EnvURI+")")
	}

	var (
		svcReader  *servicesReader
		svcMissing []string
	)
	if hasSvcDSN {
		svcReader, svcMissing, err = servicesLaneReader(servicesSource)
		if err != nil {
			return fmt.Errorf("eshu-api: service intelligence report compute: %w", err)
		}
	} else {
		svcMissing = []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	servicesDBReady := len(svcMissing) == 0 && svcReader != nil
	if !servicesDBReady {
		log.Error("service intelligence report compute services reader pool is unconfigured; route answers local 503",
			"missing", strings.Join(svcMissing, ", "))
	}

	var (
		scReader  *supplyChainReader
		scMissing []string
	)
	if hasSCDSN {
		scReader, scMissing, err = supplyChainLaneReader(supplySource)
		if err != nil {
			return fmt.Errorf("eshu-api: service intelligence report compute: %w", err)
		}
	} else {
		scMissing = []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	supplyChainDBReady := len(scMissing) == 0 && scReader != nil
	if !supplyChainDBReady {
		log.Error("service intelligence report compute supply-chain reader pool is unconfigured; route answers local 503",
			"missing", strings.Join(scMissing, ", "))
	}

	if err := validatePostServicesPrimaryLine(b); err != nil {
		return fmt.Errorf("eshu-api: service intelligence report compute: %w", err)
	}

	if graphReady && servicesDBReady && supplyChainDBReady {
		instruments := svcReader.Instruments
		if instruments == nil {
			instruments = scReader.Instruments
		}
		mux, err := buildServiceIntelligenceReportMux(svcReader.DB, scReader.DB, query, readImpactFromWinners, instruments, log)
		if err != nil {
			return err
		}
		if tel := existingPostServicesTelemetry(b); tel != nil && tel.providers != nil {
			if tp := tel.providers.TracerProvider(); tp != nil {
				srv.WithLibraryTracerProvider(tp)
			}
		}
		srv.WithServiceIntelligenceReportLibrary(mux)
	}

	srv.WithServiceIntelligenceReportServicesDBReady(servicesDBReady).
		WithServiceIntelligenceReportSupplyChainDBReady(supplyChainDBReady).
		WithServiceIntelligenceReportGraphReady(graphReady)

	log.Info("service intelligence report compute lane wired",
		"graph_ready", graphReady,
		"services_db_ready", servicesDBReady,
		"supply_chain_db_ready", supplyChainDBReady,
		"library", graphReady && servicesDBReady && supplyChainDBReady,
		"read_impact_from_winners", readImpactFromWinners,
		"request_budget_ms", api.ServiceIntelligenceReportRequestBudget.Milliseconds())
	return nil
}

func parseServiceIntelWinnersRead(getenv func(string) string) (bool, error) {
	if getenv == nil {
		return true, nil
	}
	raw := strings.TrimSpace(getenv(supplyChainWinnersGateEnv))
	if raw == "" {
		return true, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("eshu-api: service intelligence report compute: %s=%q is not a valid boolean: %w",
			supplyChainWinnersGateEnv, raw, err)
	}
	return v, nil
}

// buildServiceIntelligenceReportMux mounts ONLY the #280 intelligence report
// endpoint and enforces zero silent fallback by requiring both PG pools and Neo4j.
func buildServiceIntelligenceReportMux(
	servicesDB, supplyChainDB *sql.DB,
	graph localquery.GraphQuery,
	readImpactFromWinners bool,
	instruments *localtelemetry.Instruments,
	log *slog.Logger,
) (http.Handler, error) {
	if servicesDB == nil || supplyChainDB == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: service intelligence report compute: local mux requires services DB, supply-chain DB, and graph source")
	}
	mux := http.NewServeMux()
	if err := serviceIntelligenceReportMounter(mux, localquery.ServiceIntelligenceReportDeps{
		DB:                    servicesDB,
		SupplyChainDB:         supplyChainDB,
		Graph:                 graph,
		GraphBackend:          servicesGraphBackend,
		ReadImpactFromWinners: readImpactFromWinners,
		Profile:               servicesQueryProfile,
		Getenv:                servicesGateGetenv(),
		Instruments:           instruments,
		Logger:                log,
	}); err != nil {
		return nil, fmt.Errorf("eshu-api: service intelligence report compute: mount local mux: %w", err)
	}
	return mux, nil
}

// validatePostServicesPrimaryLine sums every active primary-line pool through
// postServicesPrimaryLineTerms (including supplyChainReader, servicesReader,
// codeownersReader, compareReader, and any Wave 5 pools) so lazy Wave 5 pool
// opens cannot push the replica total past PrimaryPerReplicaShare().
func validatePostServicesPrimaryLine(b *boot) error {
	if b == nil {
		return nil
	}
	terms := postServicesPrimaryLineTerms(b, "", 0)
	terms = terms[:len(terms)-1]
	total := 0
	parts := make([]string, 0, len(terms))
	for _, term := range terms {
		total = poolbudget.SaturatingAdd(total, term.conns)
		parts = append(parts, fmt.Sprintf("%s %d", term.name, term.conns))
	}
	if total == 0 {
		return nil
	}
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return fmt.Errorf("primary-line pool budget (%s per replica, share %d): %w",
			strings.Join(parts, " + "), poolbudget.PrimaryPerReplicaShare(), err)
	}
	return nil
}

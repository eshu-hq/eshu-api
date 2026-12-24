// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Findings boot (epic #69, findings drive; census
// docs/decisions/secrets-iam-census.md, its binding arbiter ruling, and
// docs/decisions/terraform-drift-census.md). One mux serves the
// documentation, secrets/IAM, IaC, Terraform config-vs-state drift, and
// AWS runtime-drift (#369) families over one reader pool
// (findings_reader_boot.go) and, for the graph-legged routes
// (secrets/IAM posture-summary and IaC resources), the shared graphread
// runtime — no second driver, no second semaphore.
// The mux shares the boot's scoped-token chain with
// the sibling muxes, so it judges credentials identically;
// GovernanceAudit stays nil, so the local lane appends no read-authz
// audit rows. Later family PRs extend this file and their own
// api/findings_*.go selectors; cmd/eshu-api/boot.go calls only
// applyFindingsLanes.

// Pin deployment values for the findings mux, set explicitly like the
// sibling muxes (census "Vehicle"), plus the #410 minimum reader pool
// ceiling required when ESHU_API_IAC_DEAD_COMPUTE is on and DSN is set.
const (
	findingsQueryProfile    = coreserve.QueryProfile("production")
	findingsGraphBackend    = coreserve.GraphBackend("neo4j")
	findingsIaCDeadMinConns = 4
)

// applyFindingsLanes reads the six findings flags once at boot and
// wires the lanes. It runs after the repositories reader, before the
// package-registry, content, semantic search, Wave 2
// manifest/correlations/incident, codeowners, and compare lanes and
// localAuth; its reader pool joins the primary line as the twelfth
// term, so its joint check validates the twelve-term prefix;
// package-registry validates thirteen, content fourteen, semantic
// search fifteen, work-item evidence sixteen, service-catalog
// seventeen, Wave 2 manifest eighteen, Wave 2 correlations nineteen,
// Wave 2 incident twenty, codeowners twenty-one, compare twenty-two,
// services twenty-three, and the pre-allocated cloud/evidence/infra
// terms twenty-four through twenty-six (PrimaryDefaultDemand = 79 / 124). OFF
// everywhere (default) reads only the six flags and constructs the
// strictly lazy findingsReaderRuntime (zero DSN reads, zero pool opens,
// no graph, no mux) so explicitly permitted bounded Wave 2 lanes
// (such as semantic evidence #274/#275 under DocumentationGrants with
// +0 grant delta) can reuse b.findingsReader lazily when enabled, while
// every findings route keeps its terminated local 503 and
// uncensused lanes remain forbidden. Any flag ON builds the lane
// (applyFindingsCompute).
func applyFindingsLanes(b *boot, srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, chains *supplyChainChainSource, log *slog.Logger) error {
	readers := newFindingsReaderRuntime(b, srv, getenv, log)
	readers.requireMinConns = findingsIaCDeadMinConns
	b.findingsReader = readers
	return applyFindingsCompute(srv, getenv, apiKey, graph, readers.source, chains, log)
}

// applyFindingsCompute wires the findings lane when either the findings
// reader DSN or the graph read URI is present.
func applyFindingsCompute(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source findingsReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	hasDSN := envPresent(getenv, findingsread.DSNEnv)
	hasGraph := envPresent(getenv, graphread.EnvURI)
	if !hasDSN && !hasGraph {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "findings compute"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "findings")
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("findings compute lane is unconfigured",
			"lane", "findings",
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	query, graphReady, err := findingsOpenGraph(graph, hasGraph, log)
	if err != nil {
		return err
	}
	var (
		reader  *findingsReader
		missing []string
	)
	if hasDSN {
		reader, missing, err = findingsLaneReader(source)
		if err != nil {
			return fmt.Errorf("eshu-api: findings compute: %w", err)
		}
	} else {
		missing = []string{"reader pool (" + findingsread.DSNEnv + ")"}
	}
	var db *sql.DB
	var instruments *coreserve.Instruments
	if len(missing) > 0 {
		log.Error("findings PG-legged reads are unconfigured; PG-legged routes answer the local 503",
			"lane", "findings",
			"missing", strings.Join(missing, ", "))
	} else {
		db, instruments = reader.DB, reader.Instruments
	}
	mux, err := buildFindingsMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, db, query, instruments, log)
	if err != nil {
		return err
	}
	srv.WithFindingsLibrary(mux).WithFindingsDBReady(len(missing) == 0).WithFindingsGraphReady(graphReady)
	log.Info("findings compute lane wired",
		"lane", "findings",
		"db_ready", len(missing) == 0,
		"graph_ready", graphReady,
		"request_budget_ms", api.FindingsRequestBudget.Milliseconds())
	return nil
}

// findingsOpenGraph opens the shared graph runtime when configured.
func findingsOpenGraph(graph *graphReadRuntime, hasGraph bool, log *slog.Logger) (coreserve.GraphQuery, bool, error) {
	if hasGraph {
		_, enabled, err := graph.load()
		if err != nil {
			return nil, false, fmt.Errorf("eshu-api: findings compute: %w", err)
		}
		if enabled {
			source, err := graph.open()
			if err != nil {
				return nil, false, fmt.Errorf("eshu-api: findings compute: %w", err)
			}
			if source != nil {
				return source.QueryRunner().ForFindingsLane(), true, nil
			}
		}
	}
	log.Error("findings graph reads are unconfigured; graph-legged routes answer the local 503",
		"lane", "findings",
		"missing", "graph read ("+graphread.EnvURI+")")
	return nil, false, nil
}

// findingsGetenvKeys is the union of the environment keys each family
// census names for CoreServeDeps.Getenv. The secrets/IAM and
// documentation censuses name none: their handlers read no
// environment, and router construction builds with every key empty.
// Later families add their census keys.
func findingsGetenvKeys() []string {
	var keys []string
	for _, family := range [][]string{
		nil, // secrets-iam: docs/decisions/secrets-iam-census.md "Environment"
		nil, // documentation: docs/decisions/documentation-census.md "Environment keys"
	} {
		keys = append(keys, family...)
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// findingsGateGetenv is the getenv the findings mux may mirror from
// dest's own environment: only the census-named keys pass, everything
// else reads empty — never the whole environment.
func findingsGateGetenv(getenv func(string) string) func(string) string {
	allowed := map[string]bool{}
	for _, k := range findingsGetenvKeys() {
		allowed[k] = true
	}
	return func(k string) string {
		if allowed[k] {
			return getenv(k)
		}
		return ""
	}
}

// buildFindingsMuxForFlag builds the findings coreserve mux: DB the
// probed findings reader pool (nil on the missing-reader build, whose
// PG-legged routes the seam keeps on the local 503), Graph the shared
// QueryRunner (nil unless an ON family flips a graph-legged route and
// the graph is configured), Profile and
// GraphBackend the pin deployment values, Getenv the census allow-list,
// Governance from the unfiltered getenv like the siblings,
// GovernanceAudit explicitly nil. flag names the lane in a refusal.
func buildFindingsMuxForFlag(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildFindingsMuxForFlagUnified(nil, scoped, getenv, apiKey, db, graph, instruments, log)
}

func buildFindingsMuxForFlagUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
	mux, err := newCoreServeMuxWithUnified(unified, coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    findingsGateGetenv(getenv),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   findingsQueryProfile,
		GraphBackend:              findingsGraphBackend,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: findings library mux: %w", err)
	}
	return mux, nil
}

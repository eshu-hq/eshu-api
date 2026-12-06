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
// every findings route keeps its core forward byte for byte and
// uncensused lanes remain forbidden. Any flag ON builds the lane
// (applyFindingsCompute).
func applyFindingsLanes(b *boot, srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, chains *supplyChainChainSource, log *slog.Logger) error {
	flags := api.FindingsFlagsFromEnv(getenv)
	srv.WithFindingsFlags(flags)
	readers := newFindingsReaderRuntime(b, srv, getenv, log)
	if flags.IaCDead {
		readers.requireMinConns = findingsIaCDeadMinConns
	}
	b.findingsReader = readers
	if !flags.Any() {
		return nil
	}
	return applyFindingsCompute(srv, getenv, apiKey, flags, graph, readers.source, chains, log)
}

// applyFindingsCompute wires the ON lanes:
//
//   - The shared scoped-token chain builds first (a broken registry
//     refuses the boot under the ON flags). With no enforcement source
//     the lane stays unmounted — an unenforced library mux would answer
//     anonymously — one error-level line names the missing source, and
//     no graph or reader pool opens; flipped routes answer the local
//     503.
//   - The graph step runs only when an ON family has a flipped
//     graph-legged route (findingsNeedsGraph: the secrets/IAM or IaC
//     flag),
//     before the reader, so an invalid graph config refuses before any
//     pool opens. Absent graph config leaves the graph not-ready: the
//     graph-legged route answers the local 503 while the PG-only routes
//     still serve.
//   - DB is the findings reader's own probed pool. Invalid reader
//     configuration or a primary-line overflow refuses the boot. With a
//     missing piece (no DSN, a probe that did not pass) one error-level
//     line names it and the mux builds with no DB, wired not-ready: the
//     PG-legged routes answer the local 503 at the seam, never the
//     relay, and never reach the library's nil-DB 500.
//
// Values are never logged.
func applyFindingsCompute(srv *api.Server, getenv func(string) string, apiKey string, flags api.FindingsFlags, graph *graphReadRuntime, source findingsReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	flag := findingsFlagLabel(flags)
	if err := validateProductionQueryProfile(getenv, "findings compute ("+flag+")"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, flag)
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("findings compute is on but the lane is unconfigured",
			"flag", flag,
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	query, graphReady, err := findingsOpenGraph(graph, findingsNeedsGraph(flags), flag, log)
	if err != nil {
		return err
	}
	reader, missing, err := findingsLaneReader(source)
	if err != nil {
		return fmt.Errorf("eshu-api: findings compute (%s): %w", flag, err)
	}
	var db *sql.DB
	var instruments *coreserve.Instruments
	if len(missing) > 0 {
		log.Error("findings compute is on but the PG-legged reads are unconfigured; flipped routes answer the local 503",
			"flag", flag,
			"missing", strings.Join(missing, ", "))
	} else {
		db, instruments = reader.DB, reader.Instruments
	}
	mux, err := buildFindingsMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, db, query, instruments, log, flag)
	if err != nil {
		return err
	}
	srv.WithFindingsLibrary(mux).WithFindingsDBReady(len(missing) == 0).WithFindingsGraphReady(graphReady)
	log.Info("findings compute lane wired",
		"flag", flag,
		"db_ready", len(missing) == 0,
		"graph_ready", graphReady,
		"request_budget_ms", api.FindingsRequestBudget.Milliseconds())
	return nil
}

// findingsNeedsGraph reports whether an ON family has a flipped
// graph-legged route: secrets/IAM posture-summary reads the
// GRANTS_ACCESS_TO edges (eshu-hq/eshu-api#271), and the IaC flag flips
// GET /api/v0/iac/resources, whose hydration reads the Terraform nodes
// (eshu-hq/eshu-api#230). Documentation, the dead flag, Terraform
// config-vs-state drift (eshu-hq/eshu-api#444), and AWS runtime-drift
// (eshu-hq/eshu-api#369) flip no graph-legged route, so they alone
// never touch the graph runtime. ESHU_API_SECRETS_IAM_COMPUTE and
// ESHU_API_IAC_COMPUTE are therefore in the set of flags that may open
// the shared graph-read credential (internal/graphread/doc.go,
// "Security boundary"; cmd/eshu-api/graph_read_boot.go).
func findingsNeedsGraph(flags api.FindingsFlags) bool { return flags.SecretsIAM || flags.IaC }

// findingsOpenGraph opens the shared graph runtime when need is set:
// invalid graph config refuses the boot under flag; absent graph config
// logs the missing piece and leaves the graph not-ready (graph-legged
// routes answer the local 503). Unneeded never asks the runtime. The
// runner it returns is the shared QueryRunner derived by
// graphread.QueryRunner.ForFindingsLane (the findings span name; the
// findings test fakes derive theirs the same way): it shares the
// source's one slots semaphore with the impact and repositories lanes
// and with the delta-union Runner (and the status runner derived from
// it), so the per-replica graph cap is unchanged and the lanes contend
// for the same slots. QueryRunner classifies caller deadlines
// parent-first by default: a plain caller deadline that expires in the
// graph leg stays a raw context.DeadlineExceeded, as pinned core's
// reader returns it, so the handler answers its fixed 500
// (docs/decisions/secrets-iam-graph-errors.md, "Deadlines inside the
// graph leg").
func findingsOpenGraph(graph *graphReadRuntime, need bool, flag string, log *slog.Logger) (coreserve.GraphQuery, bool, error) {
	if !need {
		return nil, false, nil
	}
	_, enabled, err := graph.load()
	if err != nil {
		return nil, false, fmt.Errorf("eshu-api: findings compute (%s): %w", flag, err)
	}
	if enabled {
		source, err := graph.open()
		if err != nil {
			return nil, false, fmt.Errorf("eshu-api: findings compute (%s): %w", flag, err)
		}
		if source != nil {
			return source.QueryRunner().ForFindingsLane(), true, nil
		}
	}
	log.Error("findings compute is on but the graph reads are unconfigured; graph-legged routes answer the local 503",
		"flag", flag,
		"missing", "graph read ("+graphread.EnvURI+")")
	return nil, false, nil
}

// findingsFlagLabel names the ON flags, in boot order, for logs and
// refusals.
func findingsFlagLabel(flags api.FindingsFlags) string {
	var on []string
	for _, f := range []struct {
		on   bool
		name string
	}{
		{flags.Documentation, api.DocumentationComputeEnvVar},
		{flags.SecretsIAM, api.SecretsIAMComputeEnvVar},
		{flags.IaC, api.IaCComputeEnvVar},
		{flags.IaCDead, api.IaCDeadComputeEnvVar},
		{flags.TerraformDrift, api.TerraformDriftComputeEnvVar},
		{flags.AWSRuntimeDrift, api.AWSRuntimeDriftComputeEnvVar},
	} {
		if f.on {
			on = append(on, f.name)
		}
	}
	return strings.Join(on, ",")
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
func buildFindingsMuxForFlag(scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildFindingsMuxForFlagUnified(nil, scoped, getenv, apiKey, db, graph, instruments, log, flag)
}

func buildFindingsMuxForFlagUnified(unified *unifiedAuthBoot, scoped *coreserve.ScopedTokenAuth, getenv func(string) string, apiKey string, db *sql.DB, graph coreserve.GraphQuery, instruments *coreserve.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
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
		return nil, fmt.Errorf("eshu-api: %s on: findings library mux: %w", flag, err)
	}
	return mux, nil
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/internal/askwiring"
	localauth "github.com/eshu-hq/eshu-api/internal/auth"
	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// applyStatusCompute reads the status compute flag once at boot
// (#289 pilot, epic #69) and wires the lane.
//
//   - OFF (default): only the flag is read; no library mux is built,
//     source is never called, and the family keeps its core
//     forwards.
//   - ON: the scoped-token chain resolves first — the shared
//     chain source the supply-chain lanes build through (see
//     applyStatusComputeChained for which flag a refusal names).
//     A broken scoped-token registry refuses the boot. With no enforcement
//     source (an empty shared key and no scoped-token file) the
//     lane stays unmounted — an unenforced library mux would
//     answer anonymously (dev mode) while the flag-off gate fails
//     closed — one error-level line names the missing source, and
//     no reader pool opens; with an empty key callers get the
//     gate's standing 401 before any terminal runs, so the
//     unconfigured local 503 is a defense-in-depth terminal state
//     pinned by unit test, never a forward and never a production
//     path.
//   - ON with an enforcement source asks source for the reader
//     (status_reader_boot.go). Invalid reader configuration or a
//     primary-line overflow refuses the boot. With a missing piece
//     (no reader DSN, a probe that did not pass) one error-level
//     line names it and the mux builds with no store: the static
//     ingesters list serves locally while store-backed routes
//     (later leaves) answer the local 503 at boot, never the
//     library's read-failed 500 and never a forward (a grant
//     revoked after a ready boot degrades the list's enrichment
//     silently to the static shape, exactly as core answers it).
//     With the reader, the mux builds over its pool and the list
//     serves enriched. An invalid stored-summary configuration
//     while ON refuses the boot inside the mux build (the
//     library's own startup contract). Values are never logged.
//   - The PR5 graph half asks the graph source next
//     (status_graph_boot.go). An invalid graph configuration
//     refuses the boot; with a missing piece (no graph read
//     URI, a probe that did not pass) the mux builds graph-less
//     and the two graph leaves answer the local 503, never the
//     library's degraded 200s. With a probed graph the mux
//     carries it (GraphBackend neo4j; GraphVerify/GraphDriven
//     stay unset). Graph readiness is independent of store
//     readiness; the graph leaves need both.
func applyStatusCompute(srv *api.Server, getenv func(string) string, apiKey string, source statusReaderSource, log *slog.Logger) error {
	return applyStatusComputeChained(srv, getenv, apiKey, source, nil, nil, log)
}

// applyStatusComputeChained is applyStatusCompute with the boot's
// shared chain source: the status mux is built over the ONE
// scoped-token chain build the supply-chain read and suppression
// muxes share (the census's "shared scoped-token chain build"), so
// every library mux judges credentials through the identical
// chain. The boot runs this lane after both supply-chain lanes
// and before the impact and repositories lanes, so a co-enabled
// supply-chain lane builds the chain first and a broken registry
// refuses under that lane's flag; with both supply-chain flags
// off, this lane builds it and refuses under its own flag,
// exactly as a direct build would. A nil chains builds the chain
// directly, the shape the boot unit suites pin.
func applyStatusComputeChained(srv *api.Server, getenv func(string) string, apiKey string, source statusReaderSource, chains *supplyChainChainSource, graphSource statusGraphSource, log *slog.Logger) error {
	return applyStatusComputeWithAsk(srv, getenv, apiKey, source, chains, graphSource, nil, nil, log)
}

// applyStatusComputeWithAsk is applyStatusComputeChained with the boot's
// shared askBootBuild (#282 answer-narration posture) and builder hook.
// When askBuild is nil (direct test callers), it constructs the posture
// once via buildAskDirect using askBuilder (defaulting to askwiring.BuildAsk
// only when askBuilder is nil) so CoreServeDeps.NarrationPosture is always
// wired and any fallback construction stays observable through the
// server's builder hook.
func applyStatusComputeWithAsk(srv *api.Server, getenv func(string) string, apiKey string, source statusReaderSource, chains *supplyChainChainSource, graphSource statusGraphSource, askBuild *askBootBuild, askBuilder func(askwiring.AskDeps) askwiring.AskResult, log *slog.Logger) error {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if envPresent(getenv, pgpools.ReadDSNEnv) || envPresent(getenv, graphread.EnvURI) {
		if err := validateProductionQueryProfile(getenv, "status compute"); err != nil {
			return err
		}
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "status")
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("status compute lane is unconfigured",
			"lane", "status",
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	var (
		reader  *statusReader
		missing []string
	)
	if envPresent(getenv, pgpools.ReadDSNEnv) {
		reader, missing, err = statusLaneReader(source)
		if err != nil {
			return fmt.Errorf("eshu-api: status compute: %w", err)
		}
	} else {
		missing = []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	var db *sql.DB
	var instruments *localtelemetry.Instruments
	if len(missing) > 0 {
		log.Error("status store-backed reads are unconfigured; store-free status reads still serve locally",
			"lane", "status",
			"missing", strings.Join(missing, ", "))
	} else {
		db, instruments = reader.DB, reader.Instruments
	}
	var (
		graph        localquery.GraphQuery
		graphMissing []string
	)
	if envPresent(getenv, graphread.EnvURI) {
		graph, graphMissing, err = statusLaneGraph(graphSource)
		if err != nil {
			return fmt.Errorf("eshu-api: status compute: %w", err)
		}
	} else {
		graphMissing = []string{"graph read (" + graphread.EnvURI + ")"}
	}
	if len(graphMissing) > 0 {
		log.Error("status graph-backed reads are unconfigured; the graph-free reads still serve locally",
			"lane", "status",
			"missing", strings.Join(graphMissing, ", "))
		graph = nil
	}
	if askBuild == nil || !askBuild.built {
		askBuild = buildAskDirect(getenv, apiKey, log, askBuilder)
	}
	mux, err := buildStatusMuxGraphWithAskUnified(chains.unifiedAuth(), scoped, getenv, apiKey, db, graph, instruments, askBuild, log)
	if err != nil {
		return err
	}
	srv.WithStatusLibrary(mux).WithStatusStoreReady(len(missing) == 0).WithStatusGraphReady(len(graphMissing) == 0)
	log.Info("status compute lane wired",
		"lane", "status",
		"store_ready", len(missing) == 0,
		"graph_ready", len(graphMissing) == 0,
		"request_budget_ms", api.StatusRequestBudget.Milliseconds())
	return nil
}

// The two stored-summary gates the dest mux mirrors from its own
// environment: core and dest are set alike during cutover, so the
// library resolves the same summary read model core-as-configured
// resolves. Every other key stays blank — dest never forwards its
// whole environment, and the supply-chain two-gate getenv is a
// different lane's filter, not reused here.
const (
	statusSummaryReadEnv  = "ESHU_STATUS_SUMMARY_READ_ENABLED"
	statusSummaryStaleEnv = "ESHU_STATUS_SUMMARY_STALE_AFTER"
)

// statusGateGetenv filters getenv down to the two summary gates
// above, returning "" for every other key. A nil source yields the
// blank getenv. Disclosed consequence: the library's
// source-backpressure thresholds load from the same getenv and
// read empty here, so the coordinator's source-pacing stuck
// verdict stays unevaluated on this lane (the census records it).
func statusGateGetenv(getenv func(string) string) func(string) string {
	return func(key string) string {
		if getenv == nil {
			return ""
		}
		switch key {
		case statusSummaryReadEnv, statusSummaryStaleEnv:
			return getenv(key)
		default:
			return ""
		}
	}
}

// buildStatusMux builds the status coreserve mux over the chain
// and, when db is non-nil, the reader pool, with no graph: the
// shape the boot parity suite pins. Production builds through
// buildStatusMuxGraph.
func buildStatusMux(scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildStatusMuxGraph(scoped, getenv, apiKey, db, nil, instruments, log)
}

// buildStatusMuxGraph is buildStatusMux with the PR5 graph half:
// a non-nil graph (the probed status adapter) is set as the
// mux's Graph with GraphBackend the neo4j config value, while
// GraphVerify/GraphDriven stay at their zero values (the mux's
// own readiness surface is never handed a request by the seam).
// A nil graph keeps today's graph-less mux byte for byte: every
// unmounted handler in the mux fails closed and only the wired
// status routes are ever handed a request by the seam; with a
// graph, any other handler reached in error fails closed at the
// adapter's allowlist. A nil db builds the pilot's static-only
// mux; the seam then keeps store-backed routes on its local 503
// (store not ready). Getenv is the filtered summary-gate getenv
// above, so the mux mirrors the operator's two gate settings
// from dest's own environment and nothing else; an invalid
// summary value while the reader is enabled fails this build
// and refuses the boot.
func buildStatusMuxGraph(scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildStatusMuxGraphWithAsk(scoped, getenv, apiKey, db, graph, instruments, nil, log)
}

func buildStatusMuxGraphWithAsk(scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, askBuild *askBootBuild, log *slog.Logger) (http.Handler, error) {
	return buildStatusMuxGraphWithAskUnified(nil, scoped, getenv, apiKey, db, graph, instruments, askBuild, log)
}

func buildStatusMuxGraphWithAskUnified(unified *unifiedAuthBoot, scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, askBuild *askBootBuild, log *slog.Logger) (http.Handler, error) {
	var backend localquery.GraphBackend
	if graph != nil {
		backend = localquery.GraphBackend(graphread.RequiredBackend)
	}
	deps := localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		GraphBackend:              backend,
		Getenv:                    statusGateGetenv(getenv),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		Instruments:               instruments,
		Logger:                    log,
	}
	if askBuild != nil && askBuild.built {
		deps.NarrationPosture = askBuild.result.NarrationPosture()
	}
	mux, err := newCoreServeMuxWithUnified(unified, deps)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: status library mux: %w", err)
	}
	return mux, nil
}

// buildStatusLibrary is the chain build plus buildStatusMux over
// one call, kept for the boot parity suite; a nil mux with no
// error is the no-enforcement-source outcome.
func buildStatusLibrary(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildStatusLibraryChained(getenv, apiKey, db, instruments, nil, log)
}

// buildStatusLibraryChained is buildStatusLibrary resolving the
// chain through the boot's shared chain source, the
// applyStatusComputeChained shape for callers that build the mux
// without applying the lane. A nil chains builds the chain
// directly.
func buildStatusLibraryChained(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, chains *supplyChainChainSource, log *slog.Logger) (http.Handler, error) {
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "status")
	if err != nil || scoped == nil {
		return nil, err
	}
	return buildStatusMux(scoped, getenv, apiKey, db, instruments, log)
}

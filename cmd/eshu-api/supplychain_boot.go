// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localauth "github.com/eshu-hq/eshu-api/internal/auth"
	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// supplyChainBuildTimeout bounds the scoped-token chain build, the
// same bound the auth library chain uses (auth_mux_build.go): it
// reads a registry file at most.
const supplyChainBuildTimeout = 30 * time.Second

// applySupplyChainCompute reads the supply-chain compute flag once
// at boot (L-SCAN pilot eshu-hq/eshu-api#311; L-ADV
// eshu-hq/eshu-api#295, #296, #310; L-CIMG #297, #298, #299;
// L-IMPACT #300, #301, #302, #303; L-SBOM #304, #305, #306)
// and wires the lane (L-SECALERT #307, #308, #309 joins below).
//
//   - OFF (default): only the flag is read; no library mux is built,
//     source is never called, and the family keeps its core
//     forwards.
//   - ON: the scoped-token chain builds first. A broken
//     scoped-token registry refuses the boot. With no enforcement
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
//     (supplychain_reader_boot.go). Invalid reader configuration or
//     a primary-line overflow refuses the boot. With a missing
//     piece (no reader DSN, a probe that did not pass) one
//     error-level line names it and the mux builds with no store:
//     the static scanner-contract route serves locally while the
//     store-backed advisory, container-image, impact, SBOM, and
//     security-alert routes answer the local 503 at boot, never
//     the library's store-down 500 and never a forward (a grant
//     revoked after a ready boot is the library's store-down 500
//     at request time, exactly as core answers it). With the
//     reader, the mux builds over its pool and all seventeen
//     wired routes serve
//     locally. Values are never logged.
func applySupplyChainCompute(srv *api.Server, getenv func(string) string, apiKey string, source supplyChainReaderSource, log *slog.Logger) error {
	return applySupplyChainComputeChained(srv, getenv, apiKey, source, nil, log)
}

// applySupplyChainComputeChained is applySupplyChainCompute with
// the boot's shared chain source: the read mux, the suppression
// writer mux (L-SUPPRESS #443), and the status mux (#289) are
// built over ONE buildSupplyChainChain result, so every mux judges
// credentials through the identical scoped-token chain (arbiter
// ruling on #443). A nil chains builds the chain directly, the
// pre-writer behavior the boot unit suites pin.
func applySupplyChainComputeChained(srv *api.Server, getenv func(string) string, apiKey string, source supplyChainReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	return applySupplyChainComputeWithGraph(srv, getenv, apiKey, nil, source, chains, log)
}

// applySupplyChainComputeWithGraph wires the supply-chain coreserve mux
// over both the supply-chain reader pool (when probed ready) and the
// shared graphReadRuntime (when configured, so dual-store DevSecOps
// security routes mounted on the supply-chain lane receive Neo4j +
// Postgres truth on one shared graph driver with zero extra pools).
// When graph is nil or ESHU_API_GRAPH_READ_URI is unset, Graph stays
// nil and PG/static routes continue serving without a graph.
func applySupplyChainComputeWithGraph(srv *api.Server, getenv func(string) string, apiKey string, graph *graphReadRuntime, source supplyChainReaderSource, chains *supplyChainChainSource, log *slog.Logger) error {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if envPresent(getenv, pgpools.ReadDSNEnv) || envPresent(getenv, graphread.EnvURI) {
		if err := validateProductionQueryProfile(getenv, "supply-chain compute"); err != nil {
			return err
		}
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, "supply-chain")
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("supply-chain compute lane is unconfigured",
			"lane", "supply_chain",
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	var (
		reader  *supplyChainReader
		missing []string
	)
	if envPresent(getenv, pgpools.ReadDSNEnv) {
		reader, missing, err = supplyChainLaneReader(source)
		if err != nil {
			return fmt.Errorf("eshu-api: supply-chain compute: %w", err)
		}
	} else {
		missing = []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	var db *sql.DB
	var instruments *localtelemetry.Instruments
	if len(missing) > 0 {
		log.Error("supply-chain store-backed reads are unconfigured; the scanner contract still serves locally",
			"lane", "supply_chain",
			"missing", strings.Join(missing, ", "))
	} else {
		db, instruments = reader.DB, reader.Instruments
	}
	var query localquery.GraphQuery
	graphReady := false
	if graph != nil && envPresent(getenv, graphread.EnvURI) {
		_, enabled, err := graph.load()
		if err != nil {
			return fmt.Errorf("eshu-api: supply-chain compute: %w", err)
		}
		if enabled {
			graphSrc, err := graph.open()
			if err != nil {
				return fmt.Errorf("eshu-api: supply-chain compute: %w", err)
			}
			if graphSrc != nil {
				query = graphSrc.QueryRunner()
				graphReady = true
			}
		}
	}
	mux, err := buildSupplyChainMuxForFlagWithGraph(chains.unifiedAuth(), scoped, getenv, apiKey, db, query, instruments, log, "supply-chain")
	if err != nil {
		return err
	}
	srv.WithSupplyChainLibrary(mux).WithSupplyChainStoreReady(len(missing) == 0)
	log.Info("supply-chain compute lane wired",
		"lane", "supply_chain",
		"store_ready", len(missing) == 0,
		"graph_ready", graphReady,
		"request_budget_ms", api.SupplyChainRequestBudget.Milliseconds())
	return nil
}

// supplyChainChainSource memoizes one buildSupplyChainChain
// result for the boot, so the read mux, the suppression writer
// mux, and the status mux share the identical scoped-token chain
// (arbiter ruling on #443: one shared auth chain across the
// muxes). Sharing is safe
// by construction: the chain result is a resolver value plus the
// enforcement verdict, both read-only after the build — the same
// resolver already judges concurrent requests on one mux, so a
// second mux consulting it concurrently adds no new sharing. The
// first ON lane to ask builds it (a broken registry refuses that
// lane's boot, as a direct build would); with both flags off it
// is never built. Not safe for concurrent use; the boot is
// sequential.
type supplyChainChainSource struct {
	unified *unifiedAuthBoot
	built   bool
	scoped  *localauth.ScopedTokenChain
	err     error
}

func (c *supplyChainChainSource) unifiedAuth() *unifiedAuthBoot {
	if c == nil {
		return nil
	}
	return c.unified
}

// supplyChainChain returns the shared chain through chains when
// the boot passes one, else a direct build. flag names the asking
// lane in a build refusal: the first ON lane to ask builds, so a
// broken registry refuses under that lane's flag.
func supplyChainChain(chains *supplyChainChainSource, getenv func(string) string, apiKey string, log *slog.Logger, flag string) (*localauth.ScopedTokenChain, error) {
	if chains != nil && chains.unified != nil {
		bridged := chains.unified.coreServeDeps()
		return &localauth.ScopedTokenChain{
			Resolver:              bridged.ScopedTokenResolver,
			EnforcementConfigured: bridged.AuthEnforcementConfigured,
		}, nil
	}
	if chains == nil {
		return buildSupplyChainChainForFlag(getenv, apiKey, log, flag)
	}
	if !chains.built {
		chains.built = true
		chains.scoped, chains.err = buildSupplyChainChainForFlag(getenv, apiKey, log, flag)
	}
	return chains.scoped, chains.err
}

// buildSupplyChainChain builds the shared auth-chain judgment (the
// scoped-token chain over the shared key and any file registry). It
// returns a nil chain and no error when the chain has no
// enforcement source, so the caller leaves the lane unmounted and
// opens no reader pool.
func buildSupplyChainChain(getenv func(string) string, apiKey string, log *slog.Logger) (*localauth.ScopedTokenChain, error) {
	return buildSupplyChainChainForFlag(getenv, apiKey, log, "supply-chain")
}

// buildSupplyChainChainForFlag is buildSupplyChainChain naming
// flag in its boot refusal.
func buildSupplyChainChainForFlag(getenv func(string) string, apiKey string, log *slog.Logger, flag string) (*localauth.ScopedTokenChain, error) {
	ctx, cancel := context.WithTimeout(context.Background(), supplyChainBuildTimeout)
	defer cancel()
	scoped, err := localauth.BuildScopedTokenChain(ctx, localauth.ScopedTokenDeps{
		Getenv:     getenv,
		APIKey:     apiKey,
		Logger:     log,
		HTTPClient: authBearerNewHTTPClient(),
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: supply-chain scoped-token chain: %w", flag, err)
	}
	if !scoped.EnforcementConfigured {
		return nil, nil
	}
	return &scoped, nil
}

// The two operator read-model gates the dest mux mirrors from its
// own environment (arbiter A1 on #295): core and dest are set alike
// during cutover, so the library resolves the same catalog and
// evidence read models core-as-configured resolves. Every other
// key stays blank — dest never forwards its whole environment.
const (
	supplyChainRollupGateEnv  = "ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED"
	supplyChainWinnersGateEnv = "ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ"
)

// supplyChainGateGetenv filters getenv down to the two read-model
// gates above, returning "" for every other key. A nil source
// yields the blank getenv.
func supplyChainGateGetenv(getenv func(string) string) func(string) string {
	return func(key string) string {
		if getenv == nil {
			return ""
		}
		switch key {
		case supplyChainRollupGateEnv, supplyChainWinnersGateEnv:
			return getenv(key)
		default:
			return ""
		}
	}
}

// buildSupplyChainMux builds the supply-chain coreserve mux over
// the chain and, when db is non-nil, the reader pool, mirroring
// buildAuthLibraryMux: Graph stays nil, so every unmounted handler
// in the mux fails closed and only the wired supply-chain routes
// are ever handed a request by the seam. A nil db builds the
// pilot's static-only mux; the seam then keeps the sixteen
// store-backed routes (the three advisory, three container-image
// identity, four impact, three SBOM, and three security-alert
// reconciliation reads) on its local 503
// (store not ready). Getenv is the filtered-gate
// getenv above, so the mux mirrors the operator's two gate
// settings from dest's own environment and nothing else.
func buildSupplyChainMux(scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	return buildSupplyChainMuxForFlag(scoped, getenv, apiKey, db, instruments, log, "supply-chain")
}

// buildSupplyChainMuxForFlag is buildSupplyChainMux naming flag in
// its boot refusal: the read lane and the suppression writer lane
// (L-SUPPRESS #443) build their muxes identically — same chain,
// Graph nil, the same filtered two-gate getenv — differing only in
// the pool handed as DB (the probed reader pool for reads, the
// probed writer pool for the upsert) and in which flag a mux-build
// failure refuses under.
func buildSupplyChainMuxForFlag(scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildSupplyChainMuxForFlagUnified(nil, scoped, getenv, apiKey, db, instruments, log, flag)
}

func buildSupplyChainMuxForFlagUnified(unified *unifiedAuthBoot, scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	return buildSupplyChainMuxForFlagWithGraph(unified, scoped, getenv, apiKey, db, nil, instruments, log, flag)
}

func buildSupplyChainMuxForFlagWithGraph(unified *unifiedAuthBoot, scoped *localauth.ScopedTokenChain, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, flag string) (http.Handler, error) {
	var graphBackend localquery.GraphBackend
	if graph != nil {
		graphBackend = impactGraphBackend
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		GraphBackend:              graphBackend,
		Getenv:                    supplyChainGateGetenv(getenv),
		APIKey:                    apiKey,
		ScopedTokenResolver:       scoped.Resolver,
		AuthEnforcementConfigured: scoped.EnforcementConfigured,
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		Instruments:               instruments,
		Logger:                    log,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: supply-chain library mux: %w", flag, err)
	}
	return mux, nil
}

// buildSupplyChainLibrary is buildSupplyChainChain plus
// buildSupplyChainMux over one call, kept for the boot parity suite;
// a nil mux with no error is the no-enforcement-source outcome.
func buildSupplyChainLibrary(getenv func(string) string, apiKey string, db *sql.DB, instruments *localtelemetry.Instruments, log *slog.Logger) (http.Handler, error) {
	scoped, err := buildSupplyChainChain(getenv, apiKey, log)
	if err != nil || scoped == nil {
		return nil, err
	}
	return buildSupplyChainMux(scoped, getenv, apiKey, db, instruments, log)
}

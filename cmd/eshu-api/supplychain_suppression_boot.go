// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
)

// applySupplyChainSuppressionCompute reads the suppression compute
// flag once at boot (L-SUPPRESS eshu-hq/eshu-api#443) and wires the
// lane. It is invoked unconditionally from boot.go after
// applySupplyChainCompute — never nested inside it — so each flag
// arms its own lane and neither lane's wiring can suppress the
// other's.
//
//   - OFF (default): only the flag is read; the writer environment
//     stays unread, no chain builds, source is never called, no
//     pool opens, no mux builds, and the upsert keeps its core
//     write-through byte-for-byte.
//   - ON: the shared scoped-token chain (the same build the read
//     lane uses, through chains when the boot passes one) resolves
//     first. A broken scoped-token registry refuses the boot. With
//     no enforcement source (an empty shared key and no
//     scoped-token file) the lane stays unmounted — an unenforced
//     library mux would answer anonymously (dev mode) while the
//     flag-off gate fails closed — one error-level line names the
//     missing source, and no writer pool opens; with an empty key
//     callers get the gate's standing 401 before any terminal
//     runs, so the unconfigured local 503 is a defense-in-depth
//     terminal state pinned by unit test, never a forward and
//     never a production path (the read lane's shape, mirrored).
//   - ON with an enforcement source asks source for the writer
//     (supplychain_suppression_writer_boot.go). Invalid writer
//     configuration or a primary-line overflow refuses the boot.
//     With a missing piece (no writer DSN, a probe that did not
//     pass) one error-level line names it and NO mux is built: the
//     writer mux exists only over a probed writer pool, so the
//     upsert answers the local 503, never the library's nil-store
//     500 and never a forward (a store failure after a
//     write-ready boot is the library's fixed-body 500 at request
//     time, exactly as core answers it). With the writer, the
//     second, suppression-only mux builds over its pool — Graph
//     nil, the same filtered two-gate getenv as the read mux —
//     and only the suppression route and its trailing-slash twin
//     are ever handed to it by the seam. Values are never logged.
func applySupplyChainSuppressionCompute(srv *api.Server, getenv func(string) string, apiKey string, source supplyChainSuppressionWriterSource, chains *supplyChainChainSource, log *slog.Logger) error {
	on := api.SupplyChainSuppressionComputeEnabled(getenv)
	srv.WithSupplyChainSuppressionCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := validateProductionQueryProfile(getenv, "supply-chain suppression compute ("+api.SupplyChainSuppressionComputeEnvVar+")"); err != nil {
		return err
	}
	scoped, err := supplyChainChain(chains, getenv, apiKey, log, api.SupplyChainSuppressionComputeEnvVar)
	if err != nil {
		return err
	}
	if scoped == nil {
		log.Error("supply-chain suppression compute is on but the lane is unconfigured",
			"flag", api.SupplyChainSuppressionComputeEnvVar,
			"missing", "enforcement source (shared key or "+scopedTokensFileEnv+")")
		return nil
	}
	writer, missing, err := supplyChainSuppressionLaneWriter(source)
	if err != nil {
		return fmt.Errorf("eshu-api: supply-chain suppression compute (%s): %w", api.SupplyChainSuppressionComputeEnvVar, err)
	}
	if len(missing) > 0 {
		log.Error("supply-chain suppression compute is on but the lane is unconfigured",
			"flag", api.SupplyChainSuppressionComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		log.Info("supply-chain suppression compute lane wired",
			"flag", api.SupplyChainSuppressionComputeEnvVar,
			"write_ready", false,
			"request_budget_ms", api.SupplyChainRequestBudget.Milliseconds())
		return nil
	}
	mux, err := buildSupplyChainMuxForFlagUnified(chains.unifiedAuth(), scoped, getenv, apiKey, writer.DB, writer.Instruments, log, api.SupplyChainSuppressionComputeEnvVar)
	if err != nil {
		return err
	}
	srv.WithSupplyChainSuppressionLibrary(mux).WithSupplyChainSuppressionWriteReady(true)
	log.Info("supply-chain suppression compute lane wired",
		"flag", api.SupplyChainSuppressionComputeEnvVar,
		"write_ready", true,
		"request_budget_ms", api.SupplyChainRequestBudget.Milliseconds())
	return nil
}

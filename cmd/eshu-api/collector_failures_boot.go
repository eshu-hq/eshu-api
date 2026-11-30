// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
)

// applyCollectorFailuresCompute reads the collector-failures compute
// flag once at boot (satellite eshu-hq/eshu-api#322) and wires the lane.
//
//   - OFF (default): only the flag is read and the route keeps its core
//     forward; source is never called, so nothing else is read or opened.
//   - ON with a missing piece (no reader DSN, a probe that did not pass,
//     no reader): one error-level line names the missing pieces and the
//     lane stays unconfigured, so calls answer the apilib not-configured
//     503 and never forward. The boot continues.
//   - ON with invalid reader configuration or a primary-line overflow:
//     the boot refuses.
//   - ON with the reader: the lane serves locally through core's reader
//     on the dedicated collector-failure reader pool.
//
// source is the boot's memoized collector-failure reader
// (collector_failure_reader_boot.go), shared with the acknowledgements
// lane.
func applyCollectorFailuresCompute(srv *api.Server, getenv func(string) string, source collectorFailureReadSource, log *slog.Logger) error {
	on := api.CollectorFailuresQueryComputeEnabled(getenv)
	srv.WithCollectorFailuresCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	store, missing, err := collectorFailureLaneStore(source)
	if err != nil {
		return fmt.Errorf("eshu-api: collector-failures compute (%s): %w", api.CollectorFailuresQueryComputeEnvVar, err)
	}
	if len(missing) > 0 {
		log.Error("collector-failures compute is on but the lane is unconfigured",
			"flag", api.CollectorFailuresQueryComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	srv.WithCollectorFailureStore(store)
	log.Info("collector-failures compute lane wired",
		"flag", api.CollectorFailuresQueryComputeEnvVar,
		"request_budget_ms", api.CollectorFailuresRequestBudget.Milliseconds())
	return nil
}

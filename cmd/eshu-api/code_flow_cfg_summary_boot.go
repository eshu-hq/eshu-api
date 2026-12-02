// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
)

// applyCodeFlowCfgSummaryCompute reads the cfg-summary compute
// flag once at boot (satellite eshu-hq/eshu-api#383) and wires the
// lane.
//
//   - OFF (default): only the flag is read and the route keeps its
//     core forward; source is never called, so nothing else is
//     read or opened.
//   - ON with a missing piece (no reader DSN, a probe that did not
//     pass): one error-level line names the missing pieces and
//     the lane serves core's own store-unavailable 503 over a
//     nil-reader mount, never a forward. The boot continues.
//   - ON with invalid reader configuration or a primary-line
//     overflow: the boot refuses.
//   - ON with the reader: the lane serves locally through core's
//     cfg-summary mount on the dedicated code-flow reader pool.
//
// source is the boot's memoized code-flow reader
// (code_flow_reader_boot.go).
func applyCodeFlowCfgSummaryCompute(srv *api.Server, getenv func(string) string, source codeFlowReadSource, log *slog.Logger) error {
	on := api.CodeFlowCfgSummaryComputeEnabled(getenv)
	srv.WithCodeFlowCfgSummaryCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	handler, missing, err := codeFlowCfgSummaryLaneHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: code-flow cfg-summary compute (%s): %w", api.CodeFlowCfgSummaryComputeEnvVar, err)
	}
	if handler != nil {
		srv.WithCodeFlowCfgSummaryHandler(handler)
	}
	if len(missing) > 0 {
		log.Error("code-flow cfg-summary compute is on but the lane is unconfigured",
			"flag", api.CodeFlowCfgSummaryComputeEnvVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info("code-flow cfg-summary compute lane wired",
		"flag", api.CodeFlowCfgSummaryComputeEnvVar,
		"request_budget_ms", api.CodeFlowCfgSummaryRequestBudget.Milliseconds())
	return nil
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"log/slog"
	"net/http"

	"github.com/eshu-hq/eshu-api/api"
)

// applyCodeFlowCfgSummaryCompute reads the cfg-summary compute
// flag once at boot (satellite eshu-hq/eshu-api#383) and wires the
// lane through the shared code-flow lane apply
// (code_flow_lane_boot.go): OFF keeps the core forward and never
// calls source; ON serves locally through core's cfg-summary
// mount on the dedicated code-flow reader pool, or answers core's
// own store-unavailable 503 over a nil-reader mount when a piece
// is missing; invalid reader configuration refuses the boot.
func applyCodeFlowCfgSummaryCompute(srv *api.Server, getenv func(string) string, source codeFlowReadSource, log *slog.Logger) error {
	return codeFlowLaneBoot{
		name:   "code-flow cfg-summary",
		envVar: api.CodeFlowCfgSummaryComputeEnvVar,
		budget: api.CodeFlowCfgSummaryRequestBudget,
		setCompute: func(s *api.Server, on bool) *api.Server {
			return s.WithCodeFlowCfgSummaryCompute(on)
		},
		setHandler: func(s *api.Server, h http.Handler) *api.Server {
			return s.WithCodeFlowCfgSummaryHandler(h)
		},
	}.apply(srv, api.CodeFlowCfgSummaryComputeEnabled(getenv), source, log)
}

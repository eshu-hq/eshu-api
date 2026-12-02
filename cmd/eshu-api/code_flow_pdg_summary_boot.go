// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"log/slog"
	"net/http"

	"github.com/eshu-hq/eshu-api/api"
)

// applyCodeFlowPdgSummaryCompute reads the pdg-summary compute
// flag once at boot (satellite eshu-hq/eshu-api#384) and wires the
// lane through the shared code-flow lane apply
// (code_flow_lane_boot.go): OFF keeps the core forward and never
// calls source; ON serves locally through core's pdg-summary
// mount on the same code-flow reader pool and grant manifest as
// cfg-summary, or answers core's own store-unavailable 503 over
// a nil-reader mount when a piece is missing; invalid reader
// configuration refuses the boot.
func applyCodeFlowPdgSummaryCompute(srv *api.Server, getenv func(string) string, source codeFlowReadSource, log *slog.Logger) error {
	return codeFlowLaneBoot{
		name:   "code-flow pdg-summary",
		envVar: api.CodeFlowPdgSummaryComputeEnvVar,
		budget: api.CodeFlowPdgSummaryRequestBudget,
		setCompute: func(s *api.Server, on bool) *api.Server {
			return s.WithCodeFlowPdgSummaryCompute(on)
		},
		setHandler: func(s *api.Server, h http.Handler) *api.Server {
			return s.WithCodeFlowPdgSummaryHandler(h)
		},
	}.apply(srv, api.CodeFlowPdgSummaryComputeEnabled(getenv), source, log)
}

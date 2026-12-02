// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"log/slog"
	"net/http"

	"github.com/eshu-hq/eshu-api/api"
)

// applyCodeFlowReachingDefCompute reads the reaching-def compute
// flag once at boot (satellite eshu-hq/eshu-api#385) and wires the
// lane through the shared code-flow lane apply
// (code_flow_lane_boot.go): OFF keeps the core forward and never
// calls source; ON serves locally through core's reaching-def
// mount on the same code-flow reader pool and grant manifest as
// cfg-summary, or answers core's own store-unavailable 503 over
// a nil-reader mount when a piece is missing; invalid reader
// configuration refuses the boot.
func applyCodeFlowReachingDefCompute(srv *api.Server, getenv func(string) string, source codeFlowReadSource, log *slog.Logger) error {
	return codeFlowLaneBoot{
		name:   "code-flow reaching-def",
		envVar: api.CodeFlowReachingDefComputeEnvVar,
		budget: api.CodeFlowReachingDefRequestBudget,
		setCompute: func(s *api.Server, on bool) *api.Server {
			return s.WithCodeFlowReachingDefCompute(on)
		},
		setHandler: func(s *api.Server, h http.Handler) *api.Server {
			return s.WithCodeFlowReachingDefHandler(h)
		},
	}.apply(srv, api.CodeFlowReachingDefComputeEnabled(getenv), source, log)
}

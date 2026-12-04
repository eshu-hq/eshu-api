// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// IaC findings boot (eshu-hq/eshu-api#230): ESHU_API_IAC_COMPUTE is the
// only findings flag whose flipped routes include a graph-legged one
// (GET /api/v0/iac/resources), so it alone asks the shared graph
// runtime: configured graph opens the shared source and wires
// graph_ready; absent graph leaves resources on the local 503.

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestApplyFindingsComputeIaCOpensTheGraph pins the IaC ON boot: with
// the graph configured the shared source opens once and the lane wires
// graph_ready=true; with the graph absent the boot names the missing
// URI, wires graph_ready=false, and does not refuse.
func TestApplyFindingsComputeIaCOpensTheGraph(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env       map[string]string
		wantReady string
		wantOpen  bool
	}{
		"configured": {graphEnv(map[string]string{api.IaCComputeEnvVar: "1"}), `"graph_ready":true`, true},
		"absent":     {map[string]string{api.IaCComputeEnvVar: "1"}, `"graph_ready":false`, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			get := bootEnv(tc.env)
			graph := newGraphReadRuntime(&boot{}, get)
			src := &countingFindingsSource{reader: &findingsReader{DB: statusFakePool(t, 2)}}
			var logs bytes.Buffer
			srv := api.NewServer("http://core.invalid", "key")
			flags := api.FindingsFlagsFromEnv(get)
			if err := applyFindingsCompute(srv, get, "key", flags, graph, src.source, &supplyChainChainSource{}, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("err = %v", err)
			}
			if !strings.Contains(logs.String(), tc.wantReady) || !strings.Contains(logs.String(), `"db_ready":true`) {
				t.Errorf("logs = %s, want %s and db_ready=true", logs.String(), tc.wantReady)
			}
			if !graph.loadBuilt || (graph.source != nil) != tc.wantOpen {
				t.Fatalf("graph load %v source %v, want asked and open=%v", graph.loadBuilt, graph.source != nil, tc.wantOpen)
			}
			if !tc.wantOpen && !strings.Contains(logs.String(), graphread.EnvURI) {
				t.Errorf("logs = %s, want the missing graph URI named", logs.String())
			}
			if graph.source != nil {
				t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
			}
		})
	}
}

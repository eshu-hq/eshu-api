// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

// Shared boot wiring for the code-flow dark lanes (epic #69):
// cfg-summary (#383) shipped first; pdg-summary (#384) extracted
// this apply so every flow lane reads its flag, resolves the
// shared code-flow reader handler, and logs identically. A lane
// is its env var, its two server setters, its budget, and its
// log/error names.
//
//   - OFF (default): only the flag is read and the route keeps
//     its core forward; source is never called.
//   - ON with a missing piece (no reader DSN, a probe that did
//     not pass): one error-level line names the missing pieces
//     and the lane serves core's own store-unavailable 503 over
//     a nil-reader mount, never a forward. The boot continues.
//   - ON with invalid reader configuration or a primary-line
//     overflow: the boot refuses.
//   - ON with the reader: the lane serves locally through core's
//     mount on the dedicated code-flow reader pool.
//
// source is the boot's memoized code-flow reader
// (code_flow_reader_boot.go); every lane over it shares the one
// pool, probe, and handler mux the runtime builds once.
type codeFlowLaneBoot struct {
	// name is the lane's human name for log and error lines
	// ("code-flow cfg-summary", "code-flow pdg-summary", "code-flow reaching-def").
	name string
	// envVar is the lane's compute flag.
	envVar string
	// budget is the lane's request budget, logged at wiring.
	budget time.Duration
	// setCompute records the parsed flag on the server.
	setCompute func(*api.Server, bool) *api.Server
	// setHandler attaches the flag-ON handler on the server.
	setHandler func(*api.Server, http.Handler) *api.Server
}

// apply wires one code-flow lane from its flag.
func (lane codeFlowLaneBoot) apply(srv *api.Server, on bool, source codeFlowReadSource, log *slog.Logger) error {
	lane.setCompute(srv, on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	handler, missing, err := codeFlowLaneHandler(source)
	if err != nil {
		return fmt.Errorf("eshu-api: %s compute (%s): %w", lane.name, lane.envVar, err)
	}
	if handler != nil {
		lane.setHandler(srv, handler)
	}
	if len(missing) > 0 {
		log.Error(lane.name+" compute is on but the lane is unconfigured",
			"flag", lane.envVar,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	log.Info(lane.name+" compute lane wired",
		"flag", lane.envVar,
		"request_budget_ms", lane.budget.Milliseconds())
	return nil
}

// codeFlowLaneHandler asks source for the shared code-flow
// handler and returns it, or the missing pieces, or the boot
// refusal. It never returns a nil handler without a missing
// piece.
func codeFlowLaneHandler(source codeFlowReadSource) (http.Handler, []string, error) {
	if source == nil {
		return nil, []string{"code-flow reader (no source in this build)"}, nil
	}
	handler, missing, err := source()
	if err != nil {
		return nil, nil, err
	}
	if len(missing) == 0 && handler == nil {
		missing = []string{"code-flow reader (source returned none)"}
	}
	return handler, missing, nil
}

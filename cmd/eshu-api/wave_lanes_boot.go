// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
)

// waveLaneBootDeps is what a Wave 2 leaf wirer receives at boot.
// Getenv and Log default to the boot getenv and logger; Boot, Server,
// APIKey, Graph, and SupplyChains let independent Wave 2 leaves open
// or reuse shared pools and register drain closers without editing
// cmd/eshu-api/boot.go.
type waveLaneBootDeps struct {
	Boot         *boot
	Server       *api.Server
	Getenv       func(string) string
	APIKey       string
	Graph        *graphReadRuntime
	SupplyChains *supplyChainChainSource
	Log          *slog.Logger
}

// waveLaneWirer builds one Wave 2 compute lane's local http.Handler.
// It returns the handler, or a non-empty missing list (the lane stays
// unwired and fails closed 503), or an error for invalid configuration
// (the boot refuses and unwinds opened pools). It runs only when the
// lane's compute flag is on.
type waveLaneWirer func(waveLaneBootDeps) (http.Handler, []string, error)

// waveLaneWirers is the per-lane registry. Wave 2 leaves register from
// init() in their own cmd/eshu-api/<lane>_boot.go files so parallel PRs
// never collide on cmd/eshu-api/boot.go or this file.
var waveLaneWirers = map[api.WaveComputeLane]waveLaneWirer{}

// registerWaveLaneWirer registers w for lane in the package registry.
// It panics on an unknown lane, a nil wirer, or a duplicate entry.
func registerWaveLaneWirer(lane api.WaveComputeLane, w waveLaneWirer) {
	addWaveLaneWirer(waveLaneWirers, lane, w)
}

func addWaveLaneWirer(registry map[api.WaveComputeLane]waveLaneWirer, lane api.WaveComputeLane, w waveLaneWirer) {
	if api.WaveComputeEnvVar(lane) == "" {
		panic("eshu-api: wave lane wirer for unknown lane " + string(lane))
	}
	if w == nil {
		panic("eshu-api: nil wave lane wirer for " + string(lane))
	}
	if _, dup := registry[lane]; dup {
		panic("eshu-api: duplicate wave lane wirer for " + string(lane))
	}
	registry[lane] = w
}

// applyWaveComputeLanes reads every Wave 2 compute flag once at boot and
// configures srv:
//
//   - OFF (default): reads only the seven flags; calls no wirer, opens
//     nothing, and keeps every route on its untouched wave forward.
//   - ON without a registered wirer, or with missing dependencies: sets
//     the flag ON with a nil handler and ready=false so the route fails
//     closed locally with 503 and makes zero core calls.
//   - ON with a registered wirer returning a handler and no missing
//     pieces: attaches the handler and marks the lane ready.
//   - ON with a wirer error: refuses the boot and unwinds prior pools.
func applyWaveComputeLanes(srv *api.Server, wirers map[api.WaveComputeLane]waveLaneWirer, deps waveLaneBootDeps) error {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	if deps.Server == nil {
		deps.Server = srv
	}
	for _, lane := range api.WaveComputeLanes() {
		enabled := api.WaveComputeEnabled(lane, deps.Getenv)
		srv.WithWaveCompute(lane, enabled)
		if !enabled {
			continue
		}
		if err := wireWaveComputeLane(srv, lane, wirers[lane], deps); err != nil {
			return err
		}
	}
	return nil
}

func wireWaveComputeLane(srv *api.Server, lane api.WaveComputeLane, wirer waveLaneWirer, deps waveLaneBootDeps) error {
	flag := api.WaveComputeEnvVar(lane)
	var missing []string
	var handler http.Handler
	if wirer == nil {
		missing = []string{"lane handler (no wirer registered in this build)"}
	} else {
		var err error
		handler, missing, err = wirer(deps)
		if err != nil {
			return fmt.Errorf("eshu-api: wave compute %s (%s): %w", lane, flag, err)
		}
		if len(missing) == 0 && handler == nil {
			missing = []string{"lane handler (wirer returned none)"}
		}
	}
	if len(missing) > 0 {
		srv.WithWaveComputeHandler(lane, nil).WithWaveComputeReady(lane, false)
		deps.Log.Error("wave compute lane is on but unconfigured",
			"lane", string(lane),
			"flag", flag,
			"missing", strings.Join(missing, ", "))
		return nil
	}
	srv.WithWaveComputeHandler(lane, handler).WithWaveComputeReady(lane, true)
	deps.Log.Info("wave compute lane wired",
		"lane", string(lane),
		"flag", flag,
		"request_budget_ms", api.WaveComputeRequestBudget.Milliseconds())
	return nil
}

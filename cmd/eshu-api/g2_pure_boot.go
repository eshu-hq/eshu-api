// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

const (
	// g2PureQueryProfileEnv is checked in eshu-api's own environment
	// when either storeless G2 local compute lane is enabled.
	g2PureQueryProfileEnv = "ESHU_QUERY_PROFILE"

	// g2PureQueryProfile is the only query profile the storeless G2
	// compute mux answers as.
	g2PureQueryProfile = coreserve.QueryProfile("production")
)

// applyG2PureCompute reads ESHU_API_SURFACE_INVENTORY_COMPUTE and
// ESHU_API_VISUALIZATIONS_COMPUTE once at boot and wires the storeless
// local compute lanes (#312, #445) with zero poolbudget entry:
//
//   - Both OFF (default): reads only the two flags and builds nothing.
//   - Either ON with trimmed ESHU_QUERY_PROFILE neither "" nor "production":
//     refuses boot before building the mux.
//   - Either ON with empty apiKey: logs one ERROR naming missing
//     "enforcement source (shared key)" and leaves both library slots nil.
//   - Either ON with apiKey: builds ONE coreserve.NewCoreServeMux with
//     DB: nil, Graph: nil and attaches it to each enabled lane.
func applyG2PureCompute(srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) error {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	surfaceOn := api.SurfaceInventoryComputeEnabled(getenv)
	vizOn := api.VisualizationsComputeEnabled(getenv)
	srv.WithSurfaceInventoryCompute(surfaceOn)
	srv.WithVisualizationsCompute(vizOn)
	if !surfaceOn && !vizOn {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if profile := getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return fmt.Errorf("eshu-api: g2 storeless compute: %s=%q in eshu-api's environment; the local lane answers as the production profile only (unset it or set production)", g2PureQueryProfileEnv, profile)
	}
	if apiKey == "" {
		log.Error("g2 storeless compute is on but there is no shared key; both library slots remain nil",
			"missing", "enforcement source (shared key)")
		return nil
	}
	mux, err := buildG2PureMux(getenv, apiKey, log)
	if err != nil {
		return fmt.Errorf("eshu-api: g2 storeless compute: %w", err)
	}
	if surfaceOn {
		srv.WithSurfaceInventoryLibrary(mux)
	}
	if vizOn {
		srv.WithVisualizationsLibrary(mux)
	}
	log.Info("g2 storeless compute lanes wired",
		"surface_inventory", surfaceOn,
		"visualizations", vizOn)
	return nil
}

func g2PureQueryProfileValid(value string) bool {
	switch strings.TrimSpace(value) {
	case "", string(g2PureQueryProfile):
		return true
	}
	return false
}

func g2PureMuxDeps(getenv func(string) string, apiKey string, log *slog.Logger) coreserve.CoreServeDeps {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		Getenv:                    func(string) string { return "" },
		APIKey:                    apiKey,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		GovernanceAudit:           nil,
		Instruments:               nil,
		Logger:                    log,
		Profile:                   g2PureQueryProfile,
	}
}

func buildG2PureMux(getenv func(string) string, apiKey string, log *slog.Logger) (http.Handler, error) {
	return coreserve.NewCoreServeMux(g2PureMuxDeps(getenv, apiKey, log))
}

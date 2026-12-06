// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// Investigation packet render boot (epic #69, issue #431,
// POST /api/v0/investigation/packet/render; census
// docs/decisions/investigation-render-census.md).
//
// Pure stateless renderer (0 PostgreSQL connections, 0 Neo4j connections,
// 0 HTTP egress, 0 poolbudget terms): when
// ESHU_API_INVESTIGATION_PACKET_RENDER_COMPUTE is OFF (default), the wave
// dispatcher never calls wireInvestigationPacketRenderLane and builds
// neither telemetry nor a handler mux. When ON, this wirer:
//
//   - Fails closed unwired when deps.APIKey is empty (missing enforcement
//     source), so leafbWaveGate rejects external callers with 401 and
//     direct terminal calls answer local 503 unconfigured without
//     allocating telemetry.
//   - Mounts ONLY POST /api/v0/investigation/packet/render on a dedicated
//     *http.ServeMux via coreserve.MountInvestigationPacketRender.
//   - Reuses or initializes the boot's shared OTEL providers via
//     deps.waveTelemetry().
//   - Preserves /api/v1/ alias rewriting when the lane handler is invoked
//     directly, while leaving trailing-slash spellings to answer core's
//     plain-text 404.

const (
	investigationRenderV1Prefix = "/api/v1/"
	investigationRenderV0Prefix = "/api/v0/"
)

type investigationPacketRenderMounter func(*http.ServeMux) error

func init() {
	registerWaveLaneWirer(api.WaveLaneInvestigationPacketRender, wireInvestigationPacketRenderLane)
}

func wireInvestigationPacketRenderLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireInvestigationPacketRenderLaneWith(deps, coreserve.MountInvestigationPacketRender)
}

func wireInvestigationPacketRenderLaneWith(deps waveLaneBootDeps, mount investigationPacketRenderMounter) (http.Handler, []string, error) {
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	mux := http.NewServeMux()
	if err := mount(mux); err != nil {
		return nil, nil, fmt.Errorf("investigation packet render mux: %w", err)
	}
	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	if owned && deps.Server != nil {
		deps.Server.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	return investigationPacketRenderHandler(wrapCoreAuthWithUnified(deps.unifiedAuth(), mux)), nil, nil
}

// investigationPacketRenderHandler wraps mux so direct /api/v1/* calls
// rewrite identically to api's v1PrefixAliasMiddleware while /api/v0/*
// calls pass straight through with zero extra allocations.
func investigationPacketRenderHandler(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, investigationRenderV1Prefix) {
			r2 := r.Clone(r.Context())
			u := *r.URL
			u.Path = investigationRenderV0Prefix + r.URL.Path[len(investigationRenderV1Prefix):]
			if strings.HasPrefix(u.RawPath, investigationRenderV1Prefix) {
				u.RawPath = investigationRenderV0Prefix + u.RawPath[len(investigationRenderV1Prefix):]
			}
			r2.URL = &u
			mux.ServeHTTP(w, r2)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// Report bundle capture and validate boot (epic #69, issues #438
// POST /api/v0/report/bundle/capture and #439
// POST /api/v0/report/bundle/validate; census
// docs/decisions/report-bundle-census.md).
//
// Pure storeless handlers (0 PostgreSQL connections, 0 Neo4j connections,
// 0 HTTP egress, 0 poolbudget terms, 0 background goroutines): when a
// lane's compute flag is OFF (default), the wave dispatcher never calls
// its wirer and builds neither telemetry nor a handler mux. When ON,
// each wirer:
//
//   - Refuses boot before touching APIKey, mounting, or telemetry when
//     ESHU_QUERY_PROFILE (trimmed) is neither "" nor "production".
//   - Fails closed unwired when deps.APIKey is empty (missing enforcement
//     source), so leafbWaveGate rejects external callers with 401 and
//     direct terminal calls answer local 503 unconfigured without
//     allocating telemetry.
//   - Mounts ONLY its single route on a dedicated *http.ServeMux via
//     coreserve.MountReportBundleCapture or
//     coreserve.MountReportBundleValidate.
//   - Reuses or initializes the boot's shared OTEL providers via
//     deps.waveTelemetry() only after the mount succeeds.
//   - Preserves /api/v1/ alias rewriting (Path and RawPath) when the lane
//     handler is invoked directly, while leaving trailing-slash spellings
//     and sibling routes to answer plain-text 404.

const (
	reportBundleV1Prefix = "/api/v1/"
	reportBundleV0Prefix = "/api/v0/"
)

type reportBundleMounter func(*http.ServeMux) error

func init() {
	registerWaveLaneWirer(api.WaveLaneReportBundleCapture, wireReportBundleCaptureLane)
	registerWaveLaneWirer(api.WaveLaneReportBundleValidate, wireReportBundleValidateLane)
}

func wireReportBundleCaptureLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireReportBundleLaneWith(deps, "report bundle capture", coreserve.MountReportBundleCapture)
}

func wireReportBundleValidateLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireReportBundleLaneWith(deps, "report bundle validate", coreserve.MountReportBundleValidate)
}

func wireReportBundleLaneWith(deps waveLaneBootDeps, label string, mount reportBundleMounter) (http.Handler, []string, error) {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if profile := deps.Getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q in eshu-api's environment; %s answers as the production profile only (unset it or set production)",
			g2PureQueryProfileEnv, profile, label)
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	mux := http.NewServeMux()
	if err := mount(mux); err != nil {
		return nil, nil, fmt.Errorf("%s mux: %w", label, err)
	}
	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	if owned && deps.Server != nil {
		deps.Server.WithMetricsAppender(tel.writeMetrics)
		tel.installGlobals()
	}
	return reportBundleV1AliasHandler(wrapCoreAuthWithUnified(deps.unifiedAuth(), mux)), nil, nil
}

// reportBundleV1AliasHandler wraps mux so direct /api/v1/* calls rewrite
// identically to api's v1PrefixAliasMiddleware while /api/v0/* calls pass
// straight through with zero extra allocations.
func reportBundleV1AliasHandler(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, reportBundleV1Prefix) {
			r2 := r.Clone(r.Context())
			u := *r.URL
			u.Path = reportBundleV0Prefix + r.URL.Path[len(reportBundleV1Prefix):]
			if strings.HasPrefix(u.RawPath, reportBundleV1Prefix) {
				u.RawPath = reportBundleV0Prefix + u.RawPath[len(reportBundleV1Prefix):]
			}
			r2.URL = &u
			mux.ServeHTTP(w, r2)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

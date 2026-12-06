// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"os"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// Answer-quality score boot (epic #69, issue #337 POST
// /api/v0/answer-quality/score; census
// docs/decisions/answer-quality-score-census.md).
//
// Pure storeless handler (0 PostgreSQL connections, 0 Neo4j connections,
// 0 HTTP egress, 0 poolbudget terms, 0 background goroutines): when
// ESHU_API_ANSWER_QUALITY_SCORE_COMPUTE is OFF (default), the wave
// dispatcher never calls its wirer and builds neither telemetry nor a
// handler mux. When ON, the wirer:
//
//   - Refuses boot before touching APIKey, mounting, or telemetry when
//     ESHU_QUERY_PROFILE (trimmed) is neither "" nor "production".
//   - Fails closed unwired when deps.APIKey is empty (missing enforcement
//     source), so leafbWaveGate rejects external callers with 401 and
//     direct terminal calls answer local 503 unconfigured without
//     allocating telemetry.
//   - Mounts ONLY POST /api/v0/answer-quality/score on a dedicated
//     *http.ServeMux via coreserve.MountAnswerQualityScore.
//   - Reuses or initializes the boot's shared OTEL providers via
//     deps.waveTelemetry() only after the mount succeeds.
//   - Preserves /api/v1/ alias rewriting (Path and RawPath) when the lane
//     handler is invoked directly, while leaving trailing-slash spellings
//     and sibling routes to answer plain-text 404.

type answerQualityScoreMounter func(*http.ServeMux) error

func init() {
	registerWaveLaneWirer(api.WaveLaneAnswerQualityScore, wireAnswerQualityScoreLane)
}

func wireAnswerQualityScoreLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireAnswerQualityScoreLaneWith(deps, coreserve.MountAnswerQualityScore)
}

func wireAnswerQualityScoreLaneWith(deps waveLaneBootDeps, mount answerQualityScoreMounter) (http.Handler, []string, error) {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if profile := deps.Getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q in eshu-api's environment; answer quality score answers as the production profile only (unset it or set production)",
			g2PureQueryProfileEnv, profile)
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	mux := http.NewServeMux()
	if err := mount(mux); err != nil {
		return nil, nil, fmt.Errorf("answer quality score mux: %w", err)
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

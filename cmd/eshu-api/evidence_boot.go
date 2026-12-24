// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"weak"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/evidenceread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
)

// Wave 2B evidence compute boot wirers (epic #69):
//   - GET /api/v0/evidence/admission-decisions (#221) — PG-only via evidenceReaderFor(deps)
//   - GET /api/v0/evidence/bundle (#222) — dual-store via b.statusReader + b.statusGraph
//   - GET /api/v0/evidence/relationships/{resolved_id} (#223) — PG-only via evidenceReaderFor(deps)
//   - POST /api/v0/evidence/citations (#409) — PG-only via evidenceReaderFor(deps)
//
// Each mux is weak-memoized per *boot so enabling multiple evidence lanes
// builds at most one PG-only coreserve mux over the single shared evidenceread
// pool and at most one bundle mux over statusReader + statusGraph. Neither
// wirer ever returns a mux with a nil DB (closing #221's boxed-nil panic and
// #223/#409's 501) or a nil Graph on #222 (closing silent repository_count=0
// degradation).

const evidenceQueryProfile = coreserve.QueryProfile("production")

func init() {
	registerWaveLaneWirer(api.WaveLaneEvidenceAdmissionDecisions, wireEvidencePGCompute)
	registerWaveLaneWirer(api.WaveLaneEvidenceBundle, wireEvidenceBundleCompute)
	registerWaveLaneWirer(api.WaveLaneEvidenceRelationships, wireEvidencePGCompute)
	registerWaveLaneWirer(api.WaveLaneEvidenceCitations, wireEvidencePGCompute)
}

type evidenceMuxRuntime struct {
	newMux func(coreserve.CoreServeDeps) (http.Handler, error)

	pgMu      sync.Mutex
	pgBuilt   bool
	pgHandler http.Handler
	pgMissing []string
	pgErr     error

	bundleMu      sync.Mutex
	bundleBuilt   bool
	bundleHandler http.Handler
	bundleMissing []string
	bundleErr     error
}

var (
	evidenceMuxCacheMu sync.Mutex
	evidenceMuxCache   = map[weak.Pointer[boot]]*evidenceMuxRuntime{}
)

func newEvidenceMuxRuntime() *evidenceMuxRuntime {
	return &evidenceMuxRuntime{newMux: coreserve.NewCoreServeMux}
}

func evidenceMuxRuntimeFor(b *boot) *evidenceMuxRuntime {
	if b == nil {
		return newEvidenceMuxRuntime()
	}
	wp := weak.Make(b)
	evidenceMuxCacheMu.Lock()
	defer evidenceMuxCacheMu.Unlock()
	if rt, ok := evidenceMuxCache[wp]; ok {
		return rt
	}
	rt := newEvidenceMuxRuntime()
	evidenceMuxCache[wp] = rt
	runtime.AddCleanup(b, func(key weak.Pointer[boot]) {
		evidenceMuxCacheMu.Lock()
		delete(evidenceMuxCache, key)
		evidenceMuxCacheMu.Unlock()
	}, wp)
	return rt
}

// wireEvidencePGCompute wires #221 (admission-decisions), #223 (relationships),
// and #409 (citations) onto one per-boot coreserve mux backed by the shared
// evidenceread pool.
func wireEvidencePGCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return evidenceMuxRuntimeFor(deps.Boot).resolvePG(deps)
}

// wireEvidenceBundleCompute wires #222 (GET /api/v0/evidence/bundle) onto one
// per-boot dual-store coreserve mux backed by statusReader and statusGraph.
func wireEvidenceBundleCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return evidenceMuxRuntimeFor(deps.Boot).resolveBundle(deps)
}

func (rt *evidenceMuxRuntime) resolvePG(deps waveLaneBootDeps) (http.Handler, []string, error) {
	rt.pgMu.Lock()
	defer rt.pgMu.Unlock()
	if !rt.pgBuilt {
		rt.pgBuilt = true
		rt.pgHandler, rt.pgMissing, rt.pgErr = buildEvidencePGHandler(deps, rt.newMux)
	}
	return rt.pgHandler, slices.Clone(rt.pgMissing), rt.pgErr
}

func (rt *evidenceMuxRuntime) resolveBundle(deps waveLaneBootDeps) (http.Handler, []string, error) {
	rt.bundleMu.Lock()
	defer rt.bundleMu.Unlock()
	if !rt.bundleBuilt {
		rt.bundleBuilt = true
		rt.bundleHandler, rt.bundleMissing, rt.bundleErr = buildEvidenceBundleHandler(deps, rt.newMux)
	}
	return rt.bundleHandler, slices.Clone(rt.bundleMissing), rt.bundleErr
}

func normalizeEvidenceDeps(deps waveLaneBootDeps) (waveLaneBootDeps, func(string) string, *slog.Logger) {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	return deps, deps.Getenv, deps.Log
}

func buildEvidencePGHandler(deps waveLaneBootDeps, newMux func(coreserve.CoreServeDeps) (http.Handler, error)) (http.Handler, []string, error) {
	deps, getenv, log := normalizeEvidenceDeps(deps)
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	if !envPresent(getenv, evidenceread.DSNEnv) {
		return nil, []string{"reader pool (" + evidenceread.DSNEnv + ")"}, nil
	}
	if profile := getenv(contentQueryProfileEnv); !contentQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q in eshu-api's environment; the evidence lane answers as the %s profile only (unset it or set %s)",
			contentQueryProfileEnv, strings.TrimSpace(profile), evidenceQueryProfile, evidenceQueryProfile)
	}
	reader, missing, err := evidenceReaderFor(deps)
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		return nil, missing, nil
	}
	if reader == nil || reader.DB == nil {
		return nil, []string{"evidence reader (source returned none)"}, nil
	}
	mux, err := newUnifiedMuxBuilder(deps.unifiedAuth(), newMux)(coreserve.CoreServeDeps{
		DB:                        reader.DB,
		Graph:                     nil,
		GraphDriven:               false,
		Profile:                   evidenceQueryProfile,
		Getenv:                    func(string) string { return "" },
		APIKey:                    deps.APIKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: deps.APIKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, deps.APIKey != ""),
		GovernanceAudit:           nil,
		Instruments:               reader.Instruments,
		Logger:                    log,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("evidence library mux: %w", err)
	}
	return mux, nil, nil
}

func buildEvidenceBundleHandler(deps waveLaneBootDeps, newMux func(coreserve.CoreServeDeps) (http.Handler, error)) (http.Handler, []string, error) {
	deps, getenv, log := normalizeEvidenceDeps(deps)
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	if !envPresent(getenv, statusread.DSNEnv) && !envPresent(getenv, graphread.EnvURI) {
		return nil, []string{
			"reader pool (" + statusread.DSNEnv + ")",
			"graph read (" + graphread.EnvURI + ")",
		}, nil
	}
	if profile := getenv(contentQueryProfileEnv); !contentQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q in eshu-api's environment; the evidence bundle lane answers as the %s profile only (unset it or set %s)",
			contentQueryProfileEnv, strings.TrimSpace(profile), evidenceQueryProfile, evidenceQueryProfile)
	}
	var readerSrc statusReaderSource
	if deps.Boot != nil && deps.Boot.statusReader != nil {
		readerSrc = deps.Boot.statusReader.source
	}
	var reader *statusReader
	var readerMissing []string
	var err error
	if envPresent(getenv, statusread.DSNEnv) {
		reader, readerMissing, err = statusLaneReader(readerSrc)
		if err != nil {
			return nil, nil, err
		}
	} else {
		readerMissing = []string{"reader pool (" + statusread.DSNEnv + ")"}
	}
	var graphSrc statusGraphSource
	if deps.Boot != nil && deps.Boot.statusGraph != nil {
		graphSrc = deps.Boot.statusGraph.source
	}
	var graph coreserve.GraphQuery
	var graphMissing []string
	if envPresent(getenv, graphread.EnvURI) {
		graph, graphMissing, err = statusLaneGraph(graphSrc)
		if err != nil {
			return nil, nil, err
		}
	} else {
		graphMissing = []string{"graph read (" + graphread.EnvURI + ")"}
	}
	if len(readerMissing) > 0 || len(graphMissing) > 0 {
		missing := make([]string, 0, len(readerMissing)+len(graphMissing))
		missing = append(missing, readerMissing...)
		missing = append(missing, graphMissing...)
		return nil, missing, nil
	}
	mux, err := newUnifiedMuxBuilder(deps.unifiedAuth(), newMux)(coreserve.CoreServeDeps{
		DB:                        reader.DB,
		Graph:                     graph,
		GraphBackend:              coreserve.GraphBackendNeo4j,
		GraphDriven:               false,
		Profile:                   evidenceQueryProfile,
		Getenv:                    statusGateGetenv(getenv),
		APIKey:                    deps.APIKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: deps.APIKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(getenv, deps.APIKey != ""),
		GovernanceAudit:           nil,
		Instruments:               reader.Instruments,
		Logger:                    log,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("evidence bundle library mux: %w", err)
	}
	return mux, nil, nil
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"weak"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Workloads boot (epic #69 Wave 2G, issues #314 GET /api/v0/workloads/{workload_id}/context,
// #315 GET /api/v0/workloads/{workload_id}/story; census docs/decisions/workloads-census.md):
//
// Reuses the shared graphread QueryRunner and the
// lazily initialized cohesive read pool (b.servicesReader.source(), +0 tables,
// +0 columns, +0 functions, +0 poolbudget terms). Both lanes fail closed unwired
// (local 503, zero core calls) unless ALL of deps.APIKey != "", graphReady, and
// dbReady hold so neither the nil-Graph panic in lookupWorkloadRows nor the silent
// nil-DB 200 degradation in EnrichServiceQueryContextWithOptions is reachable.

const (
	workloadsQueryProfile = localquery.QueryProfile("production")
	workloadsGraphBackend = localquery.GraphBackendNeo4j
	workloadsV1Prefix     = "/api/v1/"
	workloadsV0Prefix     = "/api/v0/"
)

func init() {
	registerWaveLaneWirer(api.WaveLaneWorkloadsContext, wireWorkloadsContextWaveLane)
	registerWaveLaneWirer(api.WaveLaneWorkloadsStory, wireWorkloadsStoryWaveLane)
}

type workloadsMuxBuilder func(getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error)

type workloadsLaneRuntime struct {
	buildMux workloadsMuxBuilder

	mu  sync.Mutex
	mux http.Handler
}

var (
	workloadsBootMu    sync.Mutex
	workloadsBootCache = map[weak.Pointer[boot]]*workloadsLaneRuntime{}
)

func workloadsRuntimeFor(deps waveLaneBootDeps) *workloadsLaneRuntime {
	builder := buildWorkloadsMuxForLane
	if unified := deps.unifiedAuth(); unified != nil {
		builder = func(getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
			return buildWorkloadsMuxForLaneWithUnified(unified, getenv, apiKey, db, graph, instruments, log, lane)
		}
	}
	if deps.Boot == nil {
		return &workloadsLaneRuntime{buildMux: builder}
	}
	wp := weak.Make(deps.Boot)
	workloadsBootMu.Lock()
	defer workloadsBootMu.Unlock()
	if rt, ok := workloadsBootCache[wp]; ok {
		return rt
	}
	rt := &workloadsLaneRuntime{buildMux: builder}
	workloadsBootCache[wp] = rt
	runtime.AddCleanup(deps.Boot, func(key weak.Pointer[boot]) {
		workloadsBootMu.Lock()
		delete(workloadsBootCache, key)
		workloadsBootMu.Unlock()
	}, wp)
	return rt
}

func wireWorkloadsContextWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireWorkloadsWaveLane(api.WaveLaneWorkloadsContext, deps)
}

func wireWorkloadsStoryWaveLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireWorkloadsWaveLane(api.WaveLaneWorkloadsStory, deps)
}

func wireWorkloadsWaveLane(lane api.WaveComputeLane, deps waveLaneBootDeps) (http.Handler, []string, error) {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if !envPresent(deps.Getenv, graphread.EnvURI) && !envPresent(deps.Getenv, pgpools.ReadDSNEnv) {
		return nil, []string{
			"graph read (" + graphread.EnvURI + ")",
			"reader pool (" + pgpools.ReadDSNEnv + ")",
		}, nil
	}
	if profile := deps.Getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q is unsupported; leave blank or set %q",
			g2PureQueryProfileEnv, strings.TrimSpace(profile), workloadsQueryProfile)
	}
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}

	var missing []string
	var query localquery.GraphQuery
	if envPresent(deps.Getenv, graphread.EnvURI) {
		_, enabled, err := deps.Graph.load()
		if err != nil {
			return nil, nil, err
		}
		if enabled {
			opened, err := deps.Graph.open()
			if err != nil {
				return nil, nil, err
			}
			if opened != nil {
				query = opened.QueryRunner()
			}
		}
	}
	if query == nil {
		missing = append(missing, "graph read ("+graphread.EnvURI+")")
	}

	var src servicesReaderSource
	if deps.Boot != nil && deps.Boot.servicesReader != nil {
		src = deps.Boot.servicesReader.source
	}
	var reader *servicesReader
	var readerMissing []string
	if envPresent(deps.Getenv, pgpools.ReadDSNEnv) || src == nil {
		var err error
		reader, readerMissing, err = servicesLaneReader(src)
		if err != nil {
			return nil, nil, err
		}
	} else {
		readerMissing = []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}
	}
	missing = append(missing, readerMissing...)
	if len(missing) > 0 || query == nil || reader == nil || reader.DB == nil {
		if len(missing) == 0 {
			missing = append(missing, "workloads store dependencies")
		}
		return nil, missing, nil
	}

	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	if owned {
		if deps.Server != nil {
			deps.Server.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	instruments := reader.Instruments
	if instruments == nil && tel != nil {
		instruments = tel.instruments
	}

	rt := workloadsRuntimeFor(deps)
	mux, err := rt.resolveMux(deps.Getenv, deps.APIKey, reader.DB, query, instruments, log, string(lane))
	if err != nil {
		return nil, nil, err
	}
	return mux, nil, nil
}

func (rt *workloadsLaneRuntime) resolveMux(getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.mux != nil {
		return rt.mux, nil
	}
	mux, err := rt.buildMux(getenv, apiKey, db, graph, instruments, log, lane)
	if err != nil {
		return nil, err
	}
	wrapped := wrapWorkloadsV1Alias(mux)
	rt.mux = wrapped
	return wrapped, nil
}

func buildWorkloadsMuxForLane(getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	return buildWorkloadsMuxForLaneWithUnified(nil, getenv, apiKey, db, graph, instruments, log, lane)
}

func buildWorkloadsMuxForLaneWithUnified(unified *unifiedAuthBoot, getenv func(string) string, apiKey string, db *sql.DB, graph localquery.GraphQuery, instruments *localtelemetry.Instruments, log *slog.Logger, lane string) (http.Handler, error) {
	if db == nil || graph == nil {
		return nil, fmt.Errorf("eshu-api: %s: workloads library mux needs both the graph source and the reader pool", lane)
	}
	mux, err := newCoreServeMuxWithUnified(unified, localquery.CoreServeDeps{
		DB:                        db,
		Graph:                     graph,
		Getenv:                    servicesGateGetenv(),
		APIKey:                    apiKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: apiKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, apiKey != ""),
		GovernanceAudit:           nil,
		Instruments:               instruments,
		Logger:                    log,
		Profile:                   workloadsQueryProfile,
		GraphBackend:              workloadsGraphBackend,
		GraphDriven:               false,
	})
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s: workloads library mux: %w", lane, err)
	}
	return mux, nil
}

func wrapWorkloadsV1Alias(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, workloadsV1Prefix) {
			r2 := r.Clone(r.Context())
			u := *r.URL
			u.Path = workloadsV0Prefix + r.URL.Path[len(workloadsV1Prefix):]
			if strings.HasPrefix(u.RawPath, workloadsV1Prefix) {
				u.RawPath = workloadsV0Prefix + u.RawPath[len(workloadsV1Prefix):]
			}
			r2.URL = &u
			next.ServeHTTP(w, r2)
			return
		}
		next.ServeHTTP(w, r)
	})
}

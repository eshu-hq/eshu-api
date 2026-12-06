// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"weak"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Relationships boot (epic #69, issues #433 POST /api/v0/relationships/catalog
// and #434 POST /api/v0/relationships/edges; census
// docs/decisions/relationships-census.md).
//
// Strictly Neo4j-only (0 PostgreSQL connections, 0 poolbudget delta): when both
// ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE and ESHU_API_RELATIONSHIPS_EDGES_COMPUTE
// are OFF (default), the wave dispatcher never calls either wirer and touches
// neither graph config nor telemetry. When either flag is ON, this wirer:
//
//   - Validates ESHU_QUERY_PROFILE (blank or "production" only).
//   - Fails closed unwired when deps.APIKey is empty (zero graph opens; D4 gate
//     rejects external callers with 401) or when deps.Graph is absent/unconfigured
//     (local 503 unconfigured, zero core calls).
//   - Reuses the boot's shared memoized graphReadRuntime (deps.Graph), deriving
//     opened.QueryRunner().WithCoreCallerDeadline() over the shared Bolt driver
//     pool, slots semaphore, AccessModeRead, and write-token scanner.
//   - Builds one shared coreserve.NewCoreServeMux per *boot with DB: nil and
//     GraphDriven: false (mandatory: prevents InfraHandler's uncancelled 5-minute
//     fulltext.Readiness.Watch goroutine), ScopedTokenResolver: nil (foreign
//     bearer tokens and session cookies relay explicitly via d4ReadGate), and
//     GovernanceAudit: nil.
//   - Wraps /api/v1/ -> /api/v0/ path rewrite for direct lane-handler calls.

const (
	relationshipsQueryProfile = coreserve.QueryProfile("production")
	relationshipsGraphBackend = coreserve.GraphBackendNeo4j
	relationshipsV1Prefix     = "/api/v1/"
	relationshipsV0Prefix     = "/api/v0/"
)

var (
	relationshipsBootMu    sync.Mutex
	relationshipsBootCache = map[weak.Pointer[boot]]http.Handler{}
)

func init() {
	registerWaveLaneWirer(api.WaveLaneRelationshipsCatalog, wireRelationshipsCatalogCompute)
	registerWaveLaneWirer(api.WaveLaneRelationshipsEdges, wireRelationshipsEdgesCompute)
}

func wireRelationshipsCatalogCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireRelationshipsCompute(deps)
}

func wireRelationshipsEdgesCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return wireRelationshipsCompute(deps)
}

func wireRelationshipsCompute(deps waveLaneBootDeps) (http.Handler, []string, error) {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if profile := deps.Getenv(g2PureQueryProfileEnv); !g2PureQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q is unsupported; leave blank or set %q",
			g2PureQueryProfileEnv, strings.TrimSpace(profile), relationshipsQueryProfile)
	}
	if deps.APIKey == "" {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	if deps.Graph == nil {
		return nil, []string{graphread.EnvURI}, nil
	}
	_, enabled, err := deps.Graph.load()
	if err != nil {
		return nil, nil, err
	}
	if !enabled {
		return nil, []string{graphread.EnvURI}, nil
	}
	if h := cachedRelationshipsHandler(deps.Boot); h != nil {
		return h, nil, nil
	}
	opened, err := deps.Graph.open()
	if err != nil {
		return nil, nil, err
	}
	var runner *graphread.QueryRunner
	if opened != nil {
		runner = opened.QueryRunner().WithCoreCallerDeadline()
	}
	if runner == nil {
		return nil, []string{graphread.EnvURI}, nil
	}
	tel, owned, err := deps.waveTelemetry()
	if err != nil {
		return nil, nil, err
	}
	log := deps.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     runner,
		GraphBackend:              relationshipsGraphBackend,
		GraphDriven:               false,
		Getenv:                    func(string) string { return "" },
		APIKey:                    deps.APIKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: deps.APIKey != "",
		Governance:                coreserve.GovernanceStatusConfigFromEnv(deps.Getenv, deps.APIKey != ""),
		GovernanceAudit:           nil,
		Instruments:               tel.instruments,
		Logger:                    log,
		Profile:                   relationshipsQueryProfile,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("relationships library mux: %w", err)
	}
	if owned {
		if deps.Server != nil {
			deps.Server.WithMetricsAppender(tel.writeMetrics)
		}
		tel.installGlobals()
	}
	h := relationshipsV1RewriteHandler(mux)
	cacheRelationshipsHandler(deps.Boot, h)
	return h, nil, nil
}

func cachedRelationshipsHandler(b *boot) http.Handler {
	if b == nil {
		return nil
	}
	wp := weak.Make(b)
	relationshipsBootMu.Lock()
	defer relationshipsBootMu.Unlock()
	return relationshipsBootCache[wp]
}

func cacheRelationshipsHandler(b *boot, h http.Handler) {
	if b == nil || h == nil {
		return
	}
	wp := weak.Make(b)
	relationshipsBootMu.Lock()
	if _, exists := relationshipsBootCache[wp]; !exists {
		relationshipsBootCache[wp] = h
		runtime.AddCleanup(b, func(key weak.Pointer[boot]) {
			relationshipsBootMu.Lock()
			delete(relationshipsBootCache, key)
			relationshipsBootMu.Unlock()
		}, wp)
	}
	relationshipsBootMu.Unlock()
}

type relationshipsV1Handler struct {
	mux http.Handler
}

func (h *relationshipsV1Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, relationshipsV1Prefix) {
		r2 := r.Clone(r.Context())
		u := *r.URL
		u.Path = relationshipsV0Prefix + r.URL.Path[len(relationshipsV1Prefix):]
		if strings.HasPrefix(u.RawPath, relationshipsV1Prefix) {
			u.RawPath = relationshipsV0Prefix + u.RawPath[len(relationshipsV1Prefix):]
		}
		r2.URL = &u
		h.mux.ServeHTTP(w, r2)
		return
	}
	h.mux.ServeHTTP(w, r)
}

// relationshipsV1RewriteHandler wraps mux in a pointer struct so direct
// /api/v1/* calls rewrite identically to api's v1PrefixAliasMiddleware while
// /api/v0/* calls pass straight through and handlers remain comparable by
// pointer identity.
func relationshipsV1RewriteHandler(mux http.Handler) http.Handler {
	return &relationshipsV1Handler{mux: mux}
}

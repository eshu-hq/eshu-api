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

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

// Rule-packs compute boot wirer (#13811):
//   - GET  /api/v0/rule-packs         — Postgres read-only via evidenceReaderFor(deps)
//   - GET  /api/v0/rule-packs/{name}  — Postgres read-only via evidenceReaderFor(deps)
//   - POST /api/v0/rule-packs/diff    — Postgres read-only repeatable-read snapshot
//
// Shares ONE lazily-built PG-only localquery.NewCoreServeMux per *boot across
// all three lanes over the cohesive read pool (zero additional PG pools, zero
// Neo4j writes, fail-closed 503 when ESHU_API_READ_DSN is unset).

const rulePacksQueryProfile = localquery.QueryProfile("production")

func init() {
	registerWaveLaneWirer(api.WaveLaneRulePacksList, wireRulePacksLane)
	registerWaveLaneWirer(api.WaveLaneRulePacksDetail, wireRulePacksLane)
	registerWaveLaneWirer(api.WaveLaneRulePacksDiff, wireRulePacksLane)
}

type rulePacksMuxRuntime struct {
	newMux func(localquery.CoreServeDeps) (http.Handler, error)

	mu      sync.Mutex
	built   bool
	handler http.Handler
	missing []string
	err     error
}

var (
	rulePacksMuxCacheMu sync.Mutex
	rulePacksMuxCache   = map[weak.Pointer[boot]]*rulePacksMuxRuntime{}
)

func newRulePacksMuxRuntime() *rulePacksMuxRuntime {
	return &rulePacksMuxRuntime{newMux: localquery.NewCoreServeMux}
}

func rulePacksMuxRuntimeFor(b *boot) *rulePacksMuxRuntime {
	if b == nil {
		return newRulePacksMuxRuntime()
	}
	wp := weak.Make(b)
	rulePacksMuxCacheMu.Lock()
	defer rulePacksMuxCacheMu.Unlock()
	if rt, ok := rulePacksMuxCache[wp]; ok {
		return rt
	}
	rt := newRulePacksMuxRuntime()
	rulePacksMuxCache[wp] = rt
	runtime.AddCleanup(b, func(key weak.Pointer[boot]) {
		rulePacksMuxCacheMu.Lock()
		delete(rulePacksMuxCache, key)
		rulePacksMuxCacheMu.Unlock()
	}, wp)
	return rt
}

func wireRulePacksLane(deps waveLaneBootDeps) (http.Handler, []string, error) {
	return rulePacksMuxRuntimeFor(deps.Boot).resolve(deps)
}

func (rt *rulePacksMuxRuntime) resolve(deps waveLaneBootDeps) (http.Handler, []string, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.built {
		rt.built = true
		rt.handler, rt.missing, rt.err = buildRulePacksHandler(deps, rt.newMux)
	}
	return rt.handler, slices.Clone(rt.missing), rt.err
}

func buildRulePacksHandler(
	deps waveLaneBootDeps,
	newMux func(localquery.CoreServeDeps) (http.Handler, error),
) (http.Handler, []string, error) {
	if deps.Getenv == nil {
		deps.Getenv = os.Getenv
	}
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	getenv, log := deps.Getenv, deps.Log
	if !laneEnforcementConfigured(deps.unifiedAuth(), deps.APIKey) {
		return nil, []string{"enforcement source (shared key)"}, nil
	}
	if !envPresent(getenv, pgpools.ReadDSNEnv) {
		return nil, []string{"reader pool (" + pgpools.ReadDSNEnv + ")"}, nil
	}
	if profile := getenv(contentQueryProfileEnv); !contentQueryProfileValid(profile) {
		return nil, nil, fmt.Errorf("%s=%q in eshu-api's environment; the rule-packs lane answers as the %s profile only (unset it or set %s)",
			contentQueryProfileEnv, strings.TrimSpace(profile), rulePacksQueryProfile, rulePacksQueryProfile)
	}
	reader, missing, err := evidenceReaderFor(deps)
	if err != nil {
		return nil, nil, err
	}
	if len(missing) > 0 {
		return nil, missing, nil
	}
	if reader == nil || reader.DB == nil {
		return nil, []string{"rule-packs reader (source returned none)"}, nil
	}
	mux, err := newUnifiedMuxBuilder(deps.unifiedAuth(), newMux)(localquery.CoreServeDeps{
		DB:                        reader.DB,
		Graph:                     nil,
		GraphDriven:               false,
		Profile:                   rulePacksQueryProfile,
		Getenv:                    func(string) string { return "" },
		APIKey:                    deps.APIKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: deps.APIKey != "",
		Governance:                localquery.GovernanceStatusConfigFromEnv(getenv, deps.APIKey != ""),
		GovernanceAudit:           nil,
		Instruments:               reader.Instruments,
		Logger:                    log,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("rule-packs library mux: %w", err)
	}
	return factSchemaVersionsHandler(mux), nil, nil
}

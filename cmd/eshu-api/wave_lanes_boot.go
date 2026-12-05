// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// waveLaneBootDeps is what a Wave 2 leaf wirer receives at boot.
// Raw *boot access is intentionally withheld so every Wave 2 primary
// pool opens and registers its drain closer atomically through
// openPrimaryPool (enforcing the cumulative primary-line budget across
// all 14 prior pools plus every previously opened Wave 2 pool), every
// non-primary closer registers through registerNonPrimaryCloser, and
// shared per-boot lane state lives in sharedState.
type waveLaneBootDeps struct {
	state          *boot
	Server         *api.Server
	Getenv         func(string) string
	APIKey         string
	Graph          *graphReadRuntime
	SupplyChains   *supplyChainChainSource
	Log            *slog.Logger
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)
}

func newWaveLaneBootDeps(
	b *boot,
	srv *api.Server,
	getenv func(string) string,
	apiKey string,
	graph *graphReadRuntime,
	supplyChains *supplyChainChainSource,
	log *slog.Logger,
) waveLaneBootDeps {
	return waveLaneBootDeps{
		state:        b,
		Server:       srv,
		Getenv:       getenv,
		APIKey:       apiKey,
		Graph:        graph,
		SupplyChains: supplyChains,
		Log:          log,
	}
}

func contentReaderPerReplicaConns(b *boot) int {
	if b == nil || b.contentReader == nil || b.contentReader.db == nil {
		return 0
	}
	return b.contentReader.db.Stats().MaxOpenConnections
}

// openPrimaryPool validates that adding (name, conns) on top of every
// primary-line pool opened before Wave 2 and every previously opened
// Wave 2 primary-line pool stays within poolbudget.PrimaryPerReplicaShare()
// before calling openFn, then atomically records the budget term and
// registers the drain closer on the boot state. Nil state, non-positive
// conns, empty name, nil openFn, or nil returned closer fail closed.
func (d waveLaneBootDeps) openPrimaryPool(
	name string,
	conns int,
	openFn func() (func(context.Context), error),
) (int, error) {
	if d.state == nil {
		return 0, errors.New("wave primary-line pool open requires non-nil boot state")
	}
	if strings.TrimSpace(name) == "" {
		return 0, errors.New("wave primary-line pool name must not be empty")
	}
	if conns <= 0 {
		return 0, fmt.Errorf("wave primary-line pool %q requires positive conns, got %d", name, conns)
	}
	if openFn == nil {
		return 0, fmt.Errorf("wave primary-line pool %q requires non-nil opener", name)
	}
	total, err := validatePrimaryLineTerms(wavePrimaryLineTerms(d.state, primaryLineTerm{name: name, conns: conns}))
	if err != nil {
		return 0, err
	}
	closeFn, err := openFn()
	if err != nil {
		return 0, err
	}
	if closeFn == nil {
		return 0, fmt.Errorf("wave primary-line pool %q opener returned nil closer", name)
	}
	d.state.wavePrimaryPools = append(d.state.wavePrimaryPools, primaryLineTerm{name: name, conns: conns})
	d.state.opened(name, closeFn)
	return total, nil
}

// registerNonPrimaryCloser registers a drain closer for a non-primary
// resource (for example a shared telemetry provider or HTTP transport)
// and accounts for it in waveNonPrimaryClosers.
func (d waveLaneBootDeps) registerNonPrimaryCloser(name string, closeFn func(context.Context)) error {
	if d.state == nil {
		return errors.New("wave closer registration requires non-nil boot state")
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("wave closer name must not be empty")
	}
	if closeFn == nil {
		return fmt.Errorf("wave closer %q requires non-nil close function", name)
	}
	d.state.waveNonPrimaryClosers++
	d.state.opened(name, closeFn)
	return nil
}

// sharedState returns the per-boot value memoized under key, calling
// initFn once on first access. Nil state, empty key, or nil initFn
// fail closed.
func (d waveLaneBootDeps) sharedState(key string, initFn func() (any, error)) (any, error) {
	if d.state == nil {
		return nil, errors.New("wave shared state requires non-nil boot state")
	}
	if strings.TrimSpace(key) == "" {
		return nil, errors.New("wave shared state key must not be empty")
	}
	if d.state.waveShared != nil {
		if existing, ok := d.state.waveShared[key]; ok {
			return existing, nil
		}
	}
	if initFn == nil {
		return nil, fmt.Errorf("wave shared state %q requires non-nil initializer", key)
	}
	val, err := initFn()
	if err != nil {
		return nil, err
	}
	if d.state.waveShared == nil {
		d.state.waveShared = make(map[string]any)
	}
	d.state.waveShared[key] = val
	return val, nil
}

func validateWavePrimaryLine(b *boot) error {
	if b == nil || len(b.wavePrimaryPools) == 0 {
		return nil
	}
	_, err := validatePrimaryLineTerms(wavePrimaryLineTerms(b))
	return err
}

func validatePrimaryLineTerms(terms []primaryLineTerm) (int, error) {
	total := 0
	parts := make([]string, 0, len(terms))
	for _, term := range terms {
		total = poolbudget.SaturatingAdd(total, term.conns)
		parts = append(parts, fmt.Sprintf("%s %d", term.name, term.conns))
	}
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return 0, fmt.Errorf("primary-line pool budget (%s per replica, share %d): %w",
			strings.Join(parts, " + "), poolbudget.PrimaryPerReplicaShare(), err)
	}
	return poolbudget.PrimaryLine(total).Total(), nil
}

func wavePrimaryLineTerms(b *boot, extra ...primaryLineTerm) []primaryLineTerm {
	var authConns, writers, deltaConns int
	if b != nil {
		authConns = authPerReplicaConns(b.authPools)
		if b.adminMutation != nil {
			writers = b.adminMutation.perReplicaConns
		}
		deltaConns = b.deltaUnionPerReplicaConns
	}
	terms := []primaryLineTerm{
		{"auth", authConns},
		{"adminwrite", writers},
		{"delta-union reader", deltaConns},
		{"collector-failure reader", collectorReaderPerReplicaConns(b)},
		{"supply-chain reader", supplyChainReaderPerReplicaConns(b)},
		{"supply-chain suppression writer", supplyChainSuppressionWriterPerReplicaConns(b)},
		{"code-flow reader", codeFlowReaderPerReplicaConns(b)},
		{"code-content reader", codeContentReaderPerReplicaConns(b)},
		{"status reader", statusReaderPerReplicaConns(b)},
		{"impact reader", impactReaderPerReplicaConns(b)},
		{"repositories reader", repositoriesReaderPerReplicaConns(b)},
		{"findings reader", findingsReaderPerReplicaConns(b)},
		{"package registry reader", packageRegistryReaderPerReplicaConns(b)},
		{"content reader", contentReaderPerReplicaConns(b)},
	}
	if b != nil {
		terms = append(terms, b.wavePrimaryPools...)
	}
	return append(terms, extra...)
}

// waveTelemetry returns the telemetry provider already installed by an
// earlier lane or an earlier Wave 2 leaf, or builds one once, records
// its shutdown closer on d.state, and caches it on d.state.waveTelemetry.
func (d waveLaneBootDeps) waveTelemetry() (*telemetry, bool, error) {
	if d.state == nil {
		return nil, false, errors.New("wave telemetry requires non-nil boot state")
	}
	if tel := existingWaveTelemetry(d.state); tel != nil {
		return tel, false, nil
	}
	builder := d.buildTelemetry
	if builder == nil {
		builder = telemetryBuilder
	}
	tel, err := builder(d.Getenv, d.Log)
	if err != nil {
		return nil, false, fmt.Errorf("otel providers: %w", err)
	}
	d.state.waveTelemetry = tel
	d.state.waveNonPrimaryClosers++
	d.state.opened(otelProvidersCloser, tel.shutdown)
	return tel, true, nil
}

func existingWaveTelemetry(b *boot) *telemetry {
	if b == nil {
		return nil
	}
	switch {
	case b.libraryAuth != nil && b.libraryAuth.telemetry != nil:
		return b.libraryAuth.telemetry
	case b.adminMutation != nil && b.adminMutation.tel != nil:
		return b.adminMutation.tel
	case b.collectorFailureReader != nil && b.collectorFailureReader.tel != nil:
		return b.collectorFailureReader.tel
	case b.supplyChainReader != nil && b.supplyChainReader.tel != nil:
		return b.supplyChainReader.tel
	case b.supplyChainSuppressionWriter != nil && b.supplyChainSuppressionWriter.tel != nil:
		return b.supplyChainSuppressionWriter.tel
	case b.codeFlowReader != nil && b.codeFlowReader.tel != nil:
		return b.codeFlowReader.tel
	case b.codeStores != nil && b.codeStores.tel != nil:
		return b.codeStores.tel
	case b.statusReader != nil && b.statusReader.tel != nil:
		return b.statusReader.tel
	case b.impactReader != nil && b.impactReader.tel != nil:
		return b.impactReader.tel
	case b.repositoriesReader != nil && b.repositoriesReader.tel != nil:
		return b.repositoriesReader.tel
	case b.findingsReader != nil && b.findingsReader.tel != nil:
		return b.findingsReader.tel
	case b.packageRegistryReader != nil && b.packageRegistryReader.tel != nil:
		return b.packageRegistryReader.tel
	case b.contentReader != nil && b.contentReader.tel != nil:
		return b.contentReader.tel
	case b.waveTelemetry != nil:
		return b.waveTelemetry
	default:
		return nil
	}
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
//   - ON with a wirer error, an unaccounted pool closer on boot state,
//     or a cumulative primary-line budget overflow: refuses the boot and
//     unwinds prior pools.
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
	if err := validateWavePrimaryLine(deps.state); err != nil {
		return fmt.Errorf("eshu-api: wave compute post-wiring budget check: %w", err)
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
		var poolsBefore, primaryBefore, nonPrimaryBefore int
		if deps.state != nil {
			poolsBefore = len(deps.state.pools)
			primaryBefore = len(deps.state.wavePrimaryPools)
			nonPrimaryBefore = deps.state.waveNonPrimaryClosers
		}
		var err error
		handler, missing, err = wirer(deps)
		if err != nil {
			return fmt.Errorf("eshu-api: wave compute %s (%s): %w", lane, flag, err)
		}
		if deps.state != nil {
			openedPools := len(deps.state.pools) - poolsBefore
			accountedPools := (len(deps.state.wavePrimaryPools) - primaryBefore) +
				(deps.state.waveNonPrimaryClosers - nonPrimaryBefore)
			if openedPools != accountedPools {
				return fmt.Errorf(
					"eshu-api: wave compute %s (%s): registered %d pool closer(s) without primary-line budget accounting (accounted %d)",
					lane, flag, openedPools, accountedPools,
				)
			}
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

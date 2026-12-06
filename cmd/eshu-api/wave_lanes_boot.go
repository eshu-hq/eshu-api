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
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// waveLaneBootDeps is what a Wave 2 leaf wirer receives at boot.
// Getenv and Log default to the boot getenv and logger; Boot, Server,
// APIKey, Graph, and SupplyChains let independent Wave 2 leaves open
// or reuse shared pools and register drain closers without editing
// cmd/eshu-api/boot.go. Any Wave 2 leaf opening a primary-line pool
// MUST reserve its ceiling through reservePrimaryLinePool before
// opening the pool (enforcing the cumulative primary-line budget across
// all 17 prior pools plus every previously reserved Wave 2 pool) and
// obtain its telemetry provider through waveTelemetry.
type waveLaneBootDeps struct {
	Boot           *boot
	Server         *api.Server
	Getenv         func(string) string
	APIKey         string
	Graph          *graphReadRuntime
	SupplyChains   *supplyChainChainSource
	Log            *slog.Logger
	buildTelemetry func(func(string) string, *slog.Logger) (*telemetry, error)
}

func (d waveLaneBootDeps) unifiedAuth() *unifiedAuthBoot {
	if d.Boot == nil {
		return nil
	}
	return d.Boot.unifiedAuth
}

func contentReaderPerReplicaConns(b *boot) int {
	if b == nil || b.contentReader == nil || b.contentReader.db == nil {
		return 0
	}
	return b.contentReader.db.Stats().MaxOpenConnections
}

// reservePrimaryLinePool validates that adding (name, conns) on top of
// every primary-line pool opened before Wave 2 and every previously
// reserved Wave 2 primary-line pool stays within
// poolbudget.PrimaryPerReplicaShare(). On success it records the term
// on d.Boot and returns the cumulative total; on overflow it refuses
// without recording the term.
func (d waveLaneBootDeps) reservePrimaryLinePool(name string, conns int) (int, error) {
	terms := append(
		appendActiveServicesReaderTerm(wavePrimaryLineBaseTerms(d.Boot), d.Boot),
		primaryLineTerm{name: name, conns: conns},
	)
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
	if d.Boot != nil {
		d.Boot.wavePrimaryPools = append(d.Boot.wavePrimaryPools, primaryLineTerm{name: name, conns: conns})
	}
	return poolbudget.PrimaryLine(total).Total(), nil
}

// validateCurrentPrimaryLine sums every pre-wave primary-line pool plus
// every recorded Wave primary-line pool on d.Boot (without appending an
// extra 0-conn term) and validates the cumulative demand against
// poolbudget.PrimaryLine. It catches overflow when a Wave lane wirer
// lazily opens an earlier reader runtime (such as statusReader,
// findingsReader, impactReader, or supplyChainReader) whose own prefix
// check does not see pools opened after it.
func (d waveLaneBootDeps) validateCurrentPrimaryLine() error {
	terms := appendActiveServicesReaderTerm(wavePrimaryLineBaseTerms(d.Boot), d.Boot)
	total := 0
	parts := make([]string, 0, len(terms))
	for _, term := range terms {
		total = poolbudget.SaturatingAdd(total, term.conns)
		parts = append(parts, fmt.Sprintf("%s %d", term.name, term.conns))
	}
	if total == 0 {
		return nil
	}
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return fmt.Errorf("primary-line pool budget (%s per replica, share %d): %w",
			strings.Join(parts, " + "), poolbudget.PrimaryPerReplicaShare(), err)
	}
	return nil
}

func wavePrimaryLineBaseTerms(b *boot) []primaryLineTerm {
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
		{"search reader", searchReaderPerReplicaConns(b)},
		{"work-item evidence reader", workItemReaderPerReplicaConns(b)},
		{"service-catalog reader", serviceCatalogReaderPerReplicaConns(b)},
	}
	if b != nil {
		terms = append(terms, b.wavePrimaryPools...)
	}
	return terms
}

func appendActiveServicesReaderTerm(terms []primaryLineTerm, b *boot) []primaryLineTerm {
	if conns := servicesReaderPerReplicaConns(b); conns > 0 {
		return append(terms, primaryLineTerm{name: "services reader", conns: conns})
	}
	return terms
}

func wavePrimaryLineTerms(b *boot, name string, conns int) []primaryLineTerm {
	return append(wavePrimaryLineBaseTerms(b), primaryLineTerm{name: name, conns: conns})
}

// waveTelemetry returns the telemetry provider already installed by an
// earlier lane or an earlier Wave 2 leaf, or builds one once, records
// its shutdown closer on d.Boot, and caches it on d.Boot.waveTelemetry.
func (d waveLaneBootDeps) waveTelemetry() (*telemetry, bool, error) {
	if tel := existingWaveTelemetry(d.Boot); tel != nil {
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
	if d.Boot != nil {
		d.Boot.waveTelemetry = tel
		d.Boot.opened(otelProvidersCloser, tel.shutdown)
	}
	return tel, true, nil
}

func existingWaveTelemetry(b *boot) *telemetry {
	if tel := existingPreServicesWaveTelemetry(b); tel != nil {
		return tel
	}
	if b != nil && b.servicesReader != nil && b.servicesReader.tel != nil {
		return b.servicesReader.tel
	}
	return nil
}

func existingPreServicesWaveTelemetry(b *boot) *telemetry {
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
	case b.g2PureTel != nil:
		return b.g2PureTel
	case b.searchReader != nil && b.searchReader.tel != nil:
		return b.searchReader.tel
	case b.workItemReader != nil && b.workItemReader.tel != nil:
		return b.workItemReader.tel
	case b.serviceCatalogReader != nil && b.serviceCatalogReader.tel != nil:
		return b.serviceCatalogReader.tel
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
		if err := deps.validateCurrentPrimaryLine(); err != nil {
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

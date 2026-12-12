// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"os"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// applyPostWaveLanes wires the post-Wave-2 compute lanes in exact boot
// open order: storeless G2 pure, service-report compose, capabilities,
// ask, codeowners, compare, services, and Wave 5 lanes. Keeping this
// sequence here preserves boot.go headroom while leaving every
// primary-line budget prefix check intact.
func (s *server) applyPostWaveLanes(b *boot, srv *api.Server, graph *graphReadRuntime, supplyChains *supplyChainChainSource) (*deferredHandler, error) {
	if err := applyG2PureComputeWith(b, srv, os.Getenv, s.apiKey, s.log); err != nil {
		return nil, err
	}
	if err := applyServiceReportComputeWith(b, srv, os.Getenv, s.apiKey, s.log); err != nil {
		return nil, err
	}
	// The capabilities lane (#197) rides dark behind its own flag. ON
	// builds the store-free coreserve library mux over the shared
	// scoped-token chain (zero PG, zero Neo4j, zero poolbudget cost).
	if err := applyCapabilitiesCompute(srv, os.Getenv, s.apiKey, supplyChains, s.log); err != nil {
		return nil, err
	}
	// The Ask lane (#338) rides dark behind ESHU_API_ASK_COMPUTE with a
	// deferred in-process handler bound to b.handler in build() (zero pools).
	// Reuse b.askBuild from build() so BuildAsk runs at most once across
	// status (#282) and ask (#338); when ESHU_API_ASK_COMPUTE=0, Handler is
	// never mounted and POST /api/v0/ask keeps relaying to core.
	var askBuild *askBootBuild
	if b != nil {
		askBuild = b.askBuild
	}
	askDeferred := applyAskComputeBuiltUnified(srv, os.Getenv, s.apiKey, askBuild, s.askBuilder(), b.unifiedAuthBoot(), s.log)
	// The codeowners lane (#205, Option 3A) rides dark behind
	// ESHU_API_CODEOWNERS_COMPUTE. ON builds the codeowners library mux
	// only when both the shared graph source and the probed codeowners
	// reader pool are ready; its reader pool is the 21st primary-line term.
	b.codeownersReader = newCodeownersReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applyCodeownersCompute(srv, os.Getenv, s.apiKey, graph, b.codeownersReader.source, supplyChains, s.log); err != nil {
		return nil, err
	}
	// The compare lane (#399, Option A) rides dark behind
	// ESHU_API_COMPARE_COMPUTE (22nd term); the services lane
	// (#277/#278/#279/#281) rides dark behind ESHU_API_SERVICES_COMPUTE
	// (23rd term).
	b.compareReader = newCompareReaderRuntime(b, srv, os.Getenv, s.log)
	if err := applyCompareCompute(srv, os.Getenv, s.apiKey, graph, b.compareReader.source, supplyChains, s.log); err != nil {
		return nil, err
	}
	if b.servicesReader == nil {
		b.servicesReader = newServicesReaderRuntime(b, srv, os.Getenv, s.log)
	}
	if err := applyServicesComputeUnified(srv, os.Getenv, s.apiKey, graph, b.servicesReader.source, b.unifiedAuthBoot(), s.log); err != nil {
		return nil, err
	}
	return askDeferred, s.applyWave5Lanes(b, srv, graph)
}

// applyWave5Lanes wires the Wave 5 compute lanes after the services lane.
// Upcoming Wave 2A/2B lanes register here without editing boot.go.
func (s *server) applyWave5Lanes(b *boot, srv *api.Server, graph *graphReadRuntime) error {
	if err := applyCollectorExtractionReadinessComputeWith(b, srv, os.Getenv, s.apiKey, s.log); err != nil {
		return err
	}
	if err := applyComponentExtensionsComputeWith(b, srv, os.Getenv, s.apiKey, s.log); err != nil {
		return err
	}
	var src replatformingReaderSource
	if b != nil {
		b.replatformingReader = newReplatformingReaderRuntime(b, srv, os.Getenv, s.log)
		src = b.replatformingReader.source
	}
	if err := applyReplatformingComputeUnified(srv, os.Getenv, s.apiKey, src, b.unifiedAuthBoot(), s.log); err != nil {
		return err
	}
	var ecoSummaryDB *sql.DB
	var ecoInstruments *coreserve.Instruments
	if b != nil {
		if ready := b.repositoriesReader.readyReader(); ready != nil {
			ecoSummaryDB = ready.DB
			ecoInstruments = ready.Instruments
		}
	}
	if err := applyEcosystemComputeUnifiedWithSummaryReader(srv, os.Getenv, s.apiKey, graph, ecoSummaryDB, ecoInstruments, b.unifiedAuthBoot(), s.log); err != nil {
		return err
	}
	var cicdSrc cicdReaderSource
	if b != nil {
		b.cicdReader = newCICDReaderRuntime(b, srv, os.Getenv, s.log)
		cicdSrc = b.cicdReader.source
	}
	if err := applyCICDComputeUnified(srv, os.Getenv, s.apiKey, cicdSrc, b.unifiedAuthBoot(), s.log); err != nil {
		return err
	}
	if err := applyServiceIntelligenceReportCompute(b, srv, os.Getenv, s.apiKey, graph, s.log); err != nil {
		return err
	}
	var freshSrc freshnessReaderSource
	if b != nil {
		b.freshnessReader = newFreshnessReaderRuntime(b, srv, os.Getenv, s.log)
		freshSrc = b.freshnessReader.source
	}
	if err := applyFreshnessComputeUnified(srv, os.Getenv, s.apiKey, freshSrc, b.unifiedAuthBoot(), s.log); err != nil {
		return err
	}
	// The entities lane (#220/#408) rides dark behind ESHU_API_ENTITIES_COMPUTE
	// (30th primary-line consumer).
	var entitySrc entityReaderSource
	if b != nil {
		b.entityReader = newEntityReaderRuntime(b, srv, os.Getenv, s.log)
		entitySrc = b.entityReader.source
	}
	return applyEntitiesComputeUnified(srv, os.Getenv, s.apiKey, graph, entitySrc, b.unifiedAuthBoot(), s.log)
}

func servicesReaderPerReplicaConns(b *boot) int {
	if b == nil || b.servicesReader == nil || b.servicesReader.db == nil {
		return 0
	}
	return b.servicesReader.db.Stats().MaxOpenConnections
}

// postServicesPrimaryLineTerms returns every primary-line term opened
// through servicesReader plus any previously reserved Wave 5 pools and
// the candidate (name, conns) term last.
func postServicesPrimaryLineTerms(b *boot, name string, conns int) []primaryLineTerm {
	terms := append(
		wavePrimaryLineTerms(b, "codeowners reader", codeownersReaderPerReplicaConns(b)),
		primaryLineTerm{name: "compare reader", conns: compareReaderPerReplicaConns(b)},
		primaryLineTerm{name: "services reader", conns: servicesReaderPerReplicaConns(b)},
	)
	if b != nil {
		terms = append(terms, b.wave5PrimaryPools...)
	}
	return append(terms, primaryLineTerm{name: name, conns: conns})
}

// existingPostServicesTelemetry returns the telemetry provider installed
// by any earlier lane through servicesReader or an earlier Wave 5 lane,
// or nil when none has initialized telemetry yet.
func existingPostServicesTelemetry(b *boot) *telemetry {
	if tel := existingPreServicesWaveTelemetry(b); tel != nil {
		return tel
	}
	if b == nil {
		return nil
	}
	switch {
	case b.codeownersReader != nil && b.codeownersReader.tel != nil:
		return b.codeownersReader.tel
	case b.compareReader != nil && b.compareReader.tel != nil:
		return b.compareReader.tel
	case b.servicesReader != nil && b.servicesReader.tel != nil:
		return b.servicesReader.tel
	case b.wave5Telemetry != nil:
		return b.wave5Telemetry
	default:
		return nil
	}
}

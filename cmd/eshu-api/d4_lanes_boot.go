// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"os"

	"github.com/eshu-hq/eshu-api/api"
)

// applyD4FamilyLanes wires the compute lanes that share the graph source
// and the scoped-token chain, in boot order: impact, then repositories,
// then the findings lanes, then package registry. Each lane's reader
// runtime is recorded on b so the drain and the primary-line checks see
// it. It runs after the status reader and before the content lane; an error
// aborts the boot through the caller's fail path.
func (s *server) applyD4FamilyLanes(b *boot, srv *api.Server, graph *graphReadRuntime, supplyChains *supplyChainChainSource) error {
	// The impact lane (L3 vehicle + #415 pilot, L5-head reader)
	// rides dark behind its own flag. ON builds the
	// impact-specific library mux over the shared graph source
	// and the impact reader pool its runtime probed ready
	// (cmd/eshu-api/impact_boot.go,
	// cmd/eshu-api/impact_reader_boot.go). It runs after the
	// status reader, whose pool it budgets with as the tenth
	// primary-line term, and before the repositories reader,
	// whose joint check validates the eleven-term prefix.
	impactReaders := newImpactReaderRuntime(b, srv, os.Getenv, s.log)
	b.impactReader = impactReaders
	if err := applyImpactCompute(srv, os.Getenv, s.apiKey, graph, impactReaders.source, supplyChains, s.log); err != nil {
		return err
	}
	// The repositories lane (repositories wave L0) rides dark
	// behind its own flag. ON builds the repositories-specific
	// library mux over the shared graph source and the
	// repositories reader pool its runtime probed ready
	// (cmd/eshu-api/repositories_boot.go,
	// cmd/eshu-api/repositories_reader_boot.go). It runs after
	// the impact reader, whose pool it budgets with as the eleventh
	// primary-line term, and before the findings lanes.
	repositoriesReaders := newRepositoriesReaderRuntime(b, srv, os.Getenv, s.log)
	b.repositoriesReader = repositoriesReaders
	if err := applyRepositoriesCompute(srv, os.Getenv, s.apiKey, graph, repositoriesReaders.source, supplyChains, s.log); err != nil {
		return err
	}
	// The findings lanes (documentation, secrets/IAM, IaC; findings
	// drive) ride dark behind four flags over one shared mux and one
	// reader pool (cmd/eshu-api/findings_boot.go). They run after the
	// repositories reader: the findings reader is the twelfth
	// primary-line term, so its joint check validates the twelve-term
	// prefix; the package-registry reader's check below validates the
	// thirteen-term prefix, the content reader's validates the
	// fourteen-term prefix, the semantic search reader's validates the
	// fifteen-term prefix, the work-item evidence reader's validates the
	// sixteen-term prefix, the service-catalog reader's validates the
	// seventeen-term prefix, the Wave 2 manifest reader's validates the
	// eighteen-term prefix, the Wave 2 correlations reader's validates
	// the nineteen-term prefix, the Wave 2 incident reader's validates
	// the twenty-term prefix, the codeowners reader's validates the
	// twenty-one-term prefix, and the compare reader's is the final
	// twenty-two-term full sum.
	if err := applyFindingsLanes(b, srv, os.Getenv, s.apiKey, graph, supplyChains, s.log); err != nil {
		return err
	}
	// The package-registry lane (vehicle for #248-#254) rides dark
	// behind its own flag and flips no route yet. ON builds the
	// package-registry-specific library mux over the shared graph
	// source and the package-registry reader pool its runtime
	// probed ready (cmd/eshu-api/package_registry_boot.go,
	// cmd/eshu-api/package_registry_reader_boot.go). It runs after
	// the findings lanes, whose reader pool it budgets with as the
	// thirteenth primary-line term, ahead of the content (fourteenth),
	// semantic search (fifteenth), work-item evidence (sixteenth),
	// service-catalog (seventeenth), Wave 2 manifest (eighteenth), Wave 2
	// correlations (nineteenth), Wave 2 incident (twentieth), codeowners
	// (twenty-first), and compare (twenty-second and final) lanes
	// (cmd/eshu-api/boot.go).
	packageRegistryReaders := newPackageRegistryReaderRuntime(b, srv, os.Getenv, s.log)
	b.packageRegistryReader = packageRegistryReaders
	return applyPackageRegistryCompute(srv, os.Getenv, s.apiKey, graph, packageRegistryReaders.source, supplyChains, s.log)
}

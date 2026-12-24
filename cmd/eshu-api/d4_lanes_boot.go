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
// runtime is recorded on b so the drain sees it; every lane reads
// through the one cohesive read pool (#889). It runs after the status
// reader and before the content lane; an error
// aborts the boot through the caller's fail path.
func (s *server) applyD4FamilyLanes(b *boot, srv *api.Server, graph *graphReadRuntime, supplyChains *supplyChainChainSource) error {
	// The impact lane (L3 vehicle + #415 pilot, L5-head reader)
	// rides dark behind its own flag. ON builds the
	// impact-specific library mux over the shared graph source
	// and the cohesive read pool, probed ready once at boot
	// (cmd/eshu-api/impact_boot.go,
	// cmd/eshu-api/impact_reader_boot.go). It runs after the
	// status reader and before the repositories reader.
	impactReaders := newImpactReaderRuntime(b, srv, os.Getenv, s.log)
	b.impactReader = impactReaders
	if err := applyImpactCompute(srv, os.Getenv, s.apiKey, graph, impactReaders.source, supplyChains, s.log); err != nil {
		return err
	}
	// The repositories lane (repositories wave L0) rides dark
	// behind its own flag. ON builds the repositories-specific
	// library mux over the shared graph source and the
	// cohesive read pool, probed ready once at boot
	// (cmd/eshu-api/repositories_boot.go,
	// cmd/eshu-api/repositories_reader_boot.go). It runs after
	// the impact reader and before the findings lanes.
	repositoriesReaders := newRepositoriesReaderRuntime(b, srv, os.Getenv, s.log)
	b.repositoriesReader = repositoriesReaders
	if err := applyRepositoriesCompute(srv, os.Getenv, s.apiKey, graph, repositoriesReaders.source, supplyChains, s.log); err != nil {
		return err
	}
	// The findings lanes (documentation, secrets/IAM, IaC; findings
	// drive) ride dark behind four flags over one shared mux and the
	// cohesive read pool (cmd/eshu-api/findings_boot.go). They run after
	// the repositories reader and before the package-registry,
	// content, semantic search, work-item evidence, service-catalog,
	// Wave 2, codeowners, and compare lanes, all over the same pool.
	if err := applyFindingsLanes(b, srv, os.Getenv, s.apiKey, graph, supplyChains, s.log); err != nil {
		return err
	}
	// The package-registry lane (vehicle for #248-#254) rides dark
	// behind its own flag and flips no route yet. ON builds the
	// package-registry-specific library mux over the shared graph
	// source and the cohesive read pool, probed ready once at boot
	// (cmd/eshu-api/package_registry_boot.go,
	// cmd/eshu-api/package_registry_reader_boot.go). It runs after
	// the findings lanes, ahead of the content, semantic search,
	// work-item evidence, service-catalog, Wave 2, codeowners, and
	// compare lanes (cmd/eshu-api/boot.go).
	packageRegistryReaders := newPackageRegistryReaderRuntime(b, srv, os.Getenv, s.log)
	b.packageRegistryReader = packageRegistryReaders
	return applyPackageRegistryCompute(srv, os.Getenv, s.apiKey, graph, packageRegistryReaders.source, supplyChains, s.log)
}

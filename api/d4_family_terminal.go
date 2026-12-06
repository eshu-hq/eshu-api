// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// d4FamilyTerminal picks the terminal behind the D4 wave gate for one
// wave entry. The cicd, repositories, package_registry, documentation,
// and infra families reach their family switches (with non-ecosystem
// infra rows delegating to waveComputeTerminal); the evidence,
// investigation_workflows, and playbooks families dispatch Wave compute
// routes through waveComputeTerminal (leaving non-target rows on
// serveD4Terminated); every other D4 row keeps the untouched core
// forward (serveD4Terminated).
func (s *Server) d4FamilyTerminal(entry d4Route) http.HandlerFunc {
	switch entry.Family {
	case "cicd":
		return s.cicdWaveTerminal(entry)
	case "repositories":
		return s.repositoriesWaveTerminal(entry)
	case "package_registry":
		return s.packageRegistryWaveTerminal(entry)
	case "documentation":
		return s.documentationWaveTerminal(entry)
	case "infra":
		return s.infraWaveTerminal(entry)
	case "evidence", "investigation_workflows", "playbooks":
		return s.waveComputeTerminal(entry.Method, entry.Path, s.serveD4Terminated,
			authorizeD4SharedKey, d4FamilyDenyMessage)
	default:
		return s.serveD4Terminated
	}
}

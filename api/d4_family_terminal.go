// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// d4FamilyTerminal picks the terminal behind the D4 wave gate for one
// wave entry. Only the repositories, package_registry, and
// documentation families reach a family switch; every other D4 row
// keeps the untouched core forward (serveD4Terminated). Each family
// switch is the only place a route of that family can reach its local
// lane, and a row no leaf has named there keeps the core forward.
func (s *Server) d4FamilyTerminal(entry d4Route) http.HandlerFunc {
	switch entry.Family {
	case "repositories":
		return s.repositoriesWaveTerminal(entry)
	case "package_registry":
		return s.packageRegistryWaveTerminal(entry)
	case "documentation":
		return s.documentationWaveTerminal(entry)
	default:
		return s.serveD4Terminated
	}
}

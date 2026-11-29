// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// d3WaveTerminal picks the terminal behind the D3 wave gate for one
// d3Wave entry: the collector-failures query takes its flag switch
// (satellite eshu-hq/eshu-api#322, api/collector_failures_compute.go),
// and the acknowledgements query takes its own (satellite
// eshu-hq/eshu-api#321, api/collector_acks_compute.go); every other
// entry keeps the core forward, serveD3Terminated, so the gate, the
// wave table, and the OFF bytes stay as they were.
func (s *Server) d3WaveTerminal(entry d3Route) http.HandlerFunc {
	if entry.Path == adminCollectorFailuresQueryPath {
		return s.serveAdminCollectorFailuresRouted
	}
	if entry.Path == adminCollectorAcksQueryPath {
		return s.serveAdminCollectorAcksRouted
	}
	return s.serveD3Terminated
}

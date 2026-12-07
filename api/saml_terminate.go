// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// SAML-triple routes (Refs eshu-hq/eshu#9669, satellite
// eshu-hq/eshu-api#72, P8 zero-relay cleanup): GET SAML metadata/login
// and POST ACS serve locally via the wired G7 auth compute lane
// (api/auth_g7_seam.go). When the local compute lane is OFF or
// unconfigured, the terminal handlers below fail closed locally with 503
// backend_unavailable (never relaying to any core origin).

func (s *Server) samlTerminatedHandler(route string) func(http.ResponseWriter, *http.Request) {
	switch route {
	case d9SAMLMetadata:
		return s.serveSAMLMetadataTerminated
	case d9SAMLLogin:
		return s.serveSAMLLoginTerminated
	case d9SAMLACS:
		return s.serveSAMLACSTerminated
	default:
		return s.serveSAMLUnknownRouteTerminated
	}
}

func (s *Server) serveSAMLUnknownRouteTerminated(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusNotFound, http.StatusText(http.StatusNotFound),
		"eshu-api: unknown SAML route")
}

func (s *Server) serveSAMLMetadataTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveSAMLTerminated(w, r)
}

func (s *Server) serveSAMLLoginTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveSAMLTerminated(w, r)
}

func (s *Server) serveSAMLACSTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveSAMLTerminated(w, r)
}

// serveSAMLTerminated fails closed locally when the local auth compute lane
// is unconfigured or disabled; zero outbound core relay exists.
func (s *Server) serveSAMLTerminated(w http.ResponseWriter, r *http.Request) {
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

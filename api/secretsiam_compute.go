// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Secrets/IAM routes on the findings lane (eshu-hq/eshu-api#269,
// #270, #272, #273; census docs/decisions/secrets-iam-census.md). The
// four PG-only GETs flip behind ESHU_API_SECRETS_IAM_COMPUTE; they keep
// their W8a wave entries (api/w8a_wave.go) and the untouched
// w8aReadGate, and w8aWaveTerminal hands them here through
// findingsTerminal. posture-summary (#271) has a graph leg and keeps
// its W8a forward until its own PR adds a case here with needsGraph.

// Flipped secrets/IAM route paths.
const (
	secretsIAMIdentityTrustChainsPath          = "/api/v0/secrets-iam/identity-trust-chains"
	secretsIAMPostureGapsPath                  = "/api/v0/secrets-iam/posture-gaps"
	secretsIAMPrivilegePostureObservationsPath = "/api/v0/secrets-iam/privilege-posture-observations"
	secretsIAMSecretAccessPathsPath            = "/api/v0/secrets-iam/secret-access-paths"
)

// secretsIAMTerminal is the secrets/IAM selector: one case per flipped
// route, nil for every other path. The slash twins ride the same
// terminal (registerW8aWave mounts them on the same handler) and the
// library 404s them exactly as the core forward does.
func (s *Server) secretsIAMTerminal(path string) http.HandlerFunc {
	switch path {
	case secretsIAMIdentityTrustChainsPath:
		return s.serveSecretsIAMIdentityTrustChainsRouted
	case secretsIAMPostureGapsPath:
		return s.serveSecretsIAMPostureGapsRouted
	case secretsIAMPrivilegePostureObservationsPath:
		return s.serveSecretsIAMPrivilegePostureObservationsRouted
	case secretsIAMSecretAccessPathsPath:
		return s.serveSecretsIAMSecretAccessPathsRouted
	default:
		return nil
	}
}

// The routed terminals are the flag switches: OFF serves the W8a core
// forward untouched; ON serves the local lane. The two branches stay
// textually separate so the census can certify the ON lane core-free.

func (s *Server) serveSecretsIAMIdentityTrustChainsRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.SecretsIAM {
		s.serveSecretsIAMIdentityTrustChainsLocal(w, r)
		return
	}
	s.serveW8aTerminated(w, r)
}

func (s *Server) serveSecretsIAMPostureGapsRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.SecretsIAM {
		s.serveSecretsIAMPostureGapsLocal(w, r)
		return
	}
	s.serveW8aTerminated(w, r)
}

func (s *Server) serveSecretsIAMPrivilegePostureObservationsRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.SecretsIAM {
		s.serveSecretsIAMPrivilegePostureObservationsLocal(w, r)
		return
	}
	s.serveW8aTerminated(w, r)
}

func (s *Server) serveSecretsIAMSecretAccessPathsRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.SecretsIAM {
		s.serveSecretsIAMSecretAccessPathsLocal(w, r)
		return
	}
	s.serveW8aTerminated(w, r)
}

// The local terminals serve one shared-key GET with zero core contact:
// PG-legged, no graph leg.

func (s *Server) serveSecretsIAMIdentityTrustChainsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveSecretsIAMPostureGapsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveSecretsIAMPrivilegePostureObservationsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveSecretsIAMSecretAccessPathsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

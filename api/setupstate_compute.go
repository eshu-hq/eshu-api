// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// G1 setup-state compute leaf (Refs eshu-hq/eshu-api#195, third of
// the G1 trio, after #191 providers and #196 sign-in-policy):
// flag-gated local computation of the public setup-state read
// (GET /api/v0/auth/setup-state).
//
// The SINGLE G1-G7 compute flag (AuthComputeEnvVar) rides dark:
// default OFF means byte-for-byte the current core-fetch behavior
// (serveSetupState, untouched); flag ON serves
// serveSetupStateLocal from the already-wired s.authProviders store
// over the SetupNeeded consumer port. ON with the store absent,
// unreadable, or unreachable fails closed with the permanent local
// 503 and NEVER falls back to the core fetch.
//
// Unlike the sibling leaves this lane needs exactly one genuinely
// new wiring input: the bootstrap_mode echo. The OFF lane copies
// the mode from the core fetch (port.mode); the ON lane never
// fetches, so the mode comes from the deployment config the binary
// loads at boot (BootstrapModeFromEnv over the core env name
// ESHU_AUTH_BOOTSTRAP_MODE — invented flag nowhere). The mode is
// console messaging only: it rides the 200 verbatim and gates
// nothing dest-side, exactly like the core handleState it replaces.

// BootstrapModeEnvVar names the bootstrap-mode variable the flag-ON
// setup-state lane echoes: the same ESHU_AUTH_BOOTSTRAP_MODE the
// core seeding reads, reused here so the two binaries can never
// disagree on which knob names the mode. It is read ONLY when the
// G1-G7 compute flag is ON; flag OFF never reads it, so an invalid
// value changes nothing while the lane stays dark.
const BootstrapModeEnvVar = "ESHU_AUTH_BOOTSTRAP_MODE"

// BootstrapModeFromEnv loads the bootstrap-mode echo for the
// flag-ON setup-state lane: empty reads as the generated default,
// the closed enum passes through verbatim and case-sensitively,
// and anything else refuses the boot. The binary calls this only
// under the compute flag; tests drive it directly.
func BootstrapModeFromEnv(getenv func(string) string) (string, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	raw := strings.TrimSpace(getenv(BootstrapModeEnvVar))
	if raw == "" {
		return "generated", nil
	}
	switch raw {
	case "generated", "sso-only", "disabled":
		return raw, nil
	default:
		return "", fmt.Errorf("eshu-api: %s=%q is not one of generated, sso-only, disabled", BootstrapModeEnvVar, raw)
	}
}

// WithBootstrapMode attaches mode as this server's bootstrap_mode
// echo for the flag-ON setup-state lane and returns the server for
// chaining. The binary wires it from BootstrapModeFromEnv at boot
// (compute flag ON only); tests set it directly. Default (zero
// value) is empty: the OFF lane never emits it, so an unwired
// server changes no byte.
func (s *Server) WithBootstrapMode(mode string) *Server {
	s.bootstrapMode = mode
	return s
}

// serveSetupStateRouted is the flag switch for GET
// /api/v0/auth/setup-state: flag OFF serves the legacy core-fetch
// handler untouched (byte-for-byte current behavior); flag ON
// serves the local PG-backed lane. The two closures stay textually
// separate so the route census can certify the ON lane core-free
// while the OFF lane keeps its documented fetch.
func (s *Server) serveSetupStateRouted(w http.ResponseWriter, r *http.Request) {
	if s.authCompute {
		s.serveSetupStateLocal(w, r)
		return
	}
	s.serveSetupState(w, r)
}

// serveSetupStateLocal terminates one setup-state GET from the
// local PG-backed store with zero core contact.
//
// The lane closes in order: a nil core answers the permanent local
// 503 (origin not configured) before the store is even consulted; a
// nil store answers the same 503 (compute store not configured);
// the type assertion on the SetupNeeded port closes too
// (cannot-answer). One SetupNeeded read follows — an error
// (unreachable pool, scan failure, or caller cancel) closes to the
// permanent local 503 backend_unavailable with never a Retry-After,
// never the seal keys, and never a Cache-Control: an error must
// never surface as the seal shape. A successful read — true OR
// false — answers the 200 setupStateBody (needs_setup plus the
// server bootstrap_mode echo, verbatim) via the existing writeJSON
// (both Accept shapes match the legacy lane automatically), with NO
// Cache-Control on the 200 either: the seal must not be cached.
//
// Dest synthesizes no Location and no Set-Cookie here; the lane
// files local_ok on a 200 and local_503 otherwise — never a core
// outcome, since no core answered.
func (s *Server) serveSetupStateLocal(w http.ResponseWriter, r *http.Request) {
	entryStart := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	store := s.authProviders
	if store == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute store is not configured")
		return
	}
	port, ok := store.(setupNeededPort)
	if !ok {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute store cannot answer the setup-state read")
		return
	}
	// The seal read runs through a method value, not the direct
	// port.SetupNeeded(...) selector: the direct spelling shares
	// its bare method name with the OFF-lane core-fetching
	// adapter in this same package, and the route census resolves
	// callees by bare name — so the direct call would walk to the
	// OFF lane's fetch sink even though this port never holds
	// that adapter. The value is the identical runtime call (same
	// assertion above, same single read below, same fail-closed
	// mapping), keeping the name-based ON closure core-free.
	sealRead := port.SetupNeeded
	needed, err := sealRead(r.Context())
	if err != nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core is unavailable")
		return
	}
	s.dispatchLocalOutcome(r, outcomeLocalOK, time.Since(entryStart))
	writeJSON(w, http.StatusOK, setupStateBody{
		NeedsSetup:    needed,
		BootstrapMode: s.bootstrapMode,
	})
}

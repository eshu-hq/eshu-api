// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"os"
	"strings"
)

// Setup claim-mode echo (core #12776 setup seal): core's setup-state 200
// carries claim_mode next to needs_setup, and the console picks the wizard
// claim step from it. The flag-ON setup-state lane derives it the same way
// core SetupHandler.handleState does: sealed once setup is no longer
// needed, setup_token while open with ESHU_SETUP_TOKEN[_FILE] configured,
// and generated_credential otherwise. claim_mode is non-secret: it names
// which proof the claim step accepts, never the proof itself.

// The claim-mode values, spelled as core's SetupClaimMode constants.
const (
	setupClaimModeGeneratedCredential = "generated_credential"
	setupClaimModeSetupToken          = "setup_token"
	setupClaimModeSealed              = "sealed"
)

// SetupTokenEnvVar and SetupTokenFileEnvVar name the optional pre-shared
// first-run setup token core reads (internal/core/auth SetupTokenEnv,
// SetupTokenFileEnv). The file variable wins when both are set. The G5b
// library wiring reads the same variables through coreserve.BuildAuthWiring,
// so the claim-mode echo and the claim step it advertises cannot disagree.
const (
	SetupTokenEnvVar     = "ESHU_SETUP_TOKEN"      // #nosec G101 -- environment variable name, not a credential
	SetupTokenFileEnvVar = "ESHU_SETUP_TOKEN_FILE" // #nosec G101 -- environment variable name, not a credential
)

// minSetupTokenLength mirrors core query.MinSetupTokenLength.
const minSetupTokenLength = 32

// SetupTokenConfiguredFromEnv reports whether a setup token is configured,
// applying core LoadSetupTokenVerifier's rules: ESHU_SETUP_TOKEN_FILE (when
// its trimmed path is non-empty) must name a readable file whose trimmed
// content is at least 32 characters; otherwise a non-empty ESHU_SETUP_TOKEN
// must trim to at least 32 characters. Neither set means no token. Any
// violation refuses the boot, as core's does. Errors never carry the token
// value. The binary calls this only under the compute flag.
func SetupTokenConfiguredFromEnv(getenv func(string) string) (bool, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if path := strings.TrimSpace(getenv(SetupTokenFileEnvVar)); path != "" {
		raw, err := os.ReadFile(path) // #nosec G304 -- operator-controlled path from the environment, not request input
		if err != nil {
			return false, fmt.Errorf("eshu-api: read %s: %w", SetupTokenFileEnvVar, err)
		}
		return validSetupToken(SetupTokenFileEnvVar, string(raw))
	}
	if raw := getenv(SetupTokenEnvVar); raw != "" {
		return validSetupToken(SetupTokenEnvVar, raw)
	}
	return false, nil
}

// validSetupToken applies the trimmed non-empty and minimum-length rules.
func validSetupToken(name, raw string) (bool, error) {
	token := strings.TrimSpace(raw)
	if token == "" {
		return false, fmt.Errorf("eshu-api: %s is empty", name)
	}
	if len(token) < minSetupTokenLength {
		return false, fmt.Errorf("eshu-api: %s must be at least %d characters (got %d)", name, minSetupTokenLength, len(token))
	}
	return true, nil
}

// WithSetupTokenConfigured records whether a setup token is configured for
// the flag-ON setup-state claim_mode echo and returns the server for
// chaining. The binary wires it from SetupTokenConfiguredFromEnv at boot.
func (s *Server) WithSetupTokenConfigured(configured bool) *Server {
	s.setupTokenConfigured = configured
	return s
}

// setupClaimMode derives the claim_mode echo for one seal read.
func (s *Server) setupClaimMode(needed bool) string {
	switch {
	case !needed:
		return setupClaimModeSealed
	case s.setupTokenConfigured:
		return setupClaimModeSetupToken
	default:
		return setupClaimModeGeneratedCredential
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"strconv"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authread"
)

// Providers-lane login-runtime posture (eshu-hq/eshu-api#860 item 3). The
// flag-ON providers lane lists DB-backed login providers through
// authread.Store. Core's coreAuthProviderListStore declares that an
// external_saml row stays off the login page while no SAML login handler
// is live, and an external_github row while no GitHub login handler is
// live; external_oidc is never filtered by runtime. The satellite serves
// those handlers from the G7a and G7b muxes, so the posture comes from
// what those waves built:
//
//   - SAML is live when G7a is mounted AND the SAML environment activates
//     SAML (authG7aSAMLLive, recorded on authG7aMux at build). A mounted
//     G7a with SAML off answers the library's own 503, the state core
//     reaches with a nil SAML handler.
//   - GitHub is live when G7b is mounted AND the GitHub environment
//     activates GitHub login (authGitHubLoginLive, core
//     newCoreGitHubLoginHandler precedence). G7b mounts whatever the IdP
//     environment says, so mounted alone is not enough.
//
// The boot attaches the restricted store after applyAuthComputeWith has
// built lib and before the listener starts. The flag-off boot has no lib
// and serves the legacy core fetch, so it attaches nothing.

// authGitHubEnabledEnv and authGitHubConfigFileEnv are core's GitHub login
// activation variables (core internal/core/auth/env.go
// coreEnvAuthGitHubEnabled, coreEnvAuthGitHubConfigFile).
const (
	authGitHubEnabledEnv    = "ESHU_AUTH_GITHUB_ENABLED"
	authGitHubConfigFileEnv = "ESHU_AUTH_GITHUB_CONFIG_FILE"
)

// authGitHubLoginLive reports whether the GitHub environment activates
// GitHub login, mirroring core newCoreGitHubLoginHandler: a set
// ESHU_AUTH_GITHUB_ENABLED decides (false disables GitHub even with a
// config file), and unset defers to a non-blank
// ESHU_AUTH_GITHUB_CONFIG_FILE. Values are trimmed, as core's EnvOrEmpty
// trims. An unparsable switch reads as not live; core refuses that value
// when the wave wiring builds, so auth-G7b never mounts with it.
func authGitHubLoginLive(getenv func(string) string) bool {
	if raw := strings.TrimSpace(getenv(authGitHubEnabledEnv)); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		return err == nil && enabled
	}
	return strings.TrimSpace(getenv(authGitHubConfigFileEnv)) != ""
}

// authProviderLoginRuntime returns the login-runtime posture the boot
// serves. A nil lib (flag off) serves no SAML or GitHub login.
func authProviderLoginRuntime(lib *libraryAuth, getenv func(string) string) authread.LoginRuntime {
	if lib == nil {
		return authread.LoginRuntime{}
	}
	saml, _ := lib.g7a.(authG7aMux)
	return authread.LoginRuntime{
		SAML:   lib.g7a != nil && saml.samlEnv,
		GitHub: lib.g7b != nil && authGitHubLoginLive(getenv),
	}
}

// applyAuthProviderLoginRuntime attaches store, restricted to the posture
// lib serves, as srv's providers-lane store. A nil store (no cohesive
// read pool, ESHU_API_READ_DSN) or a nil lib (flag off) attaches nothing.
func applyAuthProviderLoginRuntime(srv *api.Server, store *authread.Store, lib *libraryAuth, getenv func(string) string) {
	if store == nil || lib == nil {
		return
	}
	srv.WithAuthProviderStore(store.WithLoginRuntime(authProviderLoginRuntime(lib, getenv)))
}

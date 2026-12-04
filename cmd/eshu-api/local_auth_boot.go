// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"github.com/eshu-hq/eshu-api/internal/credresolver"
	"github.com/eshu-hq/eshu-api/internal/sessionstore"
)

// localAuthResolver returns the N3 unified credential front when
// ESHU_LOCAL_AUTH switches it on, or nil (the default: the relay gates
// keep their legacy behavior byte-for-byte).
//
// The session store is genuinely absent in this lane: no session-pool
// construction has landed yet, so no *sessionstore.Store can be
// constructed. It passes a nil interface, never a typed-nil store, so
// cookie traffic takes the nil-store relay split. The later store
// wiring loads the secret-mapped ESHU_SESSION_DSN via
// sessionstore.LoadCredentialFromEnv (RoleSessionRW) and passes the
// live store here. (Unrelated: the work-items reader pool is a
// different store on its own DSN.)
func localAuthResolver(getenv func(string) string, apiKey string) *credresolver.Resolver {
	if !localAuthEnabled(getenv) {
		return nil
	}
	var sessions sessionstore.Resolver
	res := credresolver.New(apiKey, sessions)
	res.Enabled = true
	return res
}

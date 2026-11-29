// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

// Pool names one auth library pool. The set is closed: it is the label
// set the telemetry leaf (eshu-hq/eshu-api#513) emits as pool, and it
// never grows with input.
type Pool string

const (
	// Session is the browser-session pool (role eshu_api_authlib_session).
	Session Pool = "session"
	// Audit is the governance-audit append pool (role
	// eshu_api_authlib_audit).
	Audit Pool = "audit"
)

// Environment names. A DSN travels by environment only
// (secretKeyRef-mounted). Unset means the pool is absent.
const (
	// SessionDSNEnv names the session pool DSN.
	SessionDSNEnv = "ESHU_API_AUTH_SESSION_DSN"
	// SessionMaxConnsEnv optionally overrides the session pool ceiling.
	SessionMaxConnsEnv = "ESHU_API_AUTH_SESSION_MAX_CONNS"
	// AuditDSNEnv names the audit pool DSN.
	AuditDSNEnv = "ESHU_API_AUTH_AUDIT_DSN"
	// AuditMaxConnsEnv optionally overrides the audit pool ceiling.
	AuditMaxConnsEnv = "ESHU_API_AUTH_AUDIT_MAX_CONNS"
)

// Pool ceilings. The floor is 2 for the reason the adminwrite floor is 2
// (internal/adminwrite/budget.go): a pool of 1 serializes the pool per
// replica and deadlocks any handler that takes a second connection
// while it holds one.
const (
	// DefaultSessionMaxConns is the session ceiling when MAX_CONNS is
	// not given.
	DefaultSessionMaxConns = 4
	// DefaultAuditMaxConns is the audit ceiling when MAX_CONNS is not
	// given.
	DefaultAuditMaxConns = 2
	// MinMaxConns is the smallest ceiling LoadConfig accepts.
	MinMaxConns = 2
)

// appNamePrefix fills application_name when the DSN leaves it out.
const appNamePrefix = "eshu-api-authlib-"

// order is the stable order every listing and rendering uses.
var order = []Pool{Session, Audit}

// All returns the closed pool set in stable order. It returns a copy.
func All() []Pool { return append([]Pool(nil), order...) }

// Valid reports whether p is one of the closed pools.
func (p Pool) Valid() bool { return p == Session || p == Audit }

// DSNEnv is the DSN variable for p, or empty for an unknown pool.
func (p Pool) DSNEnv() string {
	switch p {
	case Session:
		return SessionDSNEnv
	case Audit:
		return AuditDSNEnv
	}
	return ""
}

// MaxConnsEnv is the ceiling variable for p, or empty for an unknown
// pool.
func (p Pool) MaxConnsEnv() string {
	switch p {
	case Session:
		return SessionMaxConnsEnv
	case Audit:
		return AuditMaxConnsEnv
	}
	return ""
}

// DefaultMaxConns is the ceiling p uses when MAX_CONNS is not given, or
// zero for an unknown pool.
func (p Pool) DefaultMaxConns() int {
	switch p {
	case Session:
		return DefaultSessionMaxConns
	case Audit:
		return DefaultAuditMaxConns
	}
	return 0
}

// AppName is the application_name default for p, or empty for an
// unknown pool.
func (p Pool) AppName() string {
	if !p.Valid() {
		return ""
	}
	return appNamePrefix + string(p)
}

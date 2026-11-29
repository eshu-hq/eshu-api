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
	// AdminRead is the auth-G3 admin read pool (role
	// eshu_api_authlib_admin_read, SELECT-only; eshu-hq/eshu-api#556).
	AdminRead Pool = "admin_read"
	// SessionWrite is the auth-G4 session and token lifecycle write pool
	// (role eshu_api_authlib_session_write, column-level grants;
	// eshu-hq/eshu-api#568).
	SessionWrite Pool = "session_write"
	// IdentityLogin is the auth-G5a local credential login pool (role
	// eshu_api_authlib_identity_login, column-level grants;
	// eshu-hq/eshu-api#579).
	IdentityLogin Pool = "identity_login"
	// IdentityWrite is the auth-G5b identity lifecycle and first-run
	// setup write pool (role eshu_api_authlib_identity_write,
	// column-level grants; eshu-hq/eshu-api#579).
	IdentityWrite Pool = "identity_write"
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
	// AdminReadDSNEnv names the admin read pool DSN.
	AdminReadDSNEnv = "ESHU_API_AUTH_ADMIN_READ_DSN"
	// AdminReadMaxConnsEnv optionally overrides the admin read pool
	// ceiling.
	AdminReadMaxConnsEnv = "ESHU_API_AUTH_ADMIN_READ_MAX_CONNS"
	// SessionWriteDSNEnv names the session write pool DSN.
	SessionWriteDSNEnv = "ESHU_API_AUTH_SESSION_WRITE_DSN"
	// SessionWriteMaxConnsEnv optionally overrides the session write
	// pool ceiling.
	SessionWriteMaxConnsEnv = "ESHU_API_AUTH_SESSION_WRITE_MAX_CONNS"
	// IdentityLoginDSNEnv names the identity login pool DSN.
	IdentityLoginDSNEnv = "ESHU_API_AUTH_IDENTITY_LOGIN_DSN"
	// IdentityLoginMaxConnsEnv optionally overrides the identity login
	// pool ceiling.
	IdentityLoginMaxConnsEnv = "ESHU_API_AUTH_IDENTITY_LOGIN_MAX_CONNS"
	// IdentityWriteDSNEnv names the identity write pool DSN.
	IdentityWriteDSNEnv = "ESHU_API_AUTH_IDENTITY_WRITE_DSN"
	// IdentityWriteMaxConnsEnv optionally overrides the identity write
	// pool ceiling.
	IdentityWriteMaxConnsEnv = "ESHU_API_AUTH_IDENTITY_WRITE_MAX_CONNS"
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
	// DefaultAdminReadMaxConns is the admin read ceiling when MAX_CONNS
	// is not given.
	DefaultAdminReadMaxConns = 2
	// DefaultSessionWriteMaxConns is the session write ceiling when
	// MAX_CONNS is not given.
	DefaultSessionWriteMaxConns = 2
	// DefaultIdentityLoginMaxConns is the identity login ceiling when
	// MAX_CONNS is not given. Login is bound by bcrypt CPU, not by
	// connections, so 2 is enough.
	DefaultIdentityLoginMaxConns = 2
	// DefaultIdentityWriteMaxConns is the identity write ceiling when
	// MAX_CONNS is not given.
	DefaultIdentityWriteMaxConns = 2
	// MinMaxConns is the smallest ceiling LoadConfig accepts.
	MinMaxConns = 2
)

// appNamePrefix fills application_name when the DSN leaves it out.
const appNamePrefix = "eshu-api-authlib-"

// order is the stable order every listing and rendering uses.
var order = []Pool{Session, Audit, AdminRead, SessionWrite, IdentityLogin, IdentityWrite}

// All returns the closed pool set in stable order. It returns a copy.
func All() []Pool { return append([]Pool(nil), order...) }

// Valid reports whether p is one of the closed pools.
func (p Pool) Valid() bool {
	return p == Session || p == Audit || p == AdminRead || p == SessionWrite ||
		p == IdentityLogin || p == IdentityWrite
}

// DSNEnv is the DSN variable for p, or empty for an unknown pool.
func (p Pool) DSNEnv() string {
	switch p {
	case Session:
		return SessionDSNEnv
	case Audit:
		return AuditDSNEnv
	case AdminRead:
		return AdminReadDSNEnv
	case SessionWrite:
		return SessionWriteDSNEnv
	case IdentityLogin:
		return IdentityLoginDSNEnv
	case IdentityWrite:
		return IdentityWriteDSNEnv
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
	case AdminRead:
		return AdminReadMaxConnsEnv
	case SessionWrite:
		return SessionWriteMaxConnsEnv
	case IdentityLogin:
		return IdentityLoginMaxConnsEnv
	case IdentityWrite:
		return IdentityWriteMaxConnsEnv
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
	case AdminRead:
		return DefaultAdminReadMaxConns
	case SessionWrite:
		return DefaultSessionWriteMaxConns
	case IdentityLogin:
		return DefaultIdentityLoginMaxConns
	case IdentityWrite:
		return DefaultIdentityWriteMaxConns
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

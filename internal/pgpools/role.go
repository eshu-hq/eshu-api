// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

// Role names one cohesive Postgres pool. The set is closed: Valid
// reports membership, and every switch over roles in this package
// covers exactly these four values.
type Role string

const (
	// Read is the SELECT-only pool (role eshu_api_read).
	Read Role = "read"
	// AuthWrite is the identity/auth writer pool
	// (role eshu_api_auth_write).
	AuthWrite Role = "auth_write"
	// AdminWrite is the admin-mutation and suppression writer pool
	// (role eshu_api_admin_write).
	AdminWrite Role = "admin_write"
	// AuditWrite is the optional append-only audit pool
	// (role eshu_api_audit_write).
	AuditWrite Role = "audit_write"
)

// Environment variables, one DSN and one ceiling per role. A DSN
// travels by environment only and is a secret: it is never rendered.
const (
	// ReadDSNEnv carries the read pool DSN.
	ReadDSNEnv = "ESHU_API_READ_DSN"
	// ReadMaxConnsEnv carries the read pool ceiling.
	ReadMaxConnsEnv = "ESHU_API_READ_MAX_CONNS"
	// AuthWriteDSNEnv carries the auth writer DSN.
	AuthWriteDSNEnv = "ESHU_API_AUTH_WRITE_DSN"
	// AuthWriteMaxConnsEnv carries the auth writer ceiling.
	AuthWriteMaxConnsEnv = "ESHU_API_AUTH_WRITE_MAX_CONNS"
	// AdminWriteDSNEnv carries the admin writer DSN.
	AdminWriteDSNEnv = "ESHU_API_ADMIN_WRITE_DSN"
	// AdminWriteMaxConnsEnv carries the admin writer ceiling.
	AdminWriteMaxConnsEnv = "ESHU_API_ADMIN_WRITE_MAX_CONNS"
	// AuditWriteDSNEnv carries the optional audit writer DSN.
	AuditWriteDSNEnv = "ESHU_API_AUDIT_WRITE_DSN"
	// AuditWriteMaxConnsEnv carries the audit writer ceiling.
	AuditWriteMaxConnsEnv = "ESHU_API_AUDIT_WRITE_MAX_CONNS"
)

// Default and minimum per-replica ceilings. The defaults sum to 22,
// or 24 with the audit pool: 12 + 6 + 4 (+ 2) <= 24.
const (
	// DefaultReadMaxConns is the read ceiling when the variable is unset.
	DefaultReadMaxConns = 12
	// DefaultAuthWriteMaxConns is the auth writer default ceiling.
	DefaultAuthWriteMaxConns = 6
	// DefaultAdminWriteMaxConns is the admin writer default ceiling.
	DefaultAdminWriteMaxConns = 4
	// DefaultAuditWriteMaxConns is the audit writer default ceiling.
	DefaultAuditWriteMaxConns = 2
	// MinReadMaxConns is the smallest read ceiling LoadConfig accepts.
	// It preserves the findings IaC dead-code concurrency floor of 4.
	MinReadMaxConns = 4
	// MinWriteMaxConns is the smallest writer ceiling LoadConfig
	// accepts. A pool of 1 serializes a lane per replica and can
	// deadlock a handler that takes a second connection.
	MinWriteMaxConns = 2
)

var roleOrder = [...]Role{Read, AuthWrite, AdminWrite, AuditWrite}

// AllRoles returns the closed role set in stable order. The slice is
// a copy.
func AllRoles() []Role { return append([]Role(nil), roleOrder[:]...) }

// Valid reports whether r is one of the four roles.
func (r Role) Valid() bool {
	switch r {
	case Read, AuthWrite, AdminWrite, AuditWrite:
		return true
	default:
		return false
	}
}

// String returns the role name.
func (r Role) String() string { return string(r) }

// DSNEnv is the variable that carries the role's DSN, or "" for an
// invalid role.
func (r Role) DSNEnv() string {
	switch r {
	case Read:
		return ReadDSNEnv
	case AuthWrite:
		return AuthWriteDSNEnv
	case AdminWrite:
		return AdminWriteDSNEnv
	case AuditWrite:
		return AuditWriteDSNEnv
	default:
		return ""
	}
}

// MaxConnsEnv is the variable that carries the role's ceiling, or ""
// for an invalid role.
func (r Role) MaxConnsEnv() string {
	switch r {
	case Read:
		return ReadMaxConnsEnv
	case AuthWrite:
		return AuthWriteMaxConnsEnv
	case AdminWrite:
		return AdminWriteMaxConnsEnv
	case AuditWrite:
		return AuditWriteMaxConnsEnv
	default:
		return ""
	}
}

// DefaultMaxConns is the ceiling used when the variable is unset, or
// 0 for an invalid role.
func (r Role) DefaultMaxConns() int {
	switch r {
	case Read:
		return DefaultReadMaxConns
	case AuthWrite:
		return DefaultAuthWriteMaxConns
	case AdminWrite:
		return DefaultAdminWriteMaxConns
	case AuditWrite:
		return DefaultAuditWriteMaxConns
	default:
		return 0
	}
}

// MinMaxConns is the smallest ceiling LoadConfig accepts for the
// role, or 0 for an invalid role.
func (r Role) MinMaxConns() int {
	switch r {
	case Read:
		return MinReadMaxConns
	case AuthWrite, AdminWrite, AuditWrite:
		return MinWriteMaxConns
	default:
		return 0
	}
}

// PoolLabel is the closed metrics label for the role's pool gauges,
// or "" for an invalid role.
func (r Role) PoolLabel() string {
	switch r {
	case Read:
		return "pg_read"
	case AuthWrite:
		return "pg_auth_write"
	case AdminWrite:
		return "pg_admin_write"
	case AuditWrite:
		return "pg_audit_write"
	default:
		return ""
	}
}

// AppName is the application_name a pool connection carries when the
// DSN leaves it out, or "" for an invalid role.
func (r Role) AppName() string {
	switch r {
	case Read:
		return "eshu-api-read"
	case AuthWrite:
		return "eshu-api-auth-write"
	case AdminWrite:
		return "eshu-api-admin-write"
	case AuditWrite:
		return "eshu-api-audit-write"
	default:
		return ""
	}
}

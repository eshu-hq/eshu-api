// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// roleConfig is one role's validated configuration. The parsed
// connection configuration carries the credential, so it stays
// unexported and every rendering omits it.
type roleConfig struct {
	role     Role
	maxConns int
	conn     *pgx.ConnConfig
}

func (c roleConfig) String() string {
	return fmt.Sprintf("pgpools.roleConfig{role=%s max_conns=%d}", c.role, c.maxConns)
}

// GoString keeps %#v from printing the parsed connection configuration.
func (c roleConfig) GoString() string { return c.String() }

// MarshalJSON keeps the credential out of JSON renderings.
func (c roleConfig) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Role     Role `json:"role"`
		MaxConns int  `json:"max_conns"`
	}{Role: c.role, MaxConns: c.maxConns})
}

// LogValue keeps slog from printing the parsed connection configuration.
func (c roleConfig) LogValue() slog.Value {
	return slog.GroupValue(slog.String("role", string(c.role)), slog.Int("max_conns", c.maxConns))
}

// Config is the validated configuration of the configured roles. The
// zero value configures nothing. It renders without any DSN text
// under every verb, JSON, and slog.
type Config struct {
	entries []roleConfig
}

// Configured lists the roles that have a DSN, in stable order.
func (c Config) Configured() []Role {
	out := make([]Role, 0, len(c.entries))
	for _, e := range c.entries {
		out = append(out, e.role)
	}
	return out
}

// Has reports whether role has a DSN.
func (c Config) Has(role Role) bool { return c.entry(role) != nil }

// MaxConns is the pool ceiling for role, or zero when role is not
// configured.
func (c Config) MaxConns(role Role) int {
	if e := c.entry(role); e != nil {
		return e.maxConns
	}
	return 0
}

// PerReplicaConns is the sum of the configured pool ceilings, the
// per-replica demand the pools add to the primary line.
func (c Config) PerReplicaConns() int {
	total := 0
	for _, e := range c.entries {
		total = poolbudget.SaturatingAdd(total, e.maxConns)
	}
	return total
}

func (c Config) entry(role Role) *roleConfig {
	for i := range c.entries {
		if c.entries[i].role == role {
			return &c.entries[i]
		}
	}
	return nil
}

func (c Config) String() string {
	return fmt.Sprintf("pgpools.Config{configured=%v per_replica_conns=%d}",
		c.Configured(), c.PerReplicaConns())
}

// GoString keeps %#v from printing any parsed connection configuration.
func (c Config) GoString() string { return c.String() }

// MarshalJSON renders only role names and ceilings, never a DSN.
func (c Config) MarshalJSON() ([]byte, error) {
	type entry struct {
		Role     Role `json:"role"`
		MaxConns int  `json:"max_conns"`
	}
	entries := make([]entry, 0, len(c.entries))
	for _, e := range c.entries {
		entries = append(entries, entry{Role: e.role, MaxConns: e.maxConns})
	}
	return json.Marshal(struct {
		Configured      []entry `json:"configured"`
		PerReplicaConns int     `json:"per_replica_conns"`
	}{Configured: entries, PerReplicaConns: c.PerReplicaConns()})
}

// LogValue keeps slog from printing any parsed connection configuration.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Any("configured", roleNames(c.Configured())),
		slog.Int("per_replica_conns", c.PerReplicaConns()),
	)
}

func roleNames(roles []Role) []string {
	out := make([]string, 0, len(roles))
	for _, r := range roles {
		out = append(out, string(r))
	}
	return out
}

// LoadConfig reads the eight pool variables. A nil getenv reads the
// process environment. A role with no DSN is simply absent from the
// result; zero configured roles is a valid empty Config.
//
// LoadConfig refuses: a MAX_CONNS value without its DSN, a DSN pgx
// cannot parse, a MAX_CONNS value that is not an integer from the
// role's minimum to poolbudget.PrimaryPerReplicaShare, two
// configured roles that resolve to the same effective role (see
// effectiveRole), and a summed per-replica demand the primary line
// refuses. No error echoes an environment value or wraps pgx parse
// text, which prints the user, host, and database.
func LoadConfig(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	var cfg Config
	identities := make(map[string]Role, len(roleOrder))
	for _, role := range roleOrder {
		rc, ok, err := loadRole(getenv, role)
		if err != nil {
			return Config{}, err
		}
		if !ok {
			continue
		}
		id := effectiveRole(rc.conn)
		if prev, dup := identities[id]; dup {
			return Config{}, fmt.Errorf("pgpools: %s and %s pools share a login identity", prev, role)
		}
		identities[id] = role
		cfg.entries = append(cfg.entries, rc)
	}
	if perReplica := cfg.PerReplicaConns(); perReplica > 0 {
		if err := poolbudget.PrimaryLine(perReplica).Validate(); err != nil {
			return Config{}, fmt.Errorf("pgpools: pool budget refused: %w", err)
		}
	}
	return cfg, nil
}

// effectiveRole is the session role a connection runs as: the DSN's
// role startup parameter when it names one, else the login user.
// pgx keeps DSN keys as written, so the lookup folds case the way
// connConfigFor folds search_path; an empty role value means the
// login user, and the resolved identifier is folded to lowercase to
// match PostgreSQL's case-insensitive unquoted role folding, making
// "postgres://U@h/db" and "postgres://u@h/db?ROLE=u" the same
// identity.
func effectiveRole(conn *pgx.ConnConfig) string {
	role, ok := conn.RuntimeParams["role"]
	if !ok {
		for k, v := range conn.RuntimeParams {
			if strings.EqualFold(k, "role") {
				role, ok = v, true
				break
			}
		}
	}
	if ok {
		role = strings.TrimSpace(role)
	}
	if !ok || role == "" {
		role = strings.TrimSpace(conn.User)
	}
	return strings.ToLower(role)
}

// loadRole reads one role's two variables. ok is false when the role
// has no DSN.
func loadRole(getenv func(string) string, role Role) (roleConfig, bool, error) {
	dsnEnv, maxEnv := role.DSNEnv(), role.MaxConnsEnv()
	dsn := strings.TrimSpace(getenv(dsnEnv))
	rawMax := strings.TrimSpace(getenv(maxEnv))
	if dsn == "" {
		if rawMax != "" {
			return roleConfig{}, false, fmt.Errorf("pgpools: %s is present but %s is empty", maxEnv, dsnEnv)
		}
		return roleConfig{}, false, nil
	}
	conn, err := pgx.ParseConfig(dsn)
	if err != nil {
		// Never wrap err: pgx parse text prints user, host, and database.
		return roleConfig{}, false, fmt.Errorf("pgpools: %s is not a parseable connection string", dsnEnv)
	}
	maxConns := role.DefaultMaxConns()
	if rawMax != "" {
		share := poolbudget.PrimaryPerReplicaShare()
		n, err := strconv.Atoi(rawMax)
		if err != nil || n < role.MinMaxConns() || n > share {
			return roleConfig{}, false, fmt.Errorf("pgpools: %s must be an integer from %d to %d",
				maxEnv, role.MinMaxConns(), share)
		}
		maxConns = n
	}
	return roleConfig{role: role, maxConns: maxConns, conn: conn}, true, nil
}

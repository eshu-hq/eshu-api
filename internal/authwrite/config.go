// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// poolConfig is one pool's validated configuration. The parsed
// connection configuration carries the credential, so it stays
// unexported and every rendering omits it.
type poolConfig struct {
	pool     Pool
	maxConns int
	conn     *pgx.ConnConfig
}

func (c poolConfig) String() string {
	return fmt.Sprintf("authwrite.poolConfig{pool=%s max_conns=%d}", c.pool, c.maxConns)
}

// GoString keeps %#v from printing the parsed connection configuration.
func (c poolConfig) GoString() string { return c.String() }

// LogValue keeps slog from printing the parsed connection configuration.
func (c poolConfig) LogValue() slog.Value {
	return slog.GroupValue(slog.String("pool", string(c.pool)), slog.Int("max_conns", c.maxConns))
}

// Config is the validated auth library pool configuration. The zero
// value is an empty configuration. It renders without any DSN text under
// every verb, JSON, and slog.
type Config struct {
	entries []poolConfig
	absent  []Pool
}

// Configured lists the pools that have a DSN, in stable order.
func (c Config) Configured() []Pool {
	out := make([]Pool, 0, len(c.entries))
	for _, e := range c.entries {
		out = append(out, e.pool)
	}
	return out
}

// Absent lists the pools that have no DSN, in stable order. An absent
// pool is fail-closed: the wiring never serves a route that needs it.
func (c Config) Absent() []Pool { return append([]Pool(nil), c.absent...) }

// PerReplicaConns is the sum of the configured pool ceilings, the
// per-replica demand this package adds to the primary line.
func (c Config) PerReplicaConns() int {
	total := 0
	for _, e := range c.entries {
		total = poolbudget.SaturatingAdd(total, e.maxConns)
	}
	return total
}

// MaxConns is the ceiling for p, or zero when p is not configured.
func (c Config) MaxConns(p Pool) int {
	for _, e := range c.entries {
		if e.pool == p {
			return e.maxConns
		}
	}
	return 0
}

func (c Config) String() string {
	return fmt.Sprintf("authwrite.Config{configured=%v absent=%v per_replica_conns=%d}",
		c.Configured(), c.absent, c.PerReplicaConns())
}

// GoString keeps %#v from printing the parsed connection configuration.
func (c Config) GoString() string { return c.String() }

// LogValue keeps slog from printing the parsed connection configuration.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Any("configured", Names(c.Configured())),
		slog.Any("absent", Names(c.absent)),
		slog.Int("per_replica_conns", c.PerReplicaConns()),
	)
}

// Names renders pools as plain strings, for log attributes.
func Names(pools []Pool) []string {
	out := make([]string, 0, len(pools))
	for _, p := range pools {
		out = append(out, string(p))
	}
	return out
}

// LoadConfig reads every pool's variables. A nil getenv reads the process
// environment.
//
// A pool with no DSN is listed by Config.Absent, never refused. The boot
// refuses: a MAX_CONNS value without a DSN, a MAX_CONNS value that is not
// an integer from MinMaxConns to the server ceiling, a DSN pgx cannot
// parse, any two pools on one login identity, and a primary-line budget
// overflow. No error echoes an environment value or wraps pgx parse
// text, which prints the user, host, and database.
func LoadConfig(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	var cfg Config
	identities := make(map[string]Pool, len(order))
	for _, p := range order {
		pc, ok, err := loadPool(getenv, p)
		if err != nil {
			return Config{}, err
		}
		if !ok {
			cfg.absent = append(cfg.absent, p)
			continue
		}
		id := pc.conn.User + "\x00" + pc.conn.RuntimeParams["role"]
		if prev, dup := identities[id]; dup {
			return Config{}, fmt.Errorf("authwrite: %s and %s pools share a login identity", prev, p)
		}
		identities[id] = p
		cfg.entries = append(cfg.entries, pc)
	}
	if perReplica := cfg.PerReplicaConns(); perReplica > 0 {
		if err := poolbudget.PrimaryLine(perReplica).Validate(); err != nil {
			return Config{}, fmt.Errorf("authwrite: auth library pool budget refused: %w", err)
		}
	}
	return cfg, nil
}

// loadPool reads one pool's variables. ok is false when the pool has no
// DSN.
func loadPool(getenv func(string) string, p Pool) (poolConfig, bool, error) {
	dsn := strings.TrimSpace(getenv(p.DSNEnv()))
	rawMax := strings.TrimSpace(getenv(p.MaxConnsEnv()))
	if dsn == "" {
		if rawMax != "" {
			return poolConfig{}, false, fmt.Errorf("authwrite: %s is present but %s is empty", p.MaxConnsEnv(), p.DSNEnv())
		}
		return poolConfig{}, false, nil
	}
	conn, err := pgx.ParseConfig(dsn)
	if err != nil {
		// Never wrap err: pgx parse text prints user, host, and database.
		return poolConfig{}, false, fmt.Errorf("authwrite: %s is not a parseable connection string", p.DSNEnv())
	}
	maxConns := p.DefaultMaxConns()
	if rawMax != "" {
		// The upper bound keeps the budget arithmetic from overflowing;
		// the budget itself refuses far below it.
		n, err := strconv.Atoi(rawMax)
		if err != nil || n < MinMaxConns || n > poolbudget.PrimaryServerMaxConnections {
			return poolConfig{}, false, fmt.Errorf("authwrite: %s must be an integer from %d to %d",
				p.MaxConnsEnv(), MinMaxConns, poolbudget.PrimaryServerMaxConnections)
		}
		maxConns = n
	}
	return poolConfig{pool: p, maxConns: maxConns, conn: conn}, true, nil
}

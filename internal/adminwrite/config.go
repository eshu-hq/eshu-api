// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// opConfig is one operation's validated configuration. The parsed
// connection configuration carries the credential, so it stays unexported
// and every rendering omits it.
type opConfig struct {
	op       Operation
	maxConns int
	conn     *pgx.ConnConfig
}

func (c opConfig) String() string {
	return fmt.Sprintf("adminwrite.opConfig{operation=%s max_conns=%d}", c.op, c.maxConns)
}

// GoString keeps %#v from printing the parsed connection configuration.
func (c opConfig) GoString() string { return c.String() }

// LogValue keeps slog from printing the parsed connection configuration.
func (c opConfig) LogValue() slog.Value {
	return slog.GroupValue(slog.String("operation", string(c.op)), slog.Int("max_conns", c.maxConns))
}

// Config is the validated writer configuration for the enabled operations.
// The zero value is an empty configuration. It renders without any DSN
// text under every verb, JSON, and slog.
type Config struct {
	ops     []opConfig
	missing []Operation
	// audit is the governance audit pool, read only under WithAuditPool;
	// nil when absent.
	audit *opConfig
}

// Configured lists the operations that have a DSN, in stable order.
func (c Config) Configured() []Operation {
	out := make([]Operation, 0, len(c.ops))
	for _, o := range c.ops {
		out = append(out, o.op)
	}
	return out
}

// Missing lists the enabled operations that have no DSN, in stable order.
// The wiring answers a local 503 for them instead of refusing the boot.
func (c Config) Missing() []Operation {
	return append([]Operation(nil), c.missing...)
}

// PerReplicaConns is the sum of the configured pool ceilings, the
// per-replica demand this package adds to the primary line.
func (c Config) PerReplicaConns() int {
	total := 0
	for _, o := range c.ops {
		total = poolbudget.SaturatingAdd(total, o.maxConns)
	}
	if c.audit != nil {
		total = poolbudget.SaturatingAdd(total, c.audit.maxConns)
	}
	return total
}

// MaxConns is the pool ceiling for op, or zero when op is not configured.
func (c Config) MaxConns(op Operation) int {
	for _, o := range c.ops {
		if o.op == op {
			return o.maxConns
		}
	}
	return 0
}

func (c Config) String() string {
	return fmt.Sprintf("adminwrite.Config{configured=%v missing=%v audit=%v per_replica_conns=%d}",
		c.Configured(), c.missing, c.AuditConfigured(), c.PerReplicaConns())
}

// GoString keeps %#v from printing the parsed connection configuration.
func (c Config) GoString() string { return c.String() }

// LogValue keeps slog from printing the parsed connection configuration.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Any("configured", names(c.Configured())),
		slog.Any("missing", names(c.missing)),
		slog.Bool("audit", c.AuditConfigured()),
		slog.Int("per_replica_conns", c.PerReplicaConns()),
	)
}

func names(ops []Operation) []string {
	out := make([]string, 0, len(ops))
	for _, o := range ops {
		out = append(out, string(o))
	}
	return out
}

// LoadConfig reads the writer environment for the enabled operations only.
// A nil getenv reads the process environment. An empty enabled list reads
// nothing and returns an empty Config.
//
// An enabled operation with no DSN is listed by Config.Missing, not
// refused. The boot refuses: an unknown or duplicate operation, a
// MAX_CONNS value without a DSN, a MAX_CONNS value that is not an integer
// from MinMaxConns to the primary's max_connections, a DSN pgx cannot
// parse, two operations that resolve to the same login identity, and a
// budget overflow. With WithAuditPool and at least one enabled operation it
// also reads AuditDSNEnv and AuditMaxConnsEnv under the same rules; the
// audit login must differ from every operation login, and its ceiling joins
// the budget. No error
// echoes an environment value or wraps pgx parse text, which prints the
// user, host, and database.
func LoadConfig(getenv func(string) string, enabled []Operation, opts ...LoadOption) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	var o loadOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	want := make(map[Operation]bool, len(enabled))
	for _, op := range enabled {
		if !op.Valid() {
			return Config{}, fmt.Errorf("adminwrite: unknown operation %q", string(op))
		}
		if want[op] {
			return Config{}, fmt.Errorf("adminwrite: operation %s enabled twice", op)
		}
		want[op] = true
	}

	var cfg Config
	identities := make(map[string]Operation, len(enabled))
	for _, op := range operations {
		if !want[op] {
			continue
		}
		oc, ok, err := loadOperation(getenv, op)
		if err != nil {
			return Config{}, err
		}
		if !ok {
			cfg.missing = append(cfg.missing, op)
			continue
		}
		id := loginIdentity(oc)
		if prev, dup := identities[id]; dup {
			return Config{}, fmt.Errorf("adminwrite: operations %s and %s share a login identity", prev, op)
		}
		identities[id] = op
		cfg.ops = append(cfg.ops, oc)
	}
	if o.audit && len(want) > 0 {
		ac, ok, err := loadPool(getenv, auditPool, AuditDSNEnv, AuditMaxConnsEnv, DefaultAuditMaxConns)
		if err != nil {
			return Config{}, err
		}
		if ok {
			if prev, dup := identities[loginIdentity(ac)]; dup {
				return Config{}, fmt.Errorf("adminwrite: operation %s and the audit pool share a login identity", prev)
			}
			cfg.audit = &ac
		}
	}
	if perReplica := cfg.PerReplicaConns(); perReplica > 0 {
		if err := poolbudget.PrimaryLine(perReplica).Validate(); err != nil {
			return Config{}, fmt.Errorf("adminwrite: writer pool budget refused: %w", err)
		}
	}
	return cfg, nil
}

// loginIdentity is the parsed user plus the role runtime parameter.
func loginIdentity(oc opConfig) string {
	return oc.conn.User + "\x00" + oc.conn.RuntimeParams["role"]
}

// loadOperation reads one operation's variables. ok is false when the
// operation has no DSN.
func loadOperation(getenv func(string) string, op Operation) (opConfig, bool, error) {
	return loadPool(getenv, op, op.DSNEnv(), op.MaxConnsEnv(), DefaultMaxConns)
}

// loadPool reads one pool's two variables. ok is false when the pool has
// no DSN.
func loadPool(getenv func(string) string, op Operation, dsnEnv, maxEnv string, defaultMax int) (opConfig, bool, error) {
	dsn := strings.TrimSpace(getenv(dsnEnv))
	rawMax := strings.TrimSpace(getenv(maxEnv))
	if dsn == "" {
		if rawMax != "" {
			return opConfig{}, false, fmt.Errorf("adminwrite: %s is present but %s is empty", maxEnv, dsnEnv)
		}
		return opConfig{}, false, nil
	}
	conn, err := pgx.ParseConfig(dsn)
	if err != nil {
		// Never wrap err: pgx parse text prints user, host, and database.
		return opConfig{}, false, fmt.Errorf("adminwrite: %s is not a parseable connection string", dsnEnv)
	}
	maxConns := defaultMax
	if rawMax != "" {
		// The upper bound keeps the budget arithmetic from overflowing;
		// the budget itself refuses far below it. The refusal names the
		// variable only, never the value.
		n, err := strconv.Atoi(rawMax)
		if err != nil || n < MinMaxConns || n > poolbudget.PrimaryServerMaxConnections {
			return opConfig{}, false, fmt.Errorf("adminwrite: %s must be an integer from %d to %d",
				maxEnv, MinMaxConns, poolbudget.PrimaryServerMaxConnections)
		}
		maxConns = n
	}
	return opConfig{op: op, maxConns: maxConns, conn: conn}, true, nil
}

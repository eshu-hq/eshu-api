// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// Environment, sizing, and naming of the semantic search reader pool. The floor
// is 2 for consistency with sibling reader pools: 1 serializes the lane per
// replica. Ceilings above MinMaxConns are capped by PrimaryServerMaxConnections.
const (
	// DSNEnv names the reader role's connection string (a secret). It is read
	// only when ESHU_API_SEMANTIC_SEARCH_COMPUTE is enabled and boot validation
	// reaches the reader open step.
	DSNEnv = "ESHU_API_SEARCH_READ_DSN"
	// MaxConnsEnv names the pool ceiling. LoadConfig refuses it without DSNEnv.
	MaxConnsEnv = "ESHU_API_SEARCH_READ_MAX_CONNS"
	// DefaultMaxConns is the ceiling when MaxConnsEnv is unset.
	DefaultMaxConns = 2
	// MinMaxConns is the smallest ceiling LoadConfig accepts.
	MinMaxConns = 2
	// PoolName is the pool label of the eshu_api_db_pool_* gauges and the
	// connect-failure counter.
	PoolName = "search_read"
	// ReaderRole is the suggested login role of the pool, the name census grant
	// rows render to. The DSN may name any role holding Grants.
	ReaderRole = "eshu_api_search_read"
)

// Config is the validated semantic search reader pool configuration. The zero
// value is an absent configuration. The parsed connection configuration carries
// the credential, so it stays unexported and every fmt/JSON/slog rendering
// omits it.
type Config struct {
	parsed   *pgx.ConnConfig
	maxConns int
}

// LoadConfig reads DSNEnv and MaxConnsEnv. A nil getenv reads os.Getenv. An
// unset DSN is an absent configuration, not an error. LoadConfig refuses
// MaxConnsEnv without a DSN, an unparseable DSN, and a ceiling outside
// [MinMaxConns, poolbudget.PrimaryServerMaxConnections]. No error echoes an
// environment value or wraps pgx parse text.
func LoadConfig(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	rawDSN := strings.TrimSpace(getenv(DSNEnv))
	rawMax := strings.TrimSpace(getenv(MaxConnsEnv))
	if rawDSN == "" {
		if rawMax != "" {
			return Config{}, fmt.Errorf("searchread: %s set without %s", MaxConnsEnv, DSNEnv)
		}
		return Config{}, nil
	}
	parsed, err := pgx.ParseConfig(rawDSN)
	if err != nil {
		// pgx.ParseConfig errors can embed DSN details; never wrap or echo them.
		return Config{}, fmt.Errorf("searchread: invalid %s", DSNEnv)
	}
	maxConns := DefaultMaxConns
	if rawMax != "" {
		n, err := strconv.Atoi(rawMax)
		if err != nil || n < MinMaxConns || n > poolbudget.PrimaryServerMaxConnections {
			return Config{}, fmt.Errorf("searchread: %s must be an integer between %d and %d", MaxConnsEnv, MinMaxConns, poolbudget.PrimaryServerMaxConnections)
		}
		maxConns = n
	}
	if parsed == nil {
		return Config{}, errors.New("searchread: parsed DSN is nil")
	}
	return Config{parsed: parsed, maxConns: maxConns}, nil
}

// Configured reports whether DSNEnv was set.
func (c Config) Configured() bool {
	return c.parsed != nil
}

// MaxConns is the pool ceiling, or zero when the pool is absent.
func (c Config) MaxConns() int {
	return c.maxConns
}

// String renders the configuration without any DSN text.
func (c Config) String() string {
	return fmt.Sprintf("searchread.Config{configured:%t max_conns:%d}", c.Configured(), c.maxConns)
}

// GoString keeps %#v from printing the parsed connection configuration.
func (c Config) GoString() string {
	return c.String()
}

// MarshalJSON renders configured and max_conns only, never the DSN.
func (c Config) MarshalJSON() ([]byte, error) {
	return fmt.Appendf(nil, `{"configured":%t,"max_conns":%d}`, c.Configured(), c.maxConns), nil
}

// LogValue keeps slog from printing the parsed connection configuration.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Bool("configured", c.Configured()),
		slog.Int("max_conns", c.maxConns),
	)
}

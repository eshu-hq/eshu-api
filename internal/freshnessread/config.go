// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package freshnessread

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

const (
	// DSNEnv names the PostgreSQL DSN environment variable for the
	// freshness reader pool.
	DSNEnv = "ESHU_API_FRESHNESS_READ_DSN"
	// MaxConnsEnv names the environment variable controlling the
	// freshness reader pool's per-replica connection ceiling.
	MaxConnsEnv = "ESHU_API_FRESHNESS_READ_MAX_CONNS"
	// PoolName identifies the freshness reader pool in telemetry and
	// diagnostics.
	PoolName = "freshness_read"
	// ReaderRole is the least-privilege PostgreSQL role expected for
	// the freshness reader pool.
	ReaderRole = "eshu_api_freshness_read"
	// ReadSpanName labels PostgreSQL query spans emitted on the
	// freshness reader pool.
	ReadSpanName = "freshness read"
	// DefaultMaxConns is the default per-replica connection ceiling of
	// the freshness reader pool.
	DefaultMaxConns = poolbudget.FreshnessReadConns
	// MinMaxConns is the minimum allowed per-replica connection ceiling.
	MinMaxConns = 2

	appName = "eshu-api-freshness-read"
)

// Config holds the validated configuration for opening the freshness
// reader pool. Its formatted, JSON, and slog representations redact
// connection credentials.
type Config struct {
	conn     *pgx.ConnConfig
	maxConns int
}

// LoadConfig reads DSNEnv and MaxConnsEnv from getenv (defaulting to
// os.Getenv when getenv is nil) and validates both without leaking DSN
// secrets in error messages.
func LoadConfig(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	rawDSN := strings.TrimSpace(getenv(DSNEnv))
	rawMax := strings.TrimSpace(getenv(MaxConnsEnv))
	if rawDSN == "" {
		if rawMax != "" {
			return Config{}, fmt.Errorf("%s is set without %s", MaxConnsEnv, DSNEnv)
		}
		return Config{}, nil
	}
	conn, err := pgx.ParseConfig(rawDSN)
	if err != nil {
		return Config{}, fmt.Errorf("%s is invalid", DSNEnv)
	}
	maxConns := DefaultMaxConns
	if rawMax != "" {
		parsed, err := strconv.Atoi(rawMax)
		if err != nil {
			return Config{}, fmt.Errorf("%s must be an integer between %d and %d", MaxConnsEnv, MinMaxConns, poolbudget.PrimaryServerMaxConnections)
		}
		if parsed < MinMaxConns || parsed > poolbudget.PrimaryServerMaxConnections {
			return Config{}, fmt.Errorf("%s (%d) must be between %d and %d", MaxConnsEnv, parsed, MinMaxConns, poolbudget.PrimaryServerMaxConnections)
		}
		maxConns = parsed
	}
	return Config{conn: conn, maxConns: maxConns}, nil
}

// Configured reports whether a DSN was supplied.
func (c Config) Configured() bool {
	return c.conn != nil
}

// MaxConns reports the validated per-replica connection ceiling, or 0
// when unconfigured.
func (c Config) MaxConns() int {
	return c.maxConns
}

// String returns a redacted summary safe for logs and formatting.
func (c Config) String() string {
	return fmt.Sprintf("freshnessread.Config{configured:%t, max_conns:%d}", c.Configured(), c.maxConns)
}

// GoString returns a redacted Go-syntax representation so %#v never
// exposes connection credentials.
func (c Config) GoString() string {
	return c.String()
}

// MarshalJSON marshals only non-sensitive configuration fields.
func (c Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Configured bool `json:"configured"`
		MaxConns   int  `json:"max_conns"`
	}{
		Configured: c.Configured(),
		MaxConns:   c.maxConns,
	})
}

// LogValue redacts connection details in structured logs.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Bool("configured", c.Configured()),
		slog.Int("max_conns", c.maxConns),
	)
}

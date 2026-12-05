// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicecatalogread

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

// Environment, sizing, and naming of the service-catalog reader pool.
// The floor is 2 for the same reason as the sibling reader pools: a pool
// of 1 serializes the lane per replica.
const (
	// DSNEnv names the reader role's connection string (a secret). It is
	// read only when boot asks for the service-catalog reader.
	DSNEnv = "ESHU_API_SERVICE_CATALOG_READ_DSN"
	// MaxConnsEnv names the pool ceiling. LoadConfig refuses it without
	// DSNEnv.
	MaxConnsEnv = "ESHU_API_SERVICE_CATALOG_READ_MAX_CONNS"
	// DefaultMaxConns is the ceiling when MaxConnsEnv is unset.
	DefaultMaxConns = 2
	// MinMaxConns is the smallest ceiling LoadConfig accepts.
	MinMaxConns = 2
	// PoolName is the pool label of the eshu_api_db_pool_* gauges and the
	// connect-failure counter.
	PoolName = "service_catalog_read"
	// ReaderRole is the suggested login role of the pool, the name the
	// census grant rows render to. The DSN may name any role holding
	// Grants; this constant only pins the suggested name.
	ReaderRole = "eshu_api_service_catalog_read"
	// appName fills application_name when the DSN leaves it out.
	appName = "eshu-api-service-catalog-read"
)

// readSpanName is the store span every statement on the pool emits.
const readSpanName = "service catalog read"

// Config is the validated reader pool configuration. The zero value is an
// absent configuration. The parsed connection configuration carries the
// credential, so it stays unexported and every rendering (each fmt verb,
// JSON, and slog) omits it.
type Config struct {
	conn     *pgx.ConnConfig
	maxConns int
}

// Configured reports whether DSNEnv was set.
func (c Config) Configured() bool { return c.conn != nil }

// MaxConns is the pool ceiling, or zero when the pool is absent. It is the
// per-replica demand the pool adds to the primary line.
func (c Config) MaxConns() int {
	if c.conn == nil {
		return 0
	}
	return c.maxConns
}

// String renders the configuration without any DSN text.
func (c Config) String() string {
	return fmt.Sprintf("servicecatalogread.Config{configured=%v max_conns=%d}", c.Configured(), c.MaxConns())
}

// GoString keeps %#v from printing the parsed connection configuration.
func (c Config) GoString() string { return c.String() }

// MarshalJSON renders the configured flag and the ceiling, never the DSN.
func (c Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Configured bool `json:"configured"`
		MaxConns   int  `json:"max_conns"`
	}{c.Configured(), c.MaxConns()})
}

// LogValue keeps slog from printing the parsed connection configuration.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(slog.Bool("configured", c.Configured()), slog.Int("max_conns", c.MaxConns()))
}

// LoadConfig reads DSNEnv and MaxConnsEnv. A nil getenv reads the process
// environment. An unset DSN is an absent configuration, not an error.
// LoadConfig refuses MaxConnsEnv without a DSN, an unparseable DSN, and
// a ceiling outside MinMaxConns..poolbudget.PrimaryServerMaxConnections.
// No error echoes an environment value or wraps pgx parse text.
func LoadConfig(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	dsn := strings.TrimSpace(getenv(DSNEnv))
	rawMax := strings.TrimSpace(getenv(MaxConnsEnv))
	if dsn == "" {
		if rawMax != "" {
			return Config{}, fmt.Errorf("servicecatalogread: %s is present but %s is empty", MaxConnsEnv, DSNEnv)
		}
		return Config{}, nil
	}
	conn, err := pgx.ParseConfig(dsn)
	if err != nil {
		// Never wrap err: pgx parse text prints user, host, and database.
		return Config{}, fmt.Errorf("servicecatalogread: %s is not a parseable connection string", DSNEnv)
	}
	maxConns := DefaultMaxConns
	if rawMax != "" {
		n, err := strconv.Atoi(rawMax)
		if err != nil || n < MinMaxConns || n > poolbudget.PrimaryServerMaxConnections {
			return Config{}, fmt.Errorf("servicecatalogread: %s must be an integer from %d to %d",
				MaxConnsEnv, MinMaxConns, poolbudget.PrimaryServerMaxConnections)
		}
		maxConns = n
	}
	return Config{conn: conn, maxConns: maxConns}, nil
}

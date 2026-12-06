// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicesread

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

// Environment, sizing, and naming of the services reader pool. The floor
// is 2 so a single replica never serializes concurrent requests.
const (
	// DSNEnv names the reader role's connection string (a secret). It is
	// read only when ESHU_API_SERVICES_COMPUTE or either workloads compute
	// flag (ESHU_API_WORKLOADS_CONTEXT_COMPUTE,
	// ESHU_API_WORKLOADS_STORY_COMPUTE) is on.
	DSNEnv = "ESHU_API_SERVICES_READ_DSN"
	// MaxConnsEnv names the pool ceiling. It is refused without DSNEnv.
	MaxConnsEnv = "ESHU_API_SERVICES_READ_MAX_CONNS"
	// DefaultMaxConns is the ceiling when MaxConnsEnv is unset.
	DefaultMaxConns = 2
	// MinMaxConns is the smallest ceiling LoadConfig accepts.
	MinMaxConns = 2
	// PoolName is the pool label of the eshu_api_db_pool_* gauges and the
	// connect-failure counter.
	PoolName = "services_read"
	// ReaderRole is the suggested login role of the pool, the name the
	// census grant rows render to. The DSN may name any role holding
	// Grants; this constant only pins the suggested name.
	ReaderRole = "eshu_api_services_read"
	// ReadSpanName is the store-span label emitted per PG query on this
	// pool via codeflowread.WrapConnectorWithName.
	ReadSpanName = "services read"
	// appName fills application_name when the DSN leaves it out.
	appName = "eshu-api-services-read"
)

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
	return fmt.Sprintf("servicesread.Config{configured=%v max_conns=%d}", c.Configured(), c.MaxConns())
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
// environment. An unset DSN is an absent configuration, not an error: the
// boot reports it as the missing piece. The boot refuses MaxConnsEnv
// without a DSN, a DSN pgx cannot parse, and a ceiling that is not an
// integer from MinMaxConns to the primary's max_connections. LoadConfig
// errors echo no environment value and wrap no pgx parse text.
func LoadConfig(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	dsn := strings.TrimSpace(getenv(DSNEnv))
	rawMax := strings.TrimSpace(getenv(MaxConnsEnv))
	if dsn == "" {
		if rawMax != "" {
			return Config{}, fmt.Errorf("servicesread: %s is present but %s is empty", MaxConnsEnv, DSNEnv)
		}
		return Config{}, nil
	}
	conn, err := pgx.ParseConfig(dsn)
	if err != nil {
		// Never wrap err: pgx parse text prints user, host, and database.
		return Config{}, fmt.Errorf("servicesread: %s is not a parseable connection string", DSNEnv)
	}
	maxConns := DefaultMaxConns
	if rawMax != "" {
		n, err := strconv.Atoi(rawMax)
		if err != nil || n < MinMaxConns || n > poolbudget.PrimaryServerMaxConnections {
			return Config{}, fmt.Errorf("servicesread: %s must be an integer from %d to %d",
				MaxConnsEnv, MinMaxConns, poolbudget.PrimaryServerMaxConnections)
		}
		maxConns = n
	}
	return Config{conn: conn, maxConns: maxConns}, nil
}

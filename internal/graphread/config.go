// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Environment inputs for the graph-read lane. They are this lane's own
// names: the legacy NEO4J_* variables and ESHU_GRAPH_BACKEND are never
// read here and never count as consent.
const (
	// EnvURI is the Bolt URI; setting it is the opt-in.
	EnvURI = "ESHU_API_GRAPH_READ_URI"
	// EnvUsername is the graph user name. On Neo4j Enterprise or Aura it
	// should carry a read-only role; Community Edition has no roles.
	EnvUsername = "ESHU_API_GRAPH_READ_USERNAME"
	// EnvPassword is that user's password. It travels by environment
	// only and is never rendered.
	EnvPassword = "ESHU_API_GRAPH_READ_PASSWORD"
	// EnvDatabase pins the database every session targets. It is required.
	EnvDatabase = "ESHU_API_GRAPH_READ_DATABASE"
	// EnvMaxConns optionally lowers the pool size and concurrency cap
	// below DefaultMaxConns; it can never raise them past the budget.
	EnvMaxConns = "ESHU_API_GRAPH_READ_MAX_CONNS"
)

// RequiredBackend is the only graph backend value under which the opt-in
// is honored. The loader receives the backend as an input parameter.
const RequiredBackend = "neo4j"

// systemDatabase is the Neo4j administrative database, refused at config
// validation: this lane reads the graph and nothing else.
const systemDatabase = "system"

// allowedSchemes are the Bolt URI schemes the driver understands.
var allowedSchemes = map[string]bool{
	"bolt": true, "bolt+s": true, "bolt+ssc": true,
	"neo4j": true, "neo4j+s": true, "neo4j+ssc": true,
}

// Config is the validated graph-read configuration. PoolSize and
// ConcurrencyCap are separate fields so Validate can prove they match even
// for a hand-built value.
type Config struct {
	URI            string
	Username       string
	Password       string
	Database       string
	PoolSize       int
	ConcurrencyCap int
}

// String redacts the password so a stray %v or %s cannot leak it.
func (c Config) String() string {
	return fmt.Sprintf("graphread.Config{URI:%s Username:%s Password:<redacted> Database:%s PoolSize:%d ConcurrencyCap:%d}",
		c.URI, c.Username, c.Database, c.PoolSize, c.ConcurrencyCap)
}

// GoString redacts the password for %#v.
func (c Config) GoString() string { return c.String() }

// Validate fails closed on any configuration the lane must not run with.
// No returned error text includes the password or the raw URI.
func (c Config) Validate() error {
	if err := validateURI(c.URI); err != nil {
		return err
	}
	if strings.TrimSpace(c.Username) == "" {
		return fmt.Errorf("graphread: %s is required when the lane is enabled", EnvUsername)
	}
	if c.Password == "" {
		return fmt.Errorf("graphread: %s is required when the lane is enabled", EnvPassword)
	}
	db := strings.TrimSpace(c.Database)
	if db == "" {
		return fmt.Errorf("graphread: %s is required when the lane is enabled", EnvDatabase)
	}
	if strings.EqualFold(db, systemDatabase) {
		return fmt.Errorf("graphread: %s must not name the %q database", EnvDatabase, systemDatabase)
	}
	budget := Budget{
		PoolSize: c.PoolSize, ConcurrencyCap: c.ConcurrencyCap,
		MaxReplicas: BudgetMaxReplicas, SurgeReplicas: BudgetSurgeReplicas, FleetCeiling: FleetConnCeiling,
	}
	return budget.Validate()
}

// validateURI checks scheme and host without echoing the value, and
// refuses embedded credentials: they would bypass the password redaction.
func validateURI(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("graphread: %s is required when the lane is enabled", EnvURI)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("graphread: %s is not a valid URI", EnvURI)
	}
	if !allowedSchemes[parsed.Scheme] {
		return fmt.Errorf("graphread: %s scheme must be one of bolt, bolt+s, bolt+ssc, neo4j, neo4j+s, neo4j+ssc", EnvURI)
	}
	if parsed.Host == "" {
		return fmt.Errorf("graphread: %s has no host", EnvURI)
	}
	if parsed.User != nil {
		return fmt.Errorf("graphread: %s must not embed credentials; use %s and %s", EnvURI, EnvUsername, EnvPassword)
	}
	return nil
}

// LoadConfig reads the lane's own environment. It returns enabled=false
// with no error when no lane variable is set. Any lane variable set
// without a URI, or an enabled lane with the graph backend not neo4j, an
// incomplete credential set, a system database, or an oversized pool,
// fails closed. A nil getenv reads the process environment.
func LoadConfig(getenv func(string) string, graphBackend string) (Config, bool, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	read := func(name string) string { return strings.TrimSpace(getenv(name)) }
	uri, user, pass := read(EnvURI), read(EnvUsername), getenv(EnvPassword)
	database, rawConns := read(EnvDatabase), read(EnvMaxConns)

	if uri == "" && user == "" && strings.TrimSpace(pass) == "" && database == "" && rawConns == "" {
		return Config{}, false, nil
	}
	if uri == "" {
		return Config{}, false, fmt.Errorf("graphread: %s is required when any other ESHU_API_GRAPH_READ_* variable is set", EnvURI)
	}
	if strings.TrimSpace(graphBackend) != RequiredBackend {
		return Config{}, false, fmt.Errorf("graphread: %s enables the lane but the graph backend is not %q", EnvURI, RequiredBackend)
	}
	conns := DefaultMaxConns
	if rawConns != "" {
		parsed, err := strconv.Atoi(rawConns)
		if err != nil || parsed <= 0 {
			return Config{}, false, fmt.Errorf("graphread: %s must be a positive integer", EnvMaxConns)
		}
		conns = parsed
	}
	cfg := Config{
		URI: uri, Username: user, Password: pass, Database: database,
		PoolSize: conns, ConcurrencyCap: conns,
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, false, err
	}
	return cfg, true, nil
}

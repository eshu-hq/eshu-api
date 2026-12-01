// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// Design defaults, not measured values.
const (
	connectTimeout  = 5 * time.Second
	connMaxIdleTime = 5 * time.Minute
	connMaxLifetime = 30 * time.Minute
	appNamePrefix   = "eshu-api-adminwrite-"
)

// The search path every primary-line session starts with. Core's trigger
// functions resolve unqualified names and core's least-privilege proof
// runs under this value, so it is forced, not defaulted.
const (
	searchPathParam = "search_path"
	searchPathValue = "public"
)

// Pools holds one lazily connecting *sql.DB per configured operation, and
// the audit pool when the Config carries one.
type Pools struct {
	dbs      map[Operation]*sql.DB
	maxes    map[Operation]int
	audit    *sql.DB
	auditMax int
}

// Open builds one pool per configured operation, plus the audit pool when
// cfg carries one. It never dials and never pings: sql.OpenDB connects on
// first use, so a primary outage cannot block API boot. An empty Config
// opens nothing. A failure closes every pool already built.
func Open(cfg Config, opts ...OpenOption) (*Pools, error) {
	var o openOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	p := &Pools{
		dbs:   make(map[Operation]*sql.DB, len(cfg.ops)),
		maxes: make(map[Operation]int, len(cfg.ops)),
	}
	open := func(oc opConfig) (*sql.DB, error) {
		if oc.conn == nil {
			return nil, fmt.Errorf("adminwrite: %s has no connection configuration", oc.op)
		}
		op := oc.op
		return openPinned(oc.conn, appNamePrefix+string(op), oc.maxConns, func(err error) error {
			return newConnectError(op, err)
		}, o.connector)
	}
	for _, oc := range cfg.ops {
		db, err := open(oc)
		if err != nil {
			_ = p.Close()
			return nil, err
		}
		p.dbs[oc.op] = db
		p.maxes[oc.op] = oc.maxConns
	}
	if cfg.audit != nil {
		db, err := open(*cfg.audit)
		if err != nil {
			_ = p.Close()
			return nil, err
		}
		p.audit, p.auditMax = db, cfg.audit.maxConns
	}
	return p, nil
}

// OpenPinned opens one lazily connecting, primary-pinned pool over a
// parsed connection configuration. It is the shared seam for every
// primary-line pool family (this package and internal/authwrite), so
// the pin has one implementation. It never dials. appName fills
// application_name when the DSN leaves it out. Every connection starts
// with search_path=public; a search_path in the DSN under any key case,
// in its options, on the role, or on the database does not change it, and
// a differently cased options key fails the connect. maxConns sets both the
// open and idle ceilings. wrap turns each connect error into the
// caller's redacted error; a nil wrap, or a wrap that returns nil,
// passes the driver error through. parsed must not be nil and is never
// mutated.
func OpenPinned(parsed *pgx.ConnConfig, appName string, maxConns int, wrap func(error) error) *sql.DB {
	// A nil hook never fails.
	db, _ := openPinned(parsed, appName, maxConns, wrap, nil)
	return db
}

// OpenPinnedWith is OpenPinned with an optional connector hook, the seam a
// pool family outside this package uses to install core's bounded
// connector (internal/failureread, eshu-hq/eshu-api#322). hook, when not
// nil, wraps the raw pgx stdlib connector; the redacting connector stays
// outermost, so every connect error still leaves through wrap. It never
// dials. It fails only when hook returns no connector.
func OpenPinnedWith(parsed *pgx.ConnConfig, appName string, maxConns int, wrap func(error) error, hook func(driver.Connector) driver.Connector) (*sql.DB, error) {
	return openPinned(parsed, appName, maxConns, wrap, hook)
}

// openPinned is OpenPinned with an optional connector hook (WithConnector).
// It fails only when the hook returns no connector.
func openPinned(parsed *pgx.ConnConfig, appName string, maxConns int, wrap func(error) error, hook func(driver.Connector) driver.Connector) (*sql.DB, error) {
	c, err := buildConnectorWith(appName, parsed, wrap, hook)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(c)
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	db.SetConnMaxIdleTime(connMaxIdleTime)
	db.SetConnMaxLifetime(connMaxLifetime)
	return db, nil
}

// buildConnector is buildConnectorWith with no hook.
func buildConnector(appName string, parsed *pgx.ConnConfig, wrap func(error) error) driver.Connector {
	c, _ := buildConnectorWith(appName, parsed, wrap, nil)
	return c
}

// buildConnectorWith is the single place a connector is built, for both
// pool families. hook, when present, wraps the pgx stdlib connector
// directly (core's bounded connector type-asserts the raw pgx connection);
// the redacting connector always stays outermost.
func buildConnectorWith(appName string, parsed *pgx.ConnConfig, wrap func(error) error, hook func(driver.Connector) driver.Connector) (driver.Connector, error) {
	inner := driver.Connector(stdlib.GetConnector(*connConfigFor(appName, parsed)))
	if hook != nil {
		if inner = hook(inner); inner == nil {
			return nil, errors.New("adminwrite: the connector hook returned no connector")
		}
	}
	return redactingConnector{wrap: wrap, inner: inner}, nil
}

// connConfigFor copies the parsed configuration, fills the defaults the DSN
// left out, forces the search_path startup parameter to public over any
// DSN value, and installs the primary pin.
//
// pgx keeps DSN keys as written, so SEARCH_PATH or Search_Path in a DSN
// is its own runtime parameter. pgx sends every parameter in map order
// and the server folds parameter names, so the last one it reads wins.
// Every key that folds to search_path is dropped before the forced one
// is set, so the startup message carries exactly one. The server gives a
// startup parameter precedence over the options parameter and over role
// and database settings, so the forced value is the session's search
// path. The server matches options by exact name: a differently cased
// options key is an unknown setting and fails the startup.
func connConfigFor(appName string, parsed *pgx.ConnConfig) *pgx.ConnConfig {
	cc := parsed.Copy()
	if _, ok := cc.RuntimeParams["application_name"]; !ok {
		cc.RuntimeParams["application_name"] = appName
	}
	maps.DeleteFunc(cc.RuntimeParams, func(k, _ string) bool {
		return strings.EqualFold(k, searchPathParam)
	})
	cc.RuntimeParams[searchPathParam] = searchPathValue
	if cc.ConnectTimeout == 0 {
		cc.ConnectTimeout = connectTimeout
	}
	cc.ValidateConnect = pinValidator(parsed.ValidateConnect)
	return cc
}

// PinnedConnConfig copies parsed, fills application_name with appName when
// the DSN leaves it out, forces search_path=public over any DSN value, and
// installs the primary pin (superuser, standby, and read-only refusals).
// It is the single pgxpool entry to the pin (internal/deltaunionread,
// eshu-hq/eshu-api#169): pgxpool constructs connections through
// pgx.ConnectConfig, so ValidateConnect runs per physical connection. A
// nil parsed returns nil. The copy is never the caller's map.
func PinnedConnConfig(appName string, parsed *pgx.ConnConfig) *pgx.ConnConfig {
	if parsed == nil {
		return nil
	}
	return connConfigFor(appName, parsed)
}

// DB returns the pool for op. It reports false when op is not configured.
func (p *Pools) DB(op Operation) (*sql.DB, bool) {
	db, ok := p.dbs[op]
	return db, ok
}

// MaxConns is the pool ceiling for op, or zero when op is not configured.
func (p *Pools) MaxConns(op Operation) int { return p.maxes[op] }

// Stats returns the database/sql statistics for op, or the zero value when
// op is not configured. The wiring emits these as gauges.
func (p *Pools) Stats(op Operation) sql.DBStats {
	if db, ok := p.dbs[op]; ok {
		return db.Stats()
	}
	return sql.DBStats{}
}

// Close closes every pool, the audit pool last. It is safe to call more
// than once: closing a closed *sql.DB returns nil.
func (p *Pools) Close() error {
	var errs []error
	for _, op := range operations {
		if db, ok := p.dbs[op]; ok {
			if err := db.Close(); err != nil {
				errs = append(errs, fmt.Errorf("adminwrite: close %s pool: %w", op, err))
			}
		}
	}
	if p.audit != nil {
		if err := p.audit.Close(); err != nil {
			errs = append(errs, fmt.Errorf("adminwrite: close %s pool: %w", auditPool, err))
		}
	}
	return errors.Join(errs...)
}

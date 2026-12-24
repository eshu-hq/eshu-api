// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

// Design defaults, not measured values.
const (
	connectTimeout  = 5 * time.Second
	connMaxIdleTime = 5 * time.Minute
	connMaxLifetime = 30 * time.Minute
)

// The search path every primary-line session starts with. Core's
// trigger functions resolve unqualified names and core's
// least-privilege proof runs under this value, so it is forced, not
// defaulted.
const (
	searchPathParam = "search_path"
	searchPathValue = "public"
)

// pinValidator returns the ValidateConnect chain every physical
// connection runs. Order: refuse a superuser login (a server
// parameter, so no query), refuse a standby, refuse a read-only
// primary, then run the validator the DSN itself produced. In pgx,
// target_session_attrs=read-write is nothing more than the read-write
// validator, so the pin is that setting made impossible to omit.
func pinValidator(parsed pgconn.ValidateConnectFunc) pgconn.ValidateConnectFunc {
	return func(ctx context.Context, conn *pgconn.PgConn) error {
		if conn.ParameterStatus("is_superuser") == "on" {
			return ErrSuperuser
		}
		if err := pgconn.ValidateConnectTargetSessionAttrsPrimary(ctx, conn); err != nil {
			return pinRefusal(ErrNotPrimary, pgconn.ErrStandbyConnection, err)
		}
		if err := pgconn.ValidateConnectTargetSessionAttrsReadWrite(ctx, conn); err != nil {
			return pinRefusal(ErrReadOnly, pgconn.ErrReadOnlyConnection, err)
		}
		if parsed != nil {
			return parsed(ctx, conn)
		}
		return nil
	}
}

// pinRefusal maps a pgx validator refusal to the package sentinel
// while keeping the pgx error matchable. Any other error passes
// through unchanged.
func pinRefusal(sentinel, pgxErr, err error) error {
	if errors.Is(err, pgxErr) {
		return fmt.Errorf("%w: %w", sentinel, err)
	}
	return err
}

// connConfigFor copies the parsed configuration, fills the defaults
// the DSN left out, forces search_path=public over any DSN value,
// and installs the primary pin. pgx keeps DSN keys as written, so
// every key that folds to search_path is dropped before the forced
// one is set: the startup message carries exactly one, and a startup
// parameter outranks options, role, and database settings.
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

// PinnedConnConfig copies parsed, fills application_name with
// appName when the DSN leaves it out, forces search_path=public, and
// installs the primary pin. It is the pgxpool entry to the pin: a
// pgxpool caller constructs connections through pgx.ConnectConfig,
// so ValidateConnect runs per physical connection. A nil parsed
// returns nil. The copy never shares the caller's map.
func PinnedConnConfig(appName string, parsed *pgx.ConnConfig) *pgx.ConnConfig {
	if parsed == nil {
		return nil
	}
	return connConfigFor(appName, parsed)
}

// OpenPinned opens one lazily connecting, primary-pinned pool over a
// parsed connection configuration. It never dials. appName fills
// application_name when the DSN leaves it out. maxConns sets both
// the open and idle ceilings. wrap turns each connect error into the
// caller's redacted error; a nil wrap, or a wrap that returns nil,
// passes the driver error through. parsed must not be nil and is
// never mutated.
func OpenPinned(parsed *pgx.ConnConfig, appName string, maxConns int, wrap func(error) error) *sql.DB {
	db, _ := openPinned(parsed, appName, maxConns, wrap, nil, "")
	return db
}

// OpenPinnedWith is OpenPinned with an optional connector hook, the
// seam a caller uses to install core's bounded connector. hook, when
// not nil, wraps the raw pgx stdlib connector; the redacting
// connector stays outermost. It fails only when hook returns no
// connector.
func OpenPinnedWith(parsed *pgx.ConnConfig, appName string, maxConns int, wrap func(error) error, hook func(driver.Connector) driver.Connector) (*sql.DB, error) {
	return openPinned(parsed, appName, maxConns, wrap, hook, "")
}

func openPinned(parsed *pgx.ConnConfig, appName string, maxConns int, wrap func(error) error, hook func(driver.Connector) driver.Connector, spanName string) (*sql.DB, error) {
	c, err := buildConnector(appName, parsed, wrap, hook, spanName)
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

// buildConnector is the single place a connector is built. hook
// wraps the pgx stdlib connector directly (core's bounded connector
// type-asserts the raw pgx connection); the span connector, when
// spanName is set, wraps that; the redacting connector always stays
// outermost so every connect error leaves through wrap.
func buildConnector(appName string, parsed *pgx.ConnConfig, wrap func(error) error, hook func(driver.Connector) driver.Connector, spanName string) (driver.Connector, error) {
	inner := driver.Connector(stdlib.GetConnector(*connConfigFor(appName, parsed)))
	if hook != nil {
		if inner = hook(inner); inner == nil {
			return nil, errors.New("pgpools: the connector hook returned no connector")
		}
	}
	if spanName != "" {
		inner = WrapReadSpanConnector(inner, spanName)
	}
	return redactingConnector{wrap: wrap, inner: inner}, nil
}

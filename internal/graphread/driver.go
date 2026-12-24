// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j/config"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// Driver pool bounds. The pool size comes from Config (budget-checked);
// these keep every wait bounded so nothing inherits the driver defaults
// (pool of 100, one-minute acquisition wait).
const (
	// acquireTimeout bounds waiting for a pooled connection.
	acquireTimeout = 2 * time.Second
	// socketConnectTimeout bounds one TCP dial.
	socketConnectTimeout = 5 * time.Second
	// maxConnectionLifetime recycles connections so a rotated
	// credential or a moved leader is picked up.
	maxConnectionLifetime = 15 * time.Minute
)

// Neo4j status codes that mean the transaction budget ran out; either can
// surface for WithTxTimeout depending on server and driver timing.
const (
	codeTransactionTimedOut  = "Neo.ClientError.Transaction.TransactionTimedOut"
	codeTransactionTerminate = "Neo.ClientError.Transaction.Terminated"
)

// Open builds a Runner over a dedicated read-only driver. It validates cfg
// first; the driver dials lazily, so Open does not contact the server.
//
// Every session is AccessModeRead on the pinned database. That is defense
// in depth, NOT the security boundary: the Neo4j Go driver manual states
// "There is no security guarantee that a write query submitted in read mode
// will be rejected." On Enterprise or Aura a read-only role for this user
// is the boundary. Community Edition has no roles, so any credential can
// write and the exact-statement allowlist in statement.go is the only
// in-process barrier.
func Open(cfg Config) (*Runner, error) {
	factory, err := newDriverFactory(cfg)
	if err != nil {
		return nil, err
	}
	return NewRunner(factory, cfg)
}

// newDriverFactory is the one driver construction site in the
// package: Open, OpenSource, OpenStatus, and OpenCodeGraphFactory all build
// through newRawDriverFactory, so the guard counts (one NewDriverWithContext
// site, one SessionConfig literal, one NewSession site) survive unchanged.
func newDriverFactory(cfg Config) (*driverFactory, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return newRawDriverFactory(cfg.URI, cfg.Username, cfg.Password, cfg.Database, cfg.PoolSize)
}

func newRawDriverFactory(uri, username, password, database string, poolSize int) (*driverFactory, error) {
	driver, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(username, password, ""),
		func(c *config.Config) {
			c.MaxConnectionPoolSize = poolSize
			c.ConnectionAcquisitionTimeout = acquireTimeout
			c.SocketConnectTimeout = socketConnectTimeout
			c.MaxConnectionLifetime = maxConnectionLifetime
		})
	if err != nil {
		// The driver error can quote the URI; report the class only.
		return nil, errors.New("graphread: driver construction failed")
	}
	return &driverFactory{driver: driver, database: database}, nil
}

// OpenCodeGraphFactory opens a lazy read-only SessionFactory for code graph
// mounts using upstream Neo4j connection settings (where pool size is sized by
// ESHU_NEO4J_MAX_CONNECTION_POOL_SIZE rather than the 4-conn delta budget).
// Every session still uses AccessModeRead through the lone driver seam.
func OpenCodeGraphFactory(uri, username, password, database string, maxConns int) (SessionFactory, error) {
	if err := validateURI(uri); err != nil {
		return nil, err
	}
	if strings.TrimSpace(username) == "" {
		return nil, errors.New("graphread: neo4j username is required")
	}
	if password == "" {
		return nil, errors.New("graphread: neo4j password is required")
	}
	if strings.TrimSpace(database) == "" {
		return nil, errors.New("graphread: neo4j database is required")
	}
	if maxConns <= 0 {
		return nil, errors.New("graphread: max connection pool size must be positive")
	}
	return newRawDriverFactory(uri, username, password, strings.TrimSpace(database), maxConns)
}

// OpenStatus builds an owning StatusRunner (status.go) over its own
// dedicated read-only driver, the status lane's shape when the shared
// source did not already open the graph pool to derive from.
// Validation and lazy dialing are Open's.
func OpenStatus(cfg Config) (*StatusRunner, error) {
	factory, err := newDriverFactory(cfg)
	if err != nil {
		return nil, err
	}
	return NewStatusRunner(factory, cfg)
}

// sessionConfig is the only session configuration the package builds:
// read access mode on the pinned database.
func sessionConfig(database string) neo4j.SessionConfig {
	return neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead, DatabaseName: database}
}

// driverFactory is the real SessionFactory over a neo4j driver.
type driverFactory struct {
	driver   neo4j.DriverWithContext
	database string
}

// NewReadSession opens one read-mode session on the pinned database.
func (f *driverFactory) NewReadSession(ctx context.Context) Session {
	return &driverSession{session: f.driver.NewSession(ctx, sessionConfig(f.database))}
}

// Close closes the driver and its pool.
func (f *driverFactory) Close(ctx context.Context) error {
	return f.driver.Close(ctx)
}

// driverSession adapts one neo4j session to Session.
type driverSession struct {
	session neo4j.SessionWithContext
}

// Run executes one auto-commit read statement with a transaction timeout
// and collects its rows. Failures are mapped; driver text never escapes.
func (s *driverSession) Run(ctx context.Context, cypher string, params map[string]any, txTimeout time.Duration) ([]map[string]any, error) {
	result, err := s.session.Run(ctx, cypher, params, neo4j.WithTxTimeout(txTimeout))
	if err != nil {
		return nil, mapDriverError(err)
	}
	records, err := result.Collect(ctx)
	if err != nil {
		return nil, mapDriverError(err)
	}
	rows := make([]map[string]any, 0, len(records))
	for _, record := range records {
		row := make(map[string]any, len(record.Keys))
		for i, key := range record.Keys {
			row[key] = record.Values[i]
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// Close closes the session.
func (s *driverSession) Close(ctx context.Context) error {
	return s.session.Close(ctx)
}

// mapDriverError maps a driver failure onto the apilib verdict sentinels.
// Mirrors the core read-policy classification: deadline first, then
// connectivity and retryable server errors as unavailable, then the
// unclassified failure. The result carries only the sentinel, a closed
// reason, and the Neo.* code, never the driver's message text.
func mapDriverError(err error) error {
	if err == nil {
		return nil
	}
	var dbErr *neo4j.Neo4jError
	hasCode := errors.As(err, &dbErr)
	code := ""
	if hasCode {
		code = dbErr.Code
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded),
		hasCode && (code == codeTransactionTimedOut || code == codeTransactionTerminate):
		return &ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: reasonDeadline, Code: code}
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("graphread: read canceled: %w", context.Canceled)
	}
	var connErr *neo4j.ConnectivityError
	if errors.As(err, &connErr) {
		return &ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: reasonConnectivity}
	}
	if hasCode {
		if isRetryableServerError(dbErr) {
			return &ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: reasonTransient, Code: code}
		}
		stmtMsg := ""
		if strings.HasPrefix(code, "Neo.ClientError.Statement.") {
			stmtMsg = dbErr.Msg
		}
		return &ReadError{Sentinel: ErrGraphReadFailed, Reason: reasonServer, Code: code, statementMsg: stmtMsg}
	}
	return &ReadError{Sentinel: ErrGraphReadFailed, Reason: reasonDriver}
}

// isRetryableServerError reports the server codes that mean the graph is
// temporarily unable to serve, not that the statement is wrong.
func isRetryableServerError(err *neo4j.Neo4jError) bool {
	if !neo4j.IsRetryable(err) {
		return false
	}
	return strings.HasPrefix(err.Code, "Neo.TransientError.") ||
		err.Code == "Neo.ClientError.Cluster.NotALeader" ||
		err.Code == "Neo.ClientError.General.ForbiddenOnReadOnlyDatabase"
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

const (
	defaultCodeGraphMaxPoolSize   = 100
	defaultCodeGraphVerifyTimeout = 10 * time.Second
)

// CodeGraph is the lazy shared Bolt driver handle behind the code mounts,
// delegating Neo4j driver ownership to internal/graphread.
type CodeGraph struct {
	factory       graphread.SessionFactory
	database      string
	backend       GraphBackend
	maxConns      int
	verifyTimeout time.Duration
	logger        *slog.Logger
	instruments   *telemetry.Instruments
}

func envFirst(getenv func(string) string, keys ...string) string {
	if getenv == nil {
		return ""
	}
	for _, k := range keys {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func loadCodeGraphBackend(getenv func(string) string) (GraphBackend, error) {
	raw := strings.ToLower(envFirst(getenv, "ESHU_GRAPH_BACKEND"))
	switch raw {
	case "", "nornicdb":
		return GraphBackendNornicDB, nil
	case "neo4j":
		return GraphBackendNeo4j, nil
	default:
		return "", fmt.Errorf("query: unsupported ESHU_GRAPH_BACKEND %q", raw)
	}
}

// OpenCodeGraph opens the lazy shared Bolt driver handle for the code mounts
// from the upstream Neo4j env through internal/graphread.
func OpenCodeGraph(ctx context.Context, getenv func(string) string, logger *slog.Logger, instruments *telemetry.Instruments) (*CodeGraph, error) {
	_ = ctx
	backend, err := loadCodeGraphBackend(getenv)
	if err != nil {
		return nil, err
	}
	uri := envFirst(getenv, "ESHU_NEO4J_URI", "NEO4J_URI")
	username := envFirst(getenv, "ESHU_NEO4J_USERNAME", "NEO4J_USERNAME")
	password := ""
	if getenv != nil {
		if p := getenv("ESHU_NEO4J_PASSWORD"); p != "" {
			password = p
		} else {
			password = getenv("NEO4J_PASSWORD")
		}
	}
	database := envFirst(getenv, "ESHU_NEO4J_DATABASE", "NEO4J_DATABASE")
	if database == "" {
		if backend == GraphBackendNeo4j {
			database = "neo4j"
		} else {
			database = "nornic"
		}
	}
	maxConns := defaultCodeGraphMaxPoolSize
	if raw := envFirst(getenv, "ESHU_NEO4J_MAX_CONNECTION_POOL_SIZE"); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed <= 0 {
			return nil, fmt.Errorf("query: ESHU_NEO4J_MAX_CONNECTION_POOL_SIZE must be a positive integer")
		}
		maxConns = parsed
	}
	verifyTimeout := defaultCodeGraphVerifyTimeout
	if raw := envFirst(getenv, "ESHU_NEO4J_VERIFY_TIMEOUT"); raw != "" {
		parsed, parseErr := time.ParseDuration(raw)
		if parseErr != nil || parsed <= 0 {
			return nil, fmt.Errorf("query: ESHU_NEO4J_VERIFY_TIMEOUT must be a positive duration")
		}
		verifyTimeout = parsed
	}
	factory, err := graphread.OpenCodeGraphFactory(uri, username, password, database, maxConns)
	if err != nil {
		return nil, err
	}
	return &CodeGraph{
		factory:       factory,
		database:      database,
		backend:       backend,
		maxConns:      maxConns,
		verifyTimeout: verifyTimeout,
		logger:        logger,
		instruments:   instruments,
	}, nil
}

// Reader returns the read-only graph executor the code mounts serve through.
// A nil handle returns a literal nil GraphQuery interface.
func (g *CodeGraph) Reader() GraphQuery {
	if g == nil {
		return nil
	}
	return NewNeo4jReader(
		g.factory,
		g.database,
		WithNeo4jReaderObservability(g.logger, g.instruments),
	)
}

// Verify checks driver connectivity, bounded by the smaller of ctx and
// ESHU_NEO4J_VERIFY_TIMEOUT. A failed Verify leaves the handle closable.
func (g *CodeGraph) Verify(ctx context.Context) error {
	if g == nil || g.factory == nil {
		return errors.New("query: code graph handle is nil")
	}
	verifyCtx, cancel := context.WithTimeout(ctx, g.verifyTimeout)
	defer cancel()
	if err := verifyCtx.Err(); err != nil {
		return err
	}
	session := g.factory.NewReadSession(verifyCtx)
	if session == nil {
		return errors.New("query: code graph session is nil")
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.WithoutCancel(verifyCtx), graphReadSessionCloseTimeout)
		defer closeCancel()
		_ = session.Close(closeCtx)
	}()
	remaining := g.verifyTimeout
	if deadline, ok := verifyCtx.Deadline(); ok {
		remaining = time.Until(deadline)
	}
	if remaining <= 0 {
		return context.DeadlineExceeded
	}
	_, err := session.Run(verifyCtx, "RETURN 1 AS ok", nil, remaining)
	return err
}

// Backend reports the configured graph backend.
func (g *CodeGraph) Backend() GraphBackend {
	if g == nil {
		return ""
	}
	return g.backend
}

// MaxConns reports the effective ESHU_NEO4J_MAX_CONNECTION_POOL_SIZE.
func (g *CodeGraph) MaxConns() int {
	if g == nil {
		return 0
	}
	return g.maxConns
}

// Close releases the underlying driver. Safe on a nil handle and after a failed Verify.
func (g *CodeGraph) Close(ctx context.Context) error {
	if g == nil || g.factory == nil {
		return nil
	}
	return g.factory.Close(ctx)
}

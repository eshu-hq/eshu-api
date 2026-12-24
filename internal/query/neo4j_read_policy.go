// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/query/graph/statement"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const (
	defaultGraphReadTimeout           = querycontract.DefaultGraphReadTimeout
	defaultGraphReadSlowThreshold     = time.Second
	defaultGraphReadRetryDelay        = 25 * time.Millisecond
	graphReadSessionCloseTimeout      = time.Second
	maxGraphReadAttempts              = 2
	neo4jTransactionTimedOutCode      = "Neo.ClientError.Transaction.TransactionTimedOut"
	neo4jTransactionTerminatedCode    = "Neo.ClientError.Transaction.Terminated"
	graphReadSlowThresholdEnv         = "ESHU_GRAPH_READ_SLOW_THRESHOLD"
	graphStatementHeadMaxLen          = 300
	graphStatementHeadTruncatedMarker = "...[truncated]"
	graphStatementFingerprintLen      = 12
)

var (
	// ErrGraphReadDeadline reports that the bounded graph-read budget expired.
	ErrGraphReadDeadline = querycontract.ErrGraphReadDeadline
	// ErrGraphUnavailable reports that the graph backend could not serve a read.
	ErrGraphUnavailable = querycontract.ErrGraphUnavailable
	// ErrGraphQueryFailed reports a graph read that failed for another reason.
	ErrGraphQueryFailed = querycontract.ErrGraphQueryFailed
)

type graphReadOutcome string

const (
	graphReadOutcomeSuccess        graphReadOutcome = "success"
	graphReadOutcomeSlow           graphReadOutcome = "slow"
	graphReadOutcomeRecovered      graphReadOutcome = "recovered"
	graphReadOutcomeDeadline       graphReadOutcome = "deadline"
	graphReadOutcomeCallerDeadline graphReadOutcome = "caller_deadline"
	graphReadOutcomeUnavailable    graphReadOutcome = "unavailable"
	graphReadOutcomeCanceled       graphReadOutcome = "canceled"
	graphReadOutcomeError          graphReadOutcome = "error"
)

// Neo4jReaderOption configures immutable reader dependencies before first use.
type Neo4jReaderOption func(*Neo4jReader)

// WithNeo4jReaderObservability wires the process logger and shared instruments.
func WithNeo4jReaderObservability(logger *slog.Logger, instruments *telemetry.Instruments) Neo4jReaderOption {
	return func(reader *Neo4jReader) {
		if logger != nil {
			reader.policy.logger = logger
		}
		reader.policy.instruments = instruments
	}
}

type neo4jReadPolicy struct {
	readTimeout   time.Duration
	slowThreshold time.Duration
	retryDelay    time.Duration
	logger        *slog.Logger
	instruments   *telemetry.Instruments
}

func defaultNeo4jReadPolicy() neo4jReadPolicy {
	logger := slog.Default()
	return neo4jReadPolicy{
		readTimeout:   defaultGraphReadTimeout,
		slowThreshold: resolveGraphReadSlowThreshold(os.Getenv, logger),
		retryDelay:    defaultGraphReadRetryDelay,
		logger:        logger,
	}
}

func resolveGraphReadSlowThreshold(getenv func(string) string, logger *slog.Logger) time.Duration {
	raw := strings.TrimSpace(getenv(graphReadSlowThresholdEnv))
	if raw == "" {
		return defaultGraphReadSlowThreshold
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil || parsed <= 0 {
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn(
			"invalid graph read slow threshold override, using default",
			telemetry.EventAttr("query.graph_read.invalid_slow_threshold"),
			telemetry.PhaseAttr(telemetry.PhaseQuery),
			slog.String("env_var", graphReadSlowThresholdEnv),
			slog.String("value", raw),
			slog.Duration("default", defaultGraphReadSlowThreshold),
		)
		return defaultGraphReadSlowThreshold
	}
	return parsed
}

func graphStatementFingerprint(cypher string) string {
	sum := sha256.Sum256([]byte(statement.Redact(cypher)))
	return hex.EncodeToString(sum[:])[:graphStatementFingerprintLen]
}

func graphStatementHead(cypher string) string {
	redacted := statement.Redact(cypher)
	runes := []rune(redacted)
	if len(runes) <= graphStatementHeadMaxLen {
		return redacted
	}
	return string(runes[:graphStatementHeadMaxLen]) + graphStatementHeadTruncatedMarker
}

type neo4jReadSession = graphread.Session

type neo4jReadSessionFactory func(context.Context, string) neo4jReadSession

func (r *Neo4jReader) runRead(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	parentCtx := ctx
	ctx, span := r.tracer.Start(
		ctx,
		"neo4j.query",
		trace.WithAttributes(
			attribute.String("db.system", "neo4j"),
			attribute.String("db.name", r.database),
			attribute.Int64(telemetry.SpanAttrGraphReadConfiguredDeadlineMS, r.policy.readTimeout.Milliseconds()),
		),
	)
	defer span.End()

	started := time.Now()
	readCtx, cancel := context.WithTimeout(ctx, r.policy.readTimeout)
	defer cancel()

	rows, attempts, err := r.runReadAttempts(readCtx, cypher, params)
	duration := time.Since(started)
	outcome, publicErr := graphReadResult(parentCtx, readCtx, err, attempts, duration, r.policy.slowThreshold)
	fingerprint := graphStatementFingerprint(cypher)
	r.recordGraphReadTelemetry(parentCtx, span, outcome, attempts, duration, publicErr, fingerprint, cypher)
	if publicErr != nil {
		return nil, publicErr
	}
	return rows, nil
}

func (r *Neo4jReader) runReadAttempts(
	ctx context.Context,
	cypher string,
	params map[string]any,
) ([]map[string]any, int, error) {
	if r.sessions == nil && r.sessionFactory == nil {
		return nil, 0, errors.New("neo4j driver is required")
	}

	for attempt := 1; attempt <= maxGraphReadAttempts; attempt++ {
		rows, err := r.runReadAttempt(ctx, cypher, params)
		if err == nil {
			return rows, attempt, nil
		}
		if attempt == maxGraphReadAttempts || !isRetryableGraphAvailabilityError(err) {
			return nil, attempt, err
		}
		if err := waitForGraphReadRetry(ctx, r.policy.retryDelay); err != nil {
			return nil, attempt, err
		}
	}

	return nil, maxGraphReadAttempts, errors.New("graph read attempts exhausted")
}

func (r *Neo4jReader) runReadAttempt(
	ctx context.Context,
	cypher string,
	params map[string]any,
) ([]map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	session := r.newReadSession(ctx)
	if session == nil {
		return nil, errors.New("neo4j read session is required")
	}
	defer r.closeNeo4jReadSession(ctx, session)

	deadline, ok := ctx.Deadline()
	if !ok {
		return nil, errors.New("neo4j read context is missing a deadline")
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return nil, context.DeadlineExceeded
	}

	rows, err := session.Run(ctx, cypher, params, remaining)
	if err != nil {
		return nil, fmt.Errorf("neo4j query: %w", err)
	}
	return rows, nil
}

func (r *Neo4jReader) newReadSession(ctx context.Context) neo4jReadSession {
	if r.sessionFactory != nil {
		return r.sessionFactory(ctx, r.database)
	}
	return r.sessions.NewReadSession(ctx)
}

func (r *Neo4jReader) closeNeo4jReadSession(readCtx context.Context, session neo4jReadSession) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(readCtx), graphReadSessionCloseTimeout)
	defer cancel()
	if err := session.Close(cleanupCtx); err != nil {
		logger := r.policy.logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.WarnContext(
			cleanupCtx,
			"graph read session cleanup failed",
			telemetry.EventAttr("query.graph_read.session_close_failed"),
			telemetry.PhaseAttr(telemetry.PhaseQuery),
			telemetry.FailureClassAttr("session_close_error"),
		)
	}
}

func waitForGraphReadRetry(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func isRetryableGraphAvailabilityError(err error) bool {
	if errors.Is(err, apilibadmin.ErrGraphUnavailable) || errors.Is(err, ErrGraphUnavailable) {
		return true
	}
	var coded interface{ GraphStatusCode() string }
	if errors.As(err, &coded) {
		code := coded.GraphStatusCode()
		return strings.HasPrefix(code, "Neo.TransientError.") ||
			code == "Neo.ClientError.Cluster.NotALeader" ||
			code == "Neo.ClientError.General.ForbiddenOnReadOnlyDatabase"
	}
	return false
}

func isGraphUnavailableError(err error) bool {
	return isRetryableGraphAvailabilityError(err)
}

func graphReadResult(
	parentCtx context.Context,
	readCtx context.Context,
	err error,
	attempts int,
	duration time.Duration,
	slowThreshold time.Duration,
) (graphReadOutcome, error) {
	if parentErr := parentCtx.Err(); parentErr != nil {
		if errors.Is(parentErr, context.DeadlineExceeded) {
			if querycontract.IsBoundedGraphReadDeadline(parentCtx) {
				return graphReadOutcomeDeadline, &graphReadError{public: ErrGraphReadDeadline, cause: parentErr}
			}
			return graphReadOutcomeCallerDeadline, parentErr
		}
		return graphReadOutcomeCanceled, parentErr
	}
	if err == nil {
		if attempts > 1 {
			return graphReadOutcomeRecovered, nil
		}
		if slowThreshold > 0 && duration >= slowThreshold {
			return graphReadOutcomeSlow, nil
		}
		return graphReadOutcomeSuccess, nil
	}
	if isGraphReadDeadlineError(readCtx, err) {
		cause := err
		if errors.Is(readCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			cause = context.DeadlineExceeded
		}
		return graphReadOutcomeDeadline, &graphReadError{public: ErrGraphReadDeadline, cause: cause}
	}
	if errors.Is(readCtx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return graphReadOutcomeCanceled, fmt.Errorf("graph query canceled: %w", context.Canceled)
	}
	if isGraphUnavailableError(err) {
		return graphReadOutcomeUnavailable, &graphReadError{public: ErrGraphUnavailable, cause: err}
	}
	return graphReadOutcomeError, &graphReadError{public: ErrGraphQueryFailed, cause: err}
}

func isGraphReadDeadlineError(ctx context.Context, err error) bool {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, apilibadmin.ErrGraphReadDeadline) || errors.Is(err, ErrGraphReadDeadline) {
		return true
	}
	var coded interface{ GraphStatusCode() string }
	if errors.As(err, &coded) {
		code := coded.GraphStatusCode()
		return code == neo4jTransactionTimedOutCode || code == neo4jTransactionTerminatedCode
	}
	return false
}

func (r *Neo4jReader) recordGraphReadTelemetry(
	ctx context.Context,
	span trace.Span,
	outcome graphReadOutcome,
	attempts int,
	duration time.Duration,
	err error,
	statementFingerprint string,
	cypher string,
) {
	queryName := querycontract.GraphQueryNameFromContext(ctx)
	span.SetAttributes(
		attribute.String(telemetry.SpanAttrGraphReadOutcome, string(outcome)),
		attribute.Int(telemetry.SpanAttrGraphReadAttempts, attempts),
		attribute.String(telemetry.SpanAttrGraphReadStatementFingerprint, statementFingerprint),
		attribute.String(telemetry.SpanAttrGraphReadQueryName, queryName),
	)
	if err != nil {
		spanErr := redactedSpanError(err)
		span.RecordError(spanErr)
		span.SetStatus(codes.Error, spanErr.Error())
	}

	recordCtx := context.WithoutCancel(ctx)
	if r.policy.instruments != nil && r.policy.instruments.Neo4jQueryDuration != nil {
		r.policy.instruments.Neo4jQueryDuration.Record(
			recordCtx,
			duration.Seconds(),
			metric.WithAttributes(
				telemetry.AttrOperation("read"),
				telemetry.AttrOutcome(string(outcome)),
			),
		)
	}

	if outcome == graphReadOutcomeError {
		r.logGraphReadError(ctx, err, duration, statementFingerprint, cypher, queryName)
		return
	}
	if outcome != graphReadOutcomeSlow && outcome != graphReadOutcomeDeadline && outcome != graphReadOutcomeUnavailable {
		return
	}
	logger := r.policy.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(
		ctx,
		"bounded graph read completed with warning",
		telemetry.EventAttr("query.graph_read.warning"),
		telemetry.PhaseAttr(telemetry.PhaseQuery),
		telemetry.FailureClassAttr(string(outcome)),
		slog.Float64("duration_seconds", duration.Seconds()),
		slog.String(telemetry.LogKeyGraphReadStatementFingerprint, statementFingerprint),
		slog.String(telemetry.LogKeyGraphReadStatementHead, graphStatementHead(cypher)),
		slog.String(telemetry.LogKeyGraphReadQueryName, queryName),
	)
}

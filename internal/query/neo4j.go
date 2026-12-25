// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/query/graph/rows"
	"github.com/eshu-hq/eshu-api/internal/query/graph/statement"
	"github.com/eshu-hq/eshu-api/internal/query/impact/deployment"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/repository"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

// Neo4jReader executes read-only Cypher queries against a Neo4j database
// through the internal/graphread SessionFactory seam (keeping the Neo4j Go
// driver confined strictly to internal/graphread).
type Neo4jReader struct {
	sessions       graphread.SessionFactory
	database       string
	tracer         trace.Tracer
	policy         neo4jReadPolicy
	sessionFactory neo4jReadSessionFactory
}

// NewNeo4jReader constructs a read-only Neo4j query executor over sessions.
func NewNeo4jReader(sessions graphread.SessionFactory, database string, options ...Neo4jReaderOption) *Neo4jReader {
	reader := &Neo4jReader{
		sessions: sessions,
		database: database,
		tracer:   otel.Tracer("eshu/go/internal/query"),
		policy:   defaultNeo4jReadPolicy(),
	}
	for _, option := range options {
		option(reader)
	}
	return reader
}

// GraphConfigured reports whether r has a live session factory wired.
func (r *Neo4jReader) GraphConfigured() bool {
	return r != nil && (r.sessions != nil || r.sessionFactory != nil)
}

// Run executes a read-only Cypher query and returns results as maps.
func (r *Neo4jReader) Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	return r.runRead(ctx, cypher, params)
}

type graphReadError struct {
	public error
	cause  error
}

func (e *graphReadError) Error() string { return e.public.Error() }
func (e *graphReadError) Unwrap() error { return e.cause }
func (e *graphReadError) Is(target error) bool {
	return target == e.public || errors.Is(e.cause, target)
}

func redactedSpanError(err error) error {
	var readErr *graphReadError
	if errors.As(err, &readErr) && readErr.public == ErrGraphQueryFailed && readErr.cause != nil {
		err = readErr.cause
	}
	return errors.New(redactDriverText(err.Error()))
}

func redactDriverText(text string) string {
	first, _, _ := strings.Cut(text, "\n")
	return statement.Redact(first)
}

type statementRejectionDetail interface {
	GraphStatusCode() string
	StatementMessage() string
}

// StatementRejection reports whether the cause is the backend rejecting the
// statement as malformed (Neo.ClientError.Statement.*) and returns its message
// with literals redacted.
func (e *graphReadError) StatementRejection() (string, bool) {
	if e.public != ErrGraphQueryFailed {
		return "", false
	}
	var detail statementRejectionDetail
	if !errors.As(e.cause, &detail) || !strings.HasPrefix(detail.GraphStatusCode(), "Neo.ClientError.Statement.") {
		return "", false
	}
	return redactDriverText(detail.StatementMessage()), true
}

func isRejectedStatement(err error) bool {
	var coded interface{ GraphStatusCode() string }
	return errors.As(err, &coded) && strings.HasPrefix(coded.GraphStatusCode(), "Neo.ClientError.Statement.")
}

func (r *Neo4jReader) logGraphReadError(
	ctx context.Context,
	err error,
	duration time.Duration,
	statementFingerprint string,
	cypher string,
	queryName string,
) {
	logger := r.policy.logger
	if logger == nil {
		logger = slog.Default()
	}
	level := slog.LevelError
	if isRejectedStatement(err) {
		level = slog.LevelWarn
	}
	logger.Log(
		ctx,
		level,
		"bounded graph read failed",
		telemetry.EventAttr("query.graph_read.error"),
		telemetry.PhaseAttr(telemetry.PhaseQuery),
		telemetry.FailureClassAttr(string(graphReadOutcomeError)),
		slog.Float64("duration_seconds", duration.Seconds()),
		slog.String(telemetry.LogKeyGraphReadStatementFingerprint, statementFingerprint),
		slog.String(telemetry.LogKeyGraphReadStatementHead, graphStatementHead(cypher)),
		slog.String(telemetry.LogKeyGraphReadQueryName, queryName),
		slog.String(telemetry.LogKeyGraphReadError, redactedSpanError(err).Error()),
	)
}

// RunSingle executes a Cypher query expecting at most one result row.
func (r *Neo4jReader) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	ctx, span := r.tracer.Start(ctx, "neo4j.query.single")
	defer span.End()

	rows, err := r.Run(ctx, cypher, params)
	if err != nil {
		span.RecordError(redactedSpanError(err))
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return rows[0], nil
}

// RelationshipTypes returns the set of relationship type names in the graph.
func (r *Neo4jReader) RelationshipTypes(ctx context.Context) (map[string]struct{}, error) {
	resultRows, err := r.Run(ctx, "CALL db.relationshipTypes()", nil)
	if err != nil {
		return nil, err
	}
	types := make(map[string]struct{}, len(resultRows))
	for _, row := range resultRows {
		for _, v := range row {
			if s, ok := v.(string); ok && s != "" {
				types[s] = struct{}{}
			}
		}
	}
	return types, nil
}

// StringVal safely extracts a string from a map value.
func StringVal(row map[string]any, key string) string {
	return querycontract.StringVal(row, key)
}

// BoolVal safely extracts a bool from a map value.
func BoolVal(row map[string]any, key string) bool {
	return querycontract.BoolVal(row, key)
}

// IntVal safely extracts an int from a map value.
func IntVal(row map[string]any, key string) int {
	return querycontract.IntVal(row, key)
}

// StringSliceVal safely extracts a []string from a map value.
func StringSliceVal(row map[string]any, key string) []string {
	return querycontract.StringSliceVal(row, key)
}

// RepoRef is the canonical repository reference returned by query endpoints.
type RepoRef = repository.RepoRef

// RepoRefFromRow converts a graph result row to a RepoRef.
func RepoRefFromRow(row map[string]any) repository.RepoRef {
	return repository.RepoRefFromRow(row)
}

func impactRelProvenanceList(raw any) []deployment.ImpactRelProvenance {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]deployment.ImpactRelProvenance, 0, len(items))
	for _, item := range items {
		if rel, ok := rows.GraphRelationshipFromValue(item); ok {
			out = append(out, impactRelProvenanceFromProps(rel.Type, rel.Props))
			continue
		}
		if rel, ok := item.(map[string]any); ok {
			props, _ := rel["properties"].(map[string]any)
			out = append(out, impactRelProvenanceFromProps(StringVal(rel, "type"), props))
		}
	}
	return out
}

func impactRelProvenanceFromProps(relType string, props map[string]any) deployment.ImpactRelProvenance {
	p := deployment.ImpactRelProvenance{RelType: relType}
	if conf, ok := props["confidence"].(float64); ok {
		p.Confidence = conf
		p.HasConf = true
	}
	if reason, ok := props["reason"].(string); ok {
		p.Reason = reason
	}
	return p
}

func impactNodeIdentityList(raw any) []deployment.ImpactNodeIdentity {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]deployment.ImpactNodeIdentity, 0, len(items))
	for _, item := range items {
		if node, ok := rows.GraphNodeFromValue(item); ok {
			identity := impactNodeIdentityFromProps(node.Props)
			identity.Labels = append([]string(nil), node.Labels...)
			out = append(out, identity)
			continue
		}
		if node, ok := item.(map[string]any); ok {
			var identity deployment.ImpactNodeIdentity
			if props, ok := node["properties"].(map[string]any); ok {
				identity = impactNodeIdentityFromProps(props)
			} else {
				identity = impactNodeIdentityFromProps(node)
			}
			identity.Labels = StringSliceVal(node, "labels")
			out = append(out, identity)
			continue
		}
		out = append(out, deployment.ImpactNodeIdentity{})
	}
	return out
}

func impactNodeIdentityFromProps(props map[string]any) deployment.ImpactNodeIdentity {
	return deployment.ImpactNodeIdentity{
		ID:           StringVal(props, "id"),
		Name:         StringVal(props, "name"),
		UID:          StringVal(props, "uid"),
		RepoID:       querycontract.FirstNonEmptyString(StringVal(props, "repo_id"), StringVal(props, "owning_repo_id")),
		ResourceType: StringVal(props, "resource_type"),
		DataType:     StringVal(props, "data_type"),
	}
}

func resourceInvestigationHopList(raw any) []map[string]any {
	items, ok := raw.([]any)
	if !ok {
		return []map[string]any{}
	}
	hops := make([]map[string]any, 0, len(items))
	for _, item := range items {
		var relType string
		var props map[string]any
		if rel, ok := rows.GraphRelationshipFromValue(item); ok {
			relType = rel.Type
			props = rel.Props
		} else if rel, ok := item.(map[string]any); ok {
			relType = StringVal(rel, "type")
			props, _ = rel["properties"].(map[string]any)
		} else {
			continue
		}
		hops = append(hops, map[string]any{
			"type":       relType,
			"confidence": props["confidence"],
			"reason":     resourceInvestigationHopReason(props),
		})
	}
	return hops
}

func resourceInvestigationHopReason(props map[string]any) string {
	if reason := StringVal(props, "reason"); reason != "" {
		return reason
	}
	return StringVal(props, "evidence_type")
}

// RepoProjection returns the standard Cypher RETURN clause for repository nodes.
func RepoProjection(alias string) string {
	return repository.RepoProjection(alias)
}

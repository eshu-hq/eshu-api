// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
	"go.opentelemetry.io/otel/trace"
)

// targetDocumentationReadBudget bounds the documentation-findings read so a
// slow documentation query cannot consume the whole service-story deadline.
const targetDocumentationReadBudget = 3 * time.Second

// targetDocumentationSection names the read error recorded on
// documentation_overview when the target-documentation read degrades.
const targetDocumentationSection = "target_documentation"

// loadServiceStoryTargetDocumentationOrDegrade reads the target documentation
// under its own budget. A failure of the read itself is returned as readErr
// and never as err, so the story keeps every other section and discloses the
// gap through documentation_overview.read_errors (#930). err is non-nil only
// when the caller's context is done: client cancellation still fails the
// request instead of being reported as a documentation problem.
func loadServiceStoryTargetDocumentationOrDegrade(
	ctx context.Context,
	logger *slog.Logger,
	content querycontract.ContentStore,
	workloadContext map[string]any,
	operation string,
	serviceName string,
) (target map[string]any, readErr error, err error) {
	return loadServiceStoryTargetDocumentationWithBudget(
		ctx, logger, content, workloadContext, operation, serviceName, targetDocumentationReadBudget,
	)
}

func loadServiceStoryTargetDocumentationWithBudget(
	ctx context.Context,
	logger *slog.Logger,
	content querycontract.ContentStore,
	workloadContext map[string]any,
	operation string,
	serviceName string,
	budget time.Duration,
) (target map[string]any, readErr error, err error) {
	readCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	target, readErr = loadServiceStoryTargetDocumentationForOperation(readCtx, content, workloadContext, operation)
	if readErr == nil {
		return target, nil, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, nil, fmt.Errorf("load service story target documentation: %w", ctxErr)
	}
	failureClass := "error"
	if readCtx.Err() != nil {
		failureClass = "timeout"
	}
	trace.SpanFromContext(ctx).RecordError(readErr)
	if logger != nil {
		logger.WarnContext(ctx, "service story target documentation read degraded",
			telemetry.FailureClassAttr("target_documentation_read_failed"),
			slog.String("service", serviceName),
			slog.String("repo_id", querycontract.SafeStr(workloadContext, "repo_id")),
			slog.String("degradation_class", failureClass),
			slog.String("error", readErr.Error()),
		)
	}
	return nil, readErr, nil
}

// markDocumentationOverviewDegraded records that the target-documentation read
// did not complete, so a reader can tell "no documentation evidence" from
// "documentation evidence could not be read".
func markDocumentationOverviewDegraded(overview map[string]any, readErr error) map[string]any {
	if readErr == nil {
		return overview
	}
	if overview == nil {
		overview = map[string]any{}
	}
	overview["partial"] = true
	overview["read_errors"] = []string{targetDocumentationSection}
	return overview
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package service_test

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/eshu-hq/eshu-api/internal/query/entity"
	"github.com/eshu-hq/eshu-api/internal/query/impact"
	"github.com/eshu-hq/eshu-api/internal/query/impact/deployment"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/service"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

type testTraceContextBackend struct{}

func (testTraceContextBackend) FetchServiceTraceContext(
	ctx context.Context,
	graph querycontract.GraphQuery,
	content querycontract.ContentStore,
	logger *slog.Logger,
	instruments *telemetry.Instruments,
	serviceName string,
	traceOptions impact.TraceEnrichmentConfig,
) (map[string]any, error) {
	entityHandler := &entity.Handler{Neo4j: graph, Content: content, Logger: logger, Instruments: instruments}
	workloadID, err := deployment.ResolveWorkloadSelector(ctx, graph, serviceName, logger, instruments)
	if err != nil {
		return nil, err
	}
	var workloadContext map[string]any
	if workloadID != "" {
		workloadContext, err = entityHandler.FetchWorkloadContextForOperation(
			ctx,
			"w.id = $workload_id",
			map[string]any{"workload_id": workloadID},
			"deployment_trace",
		)
	} else {
		workloadContext, err = entityHandler.FetchServiceReadModelWorkloadContext(ctx, serviceName)
	}
	if err != nil || workloadContext == nil {
		return workloadContext, err
	}
	if err := service.EnrichServiceQueryContextWithOptions(ctx, graph, content, workloadContext, service.QueryEnrichmentOptions{
		DirectOnly:                !traceOptions.IncludeConsumers,
		IncludeRelatedModuleUsage: traceOptions.IncludeProvisioningChains,
		MaxDepth:                  traceOptions.MaxDepth,
		Logger:                    logger,
		Operation:                 "deployment_trace",
		Instruments:               instruments,
	}); err != nil {
		return nil, fmt.Errorf("enrich service trace context: %w", err)
	}
	return workloadContext, nil
}

func (testTraceContextBackend) BuildServiceDeploymentOverview(workloadContext map[string]any) map[string]any {
	return service.BuildServiceDeploymentOverview(workloadContext)
}

func init() {
	impact.DefaultTraceContext = testTraceContextBackend{}
}

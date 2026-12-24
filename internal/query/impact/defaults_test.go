// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact_test

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/internal/query/codequery"
	"github.com/eshu-hq/eshu-api/internal/query/entity"
	"github.com/eshu-hq/eshu-api/internal/query/impact"
	"github.com/eshu-hq/eshu-api/internal/query/impact/deployment"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/answer"
	"github.com/eshu-hq/eshu-api/internal/query/service"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

type testPathProbeBackend struct{}

func (testPathProbeBackend) ResolveAnchor(ctx context.Context, reader querycontract.GraphQuery, idParam, id string) (*deployment.ResolvedImpactAnchor, error) {
	return deployment.ResolveImpactAnchorNode(ctx, reader, idParam, id)
}

func (testPathProbeBackend) ResolveAnchorCandidates(ctx context.Context, reader querycontract.GraphQuery, idParam, id string) ([]deployment.ResolvedImpactAnchor, error) {
	return deployment.ResolveImpactAnchorCandidates(ctx, reader, idParam, id)
}

func (testPathProbeBackend) TraceHops(relsRaw any) []map[string]any {
	return deployment.ImpactTraceHops(testImpactRelProvenanceList(relsRaw))
}

func (testPathProbeBackend) DependencyHops(nodesRaw, relsRaw any) []map[string]any {
	return deployment.ImpactDependencyHops(testImpactNodeIdentityList(nodesRaw), testImpactRelProvenanceList(relsRaw))
}

func (testPathProbeBackend) PathHasNodes(nodesRaw any) bool {
	for _, node := range testImpactNodeIdentityList(nodesRaw) {
		if node.ID != "" || node.UID != "" || len(node.Labels) > 0 {
			return true
		}
	}
	return false
}

func (testPathProbeBackend) PathNodes(nodesRaw any) []deployment.ImpactNodeIdentity {
	return testImpactNodeIdentityList(nodesRaw)
}

func (testPathProbeBackend) ResourceInvestigationHops(relsRaw any) []map[string]any {
	items, ok := relsRaw.([]any)
	if !ok {
		return []map[string]any{}
	}
	hops := make([]map[string]any, 0, len(items))
	for _, item := range items {
		var relType string
		var props map[string]any
		switch rel := item.(type) {
		case neo4jdriver.Relationship:
			relType = rel.Type
			props = rel.Props
		case map[string]any:
			relType = querycontract.StringVal(rel, "type")
			props, _ = rel["properties"].(map[string]any)
		default:
			continue
		}
		reason := ""
		if r, ok := props["reason"].(string); ok && strings.TrimSpace(r) != "" {
			reason = r
		} else if et, ok := props["evidence_type"].(string); ok {
			reason = et
		}
		hops = append(hops, map[string]any{
			"type":       relType,
			"confidence": props["confidence"],
			"reason":     reason,
		})
	}
	return hops
}

func testImpactRelProvenanceList(raw any) []deployment.ImpactRelProvenance {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]deployment.ImpactRelProvenance, 0, len(items))
	for _, item := range items {
		var relType string
		var props map[string]any
		switch rel := item.(type) {
		case neo4jdriver.Relationship:
			relType, props = rel.Type, rel.Props
		case map[string]any:
			relType = querycontract.StringVal(rel, "type")
			props, _ = rel["properties"].(map[string]any)
		default:
			continue
		}
		p := deployment.ImpactRelProvenance{RelType: relType}
		if conf, ok := props["confidence"].(float64); ok {
			p.Confidence = conf
			p.HasConf = true
		}
		if reason, ok := props["reason"].(string); ok {
			p.Reason = reason
		}
		out = append(out, p)
	}
	return out
}

func testImpactNodeIdentityList(raw any) []deployment.ImpactNodeIdentity {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]deployment.ImpactNodeIdentity, 0, len(items))
	for _, item := range items {
		switch node := item.(type) {
		case neo4jdriver.Node:
			id := testImpactNodeIdentityFromProps(node.Props)
			id.Labels = append([]string(nil), node.Labels...)
			out = append(out, id)
		case map[string]any:
			var id deployment.ImpactNodeIdentity
			if props, ok := node["properties"].(map[string]any); ok {
				id = testImpactNodeIdentityFromProps(props)
			} else {
				id = testImpactNodeIdentityFromProps(node)
			}
			id.Labels = querycontract.StringSliceVal(node, "labels")
			out = append(out, id)
		default:
			out = append(out, deployment.ImpactNodeIdentity{})
		}
	}
	return out
}

func testImpactNodeIdentityFromProps(props map[string]any) deployment.ImpactNodeIdentity {
	return deployment.ImpactNodeIdentity{
		ID:           querycontract.StringVal(props, "id"),
		Name:         querycontract.StringVal(props, "name"),
		UID:          querycontract.StringVal(props, "uid"),
		RepoID:       querycontract.FirstNonEmptyString(querycontract.StringVal(props, "repo_id"), querycontract.StringVal(props, "owning_repo_id")),
		ResourceType: querycontract.StringVal(props, "resource_type"),
		DataType:     querycontract.StringVal(props, "data_type"),
	}
}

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
		workloadContext, err = entityHandler.FetchWorkloadContextForOperation(ctx, "w.id = $workload_id", map[string]any{"workload_id": workloadID}, "deployment_trace")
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

type testCodeSurfaceBackend struct{}

func (testCodeSurfaceBackend) FetchCodeSurface(
	ctx context.Context,
	h *impact.Handler,
	req impact.ChangeSurfaceInvestigationRequest,
	fetchPathSymbols func(context.Context, impact.ChangeSurfaceInvestigationRequest) ([]map[string]any, bool, error),
) (map[string]any, error) {
	access := querycontract.RepositoryAccessFilterFromContext(ctx)
	if req.RepoID != "" && !impact.RepoIDAllowed(req.RepoID, access) {
		return nil, impact.ErrChangeSurfaceRepoNotGranted
	}
	files := impact.ChangeSurfaceFileMaps(req.ChangedPaths, req.RepoID)
	symbols := make([]map[string]any, 0)
	evidenceGroups := make([]map[string]any, 0)
	truncated, poolTruncated := false, false
	poolStatus := ""
	sourceBackends := []string{}

	if req.Topic != "" {
		if access.Scoped() && access.Empty() {
			// no rows
		} else if h == nil || h.Content == nil {
			return nil, codequery.ErrCodeTopicBackendUnavailable
		} else {
			investigator, ok := h.Content.(codequery.CodeTopicContentInvestigator)
			if !ok {
				return nil, codequery.ErrCodeTopicBackendUnavailable
			}
			topicReq := codequery.CodeTopicInvestigationRequest{
				Topic: req.Topic, RepoID: req.RepoID, Limit: req.Limit + 1, Offset: req.Offset,
				Intent: "change_surface", Terms: codequery.CodeTopicSearchTerms(req.Topic, "", nil),
			}
			if req.RepoID == "" && access.Scoped() {
				topicReq.AllowedRepositoryIDs = access.RepositorySearchIDs()
			}
			rows, err := investigator.InvestigateCodeTopic(ctx, topicReq)
			if err != nil {
				return nil, fmt.Errorf("investigate code topic: %w", err)
			}
			if access.Scoped() {
				filtered := make([]codequery.CodeTopicEvidenceRow, 0, len(rows))
				for _, row := range rows {
					if impact.RepoIDAllowed(row.RepoID, access) {
						filtered = append(filtered, row)
					}
				}
				rows = filtered
			}
			if req.Offset > 0 && len(rows) == 0 {
				poolStatus = "unknown_empty_page"
			}
			for _, row := range rows {
				if row.PoolTruncated {
					poolTruncated = true
					break
				}
			}
			pageTruncated := len(rows) > req.Limit
			if pageTruncated {
				rows = rows[:req.Limit]
			}
			truncated = pageTruncated || poolTruncated
			sourceBackends = append(sourceBackends, "postgres_content_store")
			for index, row := range rows {
				files = codequery.AppendMatchedFile(files, row)
				if row.EntityID != "" {
					symbols = append(symbols, codequery.CodeTopicSymbol(row, index+1))
				}
				evidenceGroups = append(evidenceGroups, codequery.CodeTopicEvidenceGroup(row, index+1))
			}
		}
	}
	pathSymbolsTruncated := false
	if len(req.ChangedPaths) > 0 && h != nil && h.Content != nil {
		pathSymbols, symbolsTruncated, err := fetchPathSymbols(ctx, req)
		if err != nil {
			return nil, err
		}
		symbols = impact.AppendUniqueSymbolMaps(symbols, pathSymbols)
		pathSymbolsTruncated = symbolsTruncated
		sourceBackends = append(sourceBackends, "postgres_content_store")
	}
	truncated = truncated || pathSymbolsTruncated
	coverage := map[string]any{
		"query_shape": "content_topic_and_changed_path_surface", "changed_path_count": len(req.ChangedPaths),
		"changed_path_lookup": "path_scoped", "returned_symbols": len(symbols),
		"limit": req.Limit, "offset": req.Offset, "truncated": truncated,
		"candidate_pool_truncated": poolTruncated, "path_symbols_truncated": pathSymbolsTruncated,
	}
	if poolStatus != "" {
		coverage["state"] = "partial"
		coverage["candidate_pool_status"] = poolStatus
	}
	return map[string]any{
		"topic": req.Topic, "changed_files": files, "matched_file_count": len(files),
		"touched_symbols": symbols, "symbol_count": len(symbols), "evidence_groups": evidenceGroups,
		"truncated": truncated, "candidate_pool_truncated": poolTruncated,
		"source_backends": impact.UniqueStrings(sourceBackends), "coverage": coverage,
	}, nil
}

func init() {
	impact.DefaultCodeSurface = testCodeSurfaceBackend{}
	impact.DefaultTraceContext = testTraceContextBackend{}
	impact.DefaultPathProbe = testPathProbeBackend{}
	impact.AttachPreChangeImpactPacket = func(data map[string]any, summary string, truth *querycontract.TruthEnvelope) map[string]any {
		metadata, _ := answer.AnswerMetadataFromData(data)
		out := answer.WithAnswerPacketCompanion(data, truth, answer.AnswerPacketCompanionInput{
			PromptFamily: "pre_change.impact",
			Question:     "What does this change affect, what evidence proves it, and what should I inspect next?",
			PrimaryTool:  "analyze_pre_change_impact",
			PrimaryRoute: "/api/v0/impact/pre-change",
			Summary:      summary,
			ResultRef:    "eshu://api-result/impact/pre-change",
			Truncated:    metadata.Truncated || len(metadata.MissingEvidence) > 0,
		})
		data["answer_packet"] = out["answer_packet"]
		return data
	}
	impact.AttachDeveloperChangePlanPacket = func(data map[string]any, summary string, truth *querycontract.TruthEnvelope) map[string]any {
		metadata, _ := answer.AnswerMetadataFromData(data)
		out := answer.WithAnswerPacketCompanion(data, truth, answer.AnswerPacketCompanionInput{
			PromptFamily: "developer.change_plan",
			Question:     "What safe, read-only action plan should guide this change?",
			PrimaryTool:  "plan_developer_change",
			PrimaryRoute: "/api/v0/impact/developer-change-plan",
			Summary:      summary,
			ResultRef:    "eshu://api-result/impact/developer-change-plan",
			Truncated:    metadata.Truncated || len(metadata.MissingEvidence) > 0,
		})
		data["answer_packet"] = out["answer_packet"]
		return data
	}
}

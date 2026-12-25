// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package chain

import (
	"fmt"
	"slices"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/array"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
)

type supplyChainRuntimePlan struct {
	Plan          supplyChainRuntimePlanNode `json:"Plan"`
	PlanningTime  float64                    `json:"Planning Time"`
	ExecutionTime float64                    `json:"Execution Time"`
}

type supplyChainRuntimePlanNode struct {
	NodeType          string                       `json:"Node Type"`
	IndexName         string                       `json:"Index Name"`
	ActualRows        float64                      `json:"Actual Rows"`
	ActualLoops       float64                      `json:"Actual Loops"`
	SharedHitBlocks   int64                        `json:"Shared Hit Blocks"`
	SharedReadBlocks  int64                        `json:"Shared Read Blocks"`
	TempReadBlocks    int64                        `json:"Temp Read Blocks"`
	TempWrittenBlocks int64                        `json:"Temp Written Blocks"`
	Plans             []supplyChainRuntimePlanNode `json:"Plans"`
}

// supplyChainRuntimeBlockNoiseFloor is the block count below which the
// 1-percent gate does not fire: a path that touches a handful of blocks on
// one run and none on the other has not drifted. Seeded regressions move
// thousands of blocks, so the floor costs no signal (#7553).
const supplyChainRuntimeBlockNoiseFloor = 16

// supplyChainRuntimeBlocksDrifted is the pure predicate behind the 1-percent
// gate: drift beyond 1 percent at or above the noise floor.
func supplyChainRuntimeBlocksDrifted(first, second int64) bool {
	diff := first - second
	if diff < 0 {
		diff = -diff
	}
	ceiling := max(first, second)
	return ceiling >= supplyChainRuntimeBlockNoiseFloor && diff*100 > ceiling
}

func supplyChainRuntimePlanNodeTypes(node supplyChainRuntimePlanNode, acc []string) []string {
	acc = append(acc, node.NodeType)
	for _, child := range node.Plans {
		acc = supplyChainRuntimePlanNodeTypes(child, acc)
	}
	return acc
}

// supplyChainRuntimePlanStabilityBreach checks two consecutive EXPLAIN runs
// of one case and returns "" on pass: identical whole-tree node-type sets,
// shared touches (hit+read; the split shifts with cache warmth) within
// 1 percent, and temp read/written within 1 percent. Temp gates on
// stability rather than zero because the high-cardinality cases spill at
// stock 4MB work_mem on both runs (#7553 verdict C).
func supplyChainRuntimePlanStabilityBreach(
	t *testing.T,
	name string,
	first, second supplyChainRuntimePlan,
) string {
	t.Helper()
	firstTypes := supplyChainRuntimePlanNodeTypes(first.Plan, nil)
	secondTypes := supplyChainRuntimePlanNodeTypes(second.Plan, nil)
	if !slices.Equal(firstTypes, secondTypes) {
		return fmt.Sprintf("node set drifted between runs:\nfirst=%v\nsecond=%v", firstTypes, secondTypes)
	}
	firstShared := first.Plan.SharedHitBlocks + first.Plan.SharedReadBlocks
	secondShared := second.Plan.SharedHitBlocks + second.Plan.SharedReadBlocks
	if supplyChainRuntimeBlocksDrifted(firstShared, secondShared) {
		return fmt.Sprintf("shared blocks drifted: %d vs %d, want within 1 percent", firstShared, secondShared)
	}
	if supplyChainRuntimeBlocksDrifted(first.Plan.TempReadBlocks, second.Plan.TempReadBlocks) {
		return fmt.Sprintf("temp_read drifted: %d vs %d, want within 1 percent",
			first.Plan.TempReadBlocks, second.Plan.TempReadBlocks)
	}
	if supplyChainRuntimeBlocksDrifted(first.Plan.TempWrittenBlocks, second.Plan.TempWrittenBlocks) {
		return fmt.Sprintf("temp_written drifted: %d vs %d, want within 1 percent",
			first.Plan.TempWrittenBlocks, second.Plan.TempWrittenBlocks)
	}
	return ""
}

func supplyChainRuntimeFilterExplainArgs(filter packet.ExplanationFilter) []any {
	args := []any{
		impact.FindingFactKind,
		filter.FindingID,
		filter.AdvisoryID,
		filter.CVEID,
		filter.PackageID,
		filter.RepositoryID,
		filter.SubjectDigest,
		filter.WorkloadID,
		filter.ServiceID,
		filter.ImageRef,
		array.Of(filter.AllowedRepositoryIDs),
		array.Of(filter.AllowedScopeIDs),
		impact.SuppressionReadAt(nil),
	}
	return append(args, supplyChainRuntimeFilterCallerArgs()...)
}

func supplyChainRuntimeFilterListArgs(filter impact.FindingFilter) []any {
	args := []any{
		impact.FindingFactKind,
		filter.CVEID,
		filter.PackageID,
		filter.RepositoryID,
		filter.SubjectDigest,
		filter.Status,
		filter.AdvisoryID,
		filter.Ecosystem,
		filter.ServiceID,
		filter.WorkloadID,
		filter.Environment,
		filter.Severity,
		filter.DetectionProfile,
		filter.PriorityBucket,
		filter.MinPriorityScore,
		filter.ImageRef,
		filter.AfterFindingID,
		impact.NormalizeSort(filter.Sort),
		filter.Limit,
		filter.SuppressionState,
		filter.IncludeSuppressed,
		array.Of(filter.AllowedRepositoryIDs),
		array.Of(filter.AllowedScopeIDs),
		// $24::timestamptz -- the suppression-expiry evaluation time. Production
		// passes supplyChainImpactSuppressionReadAt(s.Now) as the 24th argument in
		// ListSupplyChainImpactFindings, and this list is bound against that same
		// query, so a placeholder added there must be added here too. Omitting it
		// fails at bind time with "expected 24 arguments, got 23", before any plan
		// is produced, so every plan assertion below is skipped rather than run.
		impact.SuppressionReadAt(nil),
	}
	args = append(args, supplyChainRuntimeFilterCallerArgs()...)
	// Lane 2A sibling (#12259): KEV ($31) and reachability ($32) ride after the
	// caller-authorization binds, mirroring PostgresFindingStore.
	return append(args, filter.KEV, filter.Reachability)
}

func supplyChainRuntimeFilterAggregateArgs(filter impact.AggregateFilter) []any {
	args := []any{
		filter.CVEID,
		filter.PackageID,
		filter.RepositoryID,
		filter.SubjectDigest,
		filter.Status,
		filter.AdvisoryID,
		filter.Ecosystem,
		filter.ServiceID,
		filter.WorkloadID,
		filter.Environment,
		filter.Severity,
		filter.DetectionProfile,
		filter.PriorityBucket,
		filter.MinPriorityScore,
		filter.SuppressionState,
		filter.IncludeSuppressed,
		filter.ImageRef,
		array.Of(filter.AllowedRepositoryIDs),
		array.Of(filter.AllowedScopeIDs),
		impact.SuppressionReadAt(nil),
	}
	args = append(args, supplyChainRuntimeFilterCallerArgs()...)
	// Lane 2A (#12259): KEV ($27) and reachability ($28) ride after the
	// caller-authorization binds, mirroring PostgresAggregateStore.
	return append(args, filter.KEV, filter.Reachability)
}

func supplyChainRuntimeFilterCallerArgs() []any {
	return []any{false, "", "", "", "", array.Of([]string{})}
}

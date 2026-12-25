// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import "go.opentelemetry.io/otel/attribute"

// AttrAction returns an action attribute for metric recording.
func AttrAction(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionAction, v)
}

// AttrBranch returns a branch attribute for metric recording.
func AttrBranch(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionBranch, v)
}

// AttrCaller returns a caller attribute naming the service that ran a
// canonical-backends read.
func AttrCaller(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionCaller, v)
}

// AttrCollectorInstanceID returns a collector_instance_id attribute.
func AttrCollectorInstanceID(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionCollectorInstanceID, v)
}

// AttrCollectorKind returns a collector_kind attribute.
func AttrCollectorKind(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionCollectorKind, v)
}

// AttrCoverageState returns a coverage_state attribute.
func AttrCoverageState(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionCoverageState, v)
}

// AttrDomain returns a domain attribute.
func AttrDomain(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionDomain, v)
}

// AttrFailureClass returns a failure_class attribute.
func AttrFailureClass(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionFailureClass, v)
}

// AttrInvariant returns an invariant attribute naming a failed assertion.
func AttrInvariant(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionInvariant, v)
}

// AttrMetadataPath returns a metadata_path attribute.
func AttrMetadataPath(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionMetadataPath, v)
}

// AttrModelKey returns a model_key attribute naming a status summary model.
func AttrModelKey(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionModelKey, v)
}

// AttrNodeLabel returns a node_label attribute.
func AttrNodeLabel(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionNodeLabel, v)
}

// AttrOperation returns an operation attribute.
func AttrOperation(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionOperation, v)
}

// AttrOutcome returns an outcome attribute.
func AttrOutcome(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionOutcome, v)
}

// AttrOwnershipFamily returns a family attribute.
func AttrOwnershipFamily(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionOwnershipFamily, v)
}

// AttrPatternClass returns a pattern_class attribute.
func AttrPatternClass(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionPatternClass, v)
}

// AttrQueryReadCacheFamily returns the bounded route-family attribute for query
// read-cache counters.
func AttrQueryReadCacheFamily(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionOwnershipFamily, v)
}

// AttrQuotaKind returns a quota_kind attribute.
func AttrQuotaKind(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionQuotaKind, v)
}

// AttrRead returns a read attribute.
func AttrRead(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionRead, v)
}

// AttrReason returns a reason attribute.
func AttrReason(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionReason, v)
}

// AttrRequeueReason returns a reason attribute for a closed RequeueReason.
func AttrRequeueReason(r RequeueReason) attribute.KeyValue {
	return attribute.String(MetricDimensionReason, string(r))
}

// AttrResolvedBy returns a resolved_by attribute.
func AttrResolvedBy(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionResolvedBy, v)
}

// AttrRoute returns a route attribute.
func AttrRoute(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionRoute, v)
}

// AttrScopeClass returns a scope_class attribute.
func AttrScopeClass(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionScopeClass, v)
}

// AttrSearchPath returns a search_path attribute.
func AttrSearchPath(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionSearchPath, v)
}

// AttrSource returns a source attribute.
func AttrSource(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionSource, v)
}

// AttrSourceSystem returns a source_system attribute.
func AttrSourceSystem(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionSourceSystem, v)
}

// AttrStatusClass returns a status_class attribute.
func AttrStatusClass(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionStatusClass, v)
}

// AttrSummaryReason returns a reason attribute for a status summary read or scrape.
func AttrSummaryReason(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionReason, v)
}

// AttrSummarySource returns a source attribute for a status summary read or scrape.
func AttrSummarySource(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionSource, v)
}

// AttrTable returns a table attribute.
func AttrTable(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionTable, v)
}

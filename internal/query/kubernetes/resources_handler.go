// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/tracing"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// The route constants are standalone declarations so scripts/verify-openapi.sh
// can resolve the HandleFunc constants.
const resourcesRoute = "GET /api/v0/kubernetes/resources"

const resourceSummaryRoute = "GET /api/v0/kubernetes/resources/summary"

const (
	liveObjectsUnavailableMessage = "kubernetes resources require the kubernetes_live_objects_current read model"
	repoBindingUnavailableMessage = "the repo_id filter requires the graph GitOps binding reader"
	listResourcesFailedMessage    = "list kubernetes resources failed"
	summaryResourcesFailedMessage = "summarize kubernetes resources failed"
)

// RepoBinding is the bounded set of live objects the graph binds to one
// repository through KubernetesGitOpsApplication-[:DEPLOYS_FROM]->Repository,
// the application's SYNCS_RESOURCE workloads, and the application itself.
type RepoBinding struct {
	Keys      []ObjectKey
	Truncated bool
	// NotGranted reports that the caller's grant excludes the repository, so
	// the binding was not read and its size stays undisclosed.
	NotGranted bool
}

// RepoLiveObjectBinder resolves the live objects a repository deploys and the
// caller's grant admits.
type RepoLiveObjectBinder interface {
	BindRepoLiveObjects(ctx context.Context, repoID string, grant ResourceGrant, limit int) (RepoBinding, error)
}

// gateLiveObjects writes 501 or 503 and returns false when the live object
// read model cannot serve capability.
func (h *Handler) gateLiveObjects(w http.ResponseWriter, r *http.Request, capability string) bool {
	if querycontract.CapabilityUnsupported(h.profile(), capability) {
		querycontract.WriteContractError(w, r, http.StatusNotImplemented, liveObjectsUnavailableMessage,
			querycontract.ErrorCodeUnsupportedCapability, capability, h.profile(), querycontract.RequiredProfile(capability))
		return false
	}
	if h.LiveObjects == nil {
		querycontract.WriteContractError(w, r, http.StatusServiceUnavailable, liveObjectsUnavailableMessage,
			querycontract.ErrorCodeBackendUnavailable, capability, h.profile(), querycontract.RequiredProfile(capability))
		return false
	}
	return true
}

// grantFromRequest returns the caller's live object grant.
func grantFromRequest(r *http.Request) ResourceGrant {
	return GrantFromAccess(querycontract.RepositoryAccessFilterFromContext(r.Context()))
}

// parseResourceLimit reads the required limit and rejects out-of-range
// values instead of clamping them.
func parseResourceLimit(r *http.Request) (int, error) {
	raw := querycontract.QueryParam(r, "limit")
	if raw == "" {
		return 0, fmt.Errorf("%w: limit is required", errInvalidResourceFilter)
	}
	limit, err := strconv.Atoi(raw)
	if err != nil || limit <= 0 || limit > resourceMaxLimit {
		return 0, fmt.Errorf("%w: limit must be between 1 and %d", errInvalidResourceFilter, resourceMaxLimit)
	}
	return limit, nil
}

func parseResourceOffset(r *http.Request, maxOffset int) (int, error) {
	raw := querycontract.QueryParam(r, "offset")
	if raw == "" {
		return 0, nil
	}
	offset, err := strconv.Atoi(raw)
	if err != nil || offset < 0 || offset > maxOffset {
		return 0, fmt.Errorf("%w: offset must be between 0 and %d", errInvalidResourceFilter, maxOffset)
	}
	return offset, nil
}

// parseResourceMatch reads the shared list and summary filters.
func parseResourceMatch(r *http.Request) (ResourceMatch, error) {
	m := ResourceMatch{
		ClusterID:      querycontract.QueryParam(r, "cluster_id"),
		Namespace:      querycontract.QueryParam(r, "namespace"),
		Kind:           querycontract.QueryParam(r, "kind"),
		Query:          querycontract.QueryParam(r, "q"),
		ImageRef:       querycontract.QueryParam(r, "image_ref"),
		ServiceAccount: querycontract.QueryParam(r, "service_account"),
		NodeName:       querycontract.QueryParam(r, "node_name"),
		WorkloadID:     querycontract.QueryParam(r, "workload_id"),
		Environment:    querycontract.QueryParam(r, "environment"),
		RepoID:         querycontract.QueryParam(r, "repo_id"),
	}
	if raw := r.URL.Query()["label"]; len(raw) > 0 {
		if len(raw) > 1 {
			return ResourceMatch{}, fmt.Errorf("%w: label may be given once", errInvalidResourceFilter)
		}
		key, value, err := parseLabelSelector(raw[0])
		if err != nil {
			return ResourceMatch{}, err
		}
		m.LabelKey, m.LabelValue, m.HasLabel = key, value, true
	}
	return m, m.validate()
}

// Repo binding omission sections. repo_binding reports a binding that hit
// RepoBindingMaxObjects (Total is that bound). repo_binding.not_granted
// reports that the caller's grant excludes the repository, so no live objects
// were read at all: neither the GitOps-bound rows nor the rows the ownership
// read model assigns to it (Total is 0: nothing was computed).
const (
	omissionRepoBinding           = "repo_binding"
	omissionRepoBindingNotGranted = "repo_binding.not_granted"
)

// repoBindingOutcome is what bindRepo resolved for one request.
type repoBindingOutcome struct {
	// omissions are the truth omissions the binding implies.
	omissions []querycontract.TruthOmission
	// notGranted reports that the caller's grant excludes repo_id. The read
	// must return an empty result without querying live objects: the owning
	// rows of an ungranted repository are as undisclosable as its binding.
	notGranted bool
}

// bindRepo resolves the graph repo binding when repo_id is set and returns the
// outcome it implies; a failure writes failedMessage, the calling route's own
// failure text. ok=false means a response was written.
func (h *Handler) bindRepo(w http.ResponseWriter, r *http.Request, m *ResourceMatch, grant ResourceGrant, capability, failedMessage string) (outcome repoBindingOutcome, ok bool) {
	if m.RepoID == "" {
		return repoBindingOutcome{}, true
	}
	if h.RepoBinder == nil {
		querycontract.WriteContractError(w, r, http.StatusServiceUnavailable, repoBindingUnavailableMessage,
			querycontract.ErrorCodeBackendUnavailable, capability, h.profile(), querycontract.RequiredProfile(capability))
		return repoBindingOutcome{}, false
	}
	binding, err := h.RepoBinder.BindRepoLiveObjects(r.Context(), m.RepoID, grant, RepoBindingMaxObjects)
	if err != nil {
		if tracing.WriteGraphReadError(w, r, err, capability) {
			return repoBindingOutcome{}, false
		}
		tracing.WriteServerFailure(w, r, err, http.StatusInternalServerError, failedMessage)
		return repoBindingOutcome{}, false
	}
	m.RepoObjectKeys = binding.Keys
	status := "bound"
	switch {
	case binding.NotGranted:
		status = "not_granted"
		outcome.notGranted = true
		outcome.omissions = append(outcome.omissions, querycontract.TruthOmission{Section: omissionRepoBindingNotGranted, Detail: "omitted"})
	case binding.Truncated:
		status = "truncated"
		outcome.omissions = append(outcome.omissions, querycontract.TruthOmission{Section: omissionRepoBinding, Detail: "omitted", Total: RepoBindingMaxObjects})
	}
	trace.SpanFromContext(r.Context()).SetAttributes(
		attribute.String("eshu.kubernetes.repo_binding.status", status),
		attribute.Int("eshu.kubernetes.repo_binding.keys", len(binding.Keys)),
	)
	return outcome, true
}

func (h *Handler) listResources(w http.ResponseWriter, r *http.Request) {
	r, span := startQueryHandlerSpan(r, telemetry.SpanQueryKubernetesResources, resourcesRoute, ResourcesCapability)
	defer span.End()
	if !h.gateLiveObjects(w, r, ResourcesCapability) {
		return
	}
	limit, err := parseResourceLimit(r)
	if err != nil {
		querycontract.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	match, err := parseResourceMatch(r)
	if err != nil {
		querycontract.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	var after *ResourceKeyset
	if token := querycontract.QueryParam(r, "cursor"); token != "" {
		if after, err = decodeResourceCursor(token, match); err != nil {
			querycontract.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	grant := grantFromRequest(r)
	envelope := querycontract.BuildTruthEnvelope(h.profile(), ResourcesCapability, querycontract.TruthBasisRuntimeState,
		"resolved from the kubernetes_live_objects_current live object read model in browse keyset order")
	rows := []ResourceRow{}
	noRead := grant.empty()
	if !grant.empty() {
		outcome, ok := h.bindRepo(w, r, &match, grant, ResourcesCapability, listResourcesFailedMessage)
		if !ok {
			return
		}
		if outcome.notGranted {
			noRead = true
			envelope = querycontract.BuildTruthEnvelope(h.profile(), ResourcesCapability, querycontract.TruthBasisNoBackendRead,
				"scoped token grants exclude repo_id; kubernetes resources are empty")
		} else {
			rows, err = h.LiveObjects.ListLiveObjects(r.Context(), ResourceFilter{Match: match, Grant: grant, After: after, Limit: limit + 1})
			if err != nil {
				writeLiveReadFailure(w, r, err, ResourcesCapability, listResourcesFailedMessage)
				return
			}
		}
		envelope.Omissions = append(envelope.Omissions, outcome.omissions...)
	} else {
		envelope = querycontract.BuildTruthEnvelope(h.profile(), ResourcesCapability, querycontract.TruthBasisNoBackendRead,
			"scoped token grants authorize no scopes; kubernetes resources are empty")
	}
	truncated := len(rows) > limit
	if truncated {
		rows = rows[:limit]
	}
	if !noRead {
		h.applyListFreshness(envelope, rows)
	}
	body := map[string]any{"resources": rows, "count": len(rows), "limit": limit, "truncated": truncated}
	var nextArgs map[string]any
	if truncated && len(rows) > 0 {
		token, err := encodeResourceCursor(match, rows[len(rows)-1].keyset())
		if err != nil {
			tracing.WriteServerFailure(w, r, err, http.StatusInternalServerError, listResourcesFailedMessage)
			return
		}
		body["next_cursor"] = token
		nextArgs = map[string]any{"cursor": token}
	}
	hasCursor := after != nil
	if noRead {
		body["pagination"] = pagination.CursorExact(0, limit, 0, hasCursor, false, nil, "count_kubernetes_resources")
	} else {
		body["pagination"] = pagination.CursorLowerBound(len(rows), limit, hasCursor, truncated, nextArgs, "count_kubernetes_resources")
	}
	querycontract.WriteSuccess(w, r, http.StatusOK, body, envelope)
}

func (h *Handler) summarizeResources(w http.ResponseWriter, r *http.Request) {
	r, span := startQueryHandlerSpan(r, telemetry.SpanQueryKubernetesResourceSummary, resourceSummaryRoute, ResourceSummaryCapability)
	defer span.End()
	if !h.gateLiveObjects(w, r, ResourceSummaryCapability) {
		return
	}
	limit, err := parseResourceLimit(r)
	if err != nil {
		querycontract.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	offset, err := parseResourceOffset(r, resourceSummaryMaxOffset)
	if err != nil {
		querycontract.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	groupBy := ResourceGroupBy(querycontract.QueryParam(r, "group_by"))
	if _, ok := summaryGroupColumn(groupBy); !ok {
		querycontract.WriteError(w, http.StatusBadRequest,
			"group_by must be one of cluster, namespace, kind, environment, node_instance_type")
		return
	}
	match, err := parseResourceMatch(r)
	if err != nil {
		querycontract.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	grant := grantFromRequest(r)
	envelope := querycontract.BuildTruthEnvelope(h.profile(), ResourceSummaryCapability, querycontract.TruthBasisRuntimeState,
		"grouped counts from the kubernetes_live_objects_current live object read model; value \"\" is the unbound bucket")
	summary := ResourceSummary{Buckets: []ResourceSummaryBucket{}}
	noRead := grant.empty()
	if grant.empty() {
		envelope = querycontract.BuildTruthEnvelope(h.profile(), ResourceSummaryCapability, querycontract.TruthBasisNoBackendRead,
			"scoped token grants authorize no scopes; kubernetes resource counts are empty")
	} else {
		outcome, ok := h.bindRepo(w, r, &match, grant, ResourceSummaryCapability, summaryResourcesFailedMessage)
		if !ok {
			return
		}
		if outcome.notGranted {
			noRead = true
			envelope = querycontract.BuildTruthEnvelope(h.profile(), ResourceSummaryCapability, querycontract.TruthBasisNoBackendRead,
				"scoped token grants exclude repo_id; kubernetes resource counts are empty")
		} else {
			summary, err = h.LiveObjects.SummarizeLiveObjects(r.Context(), ResourceSummaryFilter{
				Match: match, Grant: grant, GroupBy: groupBy, Limit: limit + 1, Offset: offset,
			})
			if err != nil {
				writeLiveReadFailure(w, r, err, ResourceSummaryCapability, summaryResourcesFailedMessage)
				return
			}
		}
		envelope.Omissions = append(envelope.Omissions, outcome.omissions...)
	}
	truncated := len(summary.Buckets) > limit
	if truncated {
		summary.Buckets = summary.Buckets[:limit]
	}
	h.applySummaryFreshness(envelope, summary)
	var pageMeta pagination.Metadata
	switch {
	case noRead || summary.TotalBuckets > 0 || (offset == 0 && !truncated):
		pageMeta = pagination.OffsetExact(len(summary.Buckets), limit, offset, int(summary.TotalBuckets), truncated, "")
	default:
		pageMeta = pagination.OffsetLowerBound(len(summary.Buckets), limit, offset, truncated, "")
	}
	resp := map[string]any{
		"group_by":      groupBy,
		"buckets":       summary.Buckets,
		"count":         len(summary.Buckets),
		"total_buckets": summary.TotalBuckets,
		"total_objects": summary.TotalObjects,
		"limit":         limit,
		"offset":        offset,
		"truncated":     truncated,
		"pagination":    pageMeta,
	}
	if truncated && len(summary.Buckets) > 0 && offset+len(summary.Buckets) <= resourceSummaryMaxOffset {
		resp["next_offset"] = offset + len(summary.Buckets)
	} else {
		pageMeta.NextArgs = nil
		resp["pagination"] = pageMeta
	}
	querycontract.WriteSuccess(w, r, http.StatusOK, resp, envelope)
}

func (h *Handler) now() time.Time {
	if h != nil && h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func (h *Handler) snapshotStaleAfter() time.Duration {
	if h != nil && h.SnapshotStaleAfter > 0 {
		return h.SnapshotStaleAfter
	}
	return querycontract.DefaultSnapshotStaleAfter
}

// applyListFreshness stamps truth.freshness from the newest observation the
// returned rows carry, applying the shared staleness policy (#941, #946).
func (h *Handler) applyListFreshness(envelope *querycontract.TruthEnvelope, rows []ResourceRow) {
	if len(rows) == 0 {
		envelope.Freshness = querycontract.TruthFreshness{
			State:  querycontract.FreshnessUnavailable,
			Detail: "no live kubernetes objects matched the filter",
		}
		return
	}
	var newest time.Time
	for _, row := range rows {
		if row.ObservedAt.After(newest) {
			newest = row.ObservedAt
		}
	}
	h.applyLiveObjectObservedAtFreshness(envelope, newest)
}

// applySummaryFreshness stamps truth.freshness from the newest observation the
// counted rows carry, applying the shared staleness policy (#941, #946).
func (h *Handler) applySummaryFreshness(envelope *querycontract.TruthEnvelope, s ResourceSummary) {
	if s.TotalObjects == 0 {
		envelope.Freshness = querycontract.TruthFreshness{
			State:  querycontract.FreshnessUnavailable,
			Detail: "no live kubernetes objects matched the filter",
		}
		return
	}
	h.applyLiveObjectObservedAtFreshness(envelope, s.MaxObservedAt)
}

// applyLiveObjectObservedAtFreshness applies one shared freshness contract to
// non-empty live Kubernetes list and summary reads (#946): matched live
// objects with zero observation timestamps cannot be attested as fresh and
// report unavailable, while non-zero timestamps apply the shared staleness
// policy.
func (h *Handler) applyLiveObjectObservedAtFreshness(envelope *querycontract.TruthEnvelope, observedAt time.Time) {
	if observedAt.IsZero() {
		envelope.Freshness = querycontract.TruthFreshness{
			State:  querycontract.FreshnessUnavailable,
			Detail: "live kubernetes objects carry no observation timestamp",
		}
		return
	}
	envelope.Freshness = querycontract.TruthFreshness{State: querycontract.FreshnessFresh}
	querycontract.ApplyObservedAtFreshness(
		envelope, observedAt, h.now(), h.snapshotStaleAfter(),
		querycontract.FreshnessCauseMissingCollectorCompletion,
	)
}

// writeLiveReadFailure maps a store error: a filter error is 400, a graph or
// backend error keeps its contract mapping, and anything else is a fixed 500
// body with the cause recorded on the span.
func writeLiveReadFailure(w http.ResponseWriter, r *http.Request, err error, capability, message string) {
	if errors.Is(err, errInvalidResourceFilter) {
		querycontract.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if tracing.WriteGraphReadError(w, r, err, capability) {
		return
	}
	tracing.WriteServerFailure(w, r, err, http.StatusInternalServerError, message)
}

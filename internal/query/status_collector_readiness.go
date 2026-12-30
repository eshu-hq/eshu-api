// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/tracing"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/buildinfo"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/collector"
)

// collectorReadinessEntry is the redacted, console-consumable readiness record
// for one collector family or instance. It reuses the status promotion-proof
// vocabulary so the API and MCP surfaces speak the same readiness language and
// carries no credentials or raw provider payloads.
type collectorReadinessEntry struct {
	CollectorKind         string   `json:"collector_kind"`
	InstanceID            string   `json:"instance_id,omitempty"`
	DisplayName           string   `json:"display_name,omitempty"`
	PromotionState        string   `json:"promotion_state"`
	RuntimeCategory       string   `json:"runtime_category,omitempty"`
	Health                string   `json:"health,omitempty"`
	ClaimDriven           bool     `json:"claim_driven"`
	ClaimState            string   `json:"claim_state,omitempty"`
	SourceScope           string   `json:"source_scope,omitempty"`
	FixtureOnly           bool     `json:"fixture_only,omitempty"`
	EvidenceSources       []string `json:"evidence_sources,omitempty"`
	SourceSystems         []string `json:"source_systems,omitempty"`
	ObservationCount      int      `json:"observation_count,omitempty"`
	ReducerReadback       string   `json:"reducer_readback"`
	TelemetryHandles      []string `json:"telemetry_handles,omitempty"`
	Blockers              []string `json:"blockers,omitempty"`
	RecommendedNextAction string   `json:"recommended_next_action"`
	LastProofAt           any      `json:"last_proof_at,omitempty"`
	UpdatedAt             any      `json:"updated_at,omitempty"`
	// LastFailureClass, LastFailureOperation, and LastFailureAt name the newest
	// unresolved terminal fetch failure as bounded tokens. They are omitted
	// when the instance has none; the failure message never appears.
	LastFailureClass     string `json:"last_failure_class,omitempty"`
	LastFailureOperation string `json:"last_failure_operation,omitempty"`
	LastFailureAt        any    `json:"last_failure_at,omitempty"`
	// AcknowledgedFailure reports an operator-acknowledged terminal failure
	// (#8830): the instance reads promotion_state partial with the blocker
	// "terminal fetch failure acknowledged: <class> (<operation>)", never
	// implemented. It carries bounded tokens and times only; the operator's
	// reason is admin-only. Scoped callers keep it, like last_failure_*.
	AcknowledgedFailure *collectorAcknowledgedFailure `json:"acknowledged_failure,omitempty"`
	// RetiredDisabledCount and RetiredDisabledInstances carry non-blocking
	// historical metadata for disabled or deactivated sibling instances
	// coexisting with active instances of the same collector family (#12218).
	// Scoped callers keep RetiredDisabledCount while RetiredDisabledInstances
	// is withheld alongside InstanceID.
	RetiredDisabledCount     int                        `json:"retired_disabled_count,omitempty"`
	RetiredDisabledInstances []collectorRetiredInstance `json:"retired_disabled_instances,omitempty"`
	DeniedServices           []string                   `json:"denied_services,omitempty"`
	SkippedServices          []string                   `json:"skipped_services,omitempty"`
	WarningCount             int                        `json:"warning_count,omitempty"`
	WarningsTruncated        bool                       `json:"warnings_truncated,omitempty"`
}

// collectorReadinessStatusReadFailedMessage is the fixed body of a failed
// status snapshot read on GET /api/v0/status/collector-readiness and GET
// /api/v0/collector-readiness (#7674). The status snapshot reads through the
// guarded PostgreSQL reader, so a stale or timed-out reader answers the
// retryable 503 under collectorReadinessStatusCapability, which the error
// envelope names (#8227). The reader error goes on the request span, never
// into the body.
const collectorReadinessStatusReadFailedMessage = "collector readiness status read failed"

// collectorReadinessStatusCapability is the capability-matrix key a
// reader-fence 503 on GET /api/v0/status/collector-readiness and GET
// /api/v0/collector-readiness names in error.capability.
const collectorReadinessStatusCapability = "operations.collector_readiness_status"

// getCollectorReadiness serves the per-collector-family promotion readiness read
// model over the full collector fleet. It loads the same status report the rest
// of the status surface uses and projects collector.PromotionProofs so API
// and MCP callers see identical, redacted readiness truth.
//
// Short-TTL response caching and singleflight coalescing for this route are
// handled by the shared readcache.Middleware layer (#12490), which honors
// Cache-Control: no-cache, full AuthContext scope isolation, and read-cache
// telemetry.
func (h *StatusHandler) getCollectorReadiness(w http.ResponseWriter, r *http.Request) {
	if h.StatusReader == nil {
		WriteError(w, http.StatusServiceUnavailable, "status reader not configured")
		return
	}
	limit, offset, errMsg := parseStatusListPageParams(r, statusListDefaultLimit, statusListMaxLimit)
	if errMsg != "" {
		WriteError(w, http.StatusBadRequest, errMsg)
		return
	}

	redactInstance := scopedAuthContext(r.Context())

	asOf := time.Now()
	_, report, err := loadStatusReportFiltered(r.Context(), h.StatusReader, asOf, status.DefaultOptions(), operatorStatusSelection())
	if err != nil {
		if WriteGraphReadError(w, r, err, collectorReadinessStatusCapability) {
			return
		}
		tracing.WriteServerFailure(w, r, err, http.StatusInternalServerError, collectorReadinessStatusReadFailedMessage)
		return
	}

	// Evaluate evidence staleness against the snapshot's own AsOf, not a freshly
	// captured wall clock. The text (RenderText) and status-JSON surfaces already
	// classify against report.AsOf; matching them here keeps the three readiness
	// surfaces in agreement and makes the verdict a function of the snapshot
	// rather than of when this handler happens to run. In production the reader
	// stamps RawSnapshot.AsOf with the request time, so this preserves live
	// behavior while removing the wall-clock divergence.
	evidence := report.CollectorEvidence()
	runtimes := collector.RuntimeStatuses(evidence)
	proofs := collector.PromotionProofs(evidence, collector.PromotionOptions{
		AsOf:       report.AsOf,
		StaleAfter: collector.DefaultPromotionStaleAfter,
	})
	entries := collectorReadinessEntries(proofs, redactInstance)
	total := len(entries)
	start := min(offset, total)
	end := min(start+limit, total)
	page := entries[start:end]
	truncated := end < total

	payload := map[string]any{
		"version":      buildinfo.AppVersion(),
		"generated_at": asOf.UTC().Format(time.RFC3339),
		"readiness":    page,
		// status_counts is the complete server-side breakdown over ALL
		// entries before pagination (#931): its values sum strictly to
		// pagination.total, so a paginated page can never make the
		// category counts disagree with the total.
		"status_counts": collectorReadinessStatusCounts(entries),
		// collector_counts reconciles the collector-readiness entry count with
		// /status/collectors' runtime instance count over the same snapshot (#13595).
		"collector_counts": reconcileCollectorCountsWithEntries(r.Context(), collectorInventoryCounts(runtimes), total),
		"count":            len(page),
		"limit":            limit,
		"offset":           offset,
		"truncated":        truncated,
		"next_offset":      statusListNextOffset(offset, len(page), truncated),
		"pagination":       pagination.OffsetExact(len(page), limit, offset, total, truncated, ""),
	}

	WriteSuccess(w, r, http.StatusOK, payload, &TruthEnvelope{
		Level: TruthLevelExact,
		Basis: TruthBasisRuntimeState,
		Freshness: TruthFreshness{
			State:      FreshnessFresh,
			ObservedAt: asOf.UTC().Format(time.RFC3339),
		},
	})
}

// collectorCountReconciliation reconciles the runtime instance inventory
// reported by /collectors (/status/collectors) with the promotion-readiness
// inventory reported by /collector-readiness (/status/collector-readiness) on
// the same status snapshot (#13595):
//
//	readiness_entry_count == runtime_instance_count
//	    + unconfigured_family_count
//	    - retired_disabled_sibling_count
//	    - suppressed_unregistered_count
//
// It carries only aggregate counts (zero instance identities), so scoped and
// unscoped callers receive the identical reconciliation block.
type collectorCountReconciliation struct {
	RuntimeInstanceCount        int `json:"runtime_instance_count"`
	ReadinessEntryCount         int `json:"readiness_entry_count"`
	RetiredDisabledSiblingCount int `json:"retired_disabled_sibling_count"`
	UnconfiguredFamilyCount     int `json:"unconfigured_family_count"`
	SuppressedUnregisteredCount int `json:"suppressed_unregistered_count"`
}

func isDisabledRuntimeStatus(row collector.RuntimeStatus) bool {
	return row.StatusCategory == collector.RuntimeDisabled || row.Health == "disabled"
}

func collectorInventoryCounts(runtimes []collector.RuntimeStatus) collectorCountReconciliation {
	return collectorInventoryCountsWithCatalog(runtimes, collector.DefaultCatalog())
}

func collectorInventoryCountsWithCatalog(
	runtimes []collector.RuntimeStatus,
	catalog []collector.CatalogEntry,
) collectorCountReconciliation {
	byKind := make(map[string][]collector.RuntimeStatus)
	for _, row := range runtimes {
		byKind[row.CollectorKind] = append(byKind[row.CollectorKind], row)
	}

	cataloged := make(map[string]bool, len(catalog))
	counts := collectorCountReconciliation{
		RuntimeInstanceCount: len(runtimes),
	}

	reconcileFamily := func(rows []collector.RuntimeStatus) {
		var activeCount, disabledCount int
		hasConfiguredActive := false
		for _, row := range rows {
			if isDisabledRuntimeStatus(row) {
				disabledCount++
				continue
			}
			if row.CoordinatorRegistered {
				hasConfiguredActive = true
			}
			activeCount++
		}
		switch {
		case hasConfiguredActive:
			counts.ReadinessEntryCount += activeCount
			counts.RetiredDisabledSiblingCount += disabledCount
		case disabledCount > 0:
			counts.ReadinessEntryCount += disabledCount
			counts.SuppressedUnregisteredCount += activeCount
		default:
			counts.ReadinessEntryCount += activeCount
		}
	}

	for _, entry := range catalog {
		if cataloged[entry.CollectorKind] {
			continue
		}
		cataloged[entry.CollectorKind] = true
		rows := byKind[entry.CollectorKind]
		if len(rows) == 0 {
			counts.UnconfiguredFamilyCount++
			counts.ReadinessEntryCount++
			continue
		}
		reconcileFamily(rows)
	}
	for kind, rows := range byKind {
		if cataloged[kind] {
			continue
		}
		reconcileFamily(rows)
	}
	return counts
}

// reconcileCollectorCountsWithEntries verifies that the readiness entry count
// derived from RuntimeStatuses agrees with the actual PromotionProofs entry
// count rendered by getCollectorReadiness. If upstream catalog or partitioning
// logic ever diverges, it records the drift on the request span and warning
// log and pins readiness_entry_count to the rendered total.
func reconcileCollectorCountsWithEntries(
	ctx context.Context,
	counts collectorCountReconciliation,
	entryCount int,
) collectorCountReconciliation {
	if counts.ReadinessEntryCount == entryCount {
		return counts
	}
	trace.SpanFromContext(ctx).SetAttributes(
		attribute.Bool("eshu.collector_counts.readiness_drift", true),
		attribute.Int("eshu.collector_counts.derived_readiness_entries", counts.ReadinessEntryCount),
		attribute.Int("eshu.collector_counts.actual_readiness_entries", entryCount),
	)
	slog.Default().WarnContext(ctx, "collector_counts readiness_entry_count diverged from promotion proof entries",
		slog.Int("derived_readiness_entries", counts.ReadinessEntryCount),
		slog.Int("actual_readiness_entries", entryCount),
	)
	counts.ReadinessEntryCount = entryCount
	return counts
}

// collectorReadinessStatusCounts folds every entry into its promotion_state
// bucket (#931). All eight canonical promotion states are present even at
// zero; an empty state buckets as "unknown" and any future state keeps its
// own bucket, so the values always sum to len(entries) — the same total the
// handler reports as pagination.total.
func collectorReadinessStatusCounts(entries []collectorReadinessEntry) map[string]int {
	counts := map[string]int{
		collector.PromotionImplemented:      0,
		collector.PromotionPartial:          0,
		collector.PromotionFailed:           0,
		collector.PromotionStale:            0,
		collector.PromotionGated:            0,
		collector.PromotionDisabled:         0,
		collector.PromotionPermissionHidden: 0,
		collector.PromotionUnsupported:      0,
	}
	for _, entry := range entries {
		state := strings.TrimSpace(entry.PromotionState)
		if state == "" {
			state = "unknown"
		}
		counts[state]++
	}
	return counts
}

// collectorReadinessEntries projects promotion proofs into the readiness wire
// shape. When redactInstance is set (scoped callers) the per-instance identity is
// withheld so a scoped token sees family-level readiness only.
func collectorReadinessEntries(proofs []collector.PromotionProof, redactInstance bool) []collectorReadinessEntry {
	entries := make([]collectorReadinessEntry, 0, len(proofs))
	for _, proof := range proofs {
		entry := collectorReadinessEntry{
			CollectorKind:         proof.CollectorKind,
			InstanceID:            proof.InstanceID,
			DisplayName:           proof.DisplayName,
			PromotionState:        proof.PromotionState,
			RuntimeCategory:       proof.RuntimeCategory,
			Health:                proof.Health,
			ClaimDriven:           proof.ClaimDriven,
			ClaimState:            proof.ClaimState,
			SourceScope:           proof.SourceScope,
			FixtureOnly:           proof.FixtureOnly,
			EvidenceSources:       proof.EvidenceSources,
			SourceSystems:         proof.SourceSystems,
			ObservationCount:      proof.ObservationCount,
			ReducerReadback:       proof.ReducerReadback,
			TelemetryHandles:      proof.TelemetryHandles,
			Blockers:              proof.Blockers,
			RecommendedNextAction: recommendedNextAction(proof),
			LastProofAt:           nullableRFC3339(proof.LastObservedAt),
			UpdatedAt:             nullableRFC3339(proof.UpdatedAt),
			LastFailureClass:      proof.LastFailureClass,
			LastFailureOperation:  proof.LastFailureOperation,
			DeniedServices:        proof.DeniedServices,
			SkippedServices:       proof.SkippedServices,
			WarningCount:          proof.WarningCount,
			WarningsTruncated:     proof.WarningsTruncated,
		}
		if !proof.LastFailureAt.IsZero() {
			entry.LastFailureAt = nullableRFC3339(proof.LastFailureAt)
		}
		if proof.AcknowledgedFailure != nil {
			entry.AcknowledgedFailure = &collectorAcknowledgedFailure{
				FailureClass:     proof.AcknowledgedFailure.FailureClass,
				FailureOperation: proof.AcknowledgedFailure.FailureOperation,
				FailedAt:         nullableRFC3339(proof.AcknowledgedFailure.FailedAt),
				AcknowledgedAt:   nullableRFC3339(proof.AcknowledgedFailure.AcknowledgedAt),
			}
		}
		if len(proof.RetiredDisabledInstances) > 0 {
			entry.RetiredDisabledCount = len(proof.RetiredDisabledInstances)
			if !redactInstance {
				entry.RetiredDisabledInstances = collectorRetiredInstances(proof.RetiredDisabledInstances)
			}
		}
		if redactInstance {
			entry.InstanceID = ""
		}
		entries = append(entries, entry)
	}
	return entries
}

// recommendedNextAction maps a promotion proof to the single most useful next
// step a reviewer or operator should take. It reuses the proof's own safe
// blocker text so no provider detail is invented.
func recommendedNextAction(proof collector.PromotionProof) string {
	switch proof.PromotionState {
	case collector.PromotionImplemented:
		return "No action required; lane meets the promotion contract."
	case collector.PromotionPartial:
		if proof.AcknowledgedFailure != nil {
			return "A terminal failure is acknowledged and no longer fails this instance, but it is still happening. It is reported again when its class changes or it fails after a completed work item; fix the cause and let a completed work item land to clear it."
		}
		if proof.ReducerReadback == collector.ReadbackPending {
			return "Confirm reducer readback; source facts exist but have not been admitted."
		}
		return withBlocker("Complete the promotion contract", proof.Blockers)
	case collector.PromotionFailed:
		return withBlocker("Investigate the runtime failure", proof.Blockers)
	case collector.PromotionStale:
		return "Re-run the collector; the newest evidence is older than the freshness window."
	case collector.PromotionGated:
		return "Enable claims or remove the runtime profile gate to activate this lane."
	case collector.PromotionDisabled:
		return "Enable the collector instance to resume collection."
	case collector.PromotionPermissionHidden:
		return "Request access; this collector family is hidden by the active permission scope."
	case collector.PromotionUnsupported:
		return "Configure a collector instance for this family to begin collection."
	default:
		return "Review the collector configuration."
	}
}

func withBlocker(prefix string, blockers []string) string {
	if len(blockers) > 0 {
		return prefix + ": " + blockers[0]
	}
	return prefix + "."
}

// collectorAcknowledgedFailure is the wire shape of an acknowledged terminal
// failure on collector readiness.
type collectorAcknowledgedFailure struct {
	FailureClass     string `json:"failure_class"`
	FailureOperation string `json:"failure_operation"`
	FailedAt         any    `json:"failed_at,omitempty"`
	AcknowledgedAt   any    `json:"acknowledged_at,omitempty"`
}

// collectorRetiredInstance is the wire shape of one retired disabled sibling
// instance on collector readiness (#12218).
type collectorRetiredInstance struct {
	InstanceID     string `json:"instance_id"`
	DeactivatedAt  string `json:"deactivated_at,omitempty"`
	LastObservedAt string `json:"last_observed_at,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

func collectorRetiredInstances(rows []collector.RetiredInstance) []collectorRetiredInstance {
	out := make([]collectorRetiredInstance, 0, len(rows))
	for _, row := range rows {
		item := collectorRetiredInstance{
			InstanceID: row.InstanceID,
		}
		if !row.DeactivatedAt.IsZero() {
			item.DeactivatedAt = row.DeactivatedAt.UTC().Format(time.RFC3339)
		}
		if !row.LastObservedAt.IsZero() {
			item.LastObservedAt = row.LastObservedAt.UTC().Format(time.RFC3339)
		}
		if !row.UpdatedAt.IsZero() {
			item.UpdatedAt = row.UpdatedAt.UTC().Format(time.RFC3339)
		}
		out = append(out, item)
	}
	return out
}

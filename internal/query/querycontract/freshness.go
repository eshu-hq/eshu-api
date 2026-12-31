// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

import "time"

// FreshnessCause is the closed, prompt-facing reason a TruthFreshness state is
// not fresh. It explains WHY an answer is stale, building, or unavailable so a
// consumer can choose a bounded next check instead of treating the answer as
// wrong. Causality is distinct from correctness: a stale answer reflects truth
// that was correct at TruthFreshness.ObservedAt and has a known, named reason
// for lagging. The set is deliberately small and closed; handlers MUST NOT
// invent causes outside it, and MUST attach a cause only when they hold the
// evidence for it.
type FreshnessCause string

const (
	// FreshnessCausePendingRepoGeneration marks a freshness gap caused by a repo
	// whose generation has not yet completed; the next graph generation will
	// catch the answer up.
	FreshnessCausePendingRepoGeneration FreshnessCause = "pending_repo_generation"
	// FreshnessCauseReducerBacklog marks a freshness gap caused by queued reducer
	// projection that has not yet drained to the materialized graph or content.
	FreshnessCauseReducerBacklog FreshnessCause = "reducer_backlog"
	// FreshnessCauseDeadLetteredDomain marks a freshness gap caused by a
	// dead-lettered domain whose projection failed and is parked for repair.
	FreshnessCauseDeadLetteredDomain FreshnessCause = "dead_lettered_domain"
	// FreshnessCauseMissingCollectorCompletion marks a freshness gap caused by a
	// collector that has not reported a completed run for the requested coverage.
	FreshnessCauseMissingCollectorCompletion FreshnessCause = "missing_collector_completion"
	// FreshnessCauseContentCoverageUnavailable marks a freshness gap caused by
	// content coverage that is not yet indexed or available for the scope.
	FreshnessCauseContentCoverageUnavailable FreshnessCause = "content_coverage_unavailable"
	// FreshnessCauseUnsupportedProfile marks a freshness gap caused by an active
	// query profile that cannot serve authoritative truth for the capability.
	FreshnessCauseUnsupportedProfile FreshnessCause = "unsupported_profile"
	// FreshnessCauseRetentionExpired marks a freshness gap caused by history
	// that was deliberately pruned by a retention policy.
	FreshnessCauseRetentionExpired FreshnessCause = "retention_expired"
	// FreshnessCausePendingSearchVector marks a freshness gap caused by an
	// outstanding search-vector build: SearchVectorBuildRunner has active
	// scopes with pending vector rows for the semantic/hybrid search read
	// path. The cause clears once the runner publishes its search_vector_ready
	// completion signal (RunOnce completing a bounded sweep with zero pending
	// scopes).
	FreshnessCausePendingSearchVector FreshnessCause = "pending_search_vector"
)

// freshnessCauses is the closed enumeration of valid causes. Validation and the
// cause→next-call mapping both read it so a new cause cannot be added without
// a matching next-check entry.
var freshnessCauses = map[FreshnessCause]struct{}{
	FreshnessCausePendingRepoGeneration:      {},
	FreshnessCauseReducerBacklog:             {},
	FreshnessCauseDeadLetteredDomain:         {},
	FreshnessCauseMissingCollectorCompletion: {},
	FreshnessCauseContentCoverageUnavailable: {},
	FreshnessCauseUnsupportedProfile:         {},
	FreshnessCauseRetentionExpired:           {},
	FreshnessCausePendingSearchVector:        {},
}

// ValidFreshnessCause reports whether cause is a member of the closed cause
// enumeration. Callers that surface a cause from an upstream signal MUST gate on
// this so an unknown value never reaches the wire.
func ValidFreshnessCause(cause FreshnessCause) bool {
	_, ok := freshnessCauses[cause]
	return ok
}

// FreshnessNextCheck is a bounded, recommended follow-up call that drills into
// the freshness cause: a status, generation, coverage, citation, or queue
// surface a consumer can call to learn when the answer will catch up. It reuses
// the recommended_next_calls convention (a tool or route plus optional bounded
// params) rather than inventing a new shape.
type FreshnessNextCheck struct {
	// Tool is the MCP tool a consumer can call to drill into the cause. Optional
	// when Route is set.
	Tool string `json:"tool,omitempty"`
	// Route is the HTTP route a consumer can call to drill into the cause.
	// Optional when Tool is set.
	Route string `json:"route,omitempty"`
	// Reason is a short, human-readable explanation of what the next check
	// resolves.
	Reason string `json:"reason,omitempty"`
	// Params carries bounded query parameters for the next check. It is optional
	// and never free-form prose.
	Params map[string]string `json:"params,omitempty"`
}

// freshnessCauseNextChecks maps each closed cause to its bounded next check. The
// map is total over freshnessCauses; the matrix test asserts every enum value
// has an entry so a new cause cannot ship without a drilldown.
var freshnessCauseNextChecks = map[FreshnessCause]FreshnessNextCheck{
	FreshnessCausePendingRepoGeneration: {
		Tool: "get_index_status", Route: "GET /api/v0/status",
		Reason: "check repo generation progress; the answer catches up when the pending generation completes",
	},
	FreshnessCauseReducerBacklog: {
		Tool: "get_index_status", Route: "GET /api/v0/status",
		Reason: "check reducer queue depth; the answer catches up as the projection backlog drains",
	},
	FreshnessCauseDeadLetteredDomain: {
		Tool: "get_index_status", Route: "GET /api/v0/status",
		Reason: "inspect the dead-lettered domain; projection is parked for repair and will not advance until cleared",
	},
	FreshnessCauseMissingCollectorCompletion: {
		Tool: "list_collectors", Route: "GET /api/v0/status",
		Reason: "check collector completion; coverage fills in once the collector reports a completed run",
	},
	FreshnessCauseContentCoverageUnavailable: {
		Tool: "build_evidence_citation_packet", Route: "POST /api/v0/evidence/citations",
		Reason: "request content coverage; citation hydration becomes available once content is indexed",
	},
	FreshnessCauseUnsupportedProfile: {
		Tool: "get_index_status", Route: "GET /api/v0/status",
		Reason: "the active profile cannot serve authoritative truth for this capability; switch to an authoritative profile",
	},
	FreshnessCauseRetentionExpired: {
		Tool: "get_generation_lifecycle", Route: "GET /api/v0/freshness/generations",
		Reason: "the requested history was pruned by retention; inspect the retained generation window",
	},
	FreshnessCausePendingSearchVector: {
		Tool: "get_index_status", Route: "GET /api/v0/status",
		Reason: "check the search-vector build sweep; the answer catches up once the pending scopes reach zero and search_vector_ready is published",
	},
}

// FreshnessCauseNextCheck returns the bounded next check for a cause and whether
// the cause is a known enum member. An unknown cause returns the zero next check
// and false, so a handler that somehow holds an invalid cause attaches nothing.
func FreshnessCauseNextCheck(cause FreshnessCause) (FreshnessNextCheck, bool) {
	check, ok := freshnessCauseNextChecks[cause]
	return check, ok
}

// WithFreshnessCause attaches a proven freshness cause and its bounded next
// check to a TruthEnvelope's freshness. It is the single, explicit path from a
// known upstream signal to a wire cause. It is a no-op (and leaves freshness
// untouched) when:
//
//   - the envelope is nil,
//   - the freshness state is fresh (a fresh answer has no cause to explain), or
//   - the cause is not a member of the closed enumeration.
//
// This is the guardrail behind the acceptance rule "no handler invents
// freshness causes it cannot prove": a handler calls this only when it holds the
// evidence, and an unprovable or invalid cause never reaches the envelope.
func WithFreshnessCause(truth *TruthEnvelope, cause FreshnessCause) {
	if truth == nil || truth.Freshness.State == FreshnessFresh || !ValidFreshnessCause(cause) {
		return
	}
	truth.Freshness.Cause = cause
	if check, ok := freshnessCauseNextChecks[cause]; ok {
		next := check
		truth.Freshness.NextCheck = &next
	}
}

// DefaultSnapshotStaleAfter is the maximum age of a live-poll read-model
// snapshot (such as Kubernetes live resource snapshots) or an unknown
// repository freshness verdict before truth.freshness transitions from fresh
// to stale (#941). Quiet, current Git repository and content/symbol readers
// stamp content_files/content_entities indexed_at via ApplyIndexedAtFreshness
// without aging into stale after 24 hours; proven repository lag or exclusion
// is surfaced through ApplyRepositoryFreshnessVerdict (#13681).
const DefaultSnapshotStaleAfter = 24 * time.Hour

// ApplyIndexedAtFreshness stamps truth.Freshness.ObservedAt (RFC3339 UTC) from
// a content-index timestamp (content_files.indexed_at or
// content_entities.indexed_at) without fabricating staleness or
// missing_collector_completion solely from commit/index age (#13681).
//
// Content-index timestamps reflect when a repository's last committed
// generation was indexed rather than when the Git collector last polled an
// unchanged HEAD, so age past DefaultSnapshotStaleAfter (24h) is normal on a
// quiet, current Git repository. Proven staleness (not_selected, behind,
// unobserved, building, retiring, retired) is surfaced via
// ApplyRepositoryFreshnessVerdict wherever a freshness reader is available;
// index-only readers that hold only indexed_at stamp observed_at and keep the
// envelope's existing state without inventing a cause they cannot prove.
func ApplyIndexedAtFreshness(truth *TruthEnvelope, indexedAt time.Time) {
	if truth == nil || indexedAt.IsZero() {
		return
	}
	truth.Freshness.ObservedAt = indexedAt.UTC().Format(time.RFC3339)
}

// ApplyObservedAtFreshness enforces the shared snapshot freshness policy (#941):
// it stamps truth.Freshness.ObservedAt (RFC3339 UTC) whenever observedAt is
// non-zero. If truth.Freshness.State is FreshnessFresh, staleAfter > 0, and
// now.Sub(observedAt) > staleAfter, it transitions state to FreshnessStale and
// attaches staleCause and its bounded next check via WithFreshnessCause when
// staleCause is a valid closed FreshnessCause (leaving Cause empty when
// staleCause is empty). Already non-fresh envelopes keep their existing state
// and cause, and future observedAt values stay fresh.
func ApplyObservedAtFreshness(
	truth *TruthEnvelope,
	observedAt time.Time,
	now time.Time,
	staleAfter time.Duration,
	staleCause FreshnessCause,
) {
	if truth == nil || observedAt.IsZero() {
		return
	}
	truth.Freshness.ObservedAt = observedAt.UTC().Format(time.RFC3339)
	if staleAfter > 0 && !now.IsZero() && now.Sub(observedAt) > staleAfter && truth.Freshness.State == FreshnessFresh {
		truth.Freshness.State = FreshnessStale
		if staleCause != "" {
			WithFreshnessCause(truth, staleCause)
		}
	}
}

// ApplyRepositoryFreshnessVerdict maps a proven repository freshness verdict
// (from status.ComputeRepositoryFreshnessVerdict) onto truth.Freshness (#941),
// using only closed FreshnessCause values when evidence proves lag, an active
// build, unselected status, or retirement:
//   - "building": state=building, cause=pending_repo_generation
//   - "behind", "unobserved", "not_selected": state=stale, cause=missing_collector_completion
//   - "retiring", "retired": state=stale, cause=retention_expired
//   - "current": stays fresh with observedAt stamped — a proven "current"
//     verdict means the active generation drained all stages, selection is not
//     excluded, and zero unobserved pushes exist, so an older commit/mint
//     timestamp on a quiet Git repository is not missing_collector_completion
//     (#13681)
//   - "unknown" / empty: stamps observedAt if non-zero and transitions aged
//     snapshots (> staleAfter) to stale without inventing a cause
func ApplyRepositoryFreshnessVerdict(
	truth *TruthEnvelope,
	verdict string,
	observedAt time.Time,
	now time.Time,
	staleAfter time.Duration,
) {
	if truth == nil {
		return
	}
	if !observedAt.IsZero() {
		truth.Freshness.ObservedAt = observedAt.UTC().Format(time.RFC3339)
	}
	switch verdict {
	case "building":
		truth.Freshness.State = FreshnessBuilding
		WithFreshnessCause(truth, FreshnessCausePendingRepoGeneration)
	case "behind", "unobserved", "not_selected":
		truth.Freshness.State = FreshnessStale
		WithFreshnessCause(truth, FreshnessCauseMissingCollectorCompletion)
	case "retiring", "retired":
		truth.Freshness.State = FreshnessStale
		WithFreshnessCause(truth, FreshnessCauseRetentionExpired)
	case "current":
		// A "current" verdict already proves the active generation drained all
		// stages, selection is not excluded, and zero unobserved pushes exist.
		// For a quiet Git repository whose collector runs cleanly and sees no
		// new commits, observedAt is the last commit/mint timestamp rather than
		// the last collector poll, so age past staleAfter must not report
		// stale/missing_collector_completion (#13681).
	default:
		ApplyObservedAtFreshness(truth, observedAt, now, staleAfter, "")
	}
}

// NullableRFC3339 formats value for status payloads, returning nil for the
// zero time so absent timestamps read as missing rather than as the epoch.
// It lives here (not in a handler family) so the repository freshness read
// and the status stayers share one rendering without importing each other
// (#6060, lane B B3).
func NullableRFC3339(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.Format(time.RFC3339)
}

// FormatCoverageTimestamp renders ts for coverage payloads, returning "" for
// the zero time. It lives here (not in a handler family) so the repository
// ref reads and the repository coverage/stats/branches reads share one
// rendering without importing each other (#6060, lane B B3).
func FormatCoverageTimestamp(ts time.Time) string {
	if ts.IsZero() {
		return ""
	}
	return ts.UTC().Format(time.RFC3339Nano)
}

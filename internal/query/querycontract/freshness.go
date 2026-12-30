// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

import (
	"fmt"
	"time"
)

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

// Documented staleness bounds (#941). A surface may call its evidence fresh
// only while the newest evidence it actually read is younger than its bound;
// past the bound the same evidence is reported stale with observed_at set, so
// a consumer can see exactly how old the answer is instead of trusting a bare
// {"state":"fresh"}. The bounds are deliberately coarse and per evidence
// class, not per route:
//
//   - RepoContentStaleAfter (7 days) covers repository content snapshots
//     (content_files/content_entities indexed_at): repositories are reindexed
//     on change and swept periodically, so a snapshot with no indexing
//     evidence for a week can no longer be claimed current, while a dormant
//     repository reindexed within the week still reads fresh. The
//     2-month-old snapshot in #941 (2026-10-30) is stale under this bound.
//   - LiveRuntimeStaleAfter (1 hour) covers live runtime snapshots such as
//     kubernetes_live_objects_current observed_at: collectors observe live
//     objects continuously, so an hours-old newest observation (the 7-hour
//     snapshot in #941) means the live feed lagged, not that the cluster is
//     quiet.
const (
	// RepoContentStaleAfter bounds repository content-index evidence age.
	RepoContentStaleAfter = 7 * 24 * time.Hour
	// LiveRuntimeStaleAfter bounds live runtime snapshot evidence age.
	LiveRuntimeStaleAfter = time.Hour
)

// EvaluateFreshness is the single deterministic staleness decision (#941): it
// turns the newest evidence instant a handler actually read into a
// TruthFreshness under the surface's documented maxAge bound, evaluated
// against the injected now (handlers pass their Now clock; tests pin it).
//
//   - A zero observedAt means the read carried no timestamp evidence. The
//     result keeps the historical additive shape — fresh with no
//     observed_at — rather than inventing an instant or downgrading on an
//     absence the handler never claimed to measure.
//   - Age at most maxAge (the boundary itself included) is fresh; a future
//     observedAt (writer clock skew) is fresh, never stale on a negative age.
//   - Age past maxAge is stale with observed_at populated (RFC3339 UTC) and a
//     Detail naming the bound. Age alone proves no member of the closed
//     FreshnessCause enumeration, so Cause and NextCheck stay empty: a stale
//     answer was correct at observed_at, and inventing a cause here would
//     violate the "attach a cause only with evidence" rule on FreshnessCause.
func EvaluateFreshness(observedAt, now time.Time, maxAge time.Duration) TruthFreshness {
	if observedAt.IsZero() {
		return TruthFreshness{State: FreshnessFresh}
	}
	freshness := TruthFreshness{
		State:      FreshnessFresh,
		ObservedAt: observedAt.UTC().Format(time.RFC3339),
	}
	if now.Sub(observedAt) > maxAge {
		freshness.State = FreshnessStale
		freshness.Detail = fmt.Sprintf("newest evidence observed_at is older than the %s freshness bound for this surface", maxAge)
	}
	return freshness
}

// ApplyObservedFreshness stamps EvaluateFreshness onto a truth envelope. It
// is a no-op for a nil envelope, a zero observedAt (no evidence to stamp), or
// an envelope whose freshness state is not fresh — a handler that already
// chose stale, building, or unavailable from its own evidence keeps that
// verdict and its detail; the age policy only ever downgrades the default
// fresh that BuildTruthEnvelope seeds.
func ApplyObservedFreshness(truth *TruthEnvelope, observedAt, now time.Time, maxAge time.Duration) {
	if truth == nil || truth.Freshness.State != FreshnessFresh || observedAt.IsZero() {
		return
	}
	truth.Freshness = EvaluateFreshness(observedAt, now, maxAge)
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

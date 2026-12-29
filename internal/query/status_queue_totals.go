// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status"
)

// Canonical queue contract (#931 criterion 3). Two different queues feed the
// status surface, and conflating them made the endpoints contradict each
// other on one snapshot:
//
//   - The headline queue (queueToMap) counts fact work items only:
//     outstanding = pending+claimed+running+retrying, in_flight =
//     claimed+running over fact_work_items.
//   - The domain_backlogs table merges fact domains with shared-projection
//     domains, whose outstanding is pending projection intents and whose
//     in_flight is live partition leases (pgstore domainBacklogCTEs). The
//     workflow/coordinator queue behind health reasons is a third queue and
//     is never part of either figure.
//
// So a drained fact queue (outstanding 0, in_flight 0) legitimately sits
// next to a domain row showing a live lease (advisory_catalog_rollup
// in_flight 1). queueToMapWithDomainTotals makes the relationship explicit
// and checkable instead of leaving dashboards to subtract unlike totals:
//
//	domain_backlog_*_total = fact_* + shared_projection_*
//	combined_*             = domain_backlog_*_total
//
// The subtraction is exact only over the COMPLETE domain list (the raw
// snapshot's DomainBacklogs, before BuildReport's DomainLimit truncation);
// callers must pass that list. Retrying/dead_letter/failed exist only on
// fact rows (shared rows carry zero), so their domain totals equal the
// headline counts and pin the invariant.

// domainBacklogTotals sums one complete domain-backlog list per counter.
func domainBacklogTotals(domains []status.DomainBacklog) (outstanding, inFlight, retrying, deadLetter, failed int) {
	for _, d := range domains {
		outstanding += d.Outstanding
		inFlight += d.InFlight
		retrying += d.Retrying
		deadLetter += d.DeadLetter
		failed += d.Failed
	}
	return outstanding, inFlight, retrying, deadLetter, failed
}

// queueToMapWithDomainTotals renders the fact-queue headline plus the
// domain-table totals and the derived shared-projection remainder. The
// shared/combined fields are emitted only when the derivation is coherent
// (both remainders non-negative, as a complete list from one snapshot
// guarantees); an incoherent pair omits them rather than publishing a
// negative queue.
func queueToMapWithDomainTotals(q status.QueueSnapshot, domains []status.DomainBacklog) map[string]any {
	m := queueToMap(q)
	outstandingTotal, inFlightTotal, retryingTotal, deadLetterTotal, failedTotal := domainBacklogTotals(domains)
	m["fact_outstanding"] = q.Outstanding
	m["fact_in_flight"] = q.InFlight
	m["domain_backlog_outstanding_total"] = outstandingTotal
	m["domain_backlog_in_flight_total"] = inFlightTotal
	m["domain_backlog_retrying_total"] = retryingTotal
	m["domain_backlog_dead_letter_total"] = deadLetterTotal
	m["domain_backlog_failed_total"] = failedTotal
	sharedOutstanding := outstandingTotal - q.Outstanding
	sharedInFlight := inFlightTotal - q.InFlight
	if sharedOutstanding >= 0 && sharedInFlight >= 0 {
		m["shared_projection_outstanding"] = sharedOutstanding
		m["shared_projection_in_flight"] = sharedInFlight
		m["combined_outstanding"] = outstandingTotal
		m["combined_in_flight"] = inFlightTotal
	}
	return m
}

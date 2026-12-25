// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"fmt"
	"regexp"
)

var stampedPlanLegRescanRe = regexp.MustCompile(`CTE Scan on (active_origin_\w+) .*loops=(\d+)\)`)

// stampedManagedPlanViolations reports how a stamped
// management_origin=applied/declared summary plan breaks the #12565 shape:
//
//   - The whole-plan cost reaches the default jit_above_cost, or the first
//     plan line has no readable cost. Per-candidate LIMIT 1 origin laterals
//     cost about 4.5 each per candidate, so four of them over the ~7,000
//     candidates the scale fixture estimates put the plan near 148k and every
//     request paid ~60 ms of JIT compilation.
//   - A leg CTE is scanned more than once. The legs must hash-join; a leg
//     whose estimate collapses to a row or two becomes the inner side of a
//     nested loop and is rescanned per candidate (2.2 s on the scoped
//     applied shape).
func stampedManagedPlanViolations(plan string) []string {
	var bad []string
	bad = append(bad, stampedPlanCostViolations(plan)...)
	for _, m := range stampedPlanLegRescanRe.FindAllStringSubmatch(plan, -1) {
		if m[2] != "1" {
			bad = append(bad, fmt.Sprintf("rescans leg CTE %s %s times", m[1], m[2]))
		}
	}
	return bad
}

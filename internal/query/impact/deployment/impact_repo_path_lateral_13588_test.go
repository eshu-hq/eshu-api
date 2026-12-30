// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deployment

import (
	"fmt"
	"strings"
	"testing"
)

// TestImpactRepoPathCypherExcludesLateralReachabilityCliques guards the #13588
// fix: trace_resource_to_code must exclude CAN_REACH_LATERALLY edges using
// Cypher quantized path syntax so high-degree EC2 lateral cliques cannot
// explode path expansion past the graph query deadline.
func TestImpactRepoPathCypherExcludesLateralReachabilityCliques(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		template string
	}{
		{name: "unscoped", template: ImpactRepoPathCypher},
		{name: "scoped", template: ImpactScopedRepoPathCypher},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cypher := fmt.Sprintf(tc.template, "(start:CloudResource {uid: $start_id})", 5)
			if !strings.Contains(cypher, "-[:!CAN_REACH_LATERALLY]->{1,5}(repo:Repository)") {
				t.Fatalf("%s traversal must exclude CAN_REACH_LATERALLY via quantized path:\n%s", tc.name, cypher)
			}
			if strings.Contains(cypher, "-[*1..") {
				t.Fatalf("%s traversal must not use unfiltered variable-length expansion:\n%s", tc.name, cypher)
			}
		})
	}
}

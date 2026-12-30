// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/impact/deployment"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// dependencyPathEdgeTypes is the closed relationship-type list
// explain-dependency-path traverses (#13596): repository dependency and
// deployable-unit edges, structural containment, code call/import/type edges,
// package/image provenance, and runtime/infra/SQL wiring. Supply-chain
// exposure edges (AFFECTED_BY_WORKLOAD, REFERENCES_ADVISORY, and their
// advisory kin) are deliberately absent: an untyped shortestPath routed a
// service-to-service explanation through a GHSA advisory node, presenting
// vulnerability exposure as a code dependency. The typed variable-length
// pattern is also the shape the pinned NornicDB build executes reliably
// (blast_radius.go, #5279).
const dependencyPathEdgeTypes = "DEPENDS_ON|USES_MODULE|READS_CONFIG_FROM|CORRELATES_DEPLOYABLE_UNIT|DEPLOYS_FROM|DEPLOYMENT_SOURCE|DEPLOYS_TO|DISCOVERS_CONFIG_IN|PROVISIONS_DEPENDENCY_FOR|DEFINES|REPO_CONTAINS|CONTAINS|CALLS|IMPORTS|INHERITS|IMPLEMENTS|EXTENDS_BASE|RUNS_ON|RUNS_IMAGE|BUILT_FROM|INSTANCE_OF|SELECTS|SELECTS_POD|ROUTES_TO|EXPOSES_ENDPOINT|HANDLES_ROUTE|USES|OBSERVED_CALLS|SATISFIED_BY|RECONCILES_FROM|APPLIED_AS|APPLIED_FROM_MODULE|QUERIES_TABLE|READS_FROM|WRITES_TO|REFERENCES_TABLE|TRIGGERS|INDEXES|MIGRATES|PUBLISHES|HAS_VERSION|DECLARES_DEPENDENCY|DEPENDS_ON_PACKAGE"

// excludedDependencyPathEdgeTypes are the edge types the Go-side guard
// rejects when a backend returns a path despite the typed pattern (the
// legacy AppSync key guard precedent in handler.go).
var excludedDependencyPathEdgeTypes = map[string]struct{}{
	"AFFECTED_BY_WORKLOAD": {},
	"AFFECTED_BY_IMAGE":    {},
	"AFFECTED_BY":          {},
	"REFERENCES_ADVISORY":  {},
	"HAS_VULNERABILITY":    {},
	"VULNERABLE_TO":        {},
}

// advisoryPathNodeLabels are the graph labels that mark a
// vulnerability/advisory node (GHSA/CVE records): never a legitimate
// interior node of a service dependency explanation.
var advisoryPathNodeLabels = map[string]struct{}{
	"AdvisoryGroup": {},
	"Advisory":      {},
	"Vulnerability": {},
	"GHSA":          {},
	"CVE":           {},
}

func isAdvisoryIdentifier(value string) bool {
	upper := strings.ToUpper(strings.TrimSpace(value))
	return strings.HasPrefix(upper, "GHSA-") || strings.HasPrefix(upper, "CVE-")
}

// containsAdvisoryPathNode reports whether any interior path node (the
// caller-chosen endpoints excluded) carries an advisory label or
// GHSA-/CVE- identifier.
func containsAdvisoryPathNode(nodes []deployment.ImpactNodeIdentity) bool {
	for i, node := range nodes {
		if i == 0 || i == len(nodes)-1 {
			continue
		}
		if isAdvisoryIdentifier(node.ID) || isAdvisoryIdentifier(node.Name) {
			return true
		}
		for _, label := range node.Labels {
			if _, advisory := advisoryPathNodeLabels[label]; advisory {
				return true
			}
		}
	}
	return false
}

// dependencyPathUsesExcludedEdge reports whether any decoded hop rides a
// supply-chain exposure edge the typed traversal excludes.
func dependencyPathUsesExcludedEdge(hops []map[string]any) bool {
	for _, hop := range hops {
		if _, excluded := excludedDependencyPathEdgeTypes[querycontract.StringVal(hop, "type")]; excluded {
			return true
		}
	}
	return false
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import "github.com/eshu-hq/eshu-api/internal/query/querycontract"

func init() {
	exact := func() *querycontract.TruthLevel {
		v := querycontract.TruthLevelExact
		return &v
	}
	derived := func() *querycontract.TruthLevel {
		v := querycontract.TruthLevelDerived
		return &v
	}
	authExact := func() querycontract.CapabilitySupport {
		return querycontract.CapabilitySupport{
			LocalLightweightMax:   nil,
			LocalAuthoritativeMax: exact(),
			LocalFullStackMax:     exact(),
			ProductionMax:         exact(),
			RequiredProfile:       querycontract.ProfileLocalAuthoritative,
		}
	}
	authDerived := func() querycontract.CapabilitySupport {
		return querycontract.CapabilitySupport{
			LocalLightweightMax:   nil,
			LocalAuthoritativeMax: derived(),
			LocalFullStackMax:     derived(),
			ProductionMax:         derived(),
			RequiredProfile:       querycontract.ProfileLocalAuthoritative,
		}
	}
	allDerived := func() querycontract.CapabilitySupport {
		return querycontract.CapabilitySupport{
			LocalLightweightMax:   derived(),
			LocalAuthoritativeMax: derived(),
			LocalFullStackMax:     derived(),
			ProductionMax:         derived(),
		}
	}
	derivedToExact := func() querycontract.CapabilitySupport {
		return querycontract.CapabilitySupport{
			LocalLightweightMax:   derived(),
			LocalAuthoritativeMax: exact(),
			LocalFullStackMax:     exact(),
			ProductionMax:         exact(),
		}
	}
	allExact := func() querycontract.CapabilitySupport {
		return querycontract.CapabilitySupport{
			LocalLightweightMax:   exact(),
			LocalAuthoritativeMax: exact(),
			LocalFullStackMax:     exact(),
			ProductionMax:         exact(),
		}
	}

	querycontract.RegisterCapabilities(
		querycontract.CapabilityRegistration{Capability: "code_search.exact_symbol", Support: allExact()},
		querycontract.CapabilityRegistration{Capability: "code_search.fuzzy_symbol", Support: allDerived()},
		querycontract.CapabilityRegistration{Capability: "code_search.symbol_lookup", Support: allExact()},
		querycontract.CapabilityRegistration{Capability: "code_inventory.structural", Support: allDerived()},
		querycontract.CapabilityRegistration{Capability: "code_divergence.findings", Support: querycontract.CapabilitySupport{
			LocalLightweightMax:   derived(),
			LocalAuthoritativeMax: derived(),
			LocalFullStackMax:     derived(),
			ProductionMax:         nil,
		}},
		querycontract.CapabilityRegistration{Capability: "code_search.variable_lookup", Support: derivedToExact()},
		querycontract.CapabilityRegistration{Capability: "code_search.content_search", Support: allDerived()},
		querycontract.CapabilityRegistration{Capability: "code_search.topic_investigation", Support: allDerived()},
		querycontract.CapabilityRegistration{Capability: "graph_query.read_only_cypher", Support: authExact()},
		querycontract.CapabilityRegistration{Capability: "symbol_graph.decorators", Support: derivedToExact()},
		querycontract.CapabilityRegistration{Capability: "symbol_graph.argument_names", Support: derivedToExact()},
		querycontract.CapabilityRegistration{Capability: "symbol_graph.class_methods", Support: derivedToExact()},
		querycontract.CapabilityRegistration{Capability: "symbol_graph.imports", Support: derivedToExact()},
		querycontract.CapabilityRegistration{Capability: "symbol_graph.inheritance", Support: derivedToExact()},
		querycontract.CapabilityRegistration{Capability: "symbol_graph.import_dependencies", Support: authExact()},
		querycontract.CapabilityRegistration{Capability: "call_graph.direct_callers", Support: derivedToExact()},
		querycontract.CapabilityRegistration{Capability: "call_graph.direct_callees", Support: derivedToExact()},
		querycontract.CapabilityRegistration{Capability: "call_graph.relationship_story", Support: derivedToExact()},
		querycontract.CapabilityRegistration{Capability: "call_graph.transitive_callers", Support: authExact()},
		querycontract.CapabilityRegistration{Capability: "call_graph.transitive_callees", Support: authExact()},
		querycontract.CapabilityRegistration{Capability: "call_graph.call_chain_path", Support: authExact()},
		querycontract.CapabilityRegistration{Capability: "call_graph.metrics", Support: authExact()},
		querycontract.CapabilityRegistration{Capability: "codegraph.detect_changes", Support: authExact()},
		querycontract.CapabilityRegistration{Capability: "codegraph.get_repo_map", Support: authExact()},
		querycontract.CapabilityRegistration{Capability: RouteToCallerCapability, Support: authExact()},
		querycontract.CapabilityRegistration{Capability: CompareCodePathsCapability, Support: querycontract.CapabilitySupport{
			LocalLightweightMax:   nil,
			LocalAuthoritativeMax: exact(),
			LocalFullStackMax:     exact(),
			ProductionMax:         nil,
			RequiredProfile:       querycontract.ProfileLocalAuthoritative,
		}},
		querycontract.CapabilityRegistration{Capability: "code_quality.complexity", Support: allDerived()},
		querycontract.CapabilityRegistration{Capability: "code_quality.refactoring", Support: authExact()},
		querycontract.CapabilityRegistration{Capability: "code_quality.dead_code", Support: authDerived()},
		querycontract.CapabilityRegistration{Capability: "visualization.graph_query", Support: authExact()},
		querycontract.CapabilityRegistration{Capability: "platform_impact.context_overview", Support: authExact()},
		querycontract.CapabilityRegistration{Capability: CodeFlowTaintPathCapability, Support: authDerived()},
		querycontract.CapabilityRegistration{Capability: CodeFlowReachingDefCapability, Support: authExact()},
		querycontract.CapabilityRegistration{Capability: CodeFlowCFGSummaryCapability, Support: authExact()},
		querycontract.CapabilityRegistration{Capability: CodeFlowPDGSummaryCapability, Support: authDerived()},
		querycontract.CapabilityRegistration{Capability: querycontract.HardcodedSecretCapability, Support: querycontract.HardcodedSecretSupport()},
	)
}

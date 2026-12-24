// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// bootLaneRefusalSeeds drive build() legs that refuse the boot: one
// lane flag ON over an unparsable pool DSN fails that lane's runtime
// LoadConfig before any dial, so build returns the refusal with no
// pool opened and no network touched.
var bootLaneRefusalSeeds = map[string]map[string]string{
	"collector failures": {
		"ESHU_API_COLLECTOR_FAILURE_READ_DSN": ":::bogus:::",
	},
	"supply chain": {
		"ESHU_API_SUPPLY_CHAIN_READ_DSN": ":::bogus:::",
	},
	"supply suppression writer": {
		"ESHU_API_SUPPLY_CHAIN_SUPPRESSION_WRITE_DSN": ":::bogus:::",
	},
	"code flow": {
		"ESHU_API_CODE_FLOW_READ_DSN": ":::bogus:::",
	},
	"code stores": {
		"ESHU_API_CODE_CONTENT_READ_DSN": ":::bogus:::",
	},
	"status": {
		"ESHU_API_STATUS_READ_DSN": ":::bogus:::",
	},
	"impact": {
		"ESHU_API_IMPACT_READ_DSN": ":::bogus:::",
	},
	"repositories": {
		"ESHU_API_REPOSITORIES_READ_DSN": ":::bogus:::",
	},
	"findings": {
		findingsread.DSNEnv: ":::bogus:::",
	},
	"findings (iac dead min conns)": {
		findingsread.DSNEnv:      findingsReaderDSN,
		findingsread.MaxConnsEnv: "",
	},
	// The content reader leg reaches the refusal only through the
	// production source: deleting the applyContentCompute call, or
	// handing it a nil source, turns this refusal into a served boot.
	"content reader": {
		"ESHU_API_CONTENT_READ_DSN": ":::bogus:::",
	},
	// The dependencies lane (#212) is Neo4j-only: invalid graph config
	// refuses the boot before any driver dials.
	"dependencies": {
		graphread.EnvURI: ":::bogus:::",
	},
	// The content embedder leg refuses before the content pool opens.
	"content embedder": {
		"ESHU_API_CONTENT_READ_DSN":           "postgres://content_read:pw@127.0.0.1:1/eshu?sslmode=disable",
		"ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER": "bogus",
	},
	// The capabilities lane refuses a broken scoped-token registry.
	"capabilities": {
		scopedTokensFileEnv: "/nonexistent/scoped-tokens.json",
	},
	"search reader": {
		"ESHU_API_SEARCH_READ_DSN": ":::bogus:::",
	},
	"search embedder": {
		"ESHU_API_SEARCH_READ_DSN":            "postgres://search_read:pw@127.0.0.1:1/eshu?sslmode=disable",
		"ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER": "bogus",
	},
	// The graph-entities leg refuses on invalid graph config before any dial.
	"graph entities": {
		"ESHU_GRAPH_BACKEND":           "neo4j",
		"ESHU_API_GRAPH_READ_URI":      "bolt://127.0.0.1:7687",
		"ESHU_API_GRAPH_READ_USERNAME": "reader",
		"ESHU_API_GRAPH_READ_PASSWORD": "pw",
		"ESHU_API_GRAPH_READ_DATABASE": "system",
	},
	// The codeowners reader leg refuses before opening its pool.
	"codeowners reader": {
		"ESHU_API_CODEOWNERS_READ_DSN": ":::bogus:::",
	},
	// The compare reader leg refuses before opening its pool.
	"compare reader": {
		"ESHU_API_COMPARE_READ_DSN": ":::bogus:::",
	},
	// The services reader leg refuses before opening its pool.
	"services reader": {
		"ESHU_API_SERVICES_READ_DSN": ":::bogus:::",
	},
	// The services lane refuses a non-production query profile.
	"services non-production profile": {
		g2PureQueryProfileEnv: "local_lightweight",
	},
	// The CI/CD reader leg refuses before opening its pool.
	"cicd reader": {
		"ESHU_API_CICD_READ_DSN": ":::bogus:::",
	},
	// The CI/CD lane refuses a non-production query profile.
	"cicd non-production profile": {
		g2PureQueryProfileEnv: "local_lightweight",
	},
	// The freshness reader leg refuses before opening its pool.
	"freshness reader": {
		"ESHU_API_FRESHNESS_READ_DSN": ":::bogus:::",
	},
	// The freshness lane refuses a non-production query profile.
	"freshness non-production profile": {
		g2PureQueryProfileEnv: "local_lightweight",
	},
	// The entity reader leg refuses before opening its pool.
	"entity reader": {
		"ESHU_API_ENTITY_READ_DSN": ":::bogus:::",
	},
	// The entities lane refuses a non-production query profile.
	"entities non-production profile": {
		g2PureQueryProfileEnv: "local_lightweight",
	},
	// The storeless service-report compose leg refuses a non-production profile.
	"service report compose": {
		g2PureQueryProfileEnv: "local_lightweight",
	},
	// The service intelligence report leg (#280) refuses non-production profiles,
	// broken graph config, and broken services/supply-chain reader DSNs.
	"service intelligence report profile": {
		g2PureQueryProfileEnv: "local_lightweight",
	},
	"service intelligence report graph": {
		graphread.EnvURI: ":::bogus:::",
	},
	"service intelligence report services": {
		servicesread.DSNEnv: ":::bogus:::",
	},
	"service intelligence report supply-chain": {
		servicesread.DSNEnv: "",
		supplyread.DSNEnv:   ":::bogus:::",
	},
}

// TestBootIgnoresStrayMaxConnsWithoutDSN pins DERIVED-1: stray
// *_MAX_CONNS env litter without its lane's primary DSN must not refuse
// boot, and the unconfigured lane continues to answer local 503.
func TestBootIgnoresStrayMaxConnsWithoutDSN(t *testing.T) {
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_DELTA_UNION_READ_DSN", "")
	t.Setenv("ESHU_API_DELTA_UNION_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_COLLECTOR_FAILURE_READ_DSN", "")
	t.Setenv("ESHU_API_COLLECTOR_FAILURE_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_SUPPLY_CHAIN_READ_DSN", "")
	t.Setenv("ESHU_API_SUPPLY_CHAIN_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_SUPPLY_CHAIN_SUPPRESSION_WRITE_DSN", "")
	t.Setenv("ESHU_API_SUPPLY_CHAIN_SUPPRESSION_WRITE_MAX_CONNS", "4")
	t.Setenv("ESHU_API_STATUS_READ_DSN", "")
	t.Setenv("ESHU_API_STATUS_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_IMPACT_READ_DSN", "")
	t.Setenv("ESHU_API_IMPACT_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_REPOSITORIES_READ_DSN", "")
	t.Setenv("ESHU_API_REPOSITORIES_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_FINDINGS_READ_DSN", "")
	t.Setenv("ESHU_API_FINDINGS_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_CONTENT_READ_DSN", "")
	t.Setenv("ESHU_API_CONTENT_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_CODE_FLOW_READ_DSN", "")
	t.Setenv("ESHU_API_CODE_FLOW_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_CODE_CONTENT_READ_DSN", "")
	t.Setenv("ESHU_API_CODE_CONTENT_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_MANIFEST_READ_DSN", "")
	t.Setenv("ESHU_API_MANIFEST_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_CORRELATIONS_READ_DSN", "")
	t.Setenv("ESHU_API_CORRELATIONS_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_INCIDENT_READ_DSN", "")
	t.Setenv("ESHU_API_INCIDENT_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_CLOUD_READ_DSN", "")
	t.Setenv("ESHU_API_CLOUD_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_EVIDENCE_READ_DSN", "")
	t.Setenv("ESHU_API_EVIDENCE_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_INFRA_READ_DSN", "")
	t.Setenv("ESHU_API_INFRA_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_AUTH_SESSION_DSN", "")
	t.Setenv("ESHU_API_AUTH_SESSION_MAX_CONNS", "4")
	t.Setenv("ESHU_API_ADMIN_WRITE_REPLAY_DSN", "")
	t.Setenv("ESHU_API_ADMIN_WRITE_REPLAY_MAX_CONNS", "4")
	t.Setenv("ESHU_API_ADMIN_WRITE_AUDIT_DSN", "")
	t.Setenv("ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS", "4")
	t.Setenv("ESHU_API_PACKAGE_REGISTRY_READ_DSN", "")
	t.Setenv("ESHU_API_PACKAGE_REGISTRY_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_SEARCH_READ_DSN", "")
	t.Setenv("ESHU_API_SEARCH_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_WORK_ITEMS_READ_DSN", "")
	t.Setenv("ESHU_API_WORK_ITEMS_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_SERVICE_CATALOG_READ_DSN", "")
	t.Setenv("ESHU_API_SERVICE_CATALOG_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_CODEOWNERS_READ_DSN", "")
	t.Setenv("ESHU_API_CODEOWNERS_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_COMPARE_READ_DSN", "")
	t.Setenv("ESHU_API_COMPARE_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_SERVICES_READ_DSN", "")
	t.Setenv("ESHU_API_SERVICES_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_REPLATFORMING_READ_DSN", "")
	t.Setenv("ESHU_API_REPLATFORMING_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_CICD_READ_DSN", "")
	t.Setenv("ESHU_API_CICD_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_FRESHNESS_READ_DSN", "")
	t.Setenv("ESHU_API_FRESHNESS_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_API_ENTITY_READ_DSN", "")
	t.Setenv("ESHU_API_ENTITY_READ_MAX_CONNS", "4")
	t.Setenv("ESHU_NEO4J_URI", "")
	t.Setenv("ESHU_API_GRAPH_READ_URI", "")
	t.Setenv("ESHU_API_GRAPH_READ_MAX_CONNS", "4")

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := testHandler(t, srv); err != nil {
		t.Fatalf("build() with stray MAX_CONNS-only env = %v, want nil", err)
	}
}

// TestBootLaneRefusals pins the boot unwind per lane: with the lane
// flag ON and its pool DSN unparsable, build refuses before opening
// anything. Each leg covers its applicator's fail branch in build().
func TestBootLaneRefusals(t *testing.T) {
	for name, seed := range bootLaneRefusalSeeds {
		t.Run(name, func(t *testing.T) {
			for k, v := range seed {
				t.Setenv(k, v)
			}
			srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
			if b, err := srv.build(); err == nil {
				t.Fatalf("build() = %v, want a refusal for the %s lane", b, name)
			}
		})
	}
}

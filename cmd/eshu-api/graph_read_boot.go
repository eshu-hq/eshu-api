// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// graphReadPoolCloser is the drain closer name of the shared
// graph-read driver (eshu-hq/eshu-api#169, #415).
const graphReadPoolCloser = "graph_read"

// graphReadRuntime is the boot's one memoized graph source
// (arbiter ruling Q1.7 on the impact L1 adapter; the
// supplyChainReaderRuntime.source shape). The delta-union lane
// and the impact lane share one driverFactory and one slots
// semaphore sized PoolSize == ConcurrencyCap through
// graphread.Source, preserving the fleet ceiling in
// internal/graphread/budget.go (4 x (1+1) = 8): two independent
// pools or semaphores on the same server would queue on driver
// acquire and break that invariant. Config stays
// ESHU_API_GRAPH_READ_* via graphread.LoadConfig for both lanes —
// impact-specific names for the same server/database would invite
// lanes reading different graphs.
//
// The first ON lane to ask loads the config and opens the source;
// an invalid config refuses the boot under that lane's flag name
// (each caller wraps the error, the buildSupplyChainMuxForFlag
// precedent). The closer is registered once, as graph_read, on
// the first successful open. With both flags off nothing here is
// read or opened. Not safe for concurrent use; the boot is
// sequential.
//
// Consent set: only lanes whose use of the shared graph-read
// credential has a recorded owner sign-off may ask
// (internal/graphread/doc.go, "Security boundary"). The findings lane
// asks under ESHU_API_SECRETS_IAM_COMPUTE, for the posture-summary grant
// section (eshu-hq/eshu-api#271), or ESHU_API_IAC_COMPUTE, for
// GET /api/v0/iac/resources (eshu-hq/eshu-api#230) (findingsNeedsGraph),
// under the owner consent recorded at
// https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7398694517,
// which covers the QA environment only, not production. Its runner is
// the shared QueryRunner with the findings span name and core's
// caller-deadline policy, on the same slots. The runtime-declarations
// lane (eshu-hq/eshu-api#440, ESHU_API_RUNTIME_DECLARATIONS_COMPUTE,
// default OFF) asks through the same shared QueryRunner with
// ForRuntimeDeclarationsLane() (QA-only consent recorded on epic #69,
// https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7439438246;
// production not granted). The graph-entities lane
// (eshu-hq/eshu-api#229) asks under ESHU_API_GRAPH_ENTITIES_COMPUTE
// through ForGraphEntitiesLane (graphread.GraphEntitiesSpanName and
// core's caller-deadline policy, on the same slots); the flag ships
// dark by default and requires recorded owner sign-off before live
// enablement. The dual-store Wave 2D investigations lanes ask through
// QueryRunner.WithSpanName(...) on the same
// slots for read-only MATCH ... RETURN queries behind graphread's
// runtime write-token scanner (Community caveat: any Community user can
// write, so the scanner is defense in depth only):
// ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE (eshu-hq/eshu-api#242,
// GET /api/v0/investigations/services/{service_name}, span
// "investigations services graph read") and
// ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE
// (eshu-hq/eshu-api#243,
// GET /api/v0/investigations/supply-chain/impact/packet, span
// "investigations supply-chain graph read"). Dark merge (flags OFF)
// needs no live consent (flag OFF reads and opens nothing); QA flag-ON
// enablement requires recorded owner sign-off extending
// ESHU_API_GRAPH_READ_* to #242 and #243; and production remains
// blocked on a separate read-only Neo4j user plus production consent.
// The kubernetes lane (go/coreserve v0.9.14, eshu-hq/eshu#12426) asks
// under ESHU_API_KUBERNETES_COMPUTE through WithSpanName("kubernetes graph
// read") for topology and the resources repo_id filter, and the
// observability lane (go/coreserve v0.9.18, eshu-hq/eshu#12237, #12238)
// asks under ESHU_API_OBSERVABILITY_COMPUTE through
// WithSpanName("observability graph read") (or "kubernetes graph read"
// when both shared-correlations flags are ON) for graph-bound asset
// filters on /observability/{dashboards,rules,signals} (correlations_boot.go
// kubernetesGraph). The incident lane (go/coreserve v0.9.18,
// eshu-hq/eshu#12237, #12238) asks under ESHU_API_INCIDENT_COMPUTE through
// WithSpanName("incident graph read") for graph-bound filters and
// enrichment on /incidents and /incidents/{services,escalation-policies,oncall}
// (incidents_boot.go incidentGraph). All three flags ship dark by default;
// QA flag-ON enablement is covered by the owner's Epic #12238 rollout
// authorization, and production remains blocked on a separate read-only
// Neo4j user plus production consent.
type graphReadRuntime struct {
	b      *boot
	getenv func(string) string

	// Production seams; tests replace them on their own runtime.
	loadConfig func(func(string) string, string) (graphread.Config, bool, error)
	openSource func(graphread.Config) (*graphread.Source, error)

	loadBuilt bool
	cfg       graphread.Config
	enabled   bool
	loadErr   error

	openBuilt bool
	source    *graphread.Source
	openErr   error
}

// newGraphReadRuntime returns a runtime over the production
// seams. It is built before the first lane that can ask (the
// delta-union lane) and handed to every later graph consumer.
func newGraphReadRuntime(b *boot, getenv func(string) string) *graphReadRuntime {
	return &graphReadRuntime{
		b:          b,
		getenv:     getenv,
		loadConfig: graphread.LoadConfig,
		openSource: graphread.OpenSource,
	}
}

// load reads the graph-read configuration once. enabled=false
// with no error is the absent opt-in (the asking lane's missing
// piece); a non-nil error is an invalid configuration the asking
// lane refuses its boot with.
func (rt *graphReadRuntime) load() (graphread.Config, bool, error) {
	if rt == nil {
		return graphread.Config{}, false, nil
	}
	if !rt.loadBuilt {
		rt.loadBuilt = true
		rt.cfg, rt.enabled, rt.loadErr = rt.loadConfig(rt.getenv, rt.getenv(graphBackendEnvVar))
	}
	return rt.cfg, rt.enabled, rt.loadErr
}

// peek returns the shared source if an earlier lane already opened
// it, nil otherwise. It never opens the source itself: the status
// lane peeks to decide between deriving its adapter over the shared
// pool and opening its own.
func (rt *graphReadRuntime) peek() *graphread.Source {
	if rt == nil || !rt.openBuilt || rt.openErr != nil {
		return nil
	}
	return rt.source
}

// open returns the shared source, opening it on first ask. It
// returns (nil, nil) when the opt-in is absent: the caller has
// already filed that as its missing piece through load. The
// driver dials lazily, so opening never contacts the server.
func (rt *graphReadRuntime) open() (*graphread.Source, error) {
	if rt == nil {
		return nil, nil
	}
	cfg, enabled, err := rt.load()
	if err != nil || !enabled {
		return nil, err
	}
	if !rt.openBuilt {
		rt.openBuilt = true
		rt.source, rt.openErr = rt.openSource(cfg)
		if rt.openErr == nil && rt.source != nil {
			source := rt.source
			rt.b.opened(graphReadPoolCloser, func(ctx context.Context) { _ = source.Close(ctx) })
		}
	}
	return rt.source, rt.openErr
}

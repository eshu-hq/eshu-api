// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"net/http"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// The boot state lives here, apart from the build sequence in
// boot.go, so new lanes extend the state without growing the
// sequence file past the file-size cap.

// boot is what one process boot hands the serve owner: the handler
// chain, the api server whose readiness the drain flips, and every
// backing pool the boot opened, in the order the drain closes them
// (reverse open order).
type boot struct {
	handler http.Handler
	api     *api.Server
	pools   []poolCloser
	// authPools are the twelve auth library pools (session, audit,
	// admin_read, session_write, identity_login, identity_write,
	// admin_write, provider_write, provider_read, provider_probe,
	// saml_login, and oauth_login) the flag-ON boot opened lazily (issue
	// #512); nil with the flag off or no pool DSN. With session and audit open, the G2 library mux runs
	// on them (#514).
	authPools *authwrite.Pools
	// libraryAuth is the coreserve v0.3.0 auth wiring the flag-ON boot
	// built (issue #508); nil with the flag off. Its g2 mux, when built,
	// serves the auth-G2 routes (#514).
	libraryAuth *libraryAuth
	// unifiedAuth holds the shared P5 coreserve auth chain when
	// ESHU_API_UNIFIED_AUTH is enabled; nil otherwise.
	unifiedAuth *unifiedAuthBoot
	// adminMutation is the admin mutation lane runtime (eshu-hq/eshu-api#336)
	// when an ON lane opened its writer or audit pool; nil otherwise.
	adminMutation *adminMutationRuntime
	// deltaUnionReader is the delta-union reader runtime
	// (eshu-hq/eshu-api#169); its pool is nil unless the flag-ON lane
	// opened it. deltaUnionPerReplicaConns is its published primary-line
	// demand, set when the runtime opens the pool, for the collector
	// lane's joint check.
	deltaUnionReader          *deltaUnionReaderRuntime
	deltaUnionPerReplicaConns int
	// collectorFailureReader is the collector-failure reader runtime
	// (eshu-hq/eshu-api#322); its pool is nil unless an ON read lane
	// opened it.
	collectorFailureReader *collectorFailureReaderRuntime
	// supplyChainReader is the supply-chain reader runtime
	// (eshu-hq/eshu-api#295, #296, #310); its pool is nil unless the
	// ON supply-chain lane opened it.
	supplyChainReader *supplyChainReaderRuntime
	// supplyChainSuppressionWriter is the suppression writer
	// runtime (eshu-hq/eshu-api#443); its pool is nil unless the ON
	// suppression lane opened it.
	supplyChainSuppressionWriter *supplyChainSuppressionWriterRuntime
	// codeFlowReader is the code-flow reader runtime
	// (eshu-hq/eshu-api#383, #384); its pool is nil unless an ON
	// code-flow lane opened it.
	codeFlowReader *codeFlowReaderRuntime
	// codeStores is the shared code-stores runtime (epic #69);
	// its graph handle is nil unless an ON code lane opened it
	// and the verify passed, and its content pool is nil unless
	// an ON code lane opened it.
	codeStores *codeStoresRuntime
	// statusReader is the status reader runtime
	// (eshu-hq/eshu-api#289); its pool is nil unless the ON status
	// lane opened it.
	statusReader *statusReaderRuntime
	// impactReader is the impact reader runtime (epic #69 L5
	// head); its pool is nil unless the ON impact lane opened it.
	impactReader *impactReaderRuntime
	// repositoriesReader is the repositories reader runtime
	// (epic eshu-hq/eshu-api#69 repositories wave L0); its pool
	// is nil unless the ON repositories lane opened it.
	repositoriesReader *repositoriesReaderRuntime
	// findingsReader is the shared findings reader runtime
	// (documentation, secrets/IAM, and IaC families; findings drive);
	// nil unless a findings flag is on.
	findingsReader *findingsReaderRuntime
	// packageRegistryReader is the package-registry reader runtime
	// (epic #69, #248-#254); its pool is nil unless the ON lane
	// opened it.
	packageRegistryReader *packageRegistryReaderRuntime
	// contentReader is the content reader runtime (#400-#406);
	// its pool is nil unless an ON content lane opened it.
	contentReader *contentReaderRuntime
	// searchReader is the semantic search reader runtime (#441);
	// its pool is nil unless ESHU_API_SEMANTIC_SEARCH_COMPUTE opened it.
	searchReader *searchReaderRuntime
	// workItemReader is the work-item evidence reader runtime (#313);
	// its pool is nil unless the ON work-item evidence lane opened it.
	workItemReader *workItemReaderRuntime
	// serviceCatalogReader is the service-catalog reader runtime (#276);
	// its pool is nil unless the ON service-catalog lane opened it.
	serviceCatalogReader *serviceCatalogReaderRuntime
	// codeownersReader is the codeowners reader runtime (#205);
	// its pool is nil unless the ON codeowners lane opened it.
	codeownersReader *codeownersReaderRuntime
	// compareReader is the compare reader runtime (#399);
	// its pool is nil unless the ON compare lane opened it.
	compareReader *compareReaderRuntime
	// servicesReader is the services reader runtime (#277/#278/#279/#281);
	// its pool is nil unless the ON services lane opened it.
	servicesReader *servicesReaderRuntime
	// cicdReader is the CI/CD reader runtime (#199/#200/#201); its pool
	// is nil unless ESHU_API_CICD_COMPUTE opened it.
	cicdReader *cicdReaderRuntime
	// freshnessReader is the Wave 2B freshness reader runtime (#226/#227/#228);
	// its pool is nil unless the ON freshness lane opened it.
	freshnessReader *freshnessReaderRuntime
	// entityReader is the entity reader runtime (#220/#408); its pool is
	// nil unless the ON entities lane opened it.
	entityReader *entityReaderRuntime
	// graphRead is the shared graph-read runtime (#169, #415);
	// its source opens only when an ON lane (delta-union or
	// impact) first asks, and registers the one graph_read
	// closer then.
	graphRead *graphReadRuntime
	// statusGraph is the status graph runtime (PR5, #287/#288);
	// its own pool is nil unless the ON status lane opened it
	// (an adapter derived from the shared source owns none).
	statusGraph *statusGraphRuntime
	// wavePrimaryPools records the primary-line per-replica connection
	// ceilings reserved by Wave 2 compute leaves (in open order) so every
	// Wave 2 leaf validates the full cumulative primary-line sum across
	// all prior pools and all earlier Wave 2 leaves.
	wavePrimaryPools []primaryLineTerm
	// waveTelemetry holds the lane-owned OTEL telemetry provider created
	// by the first Wave 2 leaf when no earlier lane installed one, so
	// subsequent Wave 2 leaves reuse it instead of installing a duplicate.
	waveTelemetry *telemetry
	// wave5PrimaryPools records the primary-line per-replica connection
	// ceilings reserved by Wave 5 compute lanes (in open order after
	// servicesReader) so each Wave 5 lane validates the full cumulative
	// primary-line sum across all prior pools and earlier Wave 5 lanes.
	wave5PrimaryPools []primaryLineTerm
	// wave5Telemetry holds the lane-owned OTEL telemetry provider created
	// by the first Wave 5 lane when no earlier lane installed one, so
	// subsequent Wave 5 lanes reuse it instead of installing a duplicate.
	wave5Telemetry *telemetry
	// replatformingReader holds the primary-pinned PG reader runtime for
	// the Wave 2B replatforming lane (#256, #435, #436, #437).
	replatformingReader *replatformingReaderRuntime
	// g2PureTel is the OTEL telemetry used by the storeless G2 local
	// compute lanes (#312, #445), either reused from an earlier lane or
	// owned by this boot.
	g2PureTel *telemetry
	// askBuild holds the single coreserve.BuildAsk result constructed
	// before status_boot when either ESHU_API_STATUS_COMPUTE or
	// ESHU_API_ASK_COMPUTE is ON; nil when both flags are OFF.
	askBuild *askBootBuild
}

// opened records one pool the boot opened. Prepending keeps pools in
// reverse open order: the last pool opened closes first.
func (b *boot) opened(name string, closeFn func(context.Context)) {
	b.pools = append([]poolCloser{{name: name, close: closeFn}}, b.pools...)
}

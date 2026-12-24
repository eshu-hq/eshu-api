// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package poolbudget holds the global PostgreSQL connection arithmetic
// every eshu-api pool is sized against (ADR-0002). Budget pins the
// formula: PerReplicaMaxConns x (MaxReplicas + SurgeReplicas) plus the
// standing consumers and headroom must fit the server's
// max_connections, and Validate rejects a bare per-pod number.
//
// PrimaryLine is the single source of the live primary-line inputs
// (primary.go), and PrimaryPerReplicaShare is the per-replica demand
// they admit, which thirty consumers split: the authwrite pool family,
// the adminwrite pool family, the delta-union reader pool
// (internal/deltaunionread), the collector-failure reader pool
// (internal/failureread), the supply-chain reader pool
// (internal/supplyread), the supply-chain suppression writer pool
// (internal/supplywrite), the code-flow reader pool
// (internal/codeflowread), the code-content reader pool
// (internal/codecontentread), the status reader pool
// (internal/statusread), the impact reader pool
// (internal/impactread), the repositories reader pool
// (internal/repositoriesread), the findings reader pool
// (internal/findingsread), the package-registry reader pool
// (internal/packageregistryread), the content reader pool
// (internal/contentread), the semantic search reader pool
// (internal/searchread; 2 at its default), the work-item evidence
// reader pool (internal/workitemread; 2 at its default), the
// service-catalog reader pool (internal/servicecatalogread; 2 at its
// default), the manifest reader pool (internal/manifestread; 2 at its
// default), the correlations reader pool (internal/correlationsread;
// 2 at its default), the incident reader pool (internal/incidentread;
// 2 at its default), the codeowners reader pool
// (internal/codeownersread; 2 at its default), the compare reader pool
// (internal/compareread; 2 at its default), the services reader pool
// (internal/servicesread; 2 at its default), the cloud reader pool
// (internal/cloudread; 2 at its default), the evidence reader pool
// (internal/evidenceread; 2 at its default), the infra reader pool
// (internal/infraread; 2 at its default), the replatforming reader pool
// (internal/replatformingread; 2 at its default), the ci-cd reader pool
// (internal/cicdread; 2 at its default), the freshness reader pool
// (internal/freshnessread; 2 at its default), and, as the thirtieth and
// final term, the entity reader pool (internal/entityread; 2 at its
// default, making the boot's full default sum 111, inside the 124 share).
// The other reader lanes
// (internal/adminread, internal/authread) size their replica line
// with the same Budget and their own inputs.
//
// The share is 124 per replica under the 2026-12-05 ops-qa standing-fleet
// re-census (server 1000, standing fleet 692, headroom 60, 1 + 1 replicas;
// previously 33 against the stale pre-cap standing fleet of 873). At the
// defaults the twelve authwrite pools take 26 of it (session 4, audit 2,
// admin_read 2, session_write 2, identity_login 2, identity_write 2,
// admin_write 2, provider_write 2, provider_read 2, provider_probe 2,
// saml_login 2, oauth_login 2; eshu-hq/eshu-api#592 added the last six,
// 14 before). Only configured pools count, so unconfigured pools add
// nothing until their DSNs are set. The admin-mutations writer pools
// (adminwrite) split the same share: one enabled lane reserves 4 at the
// defaults (a writer pool of 2 plus the shared audit pool of 2, 30 of
// 124 with the twelve auth pools), each further lane adds its own
// MAX_CONNS, and enabling all 13 operations plus the audit pool reserves
// 28 at the defaults (13 x 2 + 2 = 28, 54 of 124 with the twelve auth
// pools). The delta-union reader pool (3 at its default), the
// collector-failure reader pool, the supply-chain reader pool, the
// supply-chain suppression writer pool, the code-flow reader pool, the
// code-content reader pool, the status reader pool, the impact reader
// pool, the repositories reader pool, the findings reader pool, the
// package-registry reader pool, the content reader pool, the semantic
// search reader pool, the work-item evidence reader pool, the
// service-catalog reader pool, the manifest reader pool, the
// correlations reader pool, the incident reader pool, the codeowners
// reader pool, the compare reader pool, the services reader pool, the
// cloud reader pool, the evidence reader pool, the infra reader pool,
// the replatforming reader pool, the ci-cd reader pool, the freshness
// reader pool, and the entity reader pool split the same share too, 2
// each at their defaults except delta-union's 3. At full sibling
// defaults the thirty consumers therefore demand
// 26 + 28 + 3 + 27*2 = 111
// per replica (PrimaryDefaultDemand), leaving 13 per replica to spare
// on the 124 share (974 of 1000 server connections across 1 + 1
// replicas). Next to the twelve auth pools at the defaults the joint
// check admits at most 98 adminwrite connections per replica (26 + 98 =
// 124, 26 + 99 refuses). A second steady replica (2 + 1 surge) cuts the
// share to (1000 - 692 - 60) / 3 = 82, so enabling all thirty
// consumers simultaneously at their defaults (111 > 82, 1085 of 1000
// server connections) refuses on 2 + 1 while 82 passes at 998.
//
// The cohesive pools of #889 (internal/pgpools) size against the
// same share at far lower demand: ReadDefaultMaxConns 12,
// AuthWriteDefaultMaxConns 6, and AdminWriteDefaultMaxConns 4 sum
// to PrimaryDefaultDemand 22 per replica (24 with the optional
// audit pool, PrimaryDefaultDemandWithAudit), <= 24 and 100 inside
// the share. The thirty-consumer sum above stays as
// LegacyPrimaryDefaultDemand until Phase 3 of #889 deletes the
// per-lane pools and their constants.
//
// These inputs describe the ops-qa primary line as of 2026-12-05;
// ops-prod is uncensused. Re-census before enabling primary-line pools
// on another cluster or after changing standing-fleet pool maxima.
//
// The type moved here (issue eshu-hq/eshu-api#512) out of the D8
// session-store package, which eshu-hq/eshu-api#482 retires. The
// package imports nothing outside the standard library and executes
// nothing.
package poolbudget

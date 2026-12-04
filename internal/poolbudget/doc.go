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
// they admit, which fourteen consumers split: the authwrite pool family,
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
// (internal/packageregistryread), and, as the last term, the content
// reader pool (internal/contentread; 2 at its default, making the
// boot's full default sum 55, twenty-two over the share). The other
// reader lanes
// (internal/adminread, internal/authread) size their replica line
// with the same Budget and their own inputs.
//
// The share is 33 per replica. At the defaults the twelve authwrite
// pools take 26 of it (session 4, audit 2, admin_read 2, session_write
// 2, identity_login 2, identity_write 2, admin_write 2, provider_write 2,
// provider_read 2, provider_probe 2, saml_login 2, oauth_login 2;
// eshu-hq/eshu-api#592 added the last six, 14 before). Only configured
// pools count, so the six G6/G7 pools add nothing until their DSNs are
// set. The admin-mutations writer pools (adminwrite) split the same
// share: one enabled lane reserves 4 at the defaults (a writer pool of 2
// plus the shared audit pool of 2, 30 of 33 with the twelve auth pools),
// and each further lane adds its own MAX_CONNS. The delta-union reader
// pool (3 at its default), the collector-failure reader pool, the
// supply-chain reader pool, the supply-chain suppression writer pool,
// the code-flow reader pool, the code-content reader pool, the status
// reader pool, the impact reader pool, the repositories reader pool,
// the findings reader pool, the package-registry reader pool, and the
// content reader pool split the same share too, 2 each at their
// defaults except delta-union's 3.
// At full sibling defaults the fourteen consumers therefore demand
// 26 + 4 + 3 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 = 55 per
// replica (PrimaryDefaultDemand), twenty-two over the 33 share:
// enabling all of them at once requires reducing
// sibling primary-line pools by at least 22 first, or the boot
// refuses. Next to the twelve auth
// pools at the defaults the joint check admits at most 7 adminwrite
// connections per replica (26 + 7 = 33, 26 + 8 refuses); the 19 it
// admitted next to the six pools before them no longer fits. A second
// steady replica (2 + 1 surge) cuts the share to 22, which the twelve
// auth pools alone (26) no longer fit: once PrimaryMaxReplicas is 2, the
// boot refuses all twelve DSNs set at the defaults. A fresh primary
// connection census must precede every L2 enablement of these pools.
//
// These inputs are stale QA census numbers. The next primary connection
// census must capture the live max_connections and the standing fleet
// (873 predates the knob change), backends per role, the auth audit pool
// wait, and login p99 together with pod CPU throttling at 10 logins/s
// (the identity login pool is bound by bcrypt CPU, not connections).
//
// The type moved here (issue eshu-hq/eshu-api#512) out of the D8
// session-store package, which eshu-hq/eshu-api#482 retires. The
// package imports nothing outside the standard library and executes
// nothing.
package poolbudget

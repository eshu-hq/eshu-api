// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package codeflowread owns the code-flow reader pool configuration
// for the code-flow dark lanes: cfg-summary (#383, behind
// ESHU_API_CODE_FLOW_CFG_SUMMARY_COMPUTE) and pdg-summary (#384,
// behind ESHU_API_CODE_FLOW_PDG_SUMMARY_COMPUTE), both served from
// this one primary-pinned pool. It is CONFIG + POOL ONLY.
//
// The reader itself is core's: cmd/eshu-api builds it with
// coreserve.NewCodeFlowReader over the pool Open returns and mounts
// all four code-flow routes over it (cfg-summary plus the
// pdg-summary/reaching-def/taint-path trio); each lane's flag decides
// whether its terminal ever routes into that mux. This package does not import
// coreserve, carries no SQL, and implements no ListCodeFlow: the
// statement, payload building, envelope/truth, selector, and fixed
// messages stay core-owned, and byte parity comes from running
// core code (census Decision 1b(c)).
//
// What the host adds, and this package owns:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby,
//     and read-only refusals and the forced search_path=public have
//     one implementation. Its role (suggested
//     eshu_api_code_flow_read) holds coreserve.CodeFlowReadGrants
//     (schema USAGE plus column SELECT on ingestion_scopes,
//     scope_generations, and fact_records; census grant manifest)
//     plus the schema probe rows. It is a separate pool from every
//     sibling reader: one role per pool. Connect errors are a
//     ConnectError with fixed text and a closed reason.
//   - Store spans at the connector layer. Core's reader runs its
//     statement straight on the pool, so the only host hook is the
//     driver: WrapConnector emits one postgresql/read span per
//     statement core's reader runs, through the request context
//     the statement carries.
//
// Replica-safety is DEFERRED (census): the lane is primary-pinned
// for the pilot and must not move to the reader/replica budget
// line until a per-operation consistency contract is pinned.
package codeflowread

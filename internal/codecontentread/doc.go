// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package codecontentread owns the code-content reader pool
// configuration for the 24 code dark lanes (epic #69): every lane
// outside the four code-flow routes reads content through this one
// primary-pinned pool. It is CONFIG + POOL ONLY.
//
// The reader itself is core's: the boot builds it with
// coreserve.NewCodeContentReader over the pool Open returns, and
// the per-lane mounts (added by the lane leaves) serve through it.
// Each lane's flag decides whether its terminal ever routes into
// the shared stores mux. This package does not import coreserve,
// carries no SQL, and implements no content query: the statements,
// payload building, and fixed messages stay core-owned, and byte
// parity comes from running core code.
//
// What the host adds, and this package owns:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby,
//     and read-only refusals and the forced search_path=public have
//     one implementation. Its role (suggested
//     eshu_api_code_content_read) holds coreserve.CodeContentReadGrants
//     (schema USAGE plus column SELECT over the fourteen content
//     tables, plus the substring-index helper EXECUTE; content census
//     manifest) plus the schema probe rows. It is a separate pool
//     from every sibling reader: one role per pool. It never rides
//     the code-flow pool (ESHU_API_CODE_FLOW_READ_DSN holds only the
//     three-table CodeFlowReadGrants). Connect errors are a
//     ConnectError with fixed text and a closed reason.
//   - Store spans at the connector layer. Core's content reader
//     issues its statements straight on the *sql.DB, so the driver
//     is the only host layer that sees every real query; no span is
//     emitted for a statement that fails to start. The span shape is
//     codeflowread's (postgresql/read), relabeled "code-content
//     read" through codeflowread.WrapConnectorWithName, never
//     fork-copied.
//
// Replica-safety is DEFERRED, exactly as for the code-flow pilot:
// the lane is primary-pinned and must not move to the reader/replica
// budget line until a per-operation consistency contract is pinned.
package codecontentread

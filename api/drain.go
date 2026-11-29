// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// reasonDraining is the closed /readyz failure reason once the binary
// has begun its graceful drain. It shares the readiness vocabulary
// (probe body details.reason and the eshu_api_readiness_total reason
// label) with the relay-failure reasons in dispatch.go.
const reasonDraining = "draining"

// BeginDrain flips readiness to not-ready for the rest of the process
// lifetime: every later /readyz answers 503 with details.reason
// "draining" and files the not_ready/draining readiness verdict,
// without dialing the core. Every other route, /health included, keeps
// serving unchanged, so requests that still reach the pod while the
// endpoint removal propagates are answered normally. The binary calls
// it on the first shutdown signal (cmd/eshu-api/drain.go). It is
// idempotent and safe for concurrent use.
func (s *Server) BeginDrain() {
	s.draining.Store(true)
}

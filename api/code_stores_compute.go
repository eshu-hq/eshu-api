// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// WithCodeStoresHandler attaches h as the shared code-stores mux
// (the coreserve mounts the lane leaves build over the shared
// graph handle and content pool) and returns the server for
// chaining. A nil h is the unconfigured stores: lanes answer the
// dest local 503. Pass a nil interface, never a typed-nil handler.
func (s *Server) WithCodeStoresHandler(h http.Handler) *Server {
	s.codeStoresHandler = h
	return s
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// documentationTerminal is the documentation family's findings
// selector (ESHU_API_DOCUMENTATION_COMPUTE). It is empty in this PR:
// every documentation route keeps its existing forward. The
// documentation PR adds one case per flipped route here, each
// returning a routed terminal whose OFF branch is that route's
// current forward, and hooks findingsTerminal into the wave picker
// that serves those routes.
func (s *Server) documentationTerminal(string) http.HandlerFunc { return nil }

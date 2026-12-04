// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// iacTerminal is the IaC family's findings selector
// (ESHU_API_IAC_COMPUTE, plus ESHU_API_IAC_DEAD_COMPUTE for POST
// /api/v0/iac/dead alone). It is empty in this PR: every IaC route
// keeps its existing forward. The IaC PRs add one case per flipped
// route here, each returning a routed terminal whose OFF branch is
// that route's current forward, and hook findingsTerminal into the
// wave picker that serves those routes.
func (s *Server) iacTerminal(string) http.HandlerFunc { return nil }

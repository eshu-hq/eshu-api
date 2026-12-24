// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import "github.com/eshu-hq/eshu-api/internal/query/compare"

// compare_alias.go is the root alias shim for the environment-compare family,
// which moved to internal/query/compare (#6642). cmd/api
// build the handler through package query, and the APIRouter field names it,
// so this stays until the #6642 alias sweep.

// CompareHandler serves POST /api/v0/compare/environments. See
// compare.Handler.
type CompareHandler = compare.Handler

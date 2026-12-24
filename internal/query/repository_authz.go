// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// RepositoryAccessFilter is the root spelling of the querycontract seam type.
// Exported impact-seam forwarders name it in their signatures so the impact
// family can move without touching callers. See #6060.
type RepositoryAccessFilter = querycontract.RepositoryAccessFilter

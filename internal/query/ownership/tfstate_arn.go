// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ownership

import "context"

// ActiveStateARNMatch captures one active Terraform state resource match for a
// candidate AWS ARN.
type ActiveStateARNMatch struct {
	ARN               string
	StateScopeID      string
	StateGenerationID string
	Lineage           string
	Address           string
	ResourceType      string
}

// StateARNLookup resolves active Terraform state resources claiming any of the
// candidate AWS ARNs via the bounded Postgres query over migration 180's partial
// ARN index.
type StateARNLookup interface {
	LoadActiveTerraformStateMatchesByARN(
		ctx context.Context,
		scopeID string,
		generationID string,
		arns []string,
	) ([]ActiveStateARNMatch, error)
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack

import (
	"context"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/rulepack/evaluator"
)

// Store is the read-only PostgreSQL contract backing rule-pack endpoints.
// The canonical PostgreSQL implementation lives in internal/pgstore/rulepack.
type Store interface {
	ListRulePacks(ctx context.Context, filter ListFilter) ([]RegistryRow, int, error)
	GetRulePack(ctx context.Context, name string) (RegistryRow, bool, error)
	DecisionCountsByDomain(ctx context.Context, domain string, access querycontract.RepositoryAccessFilter) (map[string]int, error)
	LoadInputFactsReadOnly(ctx context.Context, req FactSnapshotRequest) ([]evaluator.Fact, bool, error)
}

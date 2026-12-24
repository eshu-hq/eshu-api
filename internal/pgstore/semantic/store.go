// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package semanticstore

import "github.com/eshu-hq/eshu-api/internal/pgstore/db"

// SemanticExtractionQueueStore provides read-only observability queries over
// the semantic extraction queue.
type SemanticExtractionQueueStore struct {
	database db.ExecQueryer
}

// NewSemanticExtractionQueueStore returns a read-only SemanticExtractionQueueStore.
func NewSemanticExtractionQueueStore(database db.ExecQueryer) SemanticExtractionQueueStore {
	return SemanticExtractionQueueStore{database: database}
}

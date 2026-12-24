// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import "testing"

func TestPostgresAggregateStoreReadFromWinnersFor(t *testing.T) {
	t.Parallel()

	s := PostgresAggregateStore{}
	if s.readFromWinnersFor(AggregateFilter{}) {
		t.Fatal("zero-value store readFromWinnersFor = true, want false")
	}
	s.ReadFromWinners = true
	if !s.readFromWinnersFor(AggregateFilter{RepositoryID: "repo:1"}) {
		t.Fatal("winners-enabled store readFromWinnersFor(repo) = false, want true")
	}
}

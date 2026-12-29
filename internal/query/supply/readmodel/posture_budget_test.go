// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package readmodel

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// budgetFakeStore is a thread-safe read store for the posture-budget tests.
// onQuery sees each statement and may block, fail, or hand back rows.
type budgetFakeStore struct {
	mu      sync.Mutex
	queries []string
	onQuery func(ctx context.Context, query string) ([][]any, error)
}

func (s *budgetFakeStore) QueryContext(ctx context.Context, query string, _ ...any) (db.Rows, error) {
	s.mu.Lock()
	s.queries = append(s.queries, query)
	s.mu.Unlock()
	rows, err := s.onQuery(ctx, query)
	if err != nil {
		return nil, err
	}
	return &postureFakeRows{rows: rows}, nil
}

func (s *budgetFakeStore) QueryRowContext(context.Context, string, ...any) db.Row {
	return postureFakeRow{}
}

func (s *budgetFakeStore) BeginReadOnlySnapshot(context.Context) (db.ReadTransaction, error) {
	return nil, errors.New("budget fake opens no snapshot")
}

// TestForServiceRunsIndependentLegsConcurrently pins eshu-hq/eshu-api#930:
// the posture legs are independent Postgres reads, and running them back to
// back made the service story's supply_chain_posture stage the sum of every
// leg (9.7s observed). At least three legs must be in flight at once; the
// test fails by timing out on the rendezvous when they run sequentially.
func TestForServiceRunsIndependentLegsConcurrently(t *testing.T) {
	t.Parallel()

	const wantInFlight = 3
	var (
		mu       sync.Mutex
		inFlight = map[string]struct{}{}
		release  = make(chan struct{})
		once     sync.Once
	)
	store := &budgetFakeStore{onQuery: func(ctx context.Context, query string) ([][]any, error) {
		mu.Lock()
		inFlight[query] = struct{}{}
		if len(inFlight) >= wantInFlight {
			once.Do(func() { close(release) })
		}
		mu.Unlock()
		select {
		case <-release:
		case <-time.After(3 * time.Second):
			return nil, errors.New("legs ran sequentially: rendezvous timed out")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, nil
	}}
	enricher := NewPostureEnricher(store)

	_, err := enricher.ForService(context.Background(), "repository:r_1", "workload:w_1", Grant{AllScopes: true})
	if err != nil {
		t.Fatalf("ForService() error = %v, want the concurrent legs to finish cleanly", err)
	}
}

// TestForServiceSlowLegDegradesAloneWithinBudget proves a stuck leg is cut at
// the budget and recorded in ReadErrors while the legs that finished keep
// their evidence, so one slow Postgres read no longer holds the story for its
// full runtime or drops the sections that answered.
func TestForServiceSlowLegDegradesAloneWithinBudget(t *testing.T) {
	t.Parallel()

	store := &budgetFakeStore{onQuery: func(ctx context.Context, query string) ([][]any, error) {
		switch {
		case strings.Contains(query, "supply_chain_impact_finding_supports"):
			<-ctx.Done() // the 9.7s CVE-impact read that never answers on its own
			return nil, ctx.Err()
		case strings.Contains(query, "FROM sbom_components_current") && strings.Contains(query, "COUNT(*)"):
			return [][]any{{"npm", 4}}, nil
		default:
			return nil, nil
		}
	}}
	enricher := NewPostureEnricher(store)

	started := time.Now()
	section, err := enricher.forServiceWithBudget(context.Background(), "repository:r_1", "workload:w_1", Grant{AllScopes: true}, 100*time.Millisecond)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("ForService took %v, want it bounded near the 100ms budget", elapsed)
	}
	if err == nil {
		t.Fatal("ForService() error = nil, want the timed-out leg reported")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ForService() error = %v, want it to wrap context.DeadlineExceeded", err)
	}
	if !slices.Contains(section.ReadErrors, "cve_impact") {
		t.Errorf("ReadErrors = %v, want cve_impact recorded", section.ReadErrors)
	}
	if len(section.ReadErrors) != 1 {
		t.Errorf("ReadErrors = %v, want only the slow leg", section.ReadErrors)
	}
	if got := section.PackageSummary.TotalComponents; got != 4 {
		t.Errorf("package components = %d, want the finished leg kept (4)", got)
	}
	if section.Status != postureStatusPresent {
		t.Errorf("Status = %q, want %q: finished legs found signal", section.Status, postureStatusPresent)
	}
}

// TestForServiceReadErrorsKeepLegOrder proves ReadErrors stay in the fixed
// leg order the story contract showed before the legs ran concurrently, so
// response bytes do not depend on which leg finished first.
func TestForServiceReadErrorsKeepLegOrder(t *testing.T) {
	t.Parallel()

	store := &budgetFakeStore{onQuery: func(context.Context, string) ([][]any, error) {
		return nil, errors.New("pg down")
	}}
	section, err := NewPostureEnricher(store).ForService(context.Background(), "repository:r_1", "workload:w_1", Grant{AllScopes: true})
	if err == nil {
		t.Fatal("ForService() error = nil, want the first leg error")
	}
	want := []string{"code_scanning_alerts", "secret_scanning_alerts", "dependabot_alerts", "cve_impact", "scanning_alert_coverage", "package_dependencies"}
	if !slices.Equal(section.ReadErrors, want) {
		t.Errorf("ReadErrors = %v, want %v", section.ReadErrors, want)
	}
	if section.Status != postureStatusReadFailed {
		t.Errorf("Status = %q, want %q", section.Status, postureStatusReadFailed)
	}
}

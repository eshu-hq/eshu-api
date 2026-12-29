// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
)

type failingDocumentationStore struct {
	content.FakePortContentStore
	err   error
	block bool
}

func (s failingDocumentationStore) DocumentationFindings(
	ctx context.Context,
	_ querycontract.DocumentationFindingFilter,
) (querycontract.DocumentationFindingListReadModel, error) {
	if s.block {
		<-ctx.Done()
		return querycontract.DocumentationFindingListReadModel{}, ctx.Err()
	}
	return querycontract.DocumentationFindingListReadModel{}, s.err
}

func documentationWorkloadContext() map[string]any {
	return map[string]any{"id": "workload:api", "repo_id": "repository:api"}
}

// TestTargetDocumentationReadFailureDegradesInsteadOfFailingTheStory pins the
// #930 fix for documentation_overview: a failing documentation-findings read
// used to abort the whole service story. It now yields a partial section with
// a recorded read error, and the failure is logged for operators.
func TestTargetDocumentationReadFailureDegradesInsteadOfFailingTheStory(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	store := failingDocumentationStore{err: errors.New("query documentation findings: canceling statement due to statement timeout")}

	target, readErr, err := loadServiceStoryTargetDocumentationOrDegrade(
		t.Context(), logger, store, documentationWorkloadContext(), "service_story", "api",
	)
	if err != nil {
		t.Fatalf("error = %v, want a degraded (non-fatal) result", err)
	}
	if target != nil {
		t.Fatalf("target = %v, want nil on a failed read", target)
	}
	if readErr == nil || !strings.Contains(readErr.Error(), "statement timeout") {
		t.Fatalf("readErr = %v, want the recorded cause", readErr)
	}
	if got := logs.String(); !strings.Contains(got, "target_documentation_read_failed") {
		t.Fatalf("logs = %q, want a target_documentation_read_failed warning", got)
	}

	overview := markDocumentationOverviewDegraded(nil, readErr)
	if got := querycontract.StringSliceVal(overview, "read_errors"); len(got) != 1 || got[0] != "target_documentation" {
		t.Fatalf("read_errors = %v, want [target_documentation]", got)
	}
	if overview["partial"] != true {
		t.Fatalf("overview = %v, want partial=true", overview)
	}
}

// TestTargetDocumentationSlowReadIsBoundedByItsOwnBudget keeps a slow
// documentation read from consuming the whole story deadline.
func TestTargetDocumentationSlowReadIsBoundedByItsOwnBudget(t *testing.T) {
	t.Parallel()

	start := time.Now()
	_, readErr, err := loadServiceStoryTargetDocumentationWithBudget(
		t.Context(), nil, failingDocumentationStore{block: true}, documentationWorkloadContext(), "service_story", "api", 50*time.Millisecond,
	)
	if err != nil {
		t.Fatalf("error = %v, want degraded", err)
	}
	if !errors.Is(readErr, context.DeadlineExceeded) {
		t.Fatalf("readErr = %v, want context deadline exceeded", readErr)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("read took %s, want it cut at the 50ms budget", elapsed)
	}
}

// TestTargetDocumentationCallerCancellationStillFailsTheStory keeps genuine
// client cancellation fatal: only the section's own failures degrade.
func TestTargetDocumentationCallerCancellationStillFailsTheStory(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := loadServiceStoryTargetDocumentationOrDegrade(
		ctx, nil, failingDocumentationStore{err: context.Canceled}, documentationWorkloadContext(), "service_story", "api",
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want the caller cancellation propagated", err)
	}
}

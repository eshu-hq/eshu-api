// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type proofReadStoreStub struct{}

func (*proofReadStoreStub) ListWorkItems(context.Context, WorkItemFilter) ([]WorkItem, error) {
	return nil, nil
}

func (*proofReadStoreStub) ListDeadLetterWorkItems(context.Context, DeadLetterListFilter) ([]DeadLetterWorkItem, error) {
	return nil, nil
}

func (*proofReadStoreStub) ListReducerInputInvalidFacts(context.Context, InputInvalidFactListFilter) ([]InputInvalidFact, error) {
	return nil, nil
}

func (*proofReadStoreStub) ListChangedSincePoisonedLinks(context.Context, ChangedSincePoisonedLinkFilter) ([]ChangedSincePoisonedLink, error) {
	return nil, nil
}

func (*proofReadStoreStub) ListReplayEvents(context.Context, ReplayEventFilter) ([]ReplayEvent, error) {
	return nil, nil
}

func (*proofReadStoreStub) ListDecisions(context.Context, DecisionQueryFilter) ([]DecisionRow, error) {
	return nil, nil
}

func (*proofReadStoreStub) ListEvidence(context.Context, string) ([]EvidenceRow, error) {
	return nil, nil
}

func TestMountProofReads(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	MountProofReads(mux, &proofReadStoreStub{}, nil)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/admin/shared-projection/tuning-report", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("tuning-report status = %d, want 200", rec.Code)
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/work-items/query", strings.NewReader(`{}`))
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("work-items/query status = %d, want 200", rec.Code)
	}
}

func TestPaginationEdgeBranches(t *testing.T) {
	t.Parallel()

	m := paginationOffsetLowerBound(-1, -1, -1, true)
	if m.Returned != 0 || m.Limit != 0 || m.TotalCount != 0 || m.TotalCountAccuracy != "lower_bound" || m.CurrentPage != 0 {
		t.Fatalf("negative hasMore = %+v", m)
	}
	m = paginationOffsetLowerBound(0, 10, 20, false)
	if m.TotalCount != 0 || m.TotalCountAccuracy != "lower_bound" || m.CurrentPage != 3 {
		t.Fatalf("empty past-end offset = %+v", m)
	}
	cm := paginationCursorLowerBound(-1, -1, true, false, nil)
	if cm.Returned != 0 || cm.Limit != 0 || cm.CurrentPage != 0 || cm.TotalCountAccuracy != "lower_bound" {
		t.Fatalf("negative cursor = %+v", cm)
	}
	ex := PaginationOffsetExact(-1, -1, -1, -5, false)
	if ex.Returned != 0 || ex.Limit != 0 || ex.TotalCount != 0 || ex.TotalCountAccuracy != "exact" {
		t.Fatalf("negative exact = %+v", ex)
	}
	ex = PaginationOffsetExact(5, 10, 10, 5, false)
	if ex.TotalCount != 15 || ex.TotalCountAccuracy != "lower_bound" {
		t.Fatalf("clamped exact = %+v", ex)
	}
	ex = PaginationOffsetExact(5, 10, 10, 5, true)
	if ex.TotalCount != 16 || ex.TotalCountAccuracy != "lower_bound" || ex.NextArgs["offset"] != 15 {
		t.Fatalf("clamped exact hasMore = %+v", ex)
	}

	req := httptest.NewRequest(http.MethodGet, "/?limit=bad", nil)
	if _, _, msg := ParseQueryLimitOffset(req, 10, 100); msg == "" {
		t.Fatal("expected error for invalid limit")
	}
	req = httptest.NewRequest(http.MethodGet, "/?offset=-1", nil)
	if _, _, msg := ParseQueryLimitOffset(req, 10, 100); msg == "" {
		t.Fatal("expected error for negative offset")
	}
	req = httptest.NewRequest(http.MethodGet, "/?limit=25&offset=50", nil)
	if l, o, msg := ParseQueryLimitOffset(req, 10, 100); msg != "" || l != 25 || o != 50 {
		t.Fatalf("got (%d, %d, %q), want (25, 50, '')", l, o, msg)
	}

	fleet := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	later := fleet.Add(time.Hour)
	if got := progressEffectiveWatermark(fleet, map[string]time.Time{"s": later}, "s"); !got.Equal(later) {
		t.Fatalf("effective watermark = %v, want %v", got, later)
	}
	if got := progressEffectiveWatermark(fleet, nil, "s"); !got.Equal(fleet) {
		t.Fatalf("effective watermark = %v, want %v", got, fleet)
	}
}

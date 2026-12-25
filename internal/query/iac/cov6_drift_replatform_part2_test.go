// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iac

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestCov6PacketItemValidation(t *testing.T) {
	t.Parallel()
	valid := MigrationPacketItem{
		ItemID: "i1", Provider: "aws", ResourceType: "aws_s3_bucket", StableID: "s1",
		SourceState: ReplatformingSourceStateExact,
		OwnerCandidates: []ReplatformingOwnerCandidate{
			{Kind: "service", Value: "web", Confidence: "single_candidate"},
		},
	}
	if err := valid.validate(); err != nil {
		t.Fatalf("valid item rejected: %v", err)
	}
	bare := MigrationPacketItem{}
	if err := bare.validate(); err == nil {
		t.Fatal("bare item validates, want rejection")
	}
	badState := valid
	badState.SourceState = "bogus"
	if err := badState.validate(); err == nil {
		t.Fatal("bogus source state validates, want rejection")
	}
	readyNoBlock := valid
	readyNoBlock.ImportCandidate = &ReplatformingImportCandidate{Status: ReplatformingImportStatusReady}
	if err := readyNoBlock.validate(); err == nil {
		t.Fatal("ready candidate without block validates, want rejection")
	}
	refusedNoReasons := valid
	refusedNoReasons.ImportCandidate = &ReplatformingImportCandidate{Status: ReplatformingImportStatusRefused}
	if err := refusedNoReasons.validate(); err == nil {
		t.Fatal("refused candidate without reasons validates, want rejection")
	}
	refusedWithBlock := valid
	refusedWithBlock.ImportCandidate = &ReplatformingImportCandidate{Status: ReplatformingImportStatusRefused, RefusalReasons: []string{"r"}, ImportBlock: "block"}
	if err := refusedWithBlock.validate(); err == nil {
		t.Fatal("refused candidate with block validates, want rejection")
	}
	bogusStatus := valid
	bogusStatus.ImportCandidate = &ReplatformingImportCandidate{Status: "bogus"}
	if err := bogusStatus.validate(); err == nil {
		t.Fatal("bogus candidate status validates, want rejection")
	}
	duel := valid
	duel.OwnerCandidates = []ReplatformingOwnerCandidate{
		{Kind: "service", Value: "a"},
		{Kind: "service", Value: "b"},
	}
	if err := duel.validate(); err == nil {
		t.Fatal("reason-free competitors validate, want rejection")
	}
	ambiguous := valid
	ambiguous.SourceState = ReplatformingSourceStateAmbiguous
	if err := ambiguous.validate(); err == nil {
		t.Fatal("reason-free owner on ambiguous item validates, want rejection")
	}
	dup := ReplatformingPlan{Items: []MigrationPacketItem{valid, valid}}
	if err := dup.Validate(); err == nil {
		t.Fatal("duplicate item ids validate, want rejection")
	}
}

type fakeSelectorOffsetStore struct {
	fakeIaCManagementStore
	scopes     []ReplatformingSelectorScope
	lastLimit  int
	lastOffset int
}

func (f *fakeSelectorOffsetStore) ListReplatformingSelectors(ctx context.Context, limit int, allowed []string) (ReplatformingSelectorPage, error) {
	return f.ListReplatformingSelectorsPage(ctx, limit, 0, allowed)
}

func (f *fakeSelectorOffsetStore) ListReplatformingSelectorsPage(_ context.Context, limit, offset int, _ []string) (ReplatformingSelectorPage, error) {
	f.lastLimit, f.lastOffset = limit, offset
	if offset >= len(f.scopes) {
		return ReplatformingSelectorPage{}, nil
	}
	rem := f.scopes[offset:]
	truncated := len(rem) > limit
	if truncated {
		rem = rem[:limit]
	}
	return ReplatformingSelectorPage{Scopes: append([]ReplatformingSelectorScope(nil), rem...), Truncated: truncated}, nil
}

func TestReplatformingSelectorsOffsetPaginationAndMetadata(t *testing.T) {
	t.Parallel()
	store := &fakeSelectorOffsetStore{
		scopes: []ReplatformingSelectorScope{
			{ScopeID: "aws:111111111111:us-east-1", AccountID: "111111111111", Region: "us-east-1", FindingCount: 2},
			{ScopeID: "aws:111111111111:us-west-2", AccountID: "111111111111", Region: "us-west-2", FindingCount: 0},
			{ScopeID: "aws:222222222222:eu-west-1:s3", AccountID: "222222222222", Region: "eu-west-1", Service: "s3", FindingCount: 5},
		},
	}
	mux := http.NewServeMux()
	(&Handler{Profile: querycontract.ProfileLocalAuthoritative, Management: store}).Mount(mux)

	for _, bad := range []string{"offset=-1", "offset=10001", "offset=abc"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/replatforming/selectors?"+bad, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status=%d, want 400", bad, rec.Code)
		}
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v0/replatforming/selectors?limit=2&offset=0", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("page 1 status=%d body=%s", rec.Code, rec.Body.String())
	}
	var env map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	data := env["data"].(map[string]any)
	if data["offset"].(float64) != 0 || data["next_offset"].(float64) != 2 || data["truncated"] != true {
		t.Fatalf("page 1 data=%+v", data)
	}
	pm := data["pagination"].(map[string]any)
	if pm["mode"] != "offset" || pm["has_more"] != true || pm["total_count_accuracy"] != "lower_bound" {
		t.Fatalf("page 1 pagination=%+v", pm)
	}

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/v0/replatforming/selectors?limit=2&offset=2", nil)
	req2.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	mux.ServeHTTP(rec2, req2)
	var env2 map[string]any
	_ = json.Unmarshal(rec2.Body.Bytes(), &env2)
	data2 := env2["data"].(map[string]any)
	if data2["count"].(float64) != 1 || data2["offset"].(float64) != 2 || data2["truncated"] != false {
		t.Fatalf("page 2 data=%+v", data2)
	}
	pm2 := data2["pagination"].(map[string]any)
	if pm2["total_count"].(float64) != 3 || pm2["total_count_accuracy"] != "exact" || pm2["has_more"] != false {
		t.Fatalf("page 2 pagination=%+v", pm2)
	}

	recEmpty := httptest.NewRecorder()
	reqEmpty := httptest.NewRequest(http.MethodGet, "/api/v0/replatforming/selectors?limit=2", nil)
	reqEmpty.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	reqEmpty = reqEmpty.WithContext(auth.ContextWithAuthContext(reqEmpty.Context(), iacGrantScopedAuthContext(nil)))
	mux.ServeHTTP(recEmpty, reqEmpty)
	var envEmpty map[string]any
	_ = json.Unmarshal(recEmpty.Body.Bytes(), &envEmpty)
	pmEmpty := envEmpty["data"].(map[string]any)["pagination"].(map[string]any)
	if pmEmpty["total_count"].(float64) != 0 || pmEmpty["total_count_accuracy"] != "exact" {
		t.Fatalf("empty grant pagination=%+v", pmEmpty)
	}
}

func TestReplatformingSelectorsWithholdsNextOffsetPastMaxOffsetCap(t *testing.T) {
	t.Parallel()
	scopes := make([]ReplatformingSelectorScope, 0, 10006)
	for i := 0; i < 10006; i++ {
		scopes = append(scopes, ReplatformingSelectorScope{
			ScopeID:   "aws:111111111111:us-east-1",
			AccountID: "111111111111",
			Region:    "us-east-1",
		})
	}
	store := &fakeSelectorOffsetStore{scopes: scopes}
	mux := http.NewServeMux()
	(&Handler{Profile: querycontract.ProfileLocalAuthoritative, Management: store}).Mount(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v0/replatforming/selectors?limit=10&offset=9995", nil)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var env map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	data := env["data"].(map[string]any)
	if data["truncated"] != true {
		t.Fatalf("expected truncated=true near offset cap: %+v", data)
	}
	if _, hasNext := data["next_offset"]; hasNext {
		t.Fatalf("expected next_offset withheld past offset cap, got %v", data["next_offset"])
	}
	pm := data["pagination"].(map[string]any)
	if pm["has_more"] != true {
		t.Fatalf("expected pagination.has_more=true: %+v", pm)
	}
	if _, hasNextArgs := pm["next_args"]; hasNextArgs {
		t.Fatalf("expected pagination.next_args withheld past offset cap, got %+v", pm["next_args"])
	}
}

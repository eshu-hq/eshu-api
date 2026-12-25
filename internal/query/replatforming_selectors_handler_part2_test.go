// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReplatformingSelectorsHandlerSupportsOffsetAndPaginationMetadata(t *testing.T) {
	t.Parallel()

	store := &pagedFakeReplatformingSelectorStore{
		fakeReplatformingSelectorStore: fakeReplatformingSelectorStore{
			page: ReplatformingSelectorPage{
				Scopes: []ReplatformingSelectorScope{
					{ScopeID: "aws:123456789012:us-east-1:lambda", AccountID: "123456789012", Region: "us-east-1", Service: "lambda", FindingCount: 3},
					{ScopeID: "aws:123456789012:us-west-2:s3", AccountID: "123456789012", Region: "us-west-2", Service: "s3", FindingCount: 1},
				},
				Truncated: true,
			},
		},
	}
	handler := &IaCHandler{Management: store, Profile: ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v0/replatforming/selectors?limit=2&offset=2", nil)
	req.Header.Set("Accept", EnvelopeMIMEType)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, req)

	if got, want := recorder.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, recorder.Body.String())
	}
	if got, want := store.requested, 2; got != want {
		t.Fatalf("selector limit = %d, want %d", got, want)
	}
	if got, want := store.requestedOffset, 2; got != want {
		t.Fatalf("selector offset = %d, want %d", got, want)
	}
	var envelope ResponseEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	data := envelope.Data.(map[string]any)
	if got, want := int(data["offset"].(float64)), 2; got != want {
		t.Fatalf("offset = %d, want %d", got, want)
	}
	if got, want := int(data["next_offset"].(float64)), 4; got != want {
		t.Fatalf("next_offset = %d, want %d", got, want)
	}
	pageMeta, ok := data["pagination"].(map[string]any)
	if !ok {
		t.Fatalf("pagination = %#v, want object", data["pagination"])
	}
	if got, want := pageMeta["mode"], "offset"; got != want {
		t.Fatalf("pagination.mode = %#v, want %#v", got, want)
	}
	if got, want := pageMeta["has_more"], true; got != want {
		t.Fatalf("pagination.has_more = %#v, want %#v", got, want)
	}

	for _, bad := range []string{"-1", "10001", "abc"} {
		badReq := httptest.NewRequest(http.MethodGet, "/api/v0/replatforming/selectors?offset="+bad, nil)
		badRec := httptest.NewRecorder()
		mux.ServeHTTP(badRec, badReq)
		if got, want := badRec.Code, http.StatusBadRequest; got != want {
			t.Fatalf("offset=%s status = %d, want %d; body = %s", bad, got, want, badRec.Body.String())
		}
	}

	capReq := httptest.NewRequest(http.MethodGet, "/api/v0/replatforming/selectors?limit=2&offset=9999", nil)
	capReq.Header.Set("Accept", EnvelopeMIMEType)
	capRec := httptest.NewRecorder()
	mux.ServeHTTP(capRec, capReq)
	if got, want := capRec.Code, http.StatusOK; got != want {
		t.Fatalf("cap offset status = %d, want %d; body = %s", got, want, capRec.Body.String())
	}
	var capEnv ResponseEnvelope
	if err := json.Unmarshal(capRec.Body.Bytes(), &capEnv); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	capData := capEnv.Data.(map[string]any)
	if capData["truncated"] != true {
		t.Fatalf("expected truncated=true near offset cap: %#v", capData)
	}
	if _, hasNext := capData["next_offset"]; hasNext {
		t.Fatalf("expected next_offset withheld past offset cap, got %#v", capData["next_offset"])
	}
	capMeta := capData["pagination"].(map[string]any)
	if capMeta["has_more"] != true {
		t.Fatalf("expected pagination.has_more=true near offset cap: %#v", capMeta)
	}
	if _, hasNextArgs := capMeta["next_args"]; hasNextArgs {
		t.Fatalf("expected pagination.next_args withheld past offset cap, got %#v", capMeta["next_args"])
	}
}

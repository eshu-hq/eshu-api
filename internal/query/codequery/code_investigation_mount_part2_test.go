// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// TestMountCodeStructureInventoryMatchesDirectMountByteParity proves the
// inventory seam is a pure routing seam: for every wire shape (200 default
// kind, 200 function_count_by_file, fixed-500 store error with no backend
// leak, nil-store 503, validation 400) the seam body is byte-identical to a
// direct CodeHandler.Mount serving the same request. The count-kind case
// also pins the kind dispatch: it must reach CountStructuralInventoryByFile
// and never InspectStructuralInventory, and vice versa for the default.
func TestMountCodeStructureInventoryMatchesDirectMountByteParity(t *testing.T) {
	t.Parallel()

	storeErr := errors.New("inventory parity probe: backend exploded")
	cases := []inventoryParityCase{
		{
			name: "success/entity/envelope", profile: ProfileLocalAuthoritative,
			body: investigationInventoryBody, accept: querycontract.EnvelopeMIMEType,
			store: investigationStore, wantInspect: 1,
		},
		{
			name: "success/entity/plain", profile: ProfileLocalAuthoritative,
			body:  investigationInventoryBody,
			store: investigationStore, wantInspect: 1,
		},
		{
			name: "success/function-count/envelope", profile: ProfileLocalAuthoritative,
			body: investigationCountBody, accept: querycontract.EnvelopeMIMEType,
			store: investigationStore, wantCount: 1,
		},
		{
			name: "store-error/envelope", profile: ProfileLocalAuthoritative,
			body: investigationInventoryBody, accept: querycontract.EnvelopeMIMEType,
			store: func() *fakeInvestigationStore {
				s := investigationStore()
				s.err = storeErr
				return s
			},
			wantInspect: 1,
		},
		{
			name: "nil-store/envelope", profile: ProfileLocalAuthoritative,
			body: investigationInventoryBody, accept: querycontract.EnvelopeMIMEType,
			wantNil: true,
		},
		{
			name: "bad-kind/envelope", profile: ProfileLocalAuthoritative,
			body: `{"repo_id":"repo-1","inventory_kind":"nope"}`, accept: querycontract.EnvelopeMIMEType,
			store: investigationStore,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var wantStore, gotStore ContentStore
			if !tc.wantNil {
				wantStore = tc.store()
				gotStore = tc.store()
			}

			wantMux := http.NewServeMux()
			(&CodeHandler{Content: wantStore, Profile: tc.profile}).Mount(wantMux)
			want := serveMountedRequest(t, wantMux, "/api/v0/code/structure/inventory", tc.body, tc.accept)

			gotMux := mountStructureInventoryOnly(t, CodeInvestigationDeps{Content: gotStore, Profile: tc.profile})
			got := serveMountedRequest(t, gotMux, "/api/v0/code/structure/inventory", tc.body, tc.accept)

			if want.Code != got.Code {
				t.Fatalf("status differs: direct = %d, seam = %d; seam body = %s", want.Code, got.Code, got.Body.String())
			}
			if want.Body.String() != got.Body.String() {
				t.Errorf("body differs:\n direct %s\n seam   %s", want.Body.String(), got.Body.String())
			}
			if fs, ok := gotStore.(*fakeInvestigationStore); ok &&
				(fs.inspectCalls != tc.wantInspect || fs.countCalls != tc.wantCount) {
				t.Errorf("seam store calls = inspect %d count %d, want inspect %d count %d",
					fs.inspectCalls, fs.countCalls, tc.wantInspect, tc.wantCount)
			}

			switch tc.name {
			case "success/entity/envelope", "success/entity/plain":
				if got.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200; body = %s", got.Code, got.Body.String())
				}
				if !strings.Contains(got.Body.String(), "postgres_content_store") {
					t.Errorf("body = %s, want the postgres_content_store source backend", got.Body.String())
				}
			case "success/function-count/envelope":
				if got.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200; body = %s", got.Code, got.Body.String())
				}
				if !strings.Contains(got.Body.String(), "function_count_by_file") {
					t.Errorf("body = %s, want the function_count_by_file match kind", got.Body.String())
				}
			case "store-error/envelope":
				if got.Code != http.StatusInternalServerError {
					t.Fatalf("status = %d, want 500; body = %s", got.Code, got.Body.String())
				}
				if !strings.Contains(got.Body.String(), "structural inventory read failed") {
					t.Errorf("body = %s, want the fixed %q", got.Body.String(), "structural inventory read failed")
				}
				if strings.Contains(got.Body.String(), "backend exploded") {
					t.Errorf("body leaks the backend error: %s", got.Body.String())
				}
			case "nil-store/envelope":
				if got.Code != http.StatusServiceUnavailable {
					t.Fatalf("status = %d, want 503; body = %s", got.Code, got.Body.String())
				}
				if !strings.Contains(got.Body.String(), "structural inventory content index is unavailable") {
					t.Errorf("body = %s, want the fixed unavailable text", got.Body.String())
				}
			case "bad-kind/envelope":
				if got.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400; body = %s", got.Code, got.Body.String())
				}
				if fs, ok := gotStore.(*fakeInvestigationStore); ok && (fs.inspectCalls != 0 || fs.countCalls != 0) {
					t.Errorf("seam store calls = inspect %d count %d, want no store call before validation",
						fs.inspectCalls, fs.countCalls)
				}
			}
		})
	}
}

// topicParityCase is one byte-parity comparison between the topic seam mount
// and a direct CodeHandler.Mount serving the same request.
type topicParityCase struct {
	name      string
	profile   QueryProfile
	body      string
	accept    string
	store     func() *fakeInvestigationStore
	wantNil   bool
	wantCalls int
}

// TestMountCodeTopicInvestigationMatchesDirectMountByteParity proves the
// topic seam is a pure routing seam: for every wire shape (200 ranked page,
// 200 deadline partial with its bounded rows, fixed-500 non-deadline error
// that drops rows, nil-store 503, missing-topic 400) the seam body is
// byte-identical to a direct CodeHandler.Mount serving the same request.
func TestMountCodeTopicInvestigationMatchesDirectMountByteParity(t *testing.T) {
	t.Parallel()

	storeErr := errors.New("topic parity probe: backend exploded")
	deadlineErr := fmt.Errorf("topic parity probe: probe exceeded deadline: %w", ErrCodeTopicDeadlineTruncated)
	cases := []topicParityCase{
		{
			name: "success/envelope", profile: ProfileLocalAuthoritative,
			body: investigationTopicBody, accept: querycontract.EnvelopeMIMEType,
			store: investigationStore, wantCalls: 1,
		},
		{
			name: "success/plain", profile: ProfileLocalAuthoritative,
			body:  investigationTopicBody,
			store: investigationStore, wantCalls: 1,
		},
		{
			name: "deadline-partial/envelope", profile: ProfileLocalAuthoritative,
			body: investigationTopicBody, accept: querycontract.EnvelopeMIMEType,
			store: func() *fakeInvestigationStore {
				s := investigationStore()
				s.topicErr = deadlineErr
				return s
			},
			wantCalls: 1,
		},
		{
			name: "store-error/envelope", profile: ProfileLocalAuthoritative,
			body: investigationTopicBody, accept: querycontract.EnvelopeMIMEType,
			store: func() *fakeInvestigationStore {
				s := investigationStore()
				s.topic = investigationTopicRows()
				s.topicErr = storeErr
				return s
			},
			wantCalls: 1,
		},
		{
			name: "nil-store/envelope", profile: ProfileLocalAuthoritative,
			body: investigationTopicBody, accept: querycontract.EnvelopeMIMEType,
			wantNil: true,
		},
		{
			name: "missing-topic/envelope", profile: ProfileLocalAuthoritative,
			body: `{"repo_id":"repo-1"}`, accept: querycontract.EnvelopeMIMEType,
			store: investigationStore,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var wantStore, gotStore ContentStore
			if !tc.wantNil {
				wantStore = tc.store()
				gotStore = tc.store()
			}

			wantMux := http.NewServeMux()
			(&CodeHandler{Content: wantStore, Profile: tc.profile}).Mount(wantMux)
			want := serveMountedRequest(t, wantMux, "/api/v0/code/topics/investigate", tc.body, tc.accept)

			gotMux := mountTopicInvestigationOnly(t, CodeInvestigationDeps{Content: gotStore, Profile: tc.profile})
			got := serveMountedRequest(t, gotMux, "/api/v0/code/topics/investigate", tc.body, tc.accept)

			if want.Code != got.Code {
				t.Fatalf("status differs: direct = %d, seam = %d; seam body = %s", want.Code, got.Code, got.Body.String())
			}
			if want.Body.String() != got.Body.String() {
				t.Errorf("body differs:\n direct %s\n seam   %s", want.Body.String(), got.Body.String())
			}
			if fs, ok := gotStore.(*fakeInvestigationStore); ok && fs.topicCalls != tc.wantCalls {
				t.Errorf("seam topic calls = %d, want %d", fs.topicCalls, tc.wantCalls)
			}

			switch tc.name {
			case "success/envelope", "success/plain":
				if got.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200; body = %s", got.Code, got.Body.String())
				}
				if !strings.Contains(got.Body.String(), "postgres_content_store") {
					t.Errorf("body = %s, want the postgres_content_store source backend", got.Body.String())
				}
			case "deadline-partial/envelope":
				if got.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200; body = %s", got.Code, got.Body.String())
				}
				if !strings.Contains(got.Body.String(), `"deadline_truncated":true`) {
					t.Errorf("body = %s, want deadline_truncated set with the bounded rows", got.Body.String())
				}
				if !strings.Contains(got.Body.String(), "RefreshSession") {
					t.Errorf("body = %s, want the bounded partial rows alongside the marker", got.Body.String())
				}
			case "store-error/envelope":
				if got.Code != http.StatusInternalServerError {
					t.Fatalf("status = %d, want 500; body = %s", got.Code, got.Body.String())
				}
				if !strings.Contains(got.Body.String(), "code topic investigation read failed") {
					t.Errorf("body = %s, want the fixed %q", got.Body.String(), "code topic investigation read failed")
				}
				if strings.Contains(got.Body.String(), "RefreshSession") {
					t.Errorf("body keeps rows on a non-deadline error: %s", got.Body.String())
				}
				if strings.Contains(got.Body.String(), "backend exploded") {
					t.Errorf("body leaks the backend error: %s", got.Body.String())
				}
			case "nil-store/envelope":
				if got.Code != http.StatusServiceUnavailable {
					t.Fatalf("status = %d, want 503; body = %s", got.Code, got.Body.String())
				}
				if !strings.Contains(got.Body.String(), "code topic investigation backend is unavailable") {
					t.Errorf("body = %s, want the fixed unavailable text", got.Body.String())
				}
			case "missing-topic/envelope":
				if got.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want 400; body = %s", got.Code, got.Body.String())
				}
				if fs, ok := gotStore.(*fakeInvestigationStore); ok && fs.topicCalls != 0 {
					t.Errorf("seam topic calls = %d, want no store call before validation", fs.topicCalls)
				}
			}
		})
	}
}

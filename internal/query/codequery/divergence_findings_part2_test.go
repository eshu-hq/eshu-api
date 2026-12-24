// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq
//
// Divergence-findings handler proofs. These stay in codequery: they exercise
// the CodeHandler and DivergenceFindingsRequest through a fake store and
// pure validation, with no root-owned ContentReader SQL. The SQL-backed
// grouping proofs live in package query under the same basename.

package codequery

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// TestCodeHandlerDivergenceFindingsNextOffsetChainsPastSuppression pins
// the P1 leg: next_offset advances by consumed stats, so a
// fully-suppressed window still moves the cursor and chained pages never
// overlap or repeat.
func TestCodeHandlerDivergenceFindingsNextOffsetChainsPastSuppression(t *testing.T) {
	t.Parallel()

	store := suppressionPagingStore{}
	page1 := postDivergenceFindings(t, store, `{"repo_id":"repo-x","limit":1,"offset":0}`)
	if got, want := len(page1.Findings), 0; got != want {
		t.Fatalf("page 1 findings = %d, want %d (dead group suppresses fully)", got, want)
	}
	if !page1.Truncated {
		t.Fatal("page 1 must report truncated with stats behind the window")
	}
	if got, want := page1.NextOffset, float64(1); got != want {
		t.Fatalf("page 1 next_offset = %v, want %v (must advance past the consumed window)", got, want)
	}
	page2 := postDivergenceFindings(t, store, `{"repo_id":"repo-x","limit":1,"offset":1}`)
	if got, want := len(page2.Findings), 1; got != want {
		t.Fatalf("page 2 findings = %d, want %d", got, want)
	}
	if got, want := page2.NextOffset, float64(2); got != want {
		t.Fatalf("page 2 next_offset = %v, want %v", got, want)
	}
	page3 := postDivergenceFindings(t, store, `{"repo_id":"repo-x","limit":1,"offset":2}`)
	if got, want := len(page3.Findings), 1; got != want {
		t.Fatalf("page 3 findings = %d, want %d", got, want)
	}
	if page3.Truncated || page3.NextOffset != nil {
		t.Fatalf("page 3 must end the chain, got truncated=%v next=%v", page3.Truncated, page3.NextOffset)
	}
	seen := map[string]bool{}
	for _, page := range []divergencePage{page1, page2, page3} {
		for _, finding := range page.Findings {
			if seen[finding.FindingID] {
				t.Fatalf("duplicate finding %q across chained pages", finding.FindingID)
			}
			seen[finding.FindingID] = true
		}
	}
}

// TestCodeHandlerDivergenceFindingsEmitFinalScoreOrder pins the P2 leg:
// emission follows final post-suppression scores (240 before 200) even
// though the stat window ranked the 300-stat group first.
func TestCodeHandlerDivergenceFindingsEmitFinalScoreOrder(t *testing.T) {
	t.Parallel()

	page := postDivergenceFindings(t, suppressionPagingStore{}, `{"repo_id":"repo-x","limit":10}`)
	if got, want := len(page.Findings), 2; got != want {
		t.Fatalf("findings = %d, want %d (dead group drops)", got, want)
	}
	if got, want := page.Findings[0].Score, 240; got != want {
		t.Fatalf("first score = %d, want %d (final order, not stat order)", got, want)
	}
	if got, want := page.Findings[1].Score, 200; got != want {
		t.Fatalf("second score = %d, want %d", got, want)
	}
}

// TestDivergenceFindingsValidationBounds pins request validation: repo_id
// is required, kind is closed, limit/offset are bounded.
func TestDivergenceFindingsValidationBounds(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		req  DivergenceFindingsRequest
		want string
	}{
		{"missing repo", DivergenceFindingsRequest{Kind: "exact"}, "repo_id is required"},
		{"bad kind", DivergenceFindingsRequest{RepoID: "r", Kind: "fuzzy"}, "kind must be one of"},
		{"over limit", DivergenceFindingsRequest{RepoID: "r", Limit: 101}, "limit must be <="},
		{"negative offset", DivergenceFindingsRequest{RepoID: "r", Offset: -1}, "offset must be >="},
		{"over offset", DivergenceFindingsRequest{RepoID: "r", Offset: 10001}, "offset must be <="},
	} {
		if err := tc.req.validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: validate() = %v, want error containing %q", tc.name, err, tc.want)
		}
	}
}

// TestCodeHandlerDivergenceFindingsServesDriftedKind pins the #6837 read
// leg: kind=drifted serves the reducer-admitted pair on the same
// members x tokens currency with reasons summing to the score, the writer
// finding id as fingerprint, and truth derived.
func TestCodeHandlerDivergenceFindingsServesDriftedKind(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{"drifted", "parallel_implementation.drifted"} {
		handler := &CodeHandler{Content: fakeDivergenceStore{}, Profile: ProfileLocalAuthoritative}
		mux := http.NewServeMux()
		handler.Mount(mux)
		req := httptest.NewRequest(
			http.MethodPost,
			"/api/v0/code/divergence/findings",
			bytes.NewBufferString(`{"repo_id":"repo-x","kind":"`+kind+`"}`),
		)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if got, want := w.Code, http.StatusOK; got != want {
			t.Fatalf("kind %q status = %d, want %d body=%s", kind, got, want, w.Body.String())
		}
		var envelope struct {
			Data struct {
				Findings []struct {
					FindingID   string `json:"finding_id"`
					Kind        string `json:"kind"`
					Fingerprint string `json:"fingerprint"`
					Score       int    `json:"score"`
					Reasons     []struct {
						Value    int    `json:"value"`
						Sentence string `json:"sentence"`
					} `json:"reasons"`
					Members []struct {
						EntityID string `json:"entity_id"`
					} `json:"members"`
				} `json:"findings"`
			} `json:"data"`
			Truth struct {
				Level string `json:"level"`
			} `json:"truth"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("kind %q decode envelope: %v body=%s", kind, err, w.Body.String())
		}
		if got, want := len(envelope.Data.Findings), 1; got != want {
			t.Fatalf("kind %q findings = %d, want %d body=%s", kind, got, want, w.Body.String())
		}
		finding := envelope.Data.Findings[0]
		if finding.Kind != "parallel_implementation.drifted" {
			t.Errorf("kind %q finding kind = %q, want drifted", kind, finding.Kind)
		}
		if finding.Fingerprint != "drift-fixture" {
			t.Errorf("kind %q fingerprint = %q, want the writer finding id", kind, finding.Fingerprint)
		}
		if want := 2 * 210; finding.Score != want {
			t.Errorf("kind %q score = %d, want %d", kind, finding.Score, want)
		}
		sum := 0
		joined := ""
		for _, reason := range finding.Reasons {
			sum += reason.Value
			joined += reason.Sentence + "\n"
		}
		if sum != finding.Score {
			t.Errorf("kind %q reasons sum = %d, want score = %d", kind, sum, finding.Score)
		}
		if !strings.Contains(joined, "0.87") {
			t.Errorf("kind %q reasons must carry the measured similarity, got:\n%s", kind, joined)
		}
		if got, want := len(finding.Members), 2; got != want {
			t.Errorf("kind %q members = %d, want %d", kind, got, want)
		}
		if envelope.Truth.Level != "derived" {
			t.Errorf("kind %q truth.level = %q, want derived", kind, envelope.Truth.Level)
		}
	}
}

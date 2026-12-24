// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
)

func TestInvestigationPacketAPIDriftPaginationWalksAllFindingsWithoutSkips(t *testing.T) {
	t.Parallel()

	makeRows := func(n int) []MultiCloudRuntimeDriftFindingRow {
		rows := make([]MultiCloudRuntimeDriftFindingRow, 0, n)
		for i := 0; i < n; i++ {
			rows = append(rows, MultiCloudRuntimeDriftFindingRow{
				FactID:           fmt.Sprintf("fact-%03d", i),
				ScopeID:          "aws-account-1",
				GenerationID:     "gen-1",
				SourceSystem:     "aws",
				Provider:         "aws",
				CloudResourceUID: fmt.Sprintf("aws:ec2:us-east-1:instance/i-%03d", i),
				FindingKind:      "unmanaged_cloud_resource",
				ManagementStatus: "unmanaged",
				Confidence:       1.0,
			})
		}
		return rows
	}

	cases := []struct {
		name      string
		total     int
		baseQuery string
	}{
		{
			name:      "default_limit_over_200_findings",
			total:     250,
			baseQuery: "scope_id=aws-account-1",
		},
		{
			name:      "explicit_limit_500_over_200_findings",
			total:     250,
			baseQuery: "scope_id=aws-account-1&limit=500",
		},
		{
			name:      "max_source_facts_below_requested_limit",
			total:     100,
			baseQuery: "scope_id=aws-account-1&limit=100&max_source_facts=40",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			handler := &CloudRuntimeDriftHandler{
				Store: pagedDriftPacketTestStore{rows: makeRows(tc.total)},
			}
			mux := http.NewServeMux()
			handler.Mount(mux)

			var (
				seenFacts     []string
				seenDecisions []string
				offset        int
				pages         int
			)
			for {
				pages++
				if pages > 20 {
					t.Fatalf("exceeded expected page budget at offset=%d", offset)
				}
				target := fmt.Sprintf("/api/v0/investigations/drift/packet?%s&offset=%d", tc.baseQuery, offset)
				req := httptest.NewRequest(http.MethodGet, target, nil)
				req.Header.Set("Accept", EnvelopeMIMEType)
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("status=%d, want 200; body=%s", rec.Code, rec.Body.String())
				}

				var env struct {
					Data struct {
						packet.InvestigationEvidencePacket
						Count      int            `json:"count"`
						Limit      int            `json:"limit"`
						Offset     int            `json:"offset"`
						Truncated  bool           `json:"truncated"`
						NextOffset *int           `json:"next_offset"`
						Pagination map[string]any `json:"pagination"`
					} `json:"data"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				if len(env.Data.SourceFacts) != env.Data.Count {
					t.Fatalf("len(source_facts)=%d != count=%d on page %d", len(env.Data.SourceFacts), env.Data.Count, pages)
				}
				if len(env.Data.ReducerDecisions) != env.Data.Count {
					t.Fatalf("len(reducer_decisions)=%d != count=%d on page %d", len(env.Data.ReducerDecisions), env.Data.Count, pages)
				}
				for _, sf := range env.Data.SourceFacts {
					seenFacts = append(seenFacts, sf.FactID)
				}
				for _, rd := range env.Data.ReducerDecisions {
					seenDecisions = append(seenDecisions, rd.Subject)
				}
				if !env.Data.Truncated {
					if env.Data.NextOffset != nil {
						t.Fatalf("terminal page should omit next_offset, got %d", *env.Data.NextOffset)
					}
					if env.Data.Pagination["next_args"] != nil {
						t.Fatalf("terminal page should omit pagination.next_args, got %#v", env.Data.Pagination["next_args"])
					}
					break
				}
				if env.Data.NextOffset == nil {
					t.Fatalf("truncated page %d missing next_offset", pages)
				}
				nextArgs, ok := env.Data.Pagination["next_args"].(map[string]any)
				if !ok || int(nextArgs["offset"].(float64)) != *env.Data.NextOffset {
					t.Fatalf("pagination.next_args=%#v, want offset=%d", env.Data.Pagination["next_args"], *env.Data.NextOffset)
				}
				offset = *env.Data.NextOffset
			}

			if len(seenFacts) != tc.total {
				t.Fatalf("collected %d source_facts across %d pages, want %d", len(seenFacts), pages, tc.total)
			}
			for i := 0; i < tc.total; i++ {
				wantFact := fmt.Sprintf("fact-%03d", i)
				if seenFacts[i] != wantFact {
					t.Fatalf("source_fact[%d] = %q, want %q", i, seenFacts[i], wantFact)
				}
				wantSubject := fmt.Sprintf("aws:ec2:us-east-1:instance/i-%03d", i)
				if seenDecisions[i] != wantSubject {
					t.Fatalf("reducer_decision[%d] = %q, want %q", i, seenDecisions[i], wantSubject)
				}
			}
		})
	}
}

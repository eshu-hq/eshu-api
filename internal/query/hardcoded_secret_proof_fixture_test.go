// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/query/codequery"
)

// secretProofRequest names one argument set the differential runs through the
// legacy corpus scan and the side-table reader.
type secretProofRequest struct {
	name string
	req  codequery.HardcodedSecretInvestigationRequest
}

// secretProofRequests returns the 16 argument sets from the arbiter ruling plus
// the 8 unscoped limit-only sweep sets #7125 measured on QA.
func secretProofRequests() []secretProofRequest {
	req := func(mut func(*codequery.HardcodedSecretInvestigationRequest)) codequery.HardcodedSecretInvestigationRequest {
		r := codequery.HardcodedSecretInvestigationRequest{Limit: 26}
		if mut != nil {
			mut(&r)
		}
		return r
	}
	sets := []secretProofRequest{
		{"default", req(nil)},
		{"limit 11", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.Limit = 11 })},
		{"limit 201", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.Limit = 201 })},
		{"offset 50", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.Offset = 50 })},
		{"offset 100 limit 201", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.Offset = 100; r.Limit = 201 })},
		{"offset past the end", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.Offset = 10000; r.Limit = 201 })},
		{"single kind", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.FindingKinds = []string{"aws_access_key"} })},
		{"two kinds", req(func(r *codequery.HardcodedSecretInvestigationRequest) {
			r.FindingKinds = []string{"api_token", "password_literal"}
		})},
		{"include suppressed", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.IncludeSuppressed = true })},
		{"repo filter", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.RepoID = "repo-1" })},
		{"repo filter with padding", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.RepoID = "  repo-2 " })},
		{"language filter", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.Language = "python" })},
		{"absent language", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.Language = "cobol" })},
		{"grant array", req(func(r *codequery.HardcodedSecretInvestigationRequest) {
			r.AllowedRepositoryIDs = []string{"repo-0", "repo-3"}
		})},
		{"repo wins over grant", req(func(r *codequery.HardcodedSecretInvestigationRequest) {
			r.RepoID = "repo-1"
			r.AllowedRepositoryIDs = []string{"repo-0"}
		})},
		{"repo kind include suppressed", req(func(r *codequery.HardcodedSecretInvestigationRequest) {
			r.RepoID = "repo-2"
			r.FindingKinds = []string{"secret_literal"}
			r.IncludeSuppressed = true
		})},
		{"limit 5000", req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.Limit = 5000 })},
		{"limit 5000 include suppressed", req(func(r *codequery.HardcodedSecretInvestigationRequest) {
			r.Limit = 5000
			r.IncludeSuppressed = true
		})},
		{"rare kinds include suppressed", req(func(r *codequery.HardcodedSecretInvestigationRequest) {
			r.FindingKinds = []string{"slack_token", "private_key"}
			r.Limit = 5000
			r.IncludeSuppressed = true
		})},
		{"language and repo and kind", req(func(r *codequery.HardcodedSecretInvestigationRequest) {
			r.RepoID = "repo-0"
			r.Language = " go "
			r.FindingKinds = []string{"api_token"}
			r.Limit = 5000
		})},
	}
	for _, limit := range []int{10, 25, 50, 100, 200, 500, 1000, 2000} {
		limit := limit
		sets = append(sets, secretProofRequest{
			name: fmt.Sprintf("sweep limit %d", limit),
			req:  req(func(r *codequery.HardcodedSecretInvestigationRequest) { r.Limit = limit }),
		})
	}
	return sets
}

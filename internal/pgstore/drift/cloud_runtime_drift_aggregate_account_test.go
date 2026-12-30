// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package drift

import (
	"context"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// Cross-endpoint consistency for eshu-hq/eshu#13595 item 1: the
// provider-neutral cloud readback must aggregate AWS findings with the same
// account fan-out the AWS-only surface uses. Both builders must constrain
// fact.scope_id with an identical aws:<account>:% LIKE prefix scan.

func TestCloudAggregateAccountFilterMatchesAWSBuilder(t *testing.T) {
	t.Parallel()

	aggregateQuery, aggregateArgs := buildCloudRuntimeDriftAggregateQuery(false, CloudRuntimeDriftAggregateFilter{
		AccountID: "123456789012",
		Provider:  "aws",
		Limit:     100,
	})
	awsQuery, awsArgs := buildAWSCloudRuntimeDriftFindingQuery(false, AWSCloudRuntimeDriftFindingFilter{
		AccountID: "123456789012",
		Limit:     100,
	})
	if !strings.Contains(aggregateQuery, "fact.scope_id LIKE") {
		t.Errorf("aggregate query missing account LIKE fan-out, got:\n%s", aggregateQuery)
	}
	if !strings.Contains(awsQuery, "fact.scope_id LIKE") {
		t.Errorf("AWS query missing account LIKE fan-out, got:\n%s", awsQuery)
	}
	wantPrefix := "aws:123456789012:%"
	if !containsStringArg(aggregateArgs, wantPrefix) {
		t.Errorf("aggregate query args %#v missing prefix %q", aggregateArgs, wantPrefix)
	}
	if !containsStringArg(awsArgs, wantPrefix) {
		t.Errorf("AWS query args %#v missing prefix %q", awsArgs, wantPrefix)
	}
}

func TestCloudAggregateScopeFilterStaysExact(t *testing.T) {
	t.Parallel()

	query, args := buildCloudRuntimeDriftAggregateQuery(false, CloudRuntimeDriftAggregateFilter{
		ScopeID: "aws:123456789012:us-east-1",
		Limit:   100,
	})
	if !strings.Contains(query, "fact.scope_id = ") {
		t.Errorf("aggregate query should exact-match an explicit scope, got:\n%s", query)
	}
	if strings.Contains(query, "LIKE") {
		t.Errorf("aggregate query should not LIKE-match an explicit scope, got:\n%s", query)
	}
	if !containsStringArg(args, "aws:123456789012:us-east-1") {
		t.Errorf("aggregate query args %#v missing exact scope", args)
	}
}

func containsStringArg(args []any, want string) bool {
	for _, arg := range args {
		if s, ok := arg.(string); ok && s == want {
			return true
		}
	}
	return false
}

type noopDriftQueryer struct{}

func (noopDriftQueryer) QueryContext(context.Context, string, ...any) (db.Rows, error) {
	panic("unexpected database query on invalid account_id")
}

func TestCloudAggregateRejectsNon12DigitAccountID(t *testing.T) {
	t.Parallel()

	store := NewMultiCloudRuntimeDriftFindingReader(noopDriftQueryer{})
	bad := CloudRuntimeDriftAggregateFilter{AccountID: "123456%", Provider: "aws"}
	if _, err := store.ListActiveFindingsAcrossProviders(context.Background(), bad); err == nil || !strings.Contains(err.Error(), "12-digit") {
		t.Fatalf("ListActiveFindingsAcrossProviders(bad) = %v, want 12-digit validation error", err)
	}
	if _, err := store.CountActiveFindingsAcrossProviders(context.Background(), bad); err == nil || !strings.Contains(err.Error(), "12-digit") {
		t.Fatalf("CountActiveFindingsAcrossProviders(bad) = %v, want 12-digit validation error", err)
	}
}

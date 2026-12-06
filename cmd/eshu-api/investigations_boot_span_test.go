// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// TestInvestigationsBootGraphSpanNamesAndCallerDeadline pins the graph
// QueryRunner derivations for #242 and #243: each dual-store wirer must
// emit its documented Neo4j store span name and preserve core's raw
// caller-deadline policy (WithCoreCallerDeadline).
func TestInvestigationsBootGraphSpanNamesAndCallerDeadline(t *testing.T) {
	t.Parallel()

	vars := investigationsReadyEnv(map[string]string{
		contentQueryProfileEnv: "production",
	})
	get := bootEnv(vars)

	capture := func(got *coreserve.CoreServeDeps) investigationsMuxBuilder {
		return func(deps coreserve.CoreServeDeps) (http.Handler, error) {
			*got = deps
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }), nil
		}
	}

	b, srv, _, _ := wireTestInvestigationsBoot(t, get)
	graph, _ := findingsFakeGraphRuntime(b, get, &fakeGraphFactory{})
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: get, APIKey: "secret-key", Graph: graph}

	var d242, d243 coreserve.CoreServeDeps
	if h, m, err := wireInvestigationsServicesWith(deps, capture(&d242)); err != nil || len(m) != 0 || h == nil {
		t.Fatalf("#242 = (%v, %v, %v)", h, m, err)
	}
	if h, m, err := wireInvestigationsSupplyChainImpactWith(deps, capture(&d243)); err != nil || len(m) != 0 || h == nil {
		t.Fatalf("#243 = (%v, %v, %v)", h, m, err)
	}

	cases := []struct {
		label    string
		runner   coreserve.GraphQuery
		wantSpan string
	}{
		{"#242", d242.Graph, "investigations services graph read"},
		{"#243", d243.Graph, "investigations supply-chain graph read"},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			if tc.runner == nil {
				t.Fatalf("%s: nil Graph runner", tc.label)
			}

			var spans storespans.RecordingStoreSpans
			ctx := storespans.WithStoreSpanRecorder(context.Background(), &spans)
			if _, err := tc.runner.Run(ctx, "MATCH (n) RETURN n", nil); err != nil {
				t.Fatalf("%s: Run = %v", tc.label, err)
			}
			gotSpans := spans.Snapshot()
			if len(gotSpans) != 1 || gotSpans[0].Name != tc.wantSpan || gotSpans[0].System != storespans.StoreSystemNeo4j || gotSpans[0].Operation != storespans.StoreOpRead {
				t.Fatalf("%s: spans = %+v, want single %q neo4j read span", tc.label, gotSpans, tc.wantSpan)
			}

			expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			defer cancel()
			_, err := tc.runner.Run(expiredCtx, "MATCH (n) RETURN n", nil)
			var coreErr *graphread.CoreGraphError
			if !errors.Is(err, context.DeadlineExceeded) || errors.As(err, &coreErr) {
				t.Fatalf("%s: expired caller deadline = %v (%T), want raw context.DeadlineExceeded (WithCoreCallerDeadline)", tc.label, err, err)
			}
		})
	}
}

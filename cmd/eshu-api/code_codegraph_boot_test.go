// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
)

func TestApplyCodeGraphHostedComputeBootPaths(t *testing.T) {
	t.Parallel()

	onEnv := bootEnv(map[string]string{codeStoresGraphURIEnv: "bolt://127.0.0.1:1"})
	offEnv := bootEnv(map[string]string{})
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))

	for _, tc := range []struct {
		name  string
		path  string
		apply func(*api.Server, func(string) string, codeStoresSource, *slog.Logger) error
	}{
		{"detect_changes", "/api/v0/code/detect-changes/", applyCodeDetectChangesCompute},
		{"repo_map", "/api/v0/code/repo-map/", applyCodeRepoMapCompute},
	} {
		tc := tc
		t.Run(tc.name+"/env off skips source", func(t *testing.T) {
			t.Parallel()
			srv := api.NewServer("key")
			src := &callChainCountingSource{}
			if err := tc.apply(srv, offEnv, src.source, discard); err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if src.calls.Load() != 0 {
				t.Fatalf("source calls = %d, want 0 when env is off", src.calls.Load())
			}
		})

		t.Run(tc.name+"/source error fails boot", func(t *testing.T) {
			t.Parallel()
			boom := errors.New("stores boom")
			src := &callChainCountingSource{err: boom}
			if err := tc.apply(api.NewServer("key"), onEnv, src.source, nil); !errors.Is(err, boom) {
				t.Fatalf("err = %v, want boom", err)
			}
		})

		t.Run(tc.name+"/missing pieces, nil stores, and nil reader log unconfigured", func(t *testing.T) {
			t.Parallel()
			for _, src := range []codeStoresSource{
				(&callChainCountingSource{missing: []string{"neo4j"}}).source,
				(&callChainCountingSource{}).source,
				(&callChainCountingSource{handler: http.NewServeMux(), stores: &codeStores{}}).source,
			} {
				var logs bytes.Buffer
				if err := tc.apply(api.NewServer("key"), onEnv, src, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				if !strings.Contains(logs.String(), "unconfigured") {
					t.Fatalf("expected unconfigured log, got %q", logs.String())
				}
			}
		})

		t.Run(tc.name+"/wired stores logs wired", func(t *testing.T) {
			t.Parallel()
			graph, err := localquery.OpenCodeGraph(context.Background(), bootEnv(map[string]string{
				"ESHU_NEO4J_URI":      "bolt://127.0.0.1:1",
				"ESHU_NEO4J_USERNAME": "reader",
				"ESHU_NEO4J_PASSWORD": "pw",
			}), slog.New(slog.DiscardHandler), nil)
			if err != nil {
				t.Fatalf("OpenCodeGraph: %v", err)
			}
			t.Cleanup(func() { _ = graph.Close(context.Background()) })

			var logs bytes.Buffer
			srv := api.NewServer("key")
			src := &callChainCountingSource{handler: http.NewServeMux(), stores: &codeStores{graph: graph}}
			if err := tc.apply(srv, onEnv, src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if !strings.Contains(logs.String(), "lane wired") {
				t.Fatalf("expected wired log, got %q", logs.String())
			}
			rec := bootServeCallChain(srv, tc.path, `{"repo_id":"repository:r1"}`)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("slash twin = %d %q, want library 404", rec.Code, rec.Body.String())
			}
		})
	}

	t.Run("mount error reported as missing", func(t *testing.T) {
		t.Parallel()
		graph, err := localquery.OpenCodeGraph(context.Background(), bootEnv(map[string]string{
			"ESHU_NEO4J_URI":      "bolt://127.0.0.1:1",
			"ESHU_NEO4J_USERNAME": "reader",
			"ESHU_NEO4J_PASSWORD": "pw",
		}), slog.New(slog.DiscardHandler), nil)
		if err != nil {
			t.Fatalf("OpenCodeGraph: %v", err)
		}
		t.Cleanup(func() { _ = graph.Close(context.Background()) })
		src := &callChainCountingSource{handler: http.NewServeMux(), stores: &codeStores{graph: graph}}
		bootLog := slog.New(slog.NewJSONHandler(io.Discard, nil))
		var seenLogger *slog.Logger
		h, missing, err := codeGraphRouteStoresHandler(src.source, "test", bootLog, func(_ *http.ServeMux, deps codequery.CodeGraphDeps) error {
			seenLogger = deps.Logger
			return errors.New("refused")
		})
		if err != nil || h != nil || len(missing) == 0 {
			t.Fatalf("got h=%v missing=%v err=%v, want nil/non-empty/nil", h, missing, err)
		}
		if seenLogger != bootLog {
			t.Fatalf("codeGraphRouteStoresHandler did not forward boot logger into CodeGraphDeps.Logger")
		}
	})
}

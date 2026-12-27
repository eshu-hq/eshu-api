// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/wirecontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

func TestRepoMapHappyPathAndStrictByteBudgetTrimming(t *testing.T) {
	t.Parallel()

	symbolRows := make([]map[string]any, 0, 80)
	importRows := make([]map[string]any, 0, 40)
	for i := 0; i < 80; i++ {
		mod := fmt.Sprintf("internal/pkg%02d", i%25)
		path := fmt.Sprintf("%s/file_%02d.go", mod, i)
		symbolRows = append(symbolRows, map[string]any{
			"uid":            fmt.Sprintf("uid-%03d", i),
			"name":           fmt.Sprintf("HandlerFunctionWithDescriptiveName%03d", i),
			"qualified_name": fmt.Sprintf("%s.HandlerFunctionWithDescriptiveName%03d", mod, i),
			"labels":         []any{"Function"},
			"path":           path,
			"start_line":     int64(i + 1),
			"language":       "go",
			"extractor":      "scip",
			"module_path":    mod,
			"in_degree":      int64(100 - i),
			"out_degree":     int64(i % 7),
		})
		if i < 40 {
			importRows = append(importRows, map[string]any{
				"source_path":   path,
				"target_module": fmt.Sprintf("internal/pkg%02d", (i+1)%25),
			})
		}
	}

	graph := &stubGraphQuery{
		runSingleFn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
			return map[string]any{
				"file_count": int64(80),
				"languages":  []any{"go", "sql"},
			}, nil
		},
		runFn: func(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
			if strings.Contains(cypher, "-[rel:IMPORTS]->") {
				return importRows, nil
			}
			return symbolRows, nil
		},
	}

	t.Run("trims deterministically to <= 6000 bytes with partial truth and omissions", func(t *testing.T) {
		t.Parallel()
		res, err := RepoMap(context.Background(), Dependencies{
			Graph:   graph,
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.RepoMapRequest{
			RepoID:      "repository:r1",
			MaxHubs:     60,
			MaxClusters: 25,
			MaxBytes:    2000,
		})
		if err != nil {
			t.Fatalf("RepoMap() error = %v", err)
		}
		if err := sdkcg.ValidateRepoMapData(res.Data); err != nil {
			t.Fatalf("ValidateRepoMapData() failed: %v", err)
		}
		wireTruth := toWireTruth(res.Truth)
		if err := sdkcg.ValidateRepoMapTruth(wireTruth, sdkcg.StoreNeo4j); err != nil {
			t.Fatalf("ValidateRepoMapTruth() failed: %v", err)
		}

		raw, err := json.Marshal(wirecontract.ResponseEnvelope{Data: res.Data, Truth: wireTruth})
		if err != nil {
			t.Fatalf("marshal envelope: %v", err)
		}
		if len(raw) > 2000 {
			t.Fatalf("marshaled envelope length = %d, want <= 2000", len(raw))
		}
		if res.Data.ByteSize != len(raw) {
			t.Fatalf("data.byte_size = %d, want exact marshaled envelope length %d", res.Data.ByteSize, len(raw))
		}
		if res.Data.EstimatedTokens != res.Data.ByteSize/4 {
			t.Fatalf("estimated_tokens = %d, want %d", res.Data.EstimatedTokens, res.Data.ByteSize/4)
		}
		if res.Data.TokenEstimateMethod != sdkcg.TokenEstimateMethodBytesDiv4 {
			t.Fatalf("token_estimate_method = %q, want bytes_div_4", res.Data.TokenEstimateMethod)
		}
		if !res.Truth.Truncated || res.Truth.Level != querycontract.TruthLevelPartial {
			t.Fatalf("truth = %+v, want truncated=true level=partial", res.Truth)
		}
		if len(res.Truth.Omissions) == 0 {
			t.Fatal("truth.omissions empty, want response_byte_budget omissions")
		}
		for _, o := range res.Truth.Omissions {
			if o.Detail != "response_byte_budget" {
				t.Fatalf("omission.detail = %q, want response_byte_budget", o.Detail)
			}
		}
		if !res.Trimmed {
			t.Fatal("res.Trimmed = false, want true")
		}
	})

	t.Run("minimum 512 byte budget still stays strictly <= 512 bytes", func(t *testing.T) {
		t.Parallel()
		res, err := RepoMap(context.Background(), Dependencies{
			Graph:   graph,
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.RepoMapRequest{
			RepoID:   "repository:r1",
			MaxBytes: sdkcg.MinRepoMapMaxBytes,
		})
		if err != nil {
			t.Fatalf("RepoMap(512) error = %v", err)
		}
		wireTruth := toWireTruth(res.Truth)
		raw, err := json.Marshal(wirecontract.ResponseEnvelope{Data: res.Data, Truth: wireTruth})
		if err != nil {
			t.Fatalf("marshal envelope: %v", err)
		}
		if len(raw) > sdkcg.MinRepoMapMaxBytes {
			t.Fatalf("marshaled envelope length = %d, want <= %d: %s", len(raw), sdkcg.MinRepoMapMaxBytes, string(raw))
		}
		if err := sdkcg.ValidateRepoMapData(res.Data); err != nil {
			t.Fatalf("ValidateRepoMapData() failed: %v", err)
		}
		if err := sdkcg.ValidateRepoMapTruth(wireTruth, sdkcg.StoreNeo4j); err != nil {
			t.Fatalf("ValidateRepoMapTruth() failed: %v", err)
		}
	})
}

func TestRepoMapFailClosedAuthorizationAndValidation(t *testing.T) {
	t.Parallel()

	t.Run("nil graph returns ErrGraphUnavailable", func(t *testing.T) {
		t.Parallel()
		_, err := RepoMap(context.Background(), Dependencies{
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.RepoMapRequest{RepoID: "repository:r1"})
		if !errors.Is(err, ErrGraphUnavailable) {
			t.Fatalf("err = %v, want ErrGraphUnavailable", err)
		}
	})

	t.Run("empty grant returns empty valid repo map without touching graph", func(t *testing.T) {
		t.Parallel()
		graph := &stubGraphQuery{}
		res, err := RepoMap(context.Background(), Dependencies{
			Graph:   graph,
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{},
		}, sdkcg.RepoMapRequest{RepoID: "repository:r1"})
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if graph.calls.Load() != 0 || !res.AuthzDenied {
			t.Fatalf("calls=%d authzDenied=%v, want 0/true", graph.calls.Load(), res.AuthzDenied)
		}
		if err := sdkcg.ValidateRepoMapData(res.Data); err != nil {
			t.Fatalf("ValidateRepoMapData() failed: %v", err)
		}
	})

	t.Run("max_bytes > 6000 rejected", func(t *testing.T) {
		t.Parallel()
		_, err := RepoMap(context.Background(), Dependencies{
			Graph:   &stubGraphQuery{},
			Profile: querycontract.ProfileProduction,
			Access:  querycontract.RepositoryAccessFilter{AllScopes: true},
		}, sdkcg.RepoMapRequest{RepoID: "repository:r1", MaxBytes: 6001})
		if !errors.Is(err, sdkcg.ErrInvalidArgument) {
			t.Fatalf("err = %v, want ErrInvalidArgument", err)
		}
	})
}

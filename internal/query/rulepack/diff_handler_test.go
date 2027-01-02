// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	queryauth "github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/rulepack"
)

func TestHandlerDiffRulePack(t *testing.T) {
	t.Parallel()

	row := sampleRow("ec2_uses_profile")
	candidateYAML := strings.Replace(testEC2PackYAML, "version: 1.0.0", "version: 1.1.0", 1)
	candidateYAML = strings.Replace(candidateYAML, "confidence: 0.95", "confidence: 0.98", 1)

	t.Run("candidate vs baseline computes added/removed/changed outputs", func(t *testing.T) {
		st := &stubStore{
			byName: map[string]rulepack.RegistryRow{"ec2_uses_profile": row},
			facts:  sampleEC2Facts(),
		}
		mux := http.NewServeMux()
		(&rulepack.Handler{Store: st}).Mount(mux)

		body, _ := json.Marshal(rulepack.DiffRequest{
			PackYAML:     candidateYAML,
			BaselineYAML: testEC2PackYAML,
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v0/rule-packs/diff", bytes.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		var resp rulepack.DiffResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode diff: %v", err)
		}
		if !resp.ReadOnly || resp.Mode != "remote" || resp.BaselineSource != "request_yaml" {
			t.Fatalf("unexpected diff metadata: %+v", resp)
		}
		if resp.Facts != 4 || resp.Candidate.Version != "1.1.0" || resp.Baseline == nil || resp.Baseline.Version != "1.0.0" {
			t.Fatalf("unexpected summaries: cand=%+v base=%+v facts=%d", resp.Candidate, resp.Baseline, resp.Facts)
		}
		if resp.Summary.ChangedDecisions != 2 || resp.Summary.UnchangedIntents == 0 {
			t.Fatalf("expected 2 changed decisions (confidence 0.95->0.98) and unchanged edge intents, got %+v", resp.Summary)
		}
		if resp.ActiveRegistryPack == nil || resp.ActiveRegistryPack.Name != "ec2_uses_profile" {
			t.Fatalf("expected active registry pack summary, got %+v", resp.ActiveRegistryPack)
		}
	})

	t.Run("scoped token isolates diff facts to granted scopes", func(t *testing.T) {
		st := &stubStore{facts: sampleEC2Facts()}
		mux := http.NewServeMux()
		(&rulepack.Handler{Store: st}).Mount(mux)

		body, _ := json.Marshal(rulepack.DiffRequest{PackYAML: testEC2PackYAML})
		req := httptest.NewRequest(http.MethodPost, "/api/v0/rule-packs/diff", bytes.NewReader(body))
		ctx := queryauth.ContextWithAuthContext(req.Context(), queryauth.AuthContext{
			Mode:            queryauth.AuthModeScoped,
			AllowedScopeIDs: []string{"scope-a"},
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req.WithContext(ctx))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		var resp rulepack.DiffResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode diff: %v", err)
		}
		if resp.Facts != 2 || resp.Summary.AddedDecisions != 1 {
			t.Fatalf("expected scoped diff to see only scope-a (2 facts, 1 decision), got facts=%d summary=%+v", resp.Facts, resp.Summary)
		}
	})

	t.Run("invalid YAML and bad inputs return 400", func(t *testing.T) {
		mux := http.NewServeMux()
		(&rulepack.Handler{Store: &stubStore{}}).Mount(mux)

		badBodies := []string{
			`{}`,
			`{"pack_yaml":"api_version: wrong\n"}`,
			`{"pack_yaml":` + mustJSON(t, testEC2PackYAML) + `,"pack_name":"wrong_name"}`,
			`{"pack_yaml":` + mustJSON(t, testEC2PackYAML) + `,"pack_digest":"sha256:0000"}`,
			`{"pack_yaml":` + mustJSON(t, testEC2PackYAML) + `,"baseline_yaml":"not: valid"}`,
			`{"pack_yaml":` + mustJSON(t, testEC2PackYAML) + `,"max_facts":999999}`,
			`{"pack_yaml":` + mustJSON(t, testEC2PackYAML) + `,"unknown_field":1}`,
		}
		for _, raw := range badBodies {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v0/rule-packs/diff", strings.NewReader(raw)))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("body %q status = %d, want 400", raw, rec.Code)
			}
		}
	})

	t.Run("logs warn when active registry pack lookup fails during diff", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
		st := &stubStore{
			getErr: errors.New("registry temporarily unreachable"),
			facts:  sampleEC2Facts(),
		}
		mux := http.NewServeMux()
		(&rulepack.Handler{Store: st, Logger: logger}).Mount(mux)
		body, _ := json.Marshal(rulepack.DiffRequest{PackYAML: testEC2PackYAML})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v0/rule-packs/diff", bytes.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(logBuf.String(), "registry temporarily unreachable") {
			t.Fatalf("expected warn log for GetRulePack error, got %q", logBuf.String())
		}
	})

	t.Run("unconfigured store returns 503", func(t *testing.T) {
		mux := http.NewServeMux()
		(&rulepack.Handler{}).Mount(mux)
		body, _ := json.Marshal(rulepack.DiffRequest{PackYAML: testEC2PackYAML})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v0/rule-packs/diff", bytes.NewReader(body)))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
	})
}

func mustJSON(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

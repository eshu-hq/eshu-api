// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	queryauth "github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/rulepack"
	sdkrulepack "github.com/eshu-hq/eshu-sdk/rulepack"
	"github.com/eshu-hq/eshu-sdk/rulepack/evaluator"
)

func init() {
	querycontract.RegisterCapabilities(
		querycontract.CapabilityRegistration{Capability: rulepack.ListCapability, Support: rulepack.Support()},
		querycontract.CapabilityRegistration{Capability: rulepack.DetailCapability, Support: rulepack.Support()},
		querycontract.CapabilityRegistration{Capability: rulepack.DiffCapability, Support: rulepack.Support()},
	)
}

const testEC2PackYAML = `api_version: correlation-pack/v1
metadata:
  name: ec2_uses_profile
  version: 1.0.0
  domain: aws_resource_relationship
  description: Joins an EC2 instance to the IAM instance profile it launches with.
  owner: eshu-core
tie_policy: abstain_ambiguous
truth_ceiling: derived
limits:
  max_rules: 16
  max_matches: 4
  max_for_each: 16
  max_intents: 1000
  max_expression_depth: 6
  max_input_facts: 10000
inputs:
  - name: instances
    fact_kind: aws_ec2_instance
  - name: profiles
    fact_kind: aws_iam_instance_profile
indexes:
  - name: profiles_by_arn
    rule: extract-profile-arn
    conflict_policy: mark_ambiguous
rules:
  - name: extract-instance-profile-arn
    kind: extract_key
    input: instances
    key:
      ref: fact.attributes.iam_instance_profile_arn
      normalize: [{op: trim}]
  - name: extract-profile-arn
    kind: extract_key
    input: profiles
    key:
      ref: fact.attributes.arn
      normalize: [{op: trim}]
  - name: match-instance-to-profile
    kind: match
    left: extract-instance-profile-arn
    index: profiles_by_arn
    max_matches: 2
  - name: admit-ec2-uses-profile
    kind: admit
    match: match-instance-to-profile
    when:
      op: equals
      left: {ref: key}
      right: {ref: right.attributes.arn, normalize: [{op: trim}]}
    confidence: 0.95
    min_confidence: 0.9
  - name: derive-ec2-uses-profile
    kind: derive
    from: admit-ec2-uses-profile
    emit: [uses-profile-edge]
  - name: explain-ec2-uses-profile
    kind: explain
    for: admit-ec2-uses-profile
    message: instance launched with the instance profile whose ARN it names
    fields:
      profile_arn: {ref: key}
outputs:
  - name: uses-profile-edge
    kind: edge
    label: USES_PROFILE
    from: {ref: left.attributes.arn}
    to: {ref: right.attributes.arn}
    properties:
      source_fact: {ref: left.id}
    truth_level: derived
retraction:
  key:
    stable_id:
      namespace: ec2_uses_profile
      parts: [{ref: left.id}]
`

type stubStore struct {
	listRows           []rulepack.RegistryRow
	listTotal          int
	listErr            error
	lastFilter         rulepack.ListFilter
	byName             map[string]rulepack.RegistryRow
	getErr             error
	decisionCounts     map[string]int
	decisionErr        error
	facts              []evaluator.Fact
	factsTruncated     bool
	factsErr           error
	lastSnapshotReq    rulepack.FactSnapshotRequest
	loadCalls          int
	lastDecisionAccess querycontract.RepositoryAccessFilter
}

func (s *stubStore) ListRulePacks(_ context.Context, filter rulepack.ListFilter) ([]rulepack.RegistryRow, int, error) {
	s.lastFilter = filter
	if s.listErr != nil {
		return nil, 0, s.listErr
	}
	return s.listRows, s.listTotal, nil
}

func (s *stubStore) GetRulePack(_ context.Context, name string) (rulepack.RegistryRow, bool, error) {
	if s.getErr != nil {
		return rulepack.RegistryRow{}, false, s.getErr
	}
	row, ok := s.byName[name]
	return row, ok, nil
}

func (s *stubStore) DecisionCountsByDomain(_ context.Context, _ string, access querycontract.RepositoryAccessFilter) (map[string]int, error) {
	s.lastDecisionAccess = access
	if s.decisionErr != nil {
		return nil, s.decisionErr
	}
	return s.decisionCounts, nil
}

func (s *stubStore) LoadInputFactsReadOnly(_ context.Context, req rulepack.FactSnapshotRequest) ([]evaluator.Fact, bool, error) {
	s.loadCalls++
	s.lastSnapshotReq = req
	if s.factsErr != nil {
		return nil, false, s.factsErr
	}
	if req.Access.Empty() {
		return []evaluator.Fact{}, false, nil
	}
	if req.Access.Scoped() {
		filtered := make([]evaluator.Fact, 0, len(s.facts))
		for _, f := range s.facts {
			if req.Access.AllowsDirectScopeID(f.ScopeID) || req.Access.AllowsRepositoryID(f.ScopeID) {
				filtered = append(filtered, f)
			}
		}
		return filtered, s.factsTruncated, nil
	}
	return s.facts, s.factsTruncated, nil
}

func sampleRow(name string) rulepack.RegistryRow {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	return rulepack.RegistryRow{
		Name:             name,
		Domain:           "aws_resource_relationship",
		Source:           "embedded",
		Version:          "1.0.0",
		PackDigest:       "sha256:abc123",
		EvidenceSource:   "reducer/rule-pack/" + name,
		WorkerLane:       "cloud_inventory",
		ProvenancePrefix: "rp_",
		GrantedOutputs:   []byte(`{"edges":["USES_PROFILE"],"retract_nodes":true}`),
		PackMetadata:     []byte(`{"description":"Joins EC2 to IAM profile","readiness_phase":"cloud_inventory","inputs":[{"name":"instances","fact_kind":"aws_ec2_instance"}],"rules":[{"name":"extract","kind":"extract_key"},{"name":"admit","kind":"admit"}]}`),
		Status:           "active",
		RegisteredAt:     &now,
		UpdatedAt:        &now,
	}
}

func sampleEC2Facts() []evaluator.Fact {
	return []evaluator.Fact{
		{
			ID:      "inst-1",
			Kind:    "aws_ec2_instance",
			ScopeID: "scope-a",
			Attributes: map[string]any{
				"arn":                      "arn:aws:ec2:us-east-1:123456789012:instance/i-111",
				"iam_instance_profile_arn": "arn:aws:iam::123456789012:instance-profile/app",
			},
			TruthLevel: sdkrulepack.CoreTruthCeiling,
		},
		{
			ID:      "prof-1",
			Kind:    "aws_iam_instance_profile",
			ScopeID: "scope-a",
			Attributes: map[string]any{
				"arn": "arn:aws:iam::123456789012:instance-profile/app",
			},
			TruthLevel: sdkrulepack.CoreTruthCeiling,
		},
		{
			ID:      "inst-2",
			Kind:    "aws_ec2_instance",
			ScopeID: "scope-b",
			Attributes: map[string]any{
				"arn":                      "arn:aws:ec2:us-east-1:123456789012:instance/i-222",
				"iam_instance_profile_arn": "arn:aws:iam::123456789012:instance-profile/other",
			},
			TruthLevel: sdkrulepack.CoreTruthCeiling,
		},
		{
			ID:      "prof-2",
			Kind:    "aws_iam_instance_profile",
			ScopeID: "scope-b",
			Attributes: map[string]any{
				"arn": "arn:aws:iam::123456789012:instance-profile/other",
			},
			TruthLevel: sdkrulepack.CoreTruthCeiling,
		},
	}
}

func TestHandlerListRulePacks(t *testing.T) {
	t.Parallel()

	t.Run("unconfigured returns 503", func(t *testing.T) {
		mux := http.NewServeMux()
		(&rulepack.Handler{}).Mount(mux)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
	})

	t.Run("filters normalize bundled and decommissioned and paginate", func(t *testing.T) {
		st := &stubStore{
			listRows:  []rulepack.RegistryRow{sampleRow("ec2_uses_profile")},
			listTotal: 3,
		}
		mux := http.NewServeMux()
		(&rulepack.Handler{Store: st}).Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs?source=bundled&domain=aws_resource_relationship&status=decommissioned&limit=1&offset=1", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		if st.lastFilter.Source != "embedded" || st.lastFilter.Status != "retired" || st.lastFilter.Limit != 1 || st.lastFilter.Offset != 1 {
			t.Fatalf("unexpected filter forwarded: %+v", st.lastFilter)
		}
		var resp rulepack.RulePackListResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp.Count != 1 || resp.TotalCount != 3 || !resp.Truncated || resp.NextOffset == nil || *resp.NextOffset != 2 {
			t.Fatalf("unexpected pagination response: %+v", resp)
		}
		if len(resp.RulePacks) != 1 || resp.RulePacks[0].Name != "ec2_uses_profile" {
			t.Fatalf("unexpected rule packs: %+v", resp.RulePacks)
		}
	})

	t.Run("invalid query params return 400", func(t *testing.T) {
		mux := http.NewServeMux()
		(&rulepack.Handler{Store: &stubStore{}}).Mount(mux)
		for _, q := range []string{"limit=0", "limit=501", "offset=-1", "source=bogus", "status=bogus"} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs?"+q, nil))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("query %q status = %d, want 400", q, rec.Code)
			}
		}
	})

	t.Run("store error returns 503 with Retry-After", func(t *testing.T) {
		mux := http.NewServeMux()
		(&rulepack.Handler{Store: &stubStore{listErr: errors.New("db down")}, Logger: slog.New(slog.DiscardHandler)}).Mount(mux)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs", nil))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
			t.Fatalf("status=%d retry-after=%q, want 503/1", rec.Code, rec.Header().Get("Retry-After"))
		}
	})

	t.Run("lightweight profile returns 501", func(t *testing.T) {
		mux := http.NewServeMux()
		(&rulepack.Handler{Store: &stubStore{}, Profile: querycontract.ProfileLocalLightweight}).Mount(mux)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs", nil))
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("status = %d, want 501", rec.Code)
		}
	})
}

func TestHandlerGetRulePackDetail(t *testing.T) {
	t.Parallel()

	row := sampleRow("ec2_uses_profile")
	st := &stubStore{
		byName:         map[string]rulepack.RegistryRow{"ec2_uses_profile": row},
		decisionCounts: map[string]int{"admitted": 4, "rejected": 1},
	}
	mux := http.NewServeMux()
	(&rulepack.Handler{Store: st, Logger: slog.New(slog.DiscardHandler)}).Mount(mux)

	t.Run("200 detail with hydrated pack metadata and scoped decision counts", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs/ec2_uses_profile", nil)
		ctx := queryauth.ContextWithAuthContext(req.Context(), queryauth.AuthContext{
			Mode:            queryauth.AuthModeScoped,
			AllowedScopeIDs: []string{"scope-a"},
		})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req.WithContext(ctx))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		var detail rulepack.RulePackDetailResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
			t.Fatalf("decode detail: %v", err)
		}
		if detail.Name != "ec2_uses_profile" || detail.DecisionCounts["admitted"] != 4 || detail.CreatedAt == nil {
			t.Fatalf("unexpected detail: %+v", detail)
		}
		if detail.Description != "Joins EC2 to IAM profile" || detail.ReadinessPhase != "cloud_inventory" ||
			detail.RuleCount != 2 || len(detail.Inputs) != 1 || len(detail.Rules) != 2 {
			t.Fatalf("expected hydrated pack_metadata fields, got %+v", detail)
		}
		if !st.lastDecisionAccess.Scoped() || !st.lastDecisionAccess.AllowsDirectScopeID("scope-a") {
			t.Fatalf("expected scoped access filter forwarded to DecisionCountsByDomain, got %+v", st.lastDecisionAccess)
		}
	})

	t.Run("detail caps inputs and rules at DetailMaxListItems", func(t *testing.T) {
		bigMeta := rulepack.PackMetadata{
			Description:    "large pack",
			ReadinessPhase: "cloud_inventory",
			Inputs:         make([]rulepack.PackInputMetadata, rulepack.DetailMaxListItems+5),
			Rules:          make([]rulepack.PackRuleMetadata, rulepack.DetailMaxListItems+7),
		}
		rawMeta, _ := json.Marshal(bigMeta)
		bigRow := sampleRow("big_pack")
		bigRow.PackMetadata = rawMeta
		m := http.NewServeMux()
		(&rulepack.Handler{Store: &stubStore{byName: map[string]rulepack.RegistryRow{"big_pack": bigRow}}}).Mount(m)
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs/big_pack", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		var detail rulepack.RulePackDetailResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(detail.Inputs) != rulepack.DetailMaxListItems || len(detail.Rules) != rulepack.DetailMaxListItems || detail.RuleCount != rulepack.DetailMaxListItems+7 {
			t.Fatalf("expected capped inputs=%d rules=%d total rule_count=%d, got inputs=%d rules=%d rule_count=%d",
				rulepack.DetailMaxListItems, rulepack.DetailMaxListItems, rulepack.DetailMaxListItems+7,
				len(detail.Inputs), len(detail.Rules), detail.RuleCount)
		}
	})

	t.Run("404 unknown pack", func(t *testing.T) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs/does-not-exist", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
	})

	t.Run("decision counts failure degrades to empty map", func(t *testing.T) {
		stErr := &stubStore{
			byName:      map[string]rulepack.RegistryRow{"ec2_uses_profile": row},
			decisionErr: errors.New("counts unavailable"),
		}
		m := http.NewServeMux()
		(&rulepack.Handler{Store: stErr, Logger: slog.New(slog.DiscardHandler)}).Mount(m)
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs/ec2_uses_profile", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	})

	t.Run("503 when unconfigured", func(t *testing.T) {
		m := http.NewServeMux()
		(&rulepack.Handler{}).Mount(m)
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/rule-packs/ec2_uses_profile", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
	})
}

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

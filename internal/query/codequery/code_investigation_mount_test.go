// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
)

// fakeInvestigationStore is the seam-test content double: it embeds the
// port fake so the wide ContentStore surface stays satisfied and overrides
// only the three pin reads with canned rows or an injected error.
type fakeInvestigationStore struct {
	content.FakePortContentStore
	entities     []EntityContent
	counts       []StructuralInventoryFileCount
	topic        []CodeTopicEvidenceRow
	err          error
	topicErr     error
	inspectCalls int
	countCalls   int
	topicCalls   int
}

func (s *fakeInvestigationStore) InspectStructuralInventory(
	_ context.Context,
	_ StructuralInventoryRequest,
) ([]EntityContent, error) {
	s.inspectCalls++
	if s.err != nil {
		return nil, s.err
	}
	return s.entities, nil
}

func (s *fakeInvestigationStore) CountStructuralInventoryByFile(
	_ context.Context,
	_ StructuralInventoryRequest,
) ([]StructuralInventoryFileCount, error) {
	s.countCalls++
	if s.err != nil {
		return nil, s.err
	}
	return s.counts, nil
}

func (s *fakeInvestigationStore) InvestigateCodeTopic(
	_ context.Context,
	_ CodeTopicInvestigationRequest,
) ([]CodeTopicEvidenceRow, error) {
	s.topicCalls++
	if s.topicErr != nil {
		return s.topic, s.topicErr
	}
	return s.topic, nil
}

func investigationInventoryRows() []EntityContent {
	return []EntityContent{
		{
			EntityID:     "entity-1",
			RepoID:       "repo-1",
			RelativePath: "internal/auth/session.go",
			EntityType:   "Function",
			EntityName:   "RefreshSession",
			Language:     "go",
			StartLine:    10,
			EndLine:      20,
		},
	}
}

func investigationFileCounts() []StructuralInventoryFileCount {
	return []StructuralInventoryFileCount{
		{
			RepoID:        "repo-1",
			RelativePath:  "internal/auth/session.go",
			Language:      "go",
			FunctionCount: 3,
		},
	}
}

func investigationTopicRows() []CodeTopicEvidenceRow {
	return []CodeTopicEvidenceRow{
		{
			SourceKind:   "entity",
			RepoID:       "repo-1",
			RelativePath: "internal/auth/session.go",
			EntityID:     "entity-1",
			EntityName:   "RefreshSession",
			EntityType:   "Function",
			Language:     "go",
			StartLine:    10,
			EndLine:      20,
			MatchedTerms: []string{"session"},
			Score:        2,
		},
	}
}

// investigationStore returns a fresh fake per parity side so call counts
// never leak between the direct and seam mounts.
func investigationStore() *fakeInvestigationStore {
	return &fakeInvestigationStore{
		entities: investigationInventoryRows(),
		counts:   investigationFileCounts(),
		topic:    investigationTopicRows(),
	}
}

const (
	investigationInventoryBody = `{"repo_id":"repo-1","language":"go","limit":5}`
	investigationCountBody     = `{"repo_id":"repo-1","inventory_kind":"function_count_by_file"}`
	investigationTopicBody     = `{"topic":"session","repo_id":"repo-1"}`
)

func mountStructureInventoryOnly(t *testing.T, deps CodeInvestigationDeps) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	if err := MountCodeStructureInventory(mux, deps); err != nil {
		t.Fatalf("MountCodeStructureInventory() error = %v", err)
	}
	return mux
}

func mountTopicInvestigationOnly(t *testing.T, deps CodeInvestigationDeps) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	if err := MountCodeTopicInvestigation(mux, deps); err != nil {
		t.Fatalf("MountCodeTopicInvestigation() error = %v", err)
	}
	return mux
}

func decodeInvestigationEnvelope(t *testing.T, rec *httptest.ResponseRecorder) ResponseEnvelope {
	t.Helper()
	var env ResponseEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("json.Unmarshal() error = %v; body = %s", err, rec.Body.String())
	}
	return env
}

// TestMountCodeStructureInventoryRegistersOnlyItsRoute proves the inventory
// seam mounts exactly one route: structure/inventory serves through it while
// the topic route and other code routes stay unregistered (404).
func TestMountCodeStructureInventoryRegistersOnlyItsRoute(t *testing.T) {
	t.Parallel()

	mux := mountStructureInventoryOnly(t, CodeInvestigationDeps{
		Content: investigationStore(),
		Profile: ProfileLocalAuthoritative,
	})

	rec := serveMountedRequest(t, mux, "/api/v0/code/structure/inventory", investigationInventoryBody, querycontract.EnvelopeMIMEType)
	if rec.Code != http.StatusOK {
		t.Fatalf("structure/inventory status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}

	for _, other := range []string{
		"/api/v0/code/topics/investigate",
		"/api/v0/code/flow/cfg-summary",
		"/api/v0/code/security/secrets/investigate",
	} {
		otherRec := serveMountedRequest(t, mux, other, investigationInventoryBody, querycontract.EnvelopeMIMEType)
		if otherRec.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404 (seam must not register it); body = %s", other, otherRec.Code, otherRec.Body.String())
		}
	}
}

// TestMountCodeTopicInvestigationRegistersOnlyItsRoute proves the topic seam
// mounts exactly one route: topics/investigate serves through it while the
// inventory route and other code routes stay unregistered (404).
func TestMountCodeTopicInvestigationRegistersOnlyItsRoute(t *testing.T) {
	t.Parallel()

	mux := mountTopicInvestigationOnly(t, CodeInvestigationDeps{
		Content: investigationStore(),
		Profile: ProfileLocalAuthoritative,
	})

	rec := serveMountedRequest(t, mux, "/api/v0/code/topics/investigate", investigationTopicBody, querycontract.EnvelopeMIMEType)
	if rec.Code != http.StatusOK {
		t.Fatalf("topics/investigate status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}

	for _, other := range []string{
		"/api/v0/code/structure/inventory",
		"/api/v0/code/flow/cfg-summary",
		"/api/v0/code/imports/investigate",
	} {
		otherRec := serveMountedRequest(t, mux, other, investigationTopicBody, querycontract.EnvelopeMIMEType)
		if otherRec.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404 (seam must not register it); body = %s", other, otherRec.Code, otherRec.Body.String())
		}
	}
}

// TestMountCodeInvestigationNilMuxRegistersNothing proves a nil mux is a
// mount error for both seams, so callers cannot silently run with no route
// registered.
func TestMountCodeInvestigationNilMuxRegistersNothing(t *testing.T) {
	t.Parallel()

	deps := CodeInvestigationDeps{Content: investigationStore(), Profile: ProfileLocalAuthoritative}
	if err := MountCodeStructureInventory(nil, deps); err == nil {
		t.Error("MountCodeStructureInventory(nil, _) = nil, want a non-nil error")
	}
	if err := MountCodeTopicInvestigation(nil, deps); err == nil {
		t.Error("MountCodeTopicInvestigation(nil, _) = nil, want a non-nil error")
	}
}

// TestMountCodeInvestigationEmptyProfileServes200Not501 proves both mounts
// default an empty Profile to production: the requests serve 200 instead of
// failing the profile gate.
func TestMountCodeInvestigationEmptyProfileServes200Not501(t *testing.T) {
	t.Parallel()

	structMux := mountStructureInventoryOnly(t, CodeInvestigationDeps{Content: investigationStore()})
	structRec := serveMountedRequest(t, structMux, "/api/v0/code/structure/inventory", investigationInventoryBody, querycontract.EnvelopeMIMEType)
	if structRec.Code != http.StatusOK {
		t.Fatalf("empty-profile inventory status = %d, want 200; body = %s", structRec.Code, structRec.Body.String())
	}
	structEnv := decodeInvestigationEnvelope(t, structRec)
	if structEnv.Truth == nil || structEnv.Truth.Profile != ProfileProduction {
		t.Errorf("empty-profile inventory truth profile = %#v, want %q", structEnv.Truth, ProfileProduction)
	}

	topicMux := mountTopicInvestigationOnly(t, CodeInvestigationDeps{Content: investigationStore()})
	topicRec := serveMountedRequest(t, topicMux, "/api/v0/code/topics/investigate", investigationTopicBody, querycontract.EnvelopeMIMEType)
	if topicRec.Code != http.StatusOK {
		t.Fatalf("empty-profile topic status = %d, want 200; body = %s", topicRec.Code, topicRec.Body.String())
	}
	topicEnv := decodeInvestigationEnvelope(t, topicRec)
	if topicEnv.Truth == nil || topicEnv.Truth.Profile != ProfileProduction {
		t.Errorf("empty-profile topic truth profile = %#v, want %q", topicEnv.Truth, ProfileProduction)
	}
}

// TestMountCodeInvestigationNonEmptyProfilePassesThrough proves the mounts
// leave a non-empty Profile alone: an unregistered profile name must reach
// the handler untouched (byte-identical to a direct mount with the same
// profile) and must NOT be defaulted to production. maxTruthLevel answers
// an unregistered profile at the production ceiling, so both sides serve
// 200 with an empty truth profile.
func TestMountCodeInvestigationNonEmptyProfilePassesThrough(t *testing.T) {
	t.Parallel()

	const unknown = QueryProfile("staging-unregistered")

	structDirect := http.NewServeMux()
	(&CodeHandler{Content: investigationStore(), Profile: unknown}).Mount(structDirect)
	wantStruct := serveMountedRequest(t, structDirect, "/api/v0/code/structure/inventory", investigationInventoryBody, querycontract.EnvelopeMIMEType)

	structMux := mountStructureInventoryOnly(t, CodeInvestigationDeps{Content: investigationStore(), Profile: unknown})
	structRec := serveMountedRequest(t, structMux, "/api/v0/code/structure/inventory", investigationInventoryBody, querycontract.EnvelopeMIMEType)
	if structRec.Code != wantStruct.Code || structRec.Body.String() != wantStruct.Body.String() {
		t.Errorf("unknown-profile inventory differs from direct: status %d vs %d; seam body = %s",
			structRec.Code, wantStruct.Code, structRec.Body.String())
	}
	structEnv := decodeInvestigationEnvelope(t, structRec)
	if structEnv.Truth == nil || structEnv.Truth.Profile != "" {
		t.Errorf("unknown-profile inventory truth profile = %#v, want empty (passed through, not defaulted)", structEnv.Truth)
	}

	topicDirect := http.NewServeMux()
	(&CodeHandler{Content: investigationStore(), Profile: unknown}).Mount(topicDirect)
	wantTopic := serveMountedRequest(t, topicDirect, "/api/v0/code/topics/investigate", investigationTopicBody, querycontract.EnvelopeMIMEType)

	topicMux := mountTopicInvestigationOnly(t, CodeInvestigationDeps{Content: investigationStore(), Profile: unknown})
	topicRec := serveMountedRequest(t, topicMux, "/api/v0/code/topics/investigate", investigationTopicBody, querycontract.EnvelopeMIMEType)
	if topicRec.Code != wantTopic.Code || topicRec.Body.String() != wantTopic.Body.String() {
		t.Errorf("unknown-profile topic differs from direct: status %d vs %d; seam body = %s",
			topicRec.Code, wantTopic.Code, topicRec.Body.String())
	}
	topicEnv := decodeInvestigationEnvelope(t, topicRec)
	if topicEnv.Truth == nil || topicEnv.Truth.Profile != "" {
		t.Errorf("unknown-profile topic truth profile = %#v, want empty (passed through, not defaulted)", topicEnv.Truth)
	}
}

// inventoryParityCase is one byte-parity comparison between the inventory
// seam mount and a direct CodeHandler.Mount serving the same request.
type inventoryParityCase struct {
	name        string
	profile     QueryProfile
	body        string
	accept      string
	store       func() *fakeInvestigationStore
	wantNil     bool
	wantInspect int
	wantCount   int
}

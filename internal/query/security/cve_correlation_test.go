// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	supplychain "github.com/eshu-hq/eshu-api/internal/query/supply/chain"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/advisory"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
)

type fakeCVEGraph struct {
	mu      sync.Mutex
	calls   []recordedGraphCall
	handler func(cypher string, params map[string]any) ([]map[string]any, error)
}

func (f *fakeCVEGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	f.mu.Lock()
	cp := make(map[string]any, len(params))
	for k, v := range params {
		cp[k] = v
	}
	f.calls = append(f.calls, recordedGraphCall{cypher: cypher, params: cp})
	f.mu.Unlock()
	if f.handler != nil {
		return f.handler(cypher, cp)
	}
	return nil, nil
}

func (f *fakeCVEGraph) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	rows, err := f.Run(ctx, cypher, params)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

type fakeAdvisoryStore struct {
	rows []advisory.EvidenceRow
	err  error
}

func (f *fakeAdvisoryStore) ListAdvisoryEvidence(_ context.Context, _ advisory.EvidenceFilter) ([]advisory.EvidenceRow, error) {
	return f.rows, f.err
}

type fakeImpactStore struct {
	rows       []impact.FindingRow
	err        error
	lastFilter impact.FindingFilter
}

func (f *fakeImpactStore) ListSupplyChainImpactFindings(_ context.Context, filter impact.FindingFilter) ([]impact.FindingRow, error) {
	f.lastFilter = filter
	return f.rows, f.err
}

type fakeAlertStore struct {
	rows       []supplychain.SecurityAlertReconciliationRow
	err        error
	lastFilter supplychain.SecurityAlertReconciliationFilter
}

func (f *fakeAlertStore) ListSecurityAlertReconciliations(_ context.Context, filter supplychain.SecurityAlertReconciliationFilter) ([]supplychain.SecurityAlertReconciliationRow, error) {
	f.lastFilter = filter
	return f.rows, f.err
}

type fakeContainerStore struct {
	mu      sync.Mutex
	rows    []supplychain.ContainerImageIdentityRow
	handler func(filter supplychain.ContainerImageIdentityFilter) ([]supplychain.ContainerImageIdentityRow, error)
	filters []supplychain.ContainerImageIdentityFilter
	err     error
}

func (f *fakeContainerStore) ListContainerImageIdentities(_ context.Context, filter supplychain.ContainerImageIdentityFilter) ([]supplychain.ContainerImageIdentityRow, error) {
	f.mu.Lock()
	f.filters = append(f.filters, filter)
	f.mu.Unlock()
	if f.handler != nil {
		return f.handler(filter)
	}
	return f.rows, f.err
}

type fakeSBOMStore struct {
	mu      sync.Mutex
	page    supplychain.SBOMAttestationAttachmentPage
	handler func(filter supplychain.SBOMAttestationAttachmentFilter) (supplychain.SBOMAttestationAttachmentPage, error)
	filters []supplychain.SBOMAttestationAttachmentFilter
	err     error
}

func (f *fakeSBOMStore) ListSBOMAttestationAttachments(_ context.Context, filter supplychain.SBOMAttestationAttachmentFilter) (supplychain.SBOMAttestationAttachmentPage, error) {
	f.mu.Lock()
	f.filters = append(f.filters, filter)
	f.mu.Unlock()
	if f.handler != nil {
		return f.handler(filter)
	}
	return f.page, f.err
}

type fakeRepoNameContentStore struct {
	querycontract.ContentStore
	entries []querycontract.RepositoryCatalogEntry
}

func (f *fakeRepoNameContentStore) MatchRepositoriesByIDs(_ context.Context, _ []string) ([]querycontract.RepositoryCatalogEntry, error) {
	return f.entries, nil
}

func TestCVECorrelationValidationAndEmptyGrant(t *testing.T) {
	t.Parallel()

	fg := &fakeCVEGraph{}
	h := &Handler{Neo4j: fg, Profile: querycontract.ProfileLocalAuthoritative}
	mux := http.NewServeMux()
	h.Mount(mux)

	for _, bad := range []string{
		"/api/v0/security/cve/not-a-cve/correlation",
		"/api/v0/security/cve/CVE-2024-123/correlation",
		"/api/v0/security/cve/GHSA-xxxx-yyyy-zzzz/correlation",
	} {
		req := httptest.NewRequest(http.MethodGet, bad, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET %s status = %d, want 400; body=%s", bad, rec.Code, rec.Body.String())
		}
	}

	emptyCtx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
		Mode: auth.AuthModeScoped,
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v0/security/cve/cve-2024-3094/correlation", nil).WithContext(emptyCtx)
	req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty grant status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if len(fg.calls) != 0 {
		t.Fatalf("empty grant made %d graph calls, want 0", len(fg.calls))
	}
	var env struct {
		Data  CVECorrelationResponse      `json:"data"`
		Truth querycontract.TruthEnvelope `json:"truth"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env.Data.CVEID != "CVE-2024-3094" {
		t.Fatalf("cve_id = %q, want normalized CVE-2024-3094", env.Data.CVEID)
	}
	if env.Truth.Basis != querycontract.TruthBasisNoBackendRead {
		t.Fatalf("truth.basis = %q, want %q", env.Truth.Basis, querycontract.TruthBasisNoBackendRead)
	}
}

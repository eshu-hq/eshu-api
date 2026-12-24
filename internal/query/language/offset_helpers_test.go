// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package language

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func init() {
	truthDerived := querycontract.TruthLevelDerived
	truthExact := querycontract.TruthLevelExact
	querycontract.RegisterCapabilities(querycontract.CapabilityRegistration{
		Capability: "symbol_graph.language_entities",
		Support: querycontract.CapabilitySupport{
			LocalLightweightMax:   &truthDerived,
			LocalAuthoritativeMax: &truthExact,
			LocalFullStackMax:     &truthExact,
			ProductionMax:         &truthExact,
			RequiredProfile:       querycontract.ProfileLocalAuthoritative,
		},
	})
}

func mountLanguageQueryOnly(t *testing.T, deps LanguageQueryDeps) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	if err := MountLanguageQuery(mux, deps); err != nil {
		t.Fatalf("MountLanguageQuery() error = %v", err)
	}
	return mux
}

func serveLanguageQueryRequest(t *testing.T, mux *http.ServeMux, path, body, accept string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/authhttp"
)

const writerLinkedRepoID = "repository:r_payments"

func writerLinkFact(factID, linkedRepositoryID string) map[string]any {
	payload := map[string]any{
		"provider":                 "jira_cloud",
		"provider_work_item_id":    "20001",
		"work_item_key":            "OPS-1",
		"provider_remote_link_id":  "10001",
		"application_name":         "GitHub",
		"correlation_anchor_class": "github_pull_request",
		"url_fingerprint":          "urlfp-1",
	}
	if linkedRepositoryID != "" {
		payload["linked_repository_id"] = linkedRepositoryID
	}
	return map[string]any{
		"fact_id":   factID,
		"fact_kind": "work_item.external_link",
		"payload":   payload,
	}
}

func serveThroughBearerMiddleware(
	t *testing.T,
	req *http.Request,
	auth AuthContext,
	policy BrowserSessionRoutePolicy,
	next http.Handler,
) *httptest.ResponseRecorder {
	t.Helper()

	handler := authhttp.AuthMiddlewareWithScopedTokensAndRoutePolicy(
		"", &fakeScopedTokenResolver{context: auth, ok: true}, next, policy,
	)
	req.Header.Set("Accept", EnvelopeMIMEType)
	req.Header.Set("Authorization", "Bearer scoped-token")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

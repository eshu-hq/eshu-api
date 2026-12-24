// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"testing"
)

func documentationPacketFixture(findingID, status string) map[string]any {
	return map[string]any{
		"packet_id":      "doc-packet:service-deployment:1",
		"packet_version": "1",
		"generated_at":   "2026-05-09T19:00:00Z",
		"finding_id":     findingID,
		"finding": map[string]any{
			"finding_id":      findingID,
			"finding_version": "2026-05-09T19:00:00Z",
			"finding_type":    "service_deployment_drift",
			"status":          status,
		},
		"document": map[string]any{
			"source_id":     "doc-source:confluence:platform",
			"document_id":   "doc:confluence:123",
			"external_id":   "123",
			"canonical_uri": "https://example.atlassian.net/wiki/spaces/PLAT/pages/123",
			"revision_id":   "17",
			"title":         "Payment Service Deployment",
		},
		"section": map[string]any{
			"section_id":   "body",
			"heading_text": "Deployment",
			"text_hash":    "sha256:section",
		},
		"bounded_excerpt": map[string]any{
			"text":             "payment-service deploys from platform/payment-chart",
			"text_hash":        "sha256:excerpt",
			"source_start_ref": "storage:body",
			"source_end_ref":   "storage:body",
		},
		"linked_entities": []any{
			map[string]any{
				"entity_id":    "service:payment-service",
				"entity_type":  "service",
				"match_status": "exact",
				"confidence":   "observed",
			},
		},
		"current_truth": map[string]any{
			"claim_key":        "deployment_source",
			"documented_value": "platform/payment-chart",
			"current_value":    "platform/payment-service/deploy",
			"truth_level":      "derived",
			"freshness_state":  "fresh",
		},
		"evidence_refs": []any{
			map[string]any{
				"fact_id":          "fact:deploy",
				"source_system":    "git",
				"source_uri":       "https://github.com/example/platform-deployments",
				"source_record_id": "payment-service/deploy.yaml",
			},
		},
		"truth": map[string]any{
			"label":     "derived",
			"basis":     "deployment graph evidence",
			"ambiguity": []any{},
		},
		"permissions": map[string]any{
			"viewer_can_read_source":    true,
			"packet_redacted":           false,
			"write_permission_decision": "external_updater_must_check",
		},
		"states": map[string]any{
			"finding_state":       status,
			"unsupported_reason":  "",
			"stale_reason":        "",
			"freshness_state":     "fresh",
			"permission_decision": "allowed",
		},
	}
}

func assertDocumentationError(t *testing.T, raw []byte, wantCode string) {
	t.Helper()

	var resp map[string]any
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v, want nil", err)
	}
	if got := resp["error_code"]; got != wantCode {
		t.Fatalf("error_code = %#v, want %#v; body = %s", got, wantCode, string(raw))
	}
	if got := resp["message"]; got == "" {
		t.Fatalf("message = %#v, want non-empty; body = %s", got, string(raw))
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package support

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// liveStoryData is the data payload shape GET /services/{name}/story
// returns inside the {data, truth} envelope.
func liveStoryData() map[string]any {
	return map[string]any{
		"service_name": "checkout",
		"service_identity": map[string]any{
			"service_id":   "workload:checkout",
			"service_name": "checkout",
			"kind":         "service",
			"repo_id":      "repository:r_checkout",
			"repo_name":    "checkout-api",
		},
		"entrypoints":      []any{map[string]any{"host": "checkout.example.com"}},
		"network_paths":    []any{map[string]any{"path": "edge"}},
		"deployment_lanes": []any{map[string]any{"lane_type": "kubernetes"}},
		"api_surface":      map[string]any{"endpoint_count": 3},
		"result_limits":    map[string]any{"truncated": false},
	}
}

func liveTruthEnvelope() *querycontract.TruthEnvelope {
	return &querycontract.TruthEnvelope{
		Level:      querycontract.TruthLevelExact,
		Basis:      querycontract.TruthBasisAuthoritativeGraph,
		Capability: "platform_impact.context_overview",
		Freshness:  querycontract.TruthFreshness{State: querycontract.FreshnessFresh},
	}
}

func composeReportData(t *testing.T, body []byte) map[string]any {
	t.Helper()
	rec := serveRequest(t, http.MethodPost, "/api/v0/service/report/compose", body, querycontract.EnvelopeMIMEType)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var envelope querycontract.ResponseEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	raw, err := json.Marshal(envelope.Data)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	var report map[string]any
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	return report
}

// TestComposeEndpointAcceptsLiveStoryEnvelope pins #13596 item 4: a
// caller pasting the live GET /services/{name}/story response (the
// {data, truth} envelope) as the dossier, with no separate truth field,
// must compose a supported report instead of unsupported.
func TestComposeEndpointAcceptsLiveStoryEnvelope(t *testing.T) {
	t.Parallel()

	truthRaw, err := json.Marshal(liveTruthEnvelope())
	if err != nil {
		t.Fatalf("marshal truth: %v", err)
	}
	var truthMap map[string]any
	if err := json.Unmarshal(truthRaw, &truthMap); err != nil {
		t.Fatalf("decode truth map: %v", err)
	}
	body := mustJSON(t, map[string]any{
		"dossier": map[string]any{
			"data":  liveStoryData(),
			"truth": truthMap,
		},
	})
	report := composeReportData(t, body)
	if got := report["supported"]; got != true {
		t.Fatalf("supported = %v, want true for a live story envelope; report=%v", got, report)
	}
	if got := report["truth_class"]; got == "unsupported" || got == "" {
		t.Fatalf("truth_class = %v, want a classified (non-unsupported) class", got)
	}
}

// TestComposeEndpointAcceptsWorkloadContextDossier pins #13596 item 4
// for the GET /workloads/{id}/context payload shape, which carries the
// identity at the top level instead of under service_identity.
func TestComposeEndpointAcceptsWorkloadContextDossier(t *testing.T) {
	t.Parallel()

	dossier := map[string]any{
		"id":           "workload:checkout",
		"name":         "checkout",
		"kind":         "service",
		"repo_id":      "repository:r_checkout",
		"repo_name":    "checkout-api",
		"instances":    []any{map[string]any{"instance_id": "inst-1", "environment": "production"}},
		"dependencies": []any{map[string]any{"type": "DEPENDS_ON"}},
	}
	body := mustJSON(t, ComposeRequest{Dossier: dossier, Truth: liveTruthEnvelope()})
	report := composeReportData(t, body)
	if got := report["supported"]; got != true {
		t.Fatalf("supported = %v, want true for a workload context dossier; report=%v", got, report)
	}
	subject, _ := report["subject"].(map[string]any)
	if got := subject["service_name"]; got != "checkout" {
		t.Fatalf("subject.service_name = %v, want checkout; report=%v", got, report)
	}
}

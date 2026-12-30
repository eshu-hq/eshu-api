// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package serviceintel

import "testing"

// TestFromServiceStoryAcceptsLiveEnvelopeAndWorkloadContext pins #13596
// item 4 directly at the adapter layer: a whole {data, truth} envelope
// unwraps to its story data, and a workload/service context payload
// (top-level id/name/kind/repo_id/repo_name/instances) populates the
// subject and deployment_config section so Compose yields Supported:true.
func TestFromServiceStoryAcceptsLiveEnvelopeAndWorkloadContext(t *testing.T) {
	t.Parallel()

	truth := freshExactTruth("platform_impact.context_overview")

	enveloped := map[string]any{
		"data": sampleDossier(),
		"truth": map[string]any{
			"level": "exact",
		},
	}
	in := FromServiceStory(enveloped, truth)
	if in.Subject.ServiceID != "svc:checkout" || in.Subject.ServiceName != "checkout" {
		t.Fatalf("enveloped subject = %+v, want checkout/svc:checkout", in.Subject)
	}
	report := Compose(in)
	if !report.Supported {
		t.Fatalf("enveloped dossier composed unsupported: %+v", report)
	}

	contextDossier := map[string]any{
		"id":        "workload:checkout",
		"name":      "checkout",
		"kind":      "service",
		"repo_id":   "repository:r_checkout",
		"repo_name": "checkout-api",
		"instances": []any{map[string]any{"instance_id": "inst-1"}},
	}
	ctxIn := FromServiceStory(contextDossier, truth)
	if ctxIn.Subject.ServiceID != "workload:checkout" || ctxIn.Subject.ServiceName != "checkout" {
		t.Fatalf("context subject = %+v, want checkout/workload:checkout", ctxIn.Subject)
	}
	dep := adapterInputByKind(t, ctxIn, SectionDeploymentConfig)
	if dep.NoEvidence || dep.Summary == "" {
		t.Fatalf("context instances should produce deployment_config evidence, got %+v", dep)
	}
	ctxReport := Compose(ctxIn)
	if !ctxReport.Supported {
		t.Fatalf("workload context dossier composed unsupported: %+v", ctxReport)
	}
}

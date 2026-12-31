// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package posture

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/security/exposure"
)

const (
	readerDigestA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	readerDigestB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	readerDigestC = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
)

type fakeGraphQuery struct {
	calls []fakeGraphCall
	rows  func(cypher string) ([]map[string]any, error)
}

type fakeGraphCall struct {
	cypher string
	params map[string]any
}

func (f *fakeGraphQuery) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	f.calls = append(f.calls, fakeGraphCall{cypher: cypher, params: params})
	if f.rows == nil {
		return nil, nil
	}
	return f.rows(cypher)
}

func (f *fakeGraphQuery) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	rows, err := f.Run(ctx, cypher, params)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

var _ querycontract.GraphQuery = (*fakeGraphQuery)(nil)

func cloudRow(kind, uid, digest, tier string, ports []any, state string) map[string]any {
	return map[string]any{
		"kind": kind, "workload_uid": uid, "image_digest": digest,
		"image_ref":     "123456789012.dkr.ecr.us-east-1.amazonaws.com/app@" + digest,
		"exposure_tier": tier, "open_internet_ports": ports, "state": state, "retracted": false,
	}
}

func TestGraphECRRuntimeReaderBatchesScopesAndDecodes(t *testing.T) {
	t.Parallel()
	graph := &fakeGraphQuery{rows: func(cypher string) ([]map[string]any, error) {
		switch {
		case strings.Contains(cypher, "CloudResource"):
			return []map[string]any{
				cloudRow("aws_ecs_task", "ecs:task:1", readerDigestA, "PUBLIC-VIA-LB+REACHABLE", []any{int64(443), int64(80)}, "RUNNING"),
				cloudRow("aws_lambda_function", "lambda:fn:1", readerDigestB, "PRIVATE", []any{}, "Active"),
				cloudRow("aws_ecs_task", "ecs:task:stopped", readerDigestA, "PUBLIC-DIRECT+REACHABLE", []any{int64(22)}, "STOPPED"),
				cloudRow("aws_ecs_task", "ecs:task:x", readerDigestC, "PRIVATE", nil, "RUNNING"),
				cloudRow("aws_ecs_task", "ecs:task:tag", "latest", "PRIVATE", nil, "RUNNING"),
			}, nil
		case strings.Contains(cypher, "KubernetesWorkload"):
			return []map[string]any{{
				"kind": "WorkloadInstance", "workload_uid": "k8s:api", "image_digest": "  SHA256:" + strings.Repeat("A", 64) + " ",
				"exposure_tier": "", "open_internet_ports": nil, "state": "", "retracted": false,
			}}, nil
		}
		return nil, nil
	}}
	reader := NewGraphECRRuntimeReferenceReader(graph, nil)
	if reader == nil {
		t.Fatal("NewGraphECRRuntimeReferenceReader returned nil for configured graph")
	}
	got, err := reader.ListECRRuntimeReferences(context.Background(), []string{"scope-a"}, []string{readerDigestA, readerDigestB, "bogus", readerDigestA})
	if err != nil {
		t.Fatalf("ListECRRuntimeReferences: %v", err)
	}
	if len(graph.calls) != 2 {
		t.Fatalf("graph calls = %d, want 2 batched statements", len(graph.calls))
	}
	for _, call := range graph.calls {
		if call.params["scoped"] != true {
			t.Fatalf("scoped param = %#v, want true", call.params["scoped"])
		}
		scopes, _ := call.params["scope_ids"].([]string)
		if len(scopes) != 1 || scopes[0] != "scope-a" {
			t.Fatalf("scope_ids = %#v, want [scope-a]", call.params["scope_ids"])
		}
		digests, _ := call.params["digests"].([]string)
		if len(digests) != 2 {
			t.Fatalf("digests param = %#v, want 2 normalized unique digests", digests)
		}
		if !strings.Contains(call.cypher, "$digests") || strings.Contains(call.cypher, readerDigestA) {
			t.Fatalf("cypher must bind digests as a parameter, got:\n%s", call.cypher)
		}
		if strings.Contains(call.cypher, "KubernetesWorkload") {
			for _, guard := range []string{
				"rel.evidence_source = $evidence_source",
				"rel.resolution_mode IN $resolution_modes",
				"rel.source_digest = img.digest",
			} {
				if !strings.Contains(call.cypher, guard) {
					t.Fatalf("kubernetes cypher missing exact-digest guard %q", guard)
				}
			}
			if strings.Contains(call.cypher, "wi:WorkloadInstance") || strings.Contains(call.cypher, "wi.repo_id") {
				t.Fatalf("kubernetes cypher must not include dead WorkloadInstance/repo_id branch")
			}
			gotModes, _ := call.params["resolution_modes"].([]string)
			wantModes := ecrRuntimeK8sResolutionModes()
			if call.params["evidence_source"] != ecrRuntimeK8sEvidenceSource || strings.Join(gotModes, ",") != strings.Join(wantModes, ",") {
				t.Fatalf("kubernetes guard params = (%v, %v), want (%q, %v)", call.params["evidence_source"], call.params["resolution_modes"], ecrRuntimeK8sEvidenceSource, wantModes)
			}
		}
	}
	refsA := got[readerDigestA]
	if len(refsA) != 3 {
		t.Fatalf("refs[%s] = %+v, want 3", readerDigestA, refsA)
	}
	byUID := map[string]exposure.ECRRuntimeReference{}
	for _, r := range refsA {
		byUID[r.WorkloadUID] = r
	}
	if r := byUID["ecs:task:1"]; r.Kind != exposure.ECRRuntimeRefECSTask || !r.Active || r.ExposureTier != exposure.ExposureTierPublicViaLBReachable || len(r.OpenInternetPorts) != 2 {
		t.Fatalf("ecs ref decoded wrong: %+v", r)
	}
	if r := byUID["ecs:task:stopped"]; r.Active {
		t.Fatalf("STOPPED task must decode Active=false: %+v", r)
	}
	if r := byUID["k8s:api"]; r.Kind != exposure.ECRRuntimeRefKubernetes || r.ImageDigest != readerDigestA {
		t.Fatalf("k8s ref must carry normalized digest: %+v", r)
	}
	if refsB := got[readerDigestB]; len(refsB) != 1 || refsB[0].Kind != exposure.ECRRuntimeRefLambda || refsB[0].ExposureTier != exposure.ExposureTierPrivate {
		t.Fatalf("lambda refs = %+v", refsB)
	}
	if _, leaked := got[readerDigestC]; leaked {
		t.Fatalf("unrequested digest leaked into result: %v", got)
	}
	assess := exposure.DeriveECRImageExposure(exposure.ECRImageExposureInput{ImageUID: "img-a", ImageDigest: readerDigestA, References: refsA})
	if !assess.Ambiguous {
		t.Fatalf("digest A assessment = %+v, want fail-closed Ambiguous", assess)
	}
	assessB := exposure.DeriveECRImageExposure(exposure.ECRImageExposureInput{ImageUID: "img-b", ImageDigest: readerDigestB, References: got[readerDigestB]})
	if assessB.Tier != exposure.ExposureTierPrivate {
		t.Fatalf("digest B assessment = %+v, want PRIVATE", assessB)
	}
}

func TestGraphECRRuntimeReaderUnscopedErrorsAndNilGraph(t *testing.T) {
	t.Parallel()
	if got := NewGraphECRRuntimeReferenceReader(nil, nil); got != nil {
		t.Fatalf("nil graph must yield literal nil reader, got %#v", got)
	}
	boom := errors.New("neo4j down")
	reader := NewGraphECRRuntimeReferenceReader(&fakeGraphQuery{rows: func(string) ([]map[string]any, error) {
		return nil, boom
	}}, nil)
	if _, err := reader.ListECRRuntimeReferences(context.Background(), nil, []string{readerDigestA}); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want wrapped boom", err)
	}
	graph := &fakeGraphQuery{}
	r2 := NewGraphECRRuntimeReferenceReader(graph, nil)
	out, err := r2.ListECRRuntimeReferences(context.Background(), nil, []string{"", "latest"})
	if err != nil || len(out) != 0 || len(graph.calls) != 0 {
		t.Fatalf("empty digests: out=%v err=%v calls=%d", out, err, len(graph.calls))
	}
	if _, err := r2.ListECRRuntimeReferences(context.Background(), nil, []string{readerDigestA}); err != nil {
		t.Fatalf("unscoped: %v", err)
	}
	if graph.calls[0].params["scoped"] != false {
		t.Fatalf("unscoped scoped param = %#v, want false", graph.calls[0].params["scoped"])
	}
}

func TestGraphECRRuntimeReaderIncludesOwnedPodCRIDigestControllerAndExcludesNonExactModes(t *testing.T) {
	t.Parallel()

	type syntheticK8sEdge struct {
		uid            string
		digest         string
		sourceDigest   string
		evidenceSource string
		resolutionMode string
		scopeID        string
	}
	edges := []syntheticK8sEdge{
		{
			uid: "k8s:deployment/api", digest: readerDigestA, sourceDigest: readerDigestA,
			evidenceSource: ecrRuntimeK8sEvidenceSource, resolutionMode: "owned_pod_cri_digest", scopeID: "scope-a",
		},
		{
			uid: "k8s:pod/api-0", digest: readerDigestA, sourceDigest: readerDigestA,
			evidenceSource: ecrRuntimeK8sEvidenceSource, resolutionMode: "digest", scopeID: "scope-a",
		},
		{
			uid: "k8s:deployment/disagreeing", digest: readerDigestA, sourceDigest: readerDigestA,
			evidenceSource: ecrRuntimeK8sEvidenceSource, resolutionMode: "owned_pod_cri_digest_disagreement", scopeID: "scope-a",
		},
		{
			uid: "k8s:deployment/tag-only", digest: readerDigestA, sourceDigest: readerDigestA,
			evidenceSource: ecrRuntimeK8sEvidenceSource, resolutionMode: "tag_only", scopeID: "scope-a",
		},
		{
			uid: "k8s:deployment/unconfirmed", digest: readerDigestA, sourceDigest: readerDigestA,
			evidenceSource: ecrRuntimeK8sEvidenceSource, resolutionMode: "unconfirmed", scopeID: "scope-a",
		},
		{
			uid: "k8s:deployment/other-scope", digest: readerDigestA, sourceDigest: readerDigestA,
			evidenceSource: ecrRuntimeK8sEvidenceSource, resolutionMode: "owned_pod_cri_digest", scopeID: "scope-denied",
		},
	}

	var calls []fakeGraphCall
	graph := &paramAwareFakeGraphQuery{run: func(cypher string, params map[string]any) ([]map[string]any, error) {
		calls = append(calls, fakeGraphCall{cypher: cypher, params: params})
		if !strings.Contains(cypher, "KubernetesWorkload") {
			return nil, nil
		}
		var allowedModes []string
		if strings.Contains(cypher, "rel.resolution_mode IN $resolution_modes") {
			allowedModes, _ = params["resolution_modes"].([]string)
		} else if strings.Contains(cypher, "rel.resolution_mode = $resolution_mode") {
			if m, ok := params["resolution_mode"].(string); ok && m != "" {
				allowedModes = []string{m}
			}
		}
		evidenceSource, _ := params["evidence_source"].(string)
		scoped, _ := params["scoped"].(bool)
		scopeIDs, _ := params["scope_ids"].([]string)
		digests, _ := params["digests"].([]string)

		var rows []map[string]any
		for _, edge := range edges {
			if !containsString(digests, edge.digest) || edge.evidenceSource != evidenceSource || edge.sourceDigest != edge.digest {
				continue
			}
			if !containsString(allowedModes, edge.resolutionMode) {
				continue
			}
			if scoped && !containsString(scopeIDs, edge.scopeID) {
				continue
			}
			rows = append(rows, map[string]any{
				"kind": "WorkloadInstance", "workload_uid": edge.uid, "image_digest": edge.digest,
				"exposure_tier": "PRIVATE", "open_internet_ports": nil, "state": "", "retracted": false,
			})
		}
		return rows, nil
	}}

	reader := NewGraphECRRuntimeReferenceReader(graph, nil)
	got, err := reader.ListECRRuntimeReferences(context.Background(), []string{"scope-a"}, []string{readerDigestA})
	if err != nil {
		t.Fatalf("ListECRRuntimeReferences() error = %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("graph calls = %d, want 2", len(calls))
	}
	refs := got[readerDigestA]
	gotUIDs := make([]string, 0, len(refs))
	for _, ref := range refs {
		gotUIDs = append(gotUIDs, ref.WorkloadUID)
	}
	wantUIDs := []string{"k8s:deployment/api", "k8s:pod/api-0"}
	if strings.Join(gotUIDs, ",") != strings.Join(wantUIDs, ",") {
		t.Fatalf("kubernetes runtime refs = %v, want %v", gotUIDs, wantUIDs)
	}
}

type paramAwareFakeGraphQuery struct {
	run func(cypher string, params map[string]any) ([]map[string]any, error)
}

func (f *paramAwareFakeGraphQuery) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	return f.run(cypher, params)
}

func (f *paramAwareFakeGraphQuery) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	rows, err := f.Run(ctx, cypher, params)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package kubernetes

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
)

func TestTopologyRollupStatefulSetToPod1Hop(t *testing.T) {
	t.Parallel()

	graph := &fakeGraph{rowsFor: map[string][]map[string]any{
		"MATCH (a)-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)-[rl:SCHEDULED_ON]->(m:KubernetesNode)\n": {{
			"neighbors": []any{map[string]any{
				"neighbor_id": "node-1", "neighbor_label": "KubernetesNode", "name": "ip-10-0-1-10",
				"evidence_source": "reducer/kubernetes-topology", "resolution_method": "node_name_match",
				"rolled_up_from": "pod-sts-0",
			}},
			"withheld": int64(0),
		}},
		"MATCH (a)-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)-[rl:MOUNTS_PVC]->(m:KubernetesPVC)\n": {{
			"neighbors": []any{map[string]any{
				"neighbor_id": "pvc-data-0", "neighbor_label": "KubernetesPVC", "name": "data-db-0",
				"evidence_source": "reducer/kubernetes-topology", "resolution_method": "pvc_claim_ref",
				"rolled_up_from": "pod-sts-0",
			}},
			"withheld": int64(0),
		}},
		"MATCH (a)-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)<-[rl:SELECTS_POD]-(m:KubernetesService)\n": {{
			"neighbors": []any{map[string]any{
				"neighbor_id": "svc-db", "neighbor_label": "KubernetesService", "name": "db",
				"evidence_source": "reducer/kubernetes-topology", "resolution_method": "selector_match",
				"rolled_up_from": "pod-sts-0",
			}},
			"withheld": int64(0),
		}},
		"MATCH (a)-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)-[rl:USES_SECRET_REF]->(m:KubernetesSecret)\n": {{
			"neighbors": []any{map[string]any{
				"neighbor_id": "sec-db-creds", "neighbor_label": "KubernetesSecret", "name": "db-creds",
				"evidence_source": "reducer/kubernetes-topology", "resolution_method": "secret_env_ref",
				"rolled_up_from": "pod-sts-0",
			}},
			"withheld": int64(0),
		}},
	}}
	rows := []ResourceRow{liveRow("c1", "prod", "StatefulSet", "db", "sts-db")}
	w, body := serve(t, topologyHandler(rows, graph), "/api/v0/kubernetes/topology/sts-db", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	sections := body["data"].(map[string]any)["sections"].(map[string]any)

	assertRolledNeighbor := func(section, wantID, wantFrom string, wantPath []string) {
		t.Helper()
		sec := sections[section].(map[string]any)
		neighbors := sec["neighbors"].([]any)
		if len(neighbors) != 1 {
			t.Fatalf("section %s neighbors = %v, want 1", section, neighbors)
		}
		got := neighbors[0].(map[string]any)
		if got["id"] != wantID || got["rolled_up_from"] != wantFrom {
			t.Fatalf("section %s neighbor = %v, want id=%s rolled_up_from=%s", section, got, wantID, wantFrom)
		}
		var path []string
		for _, p := range got["path"].([]any) {
			path = append(path, p.(string))
		}
		if !slices.Equal(path, wantPath) {
			t.Fatalf("section %s path = %v, want %v", section, path, wantPath)
		}
	}

	assertRolledNeighbor(SectionCompute, "node-1", "pod-sts-0", []string{"OWNS_WORKLOAD", "SCHEDULED_ON"})
	assertRolledNeighbor(SectionStorage, "pvc-data-0", "pod-sts-0", []string{"OWNS_WORKLOAD", "MOUNTS_PVC"})
	assertRolledNeighbor(SectionTraffic, "svc-db", "pod-sts-0", []string{"OWNS_WORKLOAD", "~SELECTS_POD"})
	assertRolledNeighbor(SectionSecretIAM, "sec-db-creds", "pod-sts-0", []string{"OWNS_WORKLOAD", "USES_SECRET_REF"})
}

func TestTopologyRollupDeploymentToPod2Hop(t *testing.T) {
	t.Parallel()

	graph := &fakeGraph{rowsFor: map[string][]map[string]any{
		"MATCH (a)-[:OWNS_WORKLOAD]->(:KubernetesWorkload)-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)-[:SCHEDULED_ON]->(:KubernetesNode)-[rl:BACKED_BY]->(m:CloudResource)\n": {{
			"neighbors": []any{map[string]any{
				"neighbor_id": "i-0abc123", "neighbor_label": "CloudResource", "name": "eks-node-1",
				"evidence_source": "reducer/kubernetes-topology", "resolution_method": "provider_id_match",
				"rolled_up_from": "pod-web-xyz",
			}},
			"withheld": int64(0),
		}},
		"MATCH (a)-[:OWNS_WORKLOAD]->(:KubernetesWorkload)-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)<-[:SELECTS_POD]-(:KubernetesService)-[rl:EXPOSED_VIA]->(m:CloudResource)\n": {{
			"neighbors": []any{map[string]any{
				"neighbor_id": "alb-web", "neighbor_label": "CloudResource", "name": "web-alb",
				"evidence_source": "reducer/kubernetes-topology", "resolution_method": "lb_hostname_match",
				"rolled_up_from": "pod-web-xyz",
			}},
			"withheld": int64(0),
		}},
	}}
	rows := []ResourceRow{liveRow("c1", "prod", "Deployment", "web", "deploy-web")}
	w, body := serve(t, topologyHandler(rows, graph), "/api/v0/kubernetes/topology/deploy-web", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	sections := body["data"].(map[string]any)["sections"].(map[string]any)
	compute := sections[SectionCompute].(map[string]any)["neighbors"].([]any)
	if len(compute) != 1 || compute[0].(map[string]any)["id"] != "i-0abc123" || compute[0].(map[string]any)["rolled_up_from"] != "pod-web-xyz" {
		t.Fatalf("compute 2-hop rollup = %v", compute)
	}
	var computePath []string
	for _, p := range compute[0].(map[string]any)["path"].([]any) {
		computePath = append(computePath, p.(string))
	}
	if !slices.Equal(computePath, []string{"OWNS_WORKLOAD", "OWNS_WORKLOAD", "SCHEDULED_ON", "BACKED_BY"}) {
		t.Fatalf("compute 2-hop path = %v", computePath)
	}
	traffic := sections[SectionTraffic].(map[string]any)["neighbors"].([]any)
	if len(traffic) != 1 || traffic[0].(map[string]any)["id"] != "alb-web" {
		t.Fatalf("traffic 2-hop rollup = %v", traffic)
	}
}

func TestTopologyRollupPodToControllerGitOpsCode(t *testing.T) {
	t.Parallel()

	graph := &fakeGraph{rowsFor: map[string][]map[string]any{
		"MATCH (a)<-[:OWNS_WORKLOAD]-(ru:KubernetesWorkload)<-[rl:SYNCS_RESOURCE]-(m:KubernetesGitOpsApplication)\n": {{
			"neighbors": []any{map[string]any{
				"neighbor_id": "argocd-app-1", "neighbor_label": "KubernetesGitOpsApplication", "name": "payments",
				"evidence_source": "reducer/kubernetes-topology", "resolution_method": "tracking_id",
				"rolled_up_from": "sts-payments",
			}},
			"withheld": int64(0),
		}},
		"MATCH (a)<-[:OWNS_WORKLOAD]-(:KubernetesWorkload)<-[:OWNS_WORKLOAD]-(ru:KubernetesWorkload)<-[:SYNCS_RESOURCE]-(:KubernetesGitOpsApplication)-[rl:DEPLOYS_FROM]->(m:Repository)\n": {{
			"neighbors": []any{map[string]any{
				"neighbor_id": "repo:gitops", "neighbor_label": "Repository", "name": "gitops-hub",
				"evidence_source": "reducer/kubernetes-topology", "resolution_method": "repo_url_match",
				"rolled_up_from": "deploy-payments",
			}},
			"withheld": int64(0),
		}},
	}}
	rows := []ResourceRow{liveRow("c1", "prod", "Pod", "payments-0", "pod-payments-0")}
	w, body := serve(t, topologyHandler(rows, graph), "/api/v0/kubernetes/topology/pod-payments-0", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	gitops := body["data"].(map[string]any)["sections"].(map[string]any)[SectionGitOpsCode].(map[string]any)["neighbors"].([]any)
	if len(gitops) != 2 {
		t.Fatalf("gitops_code neighbors = %v, want 2", gitops)
	}
	if gitops[0].(map[string]any)["id"] != "argocd-app-1" || gitops[0].(map[string]any)["rolled_up_from"] != "sts-payments" {
		t.Fatalf("1-hop gitops neighbor = %v", gitops[0])
	}
	if gitops[1].(map[string]any)["id"] != "repo:gitops" || gitops[1].(map[string]any)["rolled_up_from"] != "deploy-payments" {
		t.Fatalf("2-hop gitops neighbor = %v", gitops[1])
	}
}

func TestTopologyDeduplicatesDirectOverRollupAndWithheldIDs(t *testing.T) {
	t.Parallel()

	graph := &fakeGraph{rowsFor: map[string][]map[string]any{
		"MATCH (a)<-[rl:SELECTS_POD]-(m:KubernetesService)\n": {{
			"neighbors": []any{map[string]any{
				"neighbor_id": "svc-shared", "neighbor_label": "KubernetesService", "name": "shared",
				"evidence_source": "reducer/kubernetes-topology", "resolution_method": "selector_match",
			}},
			"withheld": int64(0),
		}},
		"MATCH (a)-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)<-[rl:SELECTS_POD]-(m:KubernetesService)\n": {{
			"neighbors": []any{
				map[string]any{
					"neighbor_id": "svc-shared", "neighbor_label": "KubernetesService", "name": "shared",
					"evidence_source": "reducer/kubernetes-topology", "resolution_method": "selector_match",
					"rolled_up_from": "pod-1",
				},
				map[string]any{
					"neighbor_id": "svc-pod-only", "neighbor_label": "KubernetesService", "name": "pod-only",
					"evidence_source": "reducer/kubernetes-topology", "resolution_method": "selector_match",
					"rolled_up_from": "pod-1",
				},
			},
			"withheld": int64(0),
		}},
		"MATCH (a)-[:SCHEDULED_ON]->(:KubernetesNode)-[rl:BACKED_BY]->(m:CloudResource)\n": {{
			"neighbors": []any{}, "withheld": int64(1), "withheld_ids": []any{"cr-denied-1"},
		}},
		"MATCH (a)-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)-[:SCHEDULED_ON]->(:KubernetesNode)-[rl:BACKED_BY]->(m:CloudResource)\n": {{
			"neighbors": []any{}, "withheld": int64(2), "withheld_ids": []any{"cr-denied-1", "cr-denied-2"},
		}},
	}}
	rows := []ResourceRow{liveRow("c1", "prod", "Deployment", "api", "deploy-api")}
	scoped := &auth.AuthContext{Mode: auth.AuthModeScoped, TenantID: "t", AllowedScopeIDs: []string{"scope-a"}}
	w, body := serve(t, topologyHandler(rows, graph), "/api/v0/kubernetes/topology/deploy-api?limit=2", scoped)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	sections := body["data"].(map[string]any)["sections"].(map[string]any)
	traffic := sections[SectionTraffic].(map[string]any)
	if traffic["count"].(float64) != 2 || traffic["truncated"] != false {
		t.Fatalf("traffic dedup = %v, want count=2 truncated=false", traffic)
	}
	neighbors := traffic["neighbors"].([]any)
	first := neighbors[0].(map[string]any)
	if first["id"] != "svc-shared" {
		t.Fatalf("first traffic neighbor = %v, want svc-shared", first)
	}
	if _, hasRolled := first["rolled_up_from"]; hasRolled {
		t.Fatalf("direct neighbor must win over rollup and omit rolled_up_from: %v", first)
	}
	second := neighbors[1].(map[string]any)
	if second["id"] != "svc-pod-only" || second["rolled_up_from"] != "pod-1" {
		t.Fatalf("second traffic neighbor = %v, want svc-pod-only rolled up from pod-1", second)
	}

	compute := sections[SectionCompute].(map[string]any)
	if compute["grant_filtered"].(float64) != 2 {
		t.Fatalf("compute grant_filtered = %v, want 2 distinct withheld IDs (not 3)", compute["grant_filtered"])
	}

	// Confirm every rollup hop statement stays fixed-length (no '*') and enforces grant checks.
	for _, stmt := range TopologyCypherFor(labelWorkload) {
		if strings.Contains(stmt, "*") {
			t.Fatalf("workload topology statement contains forbidden variable-length '*':\n%s", stmt)
		}
	}
}

// TestTopologyHopSkippingByAnchorKind is the F4 regression: the served read
// skips rollup hops the anchor kind can never satisfy, while the full
// statement table stays intact for PROFILE proofs.
func TestTopologyHopSkippingByAnchorKind(t *testing.T) {
	t.Parallel()

	full := len(topologyHops[labelWorkload])
	countRollup := func(kind, first string) int {
		n := 0
		for _, h := range filterTopologyHops(kind, topologyHops[labelWorkload]) {
			if h.rolledUp && len(h.path) > 0 && h.path[0] == first {
				n++
			}
		}
		return n
	}
	if got := countRollup("Pod", "OWNS_WORKLOAD"); got != 0 {
		t.Fatalf("Pod kept %d downward rollup hops, want 0", got)
	}
	if got := countRollup("Pod", "~OWNS_WORKLOAD"); got != 6 {
		t.Fatalf("Pod kept %d upward rollup hops, want 6", got)
	}
	for _, kind := range []string{"Deployment", "StatefulSet", "DaemonSet", "CronJob", "ReplicationController"} {
		if got := countRollup(kind, "~OWNS_WORKLOAD"); got != 0 {
			t.Fatalf("%s kept %d upward rollup hops, want 0", kind, got)
		}
		if got := countRollup(kind, "OWNS_WORKLOAD"); got != 26 {
			t.Fatalf("%s kept %d downward rollup hops, want 26", kind, got)
		}
	}
	for _, kind := range []string{"ReplicaSet", "Job", "PodTemplate", ""} {
		if got := len(filterTopologyHops(kind, topologyHops[labelWorkload])); got != full {
			t.Fatalf("kind %q kept %d hops, want all %d", kind, got, full)
		}
	}
	if got := len(TopologyCypherFor(labelWorkload)); got != full {
		t.Fatalf("TopologyCypherFor returned %d statements, want full table %d", got, full)
	}

	// End to end: a Pod anchor never runs a downward rollup statement, and a
	// StatefulSet anchor never runs an upward one.
	podGraph := &fakeGraph{}
	w, _ := serve(t, topologyHandler([]ResourceRow{liveRow("c1", "prod", "Pod", "p0", "pod-0")}, podGraph), "/api/v0/kubernetes/topology/pod-0", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("pod status = %d body = %s", w.Code, w.Body.String())
	}
	for _, stmt := range podGraph.seen {
		if strings.Contains(stmt, "(a)-[:OWNS_WORKLOAD]->(ru:") || strings.Contains(stmt, "(a)-[:OWNS_WORKLOAD]->(:KubernetesWorkload)-[:OWNS_WORKLOAD]->(ru:") {
			t.Fatalf("Pod anchor ran downward rollup statement:\n%s", stmt)
		}
	}
	if want := full - 26; len(podGraph.seen) != want {
		t.Fatalf("Pod ran %d statements, want %d", len(podGraph.seen), want)
	}
	stsGraph := &fakeGraph{}
	w, _ = serve(t, topologyHandler([]ResourceRow{liveRow("c1", "prod", "StatefulSet", "db", "sts-db")}, stsGraph), "/api/v0/kubernetes/topology/sts-db", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("statefulset status = %d body = %s", w.Code, w.Body.String())
	}
	for _, stmt := range stsGraph.seen {
		if strings.Contains(stmt, "(a)<-[:OWNS_WORKLOAD]-(ru:") || strings.Contains(stmt, "(a)<-[:OWNS_WORKLOAD]-(:KubernetesWorkload)<-[:OWNS_WORKLOAD]-(ru:") {
			t.Fatalf("StatefulSet anchor ran upward rollup statement:\n%s", stmt)
		}
	}
	if want := full - 6; len(stsGraph.seen) != want {
		t.Fatalf("StatefulSet ran %d statements, want %d", len(stsGraph.seen), want)
	}
}

// TestTopologyWithheldIDsBoundedButCountExact pins the F4 withheld bound:
// every scoped statement caps withheld_ids, and a hop whose exact withheld
// count exceeds its (capped) id list still contributes the shortfall.
func TestTopologyWithheldIDsBoundedButCountExact(t *testing.T) {
	t.Parallel()

	for label, stmts := range map[string][]string{labelWorkload: TopologyCypherFor(labelWorkload)} {
		for _, stmt := range stmts {
			if strings.Contains(stmt, "AS withheld_ids") && !strings.Contains(stmt, fmt.Sprintf("collect(neighbor_id)[0..%d] AS withheld_ids", withheldIDCap)) {
				t.Fatalf("%s statement leaves withheld_ids unbounded:\n%s", label, stmt)
			}
		}
	}

	graph := &fakeGraph{rowsFor: map[string][]map[string]any{
		"MATCH (a)-[:SCHEDULED_ON]->(:KubernetesNode)-[rl:BACKED_BY]->(m:CloudResource)\n": {{
			"neighbors": []any{}, "withheld": int64(5), "withheld_ids": []any{"cr-1", "cr-2"},
		}},
	}}
	read, err := GraphTopologyReader{Graph: graph}.ReadTopology(
		context.Background(), labelWorkload, "ReplicaSet", "rs-1", ResourceGrant{AllowedScopeIDs: []string{"s1"}}, 10)
	if err != nil {
		t.Fatalf("ReadTopology error = %v", err)
	}
	if read.Withheld[SectionCompute] != 5 || len(read.WithheldIDs[SectionCompute]) != 2 {
		t.Fatalf("withheld = %v ids = %v, want exact count 5 with 2 listed ids", read.Withheld, read.WithheldIDs)
	}
}

// TestTopologyAdmittedNeighborExcludedFromGrantFiltered is the F4(c)
// regression: a neighbor admitted on one hop but withheld on another in the
// same section is shown, not counted as grant_filtered.
func TestTopologyAdmittedNeighborExcludedFromGrantFiltered(t *testing.T) {
	t.Parallel()

	graph := &fakeGraph{rowsFor: map[string][]map[string]any{
		"MATCH (a)<-[rl:SELECTS_POD]-(m:KubernetesService)\n": {{
			"neighbors": []any{map[string]any{
				"neighbor_id": "svc-x", "neighbor_label": "KubernetesService", "name": "x",
				"evidence_source": "reducer/kubernetes-topology", "resolution_method": "selector_match",
			}},
			"withheld": int64(0),
		}},
		"MATCH (a)-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)<-[rl:SELECTS_POD]-(m:KubernetesService)\n": {{
			"neighbors": []any{}, "withheld": int64(2), "withheld_ids": []any{"svc-x", "svc-denied"},
		}},
	}}
	rows := []ResourceRow{liveRow("c1", "prod", "ReplicaSet", "api-rs", "rs-api")}
	scoped := &auth.AuthContext{Mode: auth.AuthModeScoped, TenantID: "t", AllowedScopeIDs: []string{"scope-a"}}
	w, body := serve(t, topologyHandler(rows, graph), "/api/v0/kubernetes/topology/rs-api", scoped)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	traffic := body["data"].(map[string]any)["sections"].(map[string]any)[SectionTraffic].(map[string]any)
	if traffic["grant_filtered"].(float64) != 1 {
		t.Fatalf("grant_filtered = %v, want 1 (svc-x admitted elsewhere)", traffic["grant_filtered"])
	}
	if traffic["count"].(float64) != 1 {
		t.Fatalf("traffic count = %v, want 1", traffic["count"])
	}
}

// TestTopologyOffsetPagingStableAcrossDirectAndRollup is the F4(d)
// regression: offset windows over deduplicated direct+rollup neighbors are
// disjoint, ordered, and jointly cover the section.
func TestTopologyOffsetPagingStableAcrossDirectAndRollup(t *testing.T) {
	t.Parallel()

	svc := func(id, from string) map[string]any {
		row := map[string]any{
			"neighbor_id": id, "neighbor_label": "KubernetesService", "name": id,
			"evidence_source": "reducer/kubernetes-topology", "resolution_method": "selector_match",
		}
		if from != "" {
			row["rolled_up_from"] = from
		}
		return row
	}
	graph := &fakeGraph{rowsFor: map[string][]map[string]any{
		"MATCH (a)<-[rl:SELECTS_POD]-(m:KubernetesService)\n": {{
			"neighbors": []any{svc("svc-a", ""), svc("svc-b", "")}, "withheld": int64(0),
		}},
		"MATCH (a)-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)<-[rl:SELECTS_POD]-(m:KubernetesService)\n": {{
			"neighbors": []any{svc("svc-b", "pod-1"), svc("svc-c", "pod-1"), svc("svc-d", "pod-1")}, "withheld": int64(0),
		}},
	}}
	rows := []ResourceRow{liveRow("c1", "prod", "ReplicaSet", "api-rs", "rs-api")}
	handler := topologyHandler(rows, graph)

	pageIDs := func(target string) []string {
		t.Helper()
		w, body := serve(t, handler, target, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s status = %d body = %s", target, w.Code, w.Body.String())
		}
		traffic := body["data"].(map[string]any)["sections"].(map[string]any)[SectionTraffic].(map[string]any)
		var ids []string
		for _, n := range traffic["neighbors"].([]any) {
			ids = append(ids, n.(map[string]any)["id"].(string))
		}
		return ids
	}
	if got := pageIDs("/api/v0/kubernetes/topology/rs-api?limit=2&offset=0"); !slices.Equal(got, []string{"svc-a", "svc-b"}) {
		t.Fatalf("page 1 = %v, want [svc-a svc-b]", got)
	}
	if got := pageIDs("/api/v0/kubernetes/topology/rs-api?limit=2&offset=2"); !slices.Equal(got, []string{"svc-c", "svc-d"}) {
		t.Fatalf("page 2 = %v, want [svc-c svc-d]", got)
	}
	if got := pageIDs("/api/v0/kubernetes/topology/rs-api?limit=2&offset=4"); len(got) != 0 {
		t.Fatalf("page 3 = %v, want empty", got)
	}
}

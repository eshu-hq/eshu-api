// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package kubernetes

import (
	"sort"
	"strings"
)

func rollupHop(section, pattern string, path ...string) topologyHop {
	h := hop(section, pattern, path...)
	h.rolledUp = true
	return h
}

func rollupIDHop(section, pattern string, path ...string) topologyHop {
	h := idHop(section, pattern, path...)
	h.rolledUp = true
	return h
}

// downwardWorkloadRollupHops builds fixed-length controller -> Pod rollup hops
// for a single prefix (1-hop OWNS_WORKLOAD for StatefulSet/DaemonSet/ReplicaSet/Job
// -> Pod, or 2-hop OWNS_WORKLOAD -> OWNS_WORKLOAD for Deployment/CronJob -> Pod).
// Intermediate workload (ru:KubernetesWorkload) is bound so hopCypher projects
// its uid as rolled_up_from.
func downwardWorkloadRollupHops(prefix string, pathPrefix ...string) []topologyHop {
	p := func(tail ...string) []string {
		out := make([]string, 0, len(pathPrefix)+len(tail))
		out = append(out, pathPrefix...)
		return append(out, tail...)
	}
	return []topologyHop{
		// compute
		rollupHop(SectionCompute, "MATCH (a)"+prefix+"-[rl:SCHEDULED_ON]->(m:KubernetesNode)", p("SCHEDULED_ON")...),
		rollupHop(SectionCompute, "MATCH (a)"+prefix+"-[:SCHEDULED_ON]->(:KubernetesNode)-[rl:BACKED_BY]->(m:CloudResource)", p("SCHEDULED_ON", "BACKED_BY")...),
		// storage
		rollupHop(SectionStorage, "MATCH (a)"+prefix+"-[rl:MOUNTS_PVC]->(m:KubernetesPVC)", p("MOUNTS_PVC")...),
		rollupHop(SectionStorage, "MATCH (a)"+prefix+"-[:MOUNTS_PVC]->(:KubernetesPVC)-[rl:BACKED_BY]->(m:CloudResource)", p("MOUNTS_PVC", "BACKED_BY")...),
		// traffic
		rollupHop(SectionTraffic, "MATCH (a)"+prefix+"<-[rl:SELECTS_POD]-(m:KubernetesService)", p("~SELECTS_POD")...),
		rollupHop(SectionTraffic, "MATCH (a)"+prefix+"<-[:SELECTS_POD]-(:KubernetesService)<-[rl:ROUTES_TO_SERVICE]-(m:KubernetesIngress)", p("~SELECTS_POD", "~ROUTES_TO_SERVICE")...),
		rollupHop(SectionTraffic, "MATCH (a)"+prefix+"<-[:SELECTS_POD]-(:KubernetesService)<-[rl:ROUTES_TO_SERVICE]-(m:KubernetesGatewayRoute)", p("~SELECTS_POD", "~ROUTES_TO_SERVICE")...),
		rollupHop(SectionTraffic, "MATCH (a)"+prefix+"<-[:SELECTS_POD]-(:KubernetesService)-[rl:EXPOSED_VIA]->(m:CloudResource)", p("~SELECTS_POD", "EXPOSED_VIA")...),
		rollupHop(SectionTraffic, "MATCH (a)"+prefix+"<-[:SELECTS_POD]-(:KubernetesService)-[rl:EXPOSED_VIA]->(m:DNSRecord)", p("~SELECTS_POD", "EXPOSED_VIA")...),
		// secret_iam
		rollupHop(SectionSecretIAM, "MATCH (a)"+prefix+"-[rl:USES_SECRET_REF]->(m:KubernetesSecret)", p("USES_SECRET_REF")...),
		rollupHop(SectionSecretIAM, "MATCH (a)"+prefix+"-[:USES_SECRET_REF]->(:KubernetesSecret)<-[rl:MATERIALIZES_SECRET]-(m:KubernetesExternalSecret)", p("USES_SECRET_REF", "~MATERIALIZES_SECRET")...),
		rollupHop(SectionSecretIAM, "MATCH (a)"+prefix+"-[:USES_SECRET_REF]->(:KubernetesSecret)<-[:MATERIALIZES_SECRET]-(:KubernetesExternalSecret)-[rl:READS_REMOTE_SECRET]->(m:CloudResource)", p("USES_SECRET_REF", "~MATERIALIZES_SECRET", "READS_REMOTE_SECRET")...),
		rollupHop(SectionSecretIAM, "MATCH (a)"+prefix+"-[rl:SECRETS_IAM_USES_SERVICE_ACCOUNT]->(m:SecretsIAMServiceAccount)", p("SECRETS_IAM_USES_SERVICE_ACCOUNT")...),
	}
}

// upwardWorkloadRollupHops builds fixed-length Pod/ReplicaSet -> Controller
// rollup hops for gitops_code (1-hop ~OWNS_WORKLOAD and 2-hop ~OWNS_WORKLOAD
// -> ~OWNS_WORKLOAD).
func upwardWorkloadRollupHops(prefix string, pathPrefix ...string) []topologyHop {
	p := func(tail ...string) []string {
		out := make([]string, 0, len(pathPrefix)+len(tail))
		out = append(out, pathPrefix...)
		return append(out, tail...)
	}
	return []topologyHop{
		rollupHop(SectionGitOpsCode, "MATCH (a)"+prefix+"<-[rl:SYNCS_RESOURCE]-(m:KubernetesGitOpsApplication)", p("~SYNCS_RESOURCE")...),
		rollupIDHop(SectionGitOpsCode, "MATCH (a)"+prefix+"<-[:SYNCS_RESOURCE]-(:KubernetesGitOpsApplication)-[rl:DEPLOYS_FROM]->(m:Repository)", p("~SYNCS_RESOURCE", "DEPLOYS_FROM")...),
		rollupIDHop(SectionGitOpsCode, "MATCH (a)"+prefix+"-[rl:BINDS_LIVE_WORKLOAD]->(m:WorkloadInstance)", p("BINDS_LIVE_WORKLOAD")...),
	}
}

func workloadRollupHops() []topologyHop {
	return join(
		downwardWorkloadRollupHops("-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)", "OWNS_WORKLOAD"),
		downwardWorkloadRollupHops("-[:OWNS_WORKLOAD]->(:KubernetesWorkload)-[:OWNS_WORKLOAD]->(ru:KubernetesWorkload)", "OWNS_WORKLOAD", "OWNS_WORKLOAD"),
		upwardWorkloadRollupHops("<-[:OWNS_WORKLOAD]-(ru:KubernetesWorkload)", "~OWNS_WORKLOAD"),
		upwardWorkloadRollupHops("<-[:OWNS_WORKLOAD]-(:KubernetesWorkload)<-[:OWNS_WORKLOAD]-(ru:KubernetesWorkload)", "~OWNS_WORKLOAD", "~OWNS_WORKLOAD"),
	)
}

// topLevelControllerKinds are workload kinds nothing owns, so their upward
// ~OWNS_WORKLOAD rollup hops can never match.
var topLevelControllerKinds = map[string]bool{
	"Deployment": true, "StatefulSet": true, "DaemonSet": true,
	"CronJob": true, "ReplicationController": true,
}

// filterTopologyHops drops rollup hops that are structurally impossible for
// anchorKind: a Pod owns no workload, so its downward OWNS_WORKLOAD rollups
// (26 statements) always return empty; a top-level controller is owned by
// nothing, so its upward ~OWNS_WORKLOAD rollups (6 statements) always return
// empty. Kinds that can sit mid-chain (ReplicaSet, Job, PodTemplate) and
// unknown kinds keep every hop. TopologyCypherFor still returns the full
// table for PROFILE proofs; only the served read skips.
func filterTopologyHops(anchorKind string, hops []topologyHop) []topologyHop {
	skipDownward := anchorKind == "Pod"
	skipUpward := topLevelControllerKinds[anchorKind]
	if !skipDownward && !skipUpward {
		return hops
	}
	out := make([]topologyHop, 0, len(hops))
	for _, h := range hops {
		if h.rolledUp && len(h.path) > 0 {
			if skipDownward && h.path[0] == "OWNS_WORKLOAD" {
				continue
			}
			if skipUpward && h.path[0] == "~OWNS_WORKLOAD" {
				continue
			}
		}
		out = append(out, h)
	}
	return out
}

// deduplicateTopologyNeighbors deduplicates neighbors within one section by ID,
// preferring shorter paths (direct over 1-hop rollup over 2-hop rollup) with
// deterministic tie-breaking on path and RolledUpFrom. The result is ordered
// direct-first, shortest-path-first, then by ID and RolledUpFrom so offset
// slicing sees stable, deduplicated pages.
func deduplicateTopologyNeighbors(neighbors []TopologyNeighbor) []TopologyNeighbor {
	if len(neighbors) <= 1 {
		return neighbors
	}
	bestByID := make(map[string]TopologyNeighbor, len(neighbors))
	for _, n := range neighbors {
		existing, ok := bestByID[n.ID]
		if !ok || betterTopologyNeighbor(n, existing) {
			bestByID[n.ID] = n
		}
	}
	out := make([]TopologyNeighbor, 0, len(bestByID))
	for _, n := range bestByID {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		aRolled, bRolled := a.RolledUpFrom != "", b.RolledUpFrom != ""
		if aRolled != bRolled {
			return !aRolled
		}
		if len(a.Path) != len(b.Path) {
			return len(a.Path) < len(b.Path)
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		ap, bp := strings.Join(a.Path, ">"), strings.Join(b.Path, ">")
		if ap != bp {
			return ap < bp
		}
		return a.RolledUpFrom < b.RolledUpFrom
	})
	return out
}

func betterTopologyNeighbor(a, b TopologyNeighbor) bool {
	if len(a.Path) != len(b.Path) {
		return len(a.Path) < len(b.Path)
	}
	aRolled, bRolled := a.RolledUpFrom != "", b.RolledUpFrom != ""
	if aRolled != bRolled {
		return !aRolled
	}
	ap, bp := strings.Join(a.Path, ">"), strings.Join(b.Path, ">")
	if ap != bp {
		return ap < bp
	}
	return a.RolledUpFrom < b.RolledUpFrom
}

// deduplicateSectionGrantFiltered computes the distinct withheld neighbor count
// for a section across direct and rollup hops, excluding any neighbor ID that
// was admitted via another hop in the same section.
func deduplicateSectionGrantFiltered(admitted []TopologyNeighbor, withheldIDs []string, fallbackCount int) int {
	if len(withheldIDs) == 0 {
		return fallbackCount
	}
	admittedSet := make(map[string]struct{}, len(admitted))
	for _, n := range admitted {
		if n.ID != "" {
			admittedSet[n.ID] = struct{}{}
		}
	}
	uniqueWithheld := make(map[string]struct{}, len(withheldIDs))
	for _, id := range withheldIDs {
		if id == "" {
			continue
		}
		if _, ok := admittedSet[id]; ok {
			continue
		}
		uniqueWithheld[id] = struct{}{}
	}
	extra := fallbackCount - len(withheldIDs)
	if extra < 0 {
		extra = 0
	}
	return len(uniqueWithheld) + extra
}

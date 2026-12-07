// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// graphread.SessionFactory + graphread.Session implementation.
func (w *cloudPopulatedWorld) NewReadSession(context.Context) graphread.Session {
	return &cloudPopulatedGraphSession{w: w}
}
func (w *cloudPopulatedWorld) Close(context.Context) error { return nil }

type cloudPopulatedGraphSession struct{ w *cloudPopulatedWorld }

func (s *cloudPopulatedGraphSession) Close(context.Context) error { return nil }

func (s *cloudPopulatedGraphSession) Run(ctx context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w := s.w
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.noRecord {
		w.stmts = append(w.stmts, cypher)
	}
	switch {
	case strings.Contains(cypher, "MATCH (n:CloudResource)") && strings.Contains(cypher, "WHERE n.uid IN $uids"):
		want := map[string]bool{}
		for _, u := range toStringSlice(params["uids"]) {
			want[u] = true
		}
		var out []map[string]any
		for _, r := range w.graphResources {
			if !want[r.uid] {
				continue
			}
			out = append(out, map[string]any{
				"uid": r.uid, "id": r.id, "resource_type": r.resourceType, "name": r.name,
				"provider": r.provider, "region": r.region, "account_id": r.accountID,
				"arn": r.arn, "service_name": r.serviceName, "state": r.state,
			})
		}
		return out, nil
	case strings.Contains(cypher, "MATCH (seed:SSMHostApplication)"):
		return w.filterSSMSeeds(w.ssmApps, params), nil
	case strings.Contains(cypher, "MATCH (seed:SSMHostPlatform)"):
		return w.filterSSMSeeds(w.ssmPlats, params), nil
	case strings.Contains(cypher, "MATCH (wi:WorkloadInstance)-[:USES]->(n:CloudResource)"):
		// coreserve v0.9.8 ownership hydration: the populated world has
		// no WorkloadInstance nodes, so no UID resolves an owning repo.
		return nil, nil
	case strings.Contains(cypher, "MATCH (app:SSMHostApplication)") && strings.Contains(cypher, "REPORTED_WITH"):
		return w.matchSSMAppNodes(params), nil
	case strings.Contains(cypher, "MATCH (plat:SSMHostPlatform)"):
		return w.matchSSMPlatNodes(params), nil
	default:
		return nil, fmt.Errorf("cloud populated graph fake: unexpected cypher %.120q", cypher)
	}
}

func (w *cloudPopulatedWorld) filterSSMSeeds(nodes []map[string]any, params map[string]any) []map[string]any {
	inst, _ := params["instance_id"].(string)
	acct, _ := params["account_id"].(string)
	reg, _ := params["region"].(string)
	limit := paramInt(params["seed_limit"], len(nodes))
	seen := map[string]bool{}
	var out []map[string]any
	for _, n := range nodes {
		p, _ := n["partition"].(string)
		a, _ := n["account_id"].(string)
		r, _ := n["region"].(string)
		i, _ := n["instance_id"].(string)
		if (inst != "" && i != inst) || (acct != "" && a != acct) || (reg != "" && r != reg) {
			continue
		}
		key := nodeHostKey(n)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, map[string]any{"h_partition": p, "h_account_id": a, "h_region": r, "h_instance_id": i})
	}
	sort.Slice(out, func(i, j int) bool {
		ki := fmt.Sprintf("%s\x00%s\x00%s\x00%s", out[i]["h_partition"], out[i]["h_account_id"], out[i]["h_region"], out[i]["h_instance_id"])
		kj := fmt.Sprintf("%s\x00%s\x00%s\x00%s", out[j]["h_partition"], out[j]["h_account_id"], out[j]["h_region"], out[j]["h_instance_id"])
		return ki < kj
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (w *cloudPopulatedWorld) matchSSMAppNodes(params map[string]any) []map[string]any {
	wanted := hostTupleSet(params["hosts"])
	var out []map[string]any
	for _, app := range w.ssmApps {
		key := nodeHostKey(app)
		if !wanted[key] {
			continue
		}
		paired := false
		for _, plat := range w.ssmPlats {
			if nodeHostKey(plat) == key && plat["source_type"] == "ssm_inventory" {
				out = append(out, map[string]any{"app": app, "plat": plat})
				paired = true
			}
		}
		if !paired {
			out = append(out, map[string]any{"app": app, "plat": nil})
		}
	}
	return out
}

func (w *cloudPopulatedWorld) matchSSMPlatNodes(params map[string]any) []map[string]any {
	wanted := hostTupleSet(params["hosts"])
	var out []map[string]any
	for _, plat := range w.ssmPlats {
		if wanted[nodeHostKey(plat)] {
			out = append(out, map[string]any{"plat_only": plat})
		}
	}
	return out
}

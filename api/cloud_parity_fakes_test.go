// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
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

// database/sql/driver.Connector + Driver + Conn implementation.
func (w *cloudPopulatedWorld) Connect(context.Context) (driver.Conn, error) {
	return &cloudPopulatedPGConn{w: w}, nil
}
func (w *cloudPopulatedWorld) Driver() driver.Driver { return cloudPopulatedPGDriver{w: w} }

type cloudPopulatedPGDriver struct{ w *cloudPopulatedWorld }

func (d cloudPopulatedPGDriver) Open(string) (driver.Conn, error) {
	return &cloudPopulatedPGConn{w: d.w}, nil
}

type cloudPopulatedPGConn struct{ w *cloudPopulatedWorld }

func (*cloudPopulatedPGConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (*cloudPopulatedPGConn) Close() error              { return nil }
func (*cloudPopulatedPGConn) Begin() (driver.Tx, error) { return cloudFakePGTx{}, nil }
func (*cloudPopulatedPGConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return cloudFakePGTx{}, nil
}
func (*cloudPopulatedPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c *cloudPopulatedPGConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	w := c.w
	switch {
	case strings.Contains(query, "SELECT EXISTS"):
		return &cloudSingleValueRows{col: "exists", val: false}, nil
	case strings.Contains(query, "WITH identity_facts"):
		// coreserve v0.9.8 enrichment facts probe (identity_facts plus
		// drift_multi_facts UNION): the populated world carries no
		// source-fact or ARN matches, so enrichment resolves empty and
		// the page renders exactly the pre-enrichment rows.
		return &cloudMatrixRows{cols: []string{
			"row_kind", "match_key", "management_origin", "owning_repo_id",
			"terraform_state_address", "drift_config_scope_id",
			"state_backend_kind", "state_locator_hash", "attributes",
		}}, nil
	case strings.Contains(query, "reducer_cloud_resource_identity"):
		return w.queryCloudInventory(query, args)
	case strings.Contains(query, "FROM graph_node_owner"):
		return w.queryCloudResourceIdentities(query, args)
	case strings.Contains(query, "aws_ssm_host_application"):
		return w.querySSMActiveFacts(query, args)
	case strings.Contains(query, "FROM fact_records AS fact"):
		return w.queryRuntimeDrift(query, args)
	default:
		return nil, fmt.Errorf("cloud populated pg fake: unexpected sql %.120q", query)
	}
}

func (w *cloudPopulatedWorld) queryCloudInventory(query string, args []driver.NamedValue) (driver.Rows, error) {
	prov := boundStr(query, args, "fact_records.payload->>'provider' = $")
	orig := boundStr(query, args, "fact_records.payload->>'management_origin' = $")
	scope := boundStr(query, args, "(fact_records.scope_id = $")
	acct := boundStr(query, args, "fact_records.payload->>'account_id' = $")
	limit := argInt(args, len(args)-2, 51)
	offset := argInt(args, len(args)-1, 0)

	var matched []cloudInventoryFactRow
	for _, f := range w.inventoryFacts {
		if !w.isActive(f.scopeID, f.generationID, f.tombstone) {
			continue
		}
		if (prov != "" && f.payload["provider"] != prov) ||
			(orig != "" && f.payload["management_origin"] != orig) ||
			(scope != "" && f.scopeID != scope && f.payload["scope_id"] != scope) ||
			(acct != "" && f.payload["account_id"] != acct) {
			continue
		}
		matched = append(matched, f)
	}
	sort.Slice(matched, func(i, j int) bool {
		ui, _ := matched[i].payload["cloud_resource_uid"].(string)
		uj, _ := matched[j].payload["cloud_resource_uid"].(string)
		if ui != uj {
			return ui < uj
		}
		return matched[i].factID < matched[j].factID
	})
	matched = sliceWindow(matched, offset, limit)
	rows := make([][]driver.Value, 0, len(matched))
	for _, f := range matched {
		b, err := json.Marshal(map[string]any{
			"fact_id": f.factID, "fact_kind": f.factKind, "scope_id": f.scopeID,
			"generation_id": f.generationID, "source_system": f.sourceSystem,
			"observed_at": f.observedAt, "payload": f.payload,
		})
		if err != nil {
			return nil, err
		}
		rows = append(rows, []driver.Value{b})
	}
	return &cloudMatrixRows{cols: []string{"payload"}, rows: rows}, nil
}

func (w *cloudPopulatedWorld) queryCloudResourceIdentities(query string, args []driver.NamedValue) (driver.Rows, error) {
	prov := boundStr(query, args, "owner.winning_row->>'collector_kind' = $")
	rtype := boundStr(query, args, "owner.winning_row->>'resource_type' = $")
	reg := boundStr(query, args, "owner.winning_row->>'region' = $")
	acct := boundStr(query, args, "owner.winning_row->>'account_id' = $")
	if strings.Contains(query, "owner.uid = ANY") {
		// coreserve v0.9.8 enrichment target probe: the populated owner
		// rows carry no source-fact, ARN, origin, repo, or state-address
		// metadata, so every target resolves with empty enrichment keys.
		rows := make([][]driver.Value, 0, len(w.ownerRows))
		for _, r := range w.ownerRows {
			if !w.isActive(r.scopeID, r.generationID, r.tombstone) {
				continue
			}
			rows = append(rows, []driver.Value{r.uid, r.resourceType, "", "", "", "", ""})
		}
		return &cloudMatrixRows{cols: []string{
			"uid", "resource_type", "source_fact_id", "arn",
			"management_origin", "owning_repo_id", "terraform_state_address",
		}, rows: rows}, nil
	}
	afterType, afterID := boundPair(query, args, "(owner.winning_row->>'resource_type', owner.uid) > ($")
	limit := argInt(args, len(args)-1, 51)

	var matched []cloudOwnerRow
	for _, r := range w.ownerRows {
		if !w.isActive(r.scopeID, r.generationID, r.tombstone) {
			continue
		}
		if (prov != "" && r.collectorKind != prov) || (rtype != "" && r.resourceType != rtype) ||
			(reg != "" && r.region != reg) || (acct != "" && r.accountID != acct) {
			continue
		}
		if afterID != "" && (r.resourceType < afterType || (r.resourceType == afterType && r.uid <= afterID)) {
			continue
		}
		matched = append(matched, r)
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].resourceType != matched[j].resourceType {
			return matched[i].resourceType < matched[j].resourceType
		}
		return matched[i].uid < matched[j].uid
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	rows := make([][]driver.Value, 0, len(matched))
	for _, r := range matched {
		rows = append(rows, []driver.Value{r.uid, r.resourceType})
	}
	return &cloudMatrixRows{cols: []string{"uid", "resource_type"}, rows: rows}, nil
}

func (w *cloudPopulatedWorld) querySSMActiveFacts(query string, args []driver.NamedValue) (driver.Rows, error) {
	inst := boundStr(query, args, "fact_records.payload->>'instance_id' = $")
	acct := boundStr(query, args, "fact_records.payload->>'account_id' = $")
	reg := boundStr(query, args, "fact_records.payload->>'region' = $")
	hostBudget := argInt(args, len(args)-1, 100)

	var matched []cloudSSMFactRow
	for _, f := range w.ssmFacts {
		if !w.isActive(f.scopeID, f.generationID, f.tombstone) {
			continue
		}
		if (inst != "" && f.payload["instance_id"] != inst) ||
			(acct != "" && f.payload["account_id"] != acct) ||
			(reg != "" && f.payload["region"] != reg) {
			continue
		}
		matched = append(matched, f)
	}
	sort.Slice(matched, func(i, j int) bool {
		ki, kj := nodeHostKey(matched[i].payload), nodeHostKey(matched[j].payload)
		if ki != kj {
			return ki < kj
		}
		return matched[i].factID < matched[j].factID
	})
	rows := make([][]driver.Value, 0, len(matched))
	hostsSeen := map[string]bool{}
	for _, f := range matched {
		hk := nodeHostKey(f.payload)
		if !hostsSeen[hk] {
			if len(hostsSeen) >= hostBudget {
				continue
			}
			hostsSeen[hk] = true
		}
		b, err := json.Marshal(map[string]any{
			"fact_id": f.factID, "fact_kind": f.factKind, "scope_id": f.scopeID,
			"generation_id": f.generationID, "is_tombstone": f.tombstone, "payload": f.payload,
		})
		if err != nil {
			return nil, err
		}
		rows = append(rows, []driver.Value{b})
	}
	return &cloudMatrixRows{cols: []string{"envelope"}, rows: rows}, nil
}

func (w *cloudPopulatedWorld) queryRuntimeDrift(query string, args []driver.NamedValue) (driver.Rows, error) {
	kindsRaw, _ := args[0].Value.(string)
	scope := boundStr(query, args, "fact.scope_id = $")
	prov := boundStr(query, args, "fact.payload->>'provider' = $")
	uid := boundStr(query, args, "fact.payload->>'cloud_resource_uid' = $")

	var matched []cloudDriftFactRow
	for _, f := range w.driftFacts {
		if !w.isActive(f.scopeID, f.generationID, f.tombstone) {
			continue
		}
		if kindsRaw != "" && !strings.Contains(kindsRaw, f.factKind) {
			continue
		}
		if (scope != "" && f.scopeID != scope) || (prov != "" && f.payload["provider"] != prov) ||
			(uid != "" && f.payload["cloud_resource_uid"] != uid) {
			continue
		}
		matched = append(matched, f)
	}
	if strings.Contains(query, "SELECT\n    COUNT(*)") {
		return &cloudSingleValueRows{col: "count", val: int64(len(matched))}, nil
	}
	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].observedAt.Equal(matched[j].observedAt) {
			return matched[i].observedAt.After(matched[j].observedAt)
		}
		return matched[i].factID < matched[j].factID
	})
	limit := argInt(args, len(args)-2, 100)
	offset := argInt(args, len(args)-1, 0)
	matched = sliceWindow(matched, offset, limit)
	rows := make([][]driver.Value, 0, len(matched))
	for _, f := range matched {
		b, err := json.Marshal(f.payload)
		if err != nil {
			return nil, err
		}
		rows = append(rows, []driver.Value{
			f.factKind, f.factID, f.scopeID, f.generationID, f.sourceSystem, f.observedAt, b,
		})
	}
	return &cloudMatrixRows{
		cols: []string{"fact_kind", "fact_id", "scope_id", "generation_id", "source_system", "observed_at", "payload"},
		rows: rows,
	}, nil
}

type cloudMatrixRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *cloudMatrixRows) Columns() []string { return r.cols }
func (*cloudMatrixRows) Close() error        { return nil }
func (r *cloudMatrixRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func boundStr(query string, args []driver.NamedValue, prefix string) string {
	idx, ok := boundIndexAfter(query, prefix)
	if !ok || idx < 1 || idx > len(args) {
		return ""
	}
	s, _ := args[idx-1].Value.(string)
	return s
}

func boundPair(query string, args []driver.NamedValue, prefix string) (string, string) {
	pos := strings.Index(query, prefix)
	if pos < 0 {
		return "", ""
	}
	rest := query[pos+len(prefix):]
	comma := strings.Index(rest, ", $")
	if comma < 0 {
		return "", ""
	}
	i1, err1 := strconv.Atoi(rest[:comma])
	end2 := strings.IndexByte(rest[comma+3:], ')')
	if end2 < 0 || err1 != nil {
		return "", ""
	}
	i2, err2 := strconv.Atoi(rest[comma+3 : comma+3+end2])
	if err2 != nil || i1 < 1 || i1 > len(args) || i2 < 1 || i2 > len(args) {
		return "", ""
	}
	s1, _ := args[i1-1].Value.(string)
	s2, _ := args[i2-1].Value.(string)
	return s1, s2
}

func boundIndexAfter(query, prefix string) (int, bool) {
	pos := strings.Index(query, prefix)
	if pos < 0 {
		return 0, false
	}
	rest := query[pos+len(prefix):]
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(rest[:end])
	return n, err == nil
}

func argInt(args []driver.NamedValue, idx, def int) int {
	if idx < 0 || idx >= len(args) {
		return def
	}
	switch v := args[idx].Value.(type) {
	case int64:
		return int(v)
	case int:
		return v
	default:
		return def
	}
}

func paramInt(v any, def int) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	default:
		return def
	}
}

func toStringSlice(v any) []string {
	s, _ := v.([]string)
	return s
}

func hostTupleSet(raw any) map[string]bool {
	out := map[string]bool{}
	items, _ := raw.([]map[string]any)
	for _, h := range items {
		out[nodeHostKey(h)] = true
	}
	return out
}

func nodeHostKey(m map[string]any) string {
	return fmt.Sprintf("%s\x00%s\x00%s\x00%s", m["partition"], m["account_id"], m["region"], m["instance_id"])
}

func sliceWindow[T any](items []T, offset, limit int) []T {
	if offset >= len(items) {
		return nil
	}
	items = items[offset:]
	if len(items) > limit {
		return items[:limit]
	}
	return items
}

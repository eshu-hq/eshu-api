// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

const (
	goal5PrimaryRepoID   = "repo:github:acme/payments"
	goal5IsolatedRepoID  = "repo:github:acme/other"
	goal5PrimaryScopeID  = "vault:prod-cluster"
	goal5IsolatedScopeID = "vault:other-cluster"
)

var goal5ForbiddenVaultColumns = []string{
	"secret_value",
	"token",
	"lease",
	"credential",
	"bound_service_accounts",
	"fencing_token",
	"updated_at",
}

// goal5FakeDB answers the Goal 5 PostgreSQL read-model queries
// (vault_inventory_current, work_items_current, and documentation
// fact_records) for hermetic coreserve parity and scoped-token tests.
type goal5FakeDB struct {
	mu      sync.Mutex
	stmts   []string
	queries atomic.Int64
}

func (d *goal5FakeDB) record(query string) {
	d.queries.Add(1)
	d.mu.Lock()
	d.stmts = append(d.stmts, query)
	d.mu.Unlock()
}

func (d *goal5FakeDB) queriesWith(sub string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, s := range d.stmts {
		if strings.Contains(s, sub) {
			out = append(out, s)
		}
	}
	return out
}

func (d *goal5FakeDB) Connect(context.Context) (driver.Conn, error) {
	return goal5FakeConn{d: d}, nil
}

func (d *goal5FakeDB) Driver() driver.Driver { return goal5FakeDriver{d: d} }

type goal5FakeDriver struct{ d *goal5FakeDB }

func (f goal5FakeDriver) Open(string) (driver.Conn, error) { return goal5FakeConn(f), nil }

type goal5FakeConn struct{ d *goal5FakeDB }

func (goal5FakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("goal5 fake: no prepare")
}
func (goal5FakeConn) Close() error { return nil }
func (goal5FakeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("goal5 fake: no tx")
}
func (goal5FakeConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c goal5FakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.d.record(query)
	switch {
	case strings.Contains(query, "FROM vault_inventory_current"):
		return goal5VaultInventoryRows(args), nil
	case strings.Contains(query, "FROM work_items_current"):
		return goal5WorkItemsRows(query, args), nil
	case strings.Contains(query, "FROM fact_records"):
		return goal5DocumentationRows(args), nil
	case strings.Contains(query, "FROM ingestion_scopes"):
		return &goal5GenericRows{cols: []string{"scope_id", "active_generation_id", "status"}}, nil
	case strings.Contains(query, "FROM scope_generations"):
		return &goal5GenericRows{cols: []string{"generation_id", "status"}}, nil
	default:
		return nil, errors.New("goal5 fake: unexpected SQL: " + query)
	}
}

func goal5ArgsContain(args []driver.NamedValue, needle string) bool {
	for _, a := range args {
		switch v := a.Value.(type) {
		case string:
			if strings.Contains(v, needle) {
				return true
			}
		case []byte:
			if strings.Contains(string(v), needle) {
				return true
			}
		default:
			if strings.Contains(fmt.Sprint(v), needle) {
				return true
			}
		}
	}
	return false
}

func goal5VaultInventoryRows(args []driver.NamedValue) driver.Rows {
	cols := []string{
		"scope_id", "entity_kind", "entity_key", "generation_id", "fact_id",
		"vault_cluster_id", "namespace", "mount_path", "auth_method", "engine_type",
		"role_name", "policy_name", "kv_path", "group_name", "entity_name", "alias_name",
		"capabilities", "policy_names", "bound_service_account_join_keys",
		"bound_namespaces", "configured_roles", "rules", "rule_count", "metadata",
		"observed_at",
	}
	if goal5ArgsContain(args, goal5IsolatedScopeID) {
		return &goal5GenericRows{cols: cols}
	}
	obs := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	return &goal5GenericRows{
		cols: cols,
		rows: [][]driver.Value{{
			goal5PrimaryScopeID, "auth_role", "vault-role:payments", "gen-1", "fact-vault-1",
			"prod-cluster", "admin", "auth/kubernetes/", "kubernetes", "",
			"payments-role", "", "", "", "", "",
			`{"read"}`, `{"payments-ro"}`, `{"sajk-1"}`,
			`{"payments"}`, `{}`, `[]`, int64(0),
			`{"mount_join_key":"mount-1","policy_join_keys":["pol-1"]}`,
			obs,
		}},
	}
}

func goal5WorkItemsRows(query string, args []driver.NamedValue) driver.Rows {
	cols := []string{
		"scope_id", "provider", "provider_work_item_id", "work_item_key",
		"generation_id", "fact_id", "project_key", "project_name", "issue_type",
		"status", "priority", "resolution", "summary", "source_url", "parent_key",
		"epic_key", "sprint_name", "sprint_state", "labels", "components",
		"fix_versions", "subtask_keys", "issue_links", "linked_repository_ids",
		"external_links", "created_at", "updated_at", "resolved_at", "observed_at",
	}
	if goal5ArgsContain(args, goal5IsolatedRepoID) || goal5ArgsContain(args, "MISSING-999") {
		return &goal5GenericRows{cols: cols}
	}
	if strings.Contains(query, "work_item_key = ") && !goal5ArgsContain(args, "PROJ-123") {
		return &goal5GenericRows{cols: cols}
	}
	obs := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	return &goal5GenericRows{
		cols: cols,
		rows: [][]driver.Value{{
			"jira:proj:PROJ", "jira", "10001", "PROJ-123",
			"gen-1", "fact-wi-1", "PROJ", "Payments", "Bug",
			"In Progress", "High", "", "Fix checkout timeout", "https://jira.example/browse/PROJ-123", "",
			"PROJ-10", "Sprint 42", "active", `{"payments"}`, `{"api"}`,
			`{"v1.2.0"}`, `{}`,
			`[{"link_type":"blocks","direction":"outward","target_work_item_key":"PROJ-124"}]`,
			`{"` + goal5PrimaryRepoID + `"}`,
			`[{"url":"https://github.com/acme/payments/pull/42","linked_repository_id":"` + goal5PrimaryRepoID + `"},{"url":"https://github.com/acme/other/pull/9","linked_repository_id":"` + goal5IsolatedRepoID + `"}]`,
			obs, obs, nil, obs,
		}},
	}
}

func goal5DocumentationRows(args []driver.NamedValue) driver.Rows {
	cols := []string{"payload"}
	if goal5ArgsContain(args, goal5IsolatedRepoID) {
		return &goal5GenericRows{cols: cols}
	}
	rowJSON := `{"fact_id":"fact-doc-1","fact_kind":"documentation_section","scope_id":"doc:confluence:OPS","generation_id":"gen-1","source_system":"confluence","source_uri":"https://confluence.example/pages/1","source_record_id":"1","observed_at":"2026-12-14T12:00:00Z","payload":{"document_id":"doc-1","section_id":"sec-1","title":"Payments Runbook","heading_text":"Failover","content":"Restart checkout worker","space_key":"OPS","document_class":"runbook","source_system":"confluence","repo_id":"` + goal5PrimaryRepoID + `"}}`
	return &goal5GenericRows{
		cols: cols,
		rows: [][]driver.Value{{[]byte(rowJSON)}},
	}
}

type goal5GenericRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *goal5GenericRows) Columns() []string { return r.cols }
func (*goal5GenericRows) Close() error        { return nil }
func (r *goal5GenericRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func newGoal5CoreMux(t *testing.T, db *goal5FakeDB, scoped localquery.ScopedTokenResolver) (http.Handler, localquery.CoreServeDeps) {
	t.Helper()
	sqlDB := sql.OpenDB(db)
	t.Cleanup(func() { _ = sqlDB.Close() })
	deps := localquery.CoreServeDeps{
		DB:                        sqlDB,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		ScopedTokenResolver:       scoped,
		Governance:                localquery.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   localquery.QueryProfile("production"),
		GraphBackend:              localquery.GraphBackendNeo4j,
	}
	mux, err := localquery.NewCoreServeMux(deps)
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux, deps
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// repositoryRetirementsVersionConnector is a fake database/sql
// connector that answers the D5 server_version_num read with version
// and refuses every other statement as an unreachable store. The
// hermetic suite stubs only the D5 seam this way; validation-only
// requests never reach the store side. One type serves as connector,
// driver, and conn so no conversion copies the version.
type repositoryRetirementsVersionConnector struct{ version int64 }

func (c repositoryRetirementsVersionConnector) Connect(context.Context) (driver.Conn, error) {
	return c, nil
}

func (c repositoryRetirementsVersionConnector) Driver() driver.Driver {
	return c
}

func (c repositoryRetirementsVersionConnector) Open(string) (driver.Conn, error) {
	return c, nil
}

func (c repositoryRetirementsVersionConnector) Prepare(string) (driver.Stmt, error) {
	return nil, io.ErrUnexpectedEOF
}

func (c repositoryRetirementsVersionConnector) Close() error { return nil }

func (c repositoryRetirementsVersionConnector) Begin() (driver.Tx, error) {
	return nil, io.ErrUnexpectedEOF
}

func (c repositoryRetirementsVersionConnector) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "server_version_num") {
		return &repositoryRetirementsVersionRows{version: c.version}, nil
	}
	return nil, driver.ErrBadConn
}

// repositoryRetirementsVersionRows is the single version row.
type repositoryRetirementsVersionRows struct {
	version int64
	done    bool
}

func (r *repositoryRetirementsVersionRows) Columns() []string { return []string{"server_version_num"} }

func (r *repositoryRetirementsVersionRows) Close() error { return nil }

func (r *repositoryRetirementsVersionRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = r.version
	return nil
}

// repositoryRetirementsGuardRig boots the configured ON
// repository-retirements lane with core's real mount over a counting
// writer DB, and returns the served chain, the server (so a caller can
// replace the host injector), and the store-contact counter.
func repositoryRetirementsGuardRig(t *testing.T) (http.Handler, *api.Server, *atomic.Int64) {
	t.Helper()
	var connects atomic.Int64
	db := sql.OpenDB(countingConnector{&connects})
	t.Cleanup(func() { _ = db.Close() })
	srv := api.NewServer("key")
	getenv := repositoryRetirementsEnv("true", nil)
	version := func(context.Context, *sql.DB) (int, error) { return 180007, nil }
	h, err := repositoryRetirementsBootWith(srv, passingRuntime(t, srv, getenv), getenv, adminMutationManifest,
		func(mux *http.ServeMux, deps coreserve.AdminMutationDeps) error {
			deps.DB = db
			return coreserve.MountAdminRepositoryRetirements(mux, deps)
		}, version)
	if err != nil {
		t.Fatalf("boot error = %v", err)
	}
	return h, srv, &connects
}

// TestRepositoryRetirementsLaneMountKeepsCoreGuard pins that the
// mounted retirements handler carries core's RequireSharedPrincipal
// guard. The other ON tests inject the shared auth context, so they
// would pass with an unguarded handler; here the host injector adds
// nothing, and core's own guard must answer its 503 (not the lane's
// unconfigured 503) before any store contact. The paired case injects
// the shared context and shows the same counting store is reached, so
// a zero count is a real signal.
func TestRepositoryRetirementsLaneMountKeepsCoreGuard(t *testing.T) {
	t.Parallel()

	h, srv, connects := repositoryRetirementsGuardRig(t)
	srv.WithAdminMutationAuthContext(func(ctx context.Context) context.Context { return ctx })
	rec := retireServe(h, repositoryRetirementsPath, repositoryRetirementsBody)
	body := rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(body, "admin mutation authorization context is not configured") {
		t.Fatalf("no shared context = %d %q, want core's guard 503", rec.Code, body)
	}
	if strings.Contains(body, `"reason":"unconfigured"`) {
		t.Fatalf("answered the lane's unconfigured 503, not core's guard: %s", body)
	}
	if n := connects.Load(); n != 0 {
		t.Fatalf("store contacts = %d behind the guard, want 0", n)
	}

	h2, _, connects2 := repositoryRetirementsGuardRig(t)
	rec2 := retireServe(h2, repositoryRetirementsPath, `{not json`)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("shared context validation = %d %q, want core's 400", rec2.Code, rec2.Body.String())
	}
	if connects2.Load() != 0 {
		t.Fatalf("validation contacted the store %d times, want 0: the 400 must precede the store", connects2.Load())
	}
	bare := http.NewServeMux()
	if err := coreserve.MountAdminRepositoryRetirements(bare, coreserve.AdminMutationDeps{}); err != nil {
		t.Fatalf("bare mount = %v, want core's POST-only mount", err)
	}
	getRec := httptest.NewRecorder()
	bare.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, repositoryRetirementsPath, nil))
	if getRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET on the mount = %d %q, want 405", getRec.Code, getRec.Body.String())
	}
}

// TestRepositoryRetirementsLaneRegistryMissRefusesBoot pins the only
// boot refusal: a pinned coreserve whose registry lists no
// repository-retirements manifest. The error names the operation and
// its flag.
func TestRepositoryRetirementsLaneRegistryMissRefusesBoot(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key")
	getenv := repositoryRetirementsEnv("true", nil)
	miss := func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool) {
		return coreserve.AdminMutationOperation{}, false
	}
	_, err := repositoryRetirementsBootWith(srv, passingRuntime(t, srv, getenv), getenv, miss, coreserve.MountAdminRepositoryRetirements, repositoryRetirementsServerVersion)
	if err == nil || !strings.Contains(err.Error(), "repository-retirements manifest") || !strings.Contains(err.Error(), repositoryRetirementsFlag) {
		t.Fatalf("registry miss = %v, want a boot refusal naming the manifest and %s", err, repositoryRetirementsFlag)
	}
}

// TestRepositoryRetirementsLaneOperationNamesAgree pins the op identity
// core's registry, the host table, and the writer families share, plus
// the measured shape of the row this lane mounts: one POST route with
// audits, 105 grants, the 40 DELETE tables (eshu#12937 dropped
// fact_work_items DELETE once row locks replaced LOCK TABLE; eshu#12944
// dropped fact_work_item_leases SELECT and DELETE when dual-writes were
// removed), exactly one sequence row, and no replay-ledger,
// governance-audit, lease-mirror, or tombstone-delete row.
func TestRepositoryRetirementsLaneOperationNamesAgree(t *testing.T) {
	t.Parallel()

	if string(api.AdminMutationRepositoryRetirements) != string(coreserve.AdminMutationRepositoryRetirements) {
		t.Fatalf("api op %q != coreserve op %q", api.AdminMutationRepositoryRetirements, coreserve.AdminMutationRepositoryRetirements)
	}
	if manifest, ok := adminMutationManifest(coreserve.AdminMutationRepositoryRetirements); !ok {
		t.Fatal("coreserve lists no repository_retirements operation")
	} else {
		if manifest.Method != "POST" || manifest.Path != "/api/v0/admin/repository-retirements" || !manifest.Audits {
			t.Fatalf("retirements manifest route = %s %s audits=%v", manifest.Method, manifest.Path, manifest.Audits)
		}
		if len(manifest.Grants) != 105 {
			t.Fatalf("retirements manifest has %d grants, want 105", len(manifest.Grants))
		}
		deletes := map[string]bool{}
		sequences := 0
		for _, g := range manifest.Grants {
			if string(g.Privilege) == "DELETE" {
				if string(g.Kind) != "table" || g.Table == "" {
					t.Fatalf("DELETE row is not a table row: %+v", g)
				}
				if g.Table == "repository_retirements" {
					t.Fatal("manifest DELETEs the tombstone table: the role must never erase a tombstone")
				}
				deletes[g.Table] = true
			}
			if string(g.Kind) == "sequence" {
				sequences++
				if g.Table != "container_image_identity_activation_epoch_seq" {
					t.Fatalf("sequence row names %q, want container_image_identity_activation_epoch_seq", g.Table)
				}
			}
			for _, forbidden := range []string{"admin_replay_requests", "governance_audit_events", "fact_work_item_leases"} {
				if g.Table == forbidden {
					t.Fatalf("manifest names forbidden table %q", forbidden)
				}
			}
		}
		wantDeletes := []string{
			"code_fingerprint_band", "code_function_fingerprint", "collector_generation_dead_letters",
			"config_artifact_fence_pending", "config_artifact_paths", "content_entities",
			"content_file_ref_delta_bases", "content_file_ref_deltas", "content_file_references",
			"content_files", "crossplane_satisfied_by_redrive_state", "crossplane_satisfied_by_redrive_target_ledger",
			"function_graph_ids", "function_sources",
			"function_summaries", "infra_resource_entities", "infra_resource_entity_dirty_repos",
			"ingestion_scopes", "package_manifest_consumption_key_dirty_scopes", "package_manifest_consumption_keys",
			"package_registry_identity_keys", "projection_decision_evidence", "projection_decisions",
			"reducer_readiness_waits", "reducer_waiting_items", "relationship_candidates",
			"relationship_evidence_facts", "relationship_generations", "relationship_reference_candidate_keys",
			"repository_content_coverage_summaries", "repository_refs", "repository_reindex_requests", "repository_selection_observations",
			"security_alert_reconciliation_keys", "service_materialization_generations", "shared_projection_intents",
			"shared_projection_unroutable_intents", "supply_chain_impact_asset_dirty_triggers", "supply_chain_impact_scope_pass_state",
			"supply_chain_impact_write_admission",
		}
		if len(deletes) != len(wantDeletes) {
			t.Fatalf("DELETE tables = %d, want %d: %v", len(deletes), len(wantDeletes), deletes)
		}
		for _, table := range wantDeletes {
			if !deletes[table] {
				t.Fatalf("DELETE set lacks %q", table)
			}
		}
		if sequences != 1 {
			t.Fatalf("sequence rows = %d, want exactly 1", sequences)
		}
	}
	if adminMutationWirers[api.AdminMutationRepositoryRetirements] == nil {
		t.Fatal("repository_retirements has no registered wirer (eshu-hq/eshu-api#333 owns it)")
	}
}

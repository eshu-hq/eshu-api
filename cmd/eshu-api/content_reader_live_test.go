// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// TestContentReaderLive is the content reader lane's least-privilege
// live proof (epic eshu-hq/eshu-api#69 content section; ruling on #69,
// comment 7397169629): a scratch database bootstrapped by core at the
// pinned parent, readiness-function EXECUTE revoked from PUBLIC, and
// one login role holding exactly contentread.Grants. The role probes
// compatible through the real reader runtime, reads every granted
// column, and runs every readiness function (sufficiency). Withholding
// any one column, function, or the schema USAGE fails that read with
// 42501 and probes incompatible naming exactly it (necessity). Every
// write shape is 42501. A superuser and a read-only primary are refused
// at connect, as is a role whose grant is missing, so flipped ON routes
// answer the local 503. It needs ESHU_TEST_PG_DSN naming a superuser on a
// throwaway cluster; the live-postgres-content CI job selects it by
// name and fails on a skip.
func TestContentReaderLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the content reader proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	for _, fn := range contentReadinessFunctions {
		db.exec(t, "REVOKE EXECUTE ON FUNCTION "+fn+" FROM PUBLIC")
	}
	grants := pgpools.ReadGrants()
	role := db.createLoginRole(t, "cr", grants)

	t.Run("manifest role probes compatible through the runtime", func(t *testing.T) {
		reader, missing := contentRuntimeSource(t, db.roleDSN(role, "auto"))
		if len(missing) != 0 || reader == nil || reader.DB == nil {
			t.Fatalf("source = (%v, %v), want a probed-compatible reader", reader, missing)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var user, searchPath string
		var inRecovery bool
		if err := reader.DB.QueryRowContext(ctx, `SELECT current_user, current_setting('search_path'), pg_is_in_recovery()`).Scan(&user, &searchPath, &inRecovery); err != nil {
			t.Fatalf("identity query: %v", err)
		}
		if user != role.name || searchPath != "public" || inRecovery {
			t.Fatalf("session = user %q search_path %q in_recovery %v, want the reader role on the primary in public", user, searchPath, inRecovery)
		}
	})

	t.Run("every granted column reads and every readiness function runs", func(t *testing.T) {
		for _, mode := range readerPlanCacheModes {
			for _, g := range grants {
				var q string
				switch g.Kind {
				case coreserve.AdminMutationObjectTable:
					q = "SELECT " + strings.Join(g.Columns, ", ") + " FROM " + g.Schema + "." + g.Table
				case coreserve.AdminMutationObjectFunction:
					q = "SELECT " + g.Schema + "." + g.Table + "()"
				default:
					continue
				}
				// A readiness function may raise 55000 (indexes not
				// ready) on a fresh corpus: that is the function
				// running, never a privilege failure.
				if got := db.sqlStateAsMode(t, role, mode, q); got != "" && got != "55000" {
					t.Fatalf("[%s] %s = %s, want success", mode, q, got)
				}
			}
		}
	})

	t.Run("each withheld column or function is 42501 and probes incompatible", func(t *testing.T) {
		for _, g := range laneGrants(t, "content") {
			switch g.Kind {
			case coreserve.AdminMutationObjectTable:
				for _, column := range g.Columns {
					short := withoutColumn(grants, g.Table, coreserve.AdminMutationPrivilegeSelect, column)
					assertContentWithheld(t, db, short, "SELECT "+column+" FROM "+g.Schema+"."+g.Table, g.Table+"."+column+" SELECT")
				}
			case coreserve.AdminMutationObjectFunction:
				short := withoutGrantRow(grants, g)
				assertContentWithheld(t, db, short, "SELECT "+g.Schema+"."+g.Table+"()", "function "+g.Table)
			case coreserve.AdminMutationObjectSchema:
				short := withoutGrantRow(grants, g)
				assertContentWithheld(t, db, short, "SELECT repo_id FROM public.content_files", "schema public")
			}
		}
	})

	t.Run("the role holds no write privilege", func(t *testing.T) {
		denied := []string{`CREATE TABLE public.content_live_probe (i int)`}
		for table, column := range map[string]string{
			"content_files": "content", "content_entities": "source_cache",
			"ingestion_scopes": "payload", "content_substring_index_state": "state",
		} {
			denied = append(denied,
				`INSERT INTO `+table+` DEFAULT VALUES`,
				`UPDATE `+table+` SET `+column+` = `+column,
				`DELETE FROM `+table,
				`TRUNCATE `+table)
		}
		for _, q := range denied {
			if got := db.sqlStateAs(t, role, q); got != sqlStateDenied {
				t.Errorf("%s as the reader = %q, want %s", q, got, sqlStateDenied)
			}
		}
	})

	t.Run("superuser is refused at connect", func(t *testing.T) {
		_, missing := contentRuntimeSource(t, db.dsn("", "", map[string]string{"sslmode": "disable"}))
		if len(missing) != 1 || !strings.Contains(missing[0], "reason=connect_superuser") {
			t.Fatalf("missing = %v, want the superuser refusal", missing)
		}
	})

	t.Run("read-only primary is refused at connect", func(t *testing.T) {
		ro := db.createLoginRole(t, "cro", grants)
		db.exec(t, "ALTER ROLE "+ro.name+" SET default_transaction_read_only = on")
		_, missing := contentRuntimeSource(t, db.roleDSN(ro, "auto"))
		if len(missing) != 1 || !strings.Contains(missing[0], "reason=connect_read_only") {
			t.Fatalf("missing = %v, want the read-only refusal", missing)
		}
	})

	t.Run("a missing grant or revoked EXECUTE leaves the lane unconfigured", func(t *testing.T) {
		weak := db.createLoginRole(t, "crw", grants)
		db.exec(t, "REVOKE EXECUTE ON FUNCTION public.eshu_require_content_lower_trgm_index_ready() FROM "+weak.name)
		reader, missing := contentRuntimeSource(t, db.roleDSN(weak, "auto"))
		if reader != nil || len(missing) != 1 || !strings.Contains(missing[0], "incompatible (missing: function eshu_require_content_lower_trgm_index_ready)") {
			t.Fatalf("source = (%v, %v), want the revoked function as the one missing piece", reader, missing)
		}
		source := func() (*contentReader, []string, error) { return reader, missing, nil }
		log, logs := jsonBootLog()
		srv := api.NewServer(contentLiveKey)
		built := 0
		build := func(func(string) string, string, *sql.DB, *coreserve.Instruments, *slog.Logger) (http.Handler, error) {
			built++
			return http.NotFoundHandler(), nil
		}
		if err := applyContentCompute(srv, bootEnv(contentBootEnv(nil)), contentLiveKey, source, build, log); err != nil {
			t.Fatalf("applyContentCompute: %v", err)
		}
		if built != 0 || !strings.Contains(logs.String(), `"library_ready":false`) {
			t.Fatalf("built %d, logs %s: want no library (every flipped ON route answers the local 503)", built, logs.String())
		}
	})

	// Runs last: it swaps a census table for a same-named view for its
	// duration and restores the table before it returns.
	t.Run("a same-named view in place of a census table probes incompatible", func(t *testing.T) {
		const table = "content_substring_index_state"
		db.exec(t, "ALTER TABLE public."+table+" RENAME TO "+table+"_live_base")
		db.exec(t, "CREATE VIEW public."+table+" AS SELECT * FROM public."+table+"_live_base")
		defer func() {
			db.exec(t, "DROP VIEW public."+table)
			db.exec(t, "ALTER TABLE public."+table+"_live_base RENAME TO "+table)
		}()
		// The role holds every census grant and the view carries the
		// table's name, so only the relation kind can fail the probe.
		r := db.createLoginRole(t, "crv", grants)
		report, err := contentProbeAs(t, db, r)
		if err != nil || report.Verdict != pgpools.VerdictIncompatible || !slices.Equal(report.Missing, []string{"table " + table}) {
			t.Fatalf("view in place of %s: Probe = (%+v, %v), want incompatible naming only the table", table, report, err)
		}
	})
}

// contentRuntimeSource runs one real reader runtime over dsn and returns
// its reader or missing pieces; a boot refusal fails the test.
func contentRuntimeSource(t *testing.T, dsn string) (*contentReader, []string) {
	t.Helper()
	log, _ := bootLog()
	srv := api.NewServer(contentLiveKey)
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	getenv := bootEnv(map[string]string{pgpools.ReadDSNEnv: dsn})
	stagePGPools(t, b, srv, getenv, log)
	rt := newContentReaderRuntime(b, srv, getenv, log)
	reader, missing, err := rt.source()
	if err != nil {
		t.Fatalf("source refused the boot: %v", err)
	}
	return reader, missing
}

// assertContentWithheld builds a role from short, runs q as it (42501
// expected), and probes it (incompatible naming exactly want).
func assertContentWithheld(t *testing.T, db *retireLiveDB, short []coreserve.AdminMutationGrant, q, want string) {
	t.Helper()
	r := db.createLoginRole(t, "crn", short)
	if got := db.sqlStateAs(t, r, q); got != sqlStateDenied {
		t.Errorf("without %s: %s = %q, want %s", want, q, got, sqlStateDenied)
	}
	report, err := contentProbeAs(t, db, r)
	if err != nil || report.Verdict != pgpools.VerdictIncompatible || !slices.Contains(report.Missing, want) {
		t.Errorf("without %s: Probe = (%+v, %v), want incompatible naming it", want, report, err)
	}
}

// withoutGrantRow returns grants minus every row equal in kind, schema,
// table, and privilege to row.
func withoutGrantRow(grants []coreserve.AdminMutationGrant, row coreserve.AdminMutationGrant) []coreserve.AdminMutationGrant {
	return slices.DeleteFunc(slices.Clone(grants), func(g coreserve.AdminMutationGrant) bool {
		return g.Kind == row.Kind && g.Schema == row.Schema && g.Table == row.Table && g.Privilege == row.Privilege
	})
}

// contentProbeAs runs contentread.Probe on a fresh pool logged in as r.
func contentProbeAs(t *testing.T, db *retireLiveDB, r liveRole) (pgpools.Report, error) {
	t.Helper()
	pool, err := sql.Open("pgx", db.roleDSN(r, "auto"))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	defer func() { _ = pool.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return pgpools.ProbeRead(ctx, pool)
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestSemanticSearchReadGrantsLive(t *testing.T) {
	baseDSN := os.Getenv("ESHU_TEST_PG_DSN")
	if baseDSN == "" {
		t.Skip("ESHU_TEST_PG_DSN not set")
	}

	adminDB, scratchDSN := createScratchSearchDB(t, baseDSN)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	suffix := randomHexSuffix(t)
	role := "search_ro_" + suffix
	password := "pw_" + suffix
	createTestRole(t, ctx, adminDB, role, password, "NOSUPERUSER NOCREATEDB NOCREATEROLE")
	grantAllCensus(t, ctx, adminDB, role)

	roleDSN := dsnWithCredentials(t, scratchDSN, role, password)
	cfg, err := LoadConfig(func(k string) string {
		if k == DSNEnv {
			return roleDSN
		}
		return ""
	})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	readerDB, err := Open(cfg, OpenOptions{})
	if err != nil {
		t.Fatalf("Open readerDB: %v", err)
	}
	t.Cleanup(func() { _ = readerDB.Close() })

	t.Run("exact 10 tables and 64-way partitioned terms probe compatible without schema_migrations", func(t *testing.T) {
		report, err := Probe(ctx, readerDB)
		if err != nil {
			t.Fatalf("Probe: %v", err)
		}
		if report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("got %+v; want compatible", report)
		}
	})

	t.Run("zero write privileges", func(t *testing.T) {
		writes := []string{
			`INSERT INTO public.ingestion_scopes (scope_id, scope_kind, observed_at) VALUES ('s1', 'repository', now())`,
			`UPDATE public.ingestion_scopes SET scope_kind = 'other'`,
			`DELETE FROM public.fact_records`,
			`TRUNCATE public.eshu_search_index_stats`,
			`CREATE TABLE public.unauthorized_search_write (i int)`,
		}
		for _, stmt := range writes {
			assertSQLStateDenied(t, ctx, readerDB, stmt, "write statement "+stmt)
		}
	})

	t.Run("necessity sweep across schema and every column of all 10 tables", func(t *testing.T) {
		if _, err := adminDB.ExecContext(ctx, fmt.Sprintf(`REVOKE USAGE ON SCHEMA public FROM "%s"`, role)); err != nil {
			t.Fatalf("revoke schema usage: %v", err)
		}
		assertSQLStateDenied(t, ctx, readerDB, `SELECT scope_id FROM public.ingestion_scopes LIMIT 0`, "without schema public USAGE")
		rep, err := Probe(ctx, readerDB)
		if err != nil {
			t.Fatalf("Probe without schema USAGE: %v", err)
		}
		if rep.Verdict != VerdictIncompatible || !slices.Equal(rep.Missing, []string{"schema public"}) {
			t.Fatalf("without schema USAGE got %+v", rep)
		}
		if _, err := adminDB.ExecContext(ctx, fmt.Sprintf(`GRANT USAGE ON SCHEMA public TO "%s"`, role)); err != nil {
			t.Fatalf("re-grant schema usage: %v", err)
		}

		for _, g := range Grants()[1:] {
			for _, col := range g.Columns {
				if _, err := adminDB.ExecContext(ctx, fmt.Sprintf(`REVOKE SELECT (%s) ON TABLE public.%s FROM "%s"`, col, g.Table, role)); err != nil {
					t.Fatalf("revoke %s.%s: %v", g.Table, col, err)
				}
				assertSQLStateDenied(t, ctx, readerDB, fmt.Sprintf(`SELECT %s FROM public.%s LIMIT 0`, col, g.Table), "revoked "+g.Table+"."+col)
				rep, err := Probe(ctx, readerDB)
				if err != nil {
					t.Fatalf("Probe missing %s.%s: %v", g.Table, col, err)
				}
				want := g.Table + "." + col
				if rep.Verdict != VerdictIncompatible || !slices.Equal(rep.Missing, []string{want}) {
					t.Fatalf("revoked %s: got %+v; want incompatible [%s]", want, rep, want)
				}
				if _, err := adminDB.ExecContext(ctx, fmt.Sprintf(`GRANT SELECT (%s) ON TABLE public.%s TO "%s"`, col, g.Table, role)); err != nil {
					t.Fatalf("re-grant %s.%s: %v", g.Table, col, err)
				}
			}
		}
	})

	t.Run("rejects view masquerading as table and non-pg_catalog jsonb document domain", func(t *testing.T) {
		altAdmin, altDSN := createScratchSearchDB(t, baseDSN)
		altRole := "search_alt_" + suffix
		createTestRole(t, ctx, altAdmin, altRole, password, "NOSUPERUSER NOCREATEDB NOCREATEROLE")

		if _, err := altAdmin.ExecContext(ctx, `DROP TABLE public.eshu_search_index_terms CASCADE`); err != nil {
			t.Fatalf("drop terms: %v", err)
		}
		if _, err := altAdmin.ExecContext(ctx, `CREATE VIEW public.eshu_search_index_terms AS SELECT ''::text AS scope_id, ''::text AS generation_id, ''::text AS document_id, ''::text AS term_key, ''::text AS term, 0::integer AS term_frequency`); err != nil {
			t.Fatalf("create fake view: %v", err)
		}
		if _, err := altAdmin.ExecContext(ctx, `CREATE DOMAIN public.custom_doc_jsonb AS pg_catalog.jsonb`); err != nil {
			t.Fatalf("create domain: %v", err)
		}
		if _, err := altAdmin.ExecContext(ctx, `ALTER TABLE public.eshu_search_index_documents ALTER COLUMN document TYPE public.custom_doc_jsonb`); err != nil {
			t.Fatalf("alter document type: %v", err)
		}
		grantAllCensus(t, ctx, altAdmin, altRole)

		altCfg, err := LoadConfig(func(k string) string {
			if k == DSNEnv {
				return dsnWithCredentials(t, altDSN, altRole, password)
			}
			return ""
		})
		if err != nil {
			t.Fatalf("LoadConfig alt: %v", err)
		}
		altReader, err := Open(altCfg, OpenOptions{})
		if err != nil {
			t.Fatalf("Open altReader: %v", err)
		}
		t.Cleanup(func() { _ = altReader.Close() })

		rep, err := Probe(ctx, altReader)
		if err != nil {
			t.Fatalf("Probe altReader: %v", err)
		}
		wantMissing := []string{"eshu_search_index_documents.document", "table eshu_search_index_terms"}
		if rep.Verdict != VerdictAbsent || !slices.Equal(rep.Missing, wantMissing) {
			t.Fatalf("got %+v; want absent with %v", rep, wantMissing)
		}
	})

	t.Run("superuser and read-only session refused at connect", func(t *testing.T) {
		suCfg, err := LoadConfig(func(k string) string {
			if k == DSNEnv {
				return scratchDSN
			}
			return ""
		})
		if err != nil {
			t.Fatalf("LoadConfig superuser: %v", err)
		}
		suDB, err := Open(suCfg, OpenOptions{})
		if err != nil {
			t.Fatalf("Open suDB: %v", err)
		}
		t.Cleanup(func() { _ = suDB.Close() })
		if err := pingShouldFailConnect(ctx, suDB); err != nil {
			t.Fatalf("superuser connect check: %v", err)
		}

		roRole := "search_ronly_" + suffix
		createTestRole(t, ctx, adminDB, roRole, password, "NOSUPERUSER NOCREATEDB NOCREATEROLE")
		grantAllCensus(t, ctx, adminDB, roRole)
		if _, err := adminDB.ExecContext(ctx, fmt.Sprintf(`ALTER ROLE "%s" SET default_transaction_read_only = on`, roRole)); err != nil {
			t.Fatalf("set default_transaction_read_only: %v", err)
		}
		roCfg, err := LoadConfig(func(k string) string {
			if k == DSNEnv {
				return dsnWithCredentials(t, scratchDSN, roRole, password)
			}
			return ""
		})
		if err != nil {
			t.Fatalf("LoadConfig read-only role: %v", err)
		}
		roDB, err := Open(roCfg, OpenOptions{})
		if err != nil {
			t.Fatalf("Open roDB: %v", err)
		}
		t.Cleanup(func() { _ = roDB.Close() })
		if err := pingShouldFailConnect(ctx, roDB); err != nil {
			t.Fatalf("read-only primary connect check: %v", err)
		}
	})
}

func assertSQLStateDenied(t *testing.T, ctx context.Context, db *sql.DB, stmt, label string) {
	t.Helper()
	_, err := db.ExecContext(ctx, stmt)
	if err == nil {
		t.Fatalf("%s (%q) succeeded; want SQLSTATE 42501", label, stmt)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("%s (%q) error = %v; want SQLSTATE 42501", label, stmt, err)
	}
}

func pingShouldFailConnect(ctx context.Context, db *sql.DB) error {
	err := db.PingContext(ctx)
	if err == nil {
		return errors.New("PingContext succeeded; want refusal")
	}
	var ce *ConnectError
	if !errors.As(err, &ce) {
		return fmt.Errorf("err = %T (%v); want *ConnectError", err, err)
	}
	return nil
}

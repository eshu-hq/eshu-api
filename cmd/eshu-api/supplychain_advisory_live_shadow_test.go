// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// requireSupplyShadowJSONBDomain pins the namespace half of the
// boot probe's payload shape check against a real catalog: in its
// own scratch database, fact_records.payload is retyped to a user
// domain public.jsonb over text. The domain shares the typname
// 'jsonb', so a typname-only probe reads compatible, boots
// store-ready, and then fails at request time (the store SQL's
// jsonb operators do not exist on the domain). The probe must
// instead judge the column incompatible under its closed census
// vocabulary, and the boot must answer the advisory routes with
// the local 503 while the static contract still serves.
func requireSupplyShadowJSONBDomain(t *testing.T, base string) {
	t.Helper()
	db := newRetireLiveDB(t, base)
	reader := db.createLoginRole(t, "scs", slices.Concat(pgpools.ReadGrants(), coreserve.AdminMutationSchemaProbeGrants()))
	db.exec(t, `CREATE DOMAIN public.jsonb AS text`)
	// Views, trigger WHEN clauses, extended statistics, and
	// indexes built over the payload column block the retype (at
	// this pin: the container_image_identity_current_supports
	// view, the package_manifest_consumption_keys_dirty_*
	// triggers, and four fact_records_*_stats objects); the
	// scratch database is dropped whole, so they need no restore.
	db.exec(t, `DO $$
DECLARE r record;
BEGIN
    FOR r IN SELECT DISTINCT s.stxname, n.nspname
             FROM pg_statistic_ext AS s
             JOIN pg_namespace AS n ON n.oid = s.stxnamespace
             JOIN pg_depend AS d ON d.objid = s.oid AND d.classid = 'pg_statistic_ext'::regclass
             JOIN pg_attribute AS a ON a.attrelid = d.refobjid AND a.attnum = d.refobjsubid
             WHERE a.attname = 'payload'
               AND (
                   d.refobjid = 'public.fact_records'::regclass
                   OR d.refobjid IN (
                       SELECT inhrelid FROM pg_inherits WHERE inhparent = 'public.fact_records'::regclass
                   )
               )
    LOOP
        EXECUTE 'DROP STATISTICS IF EXISTS ' || quote_ident(r.nspname) || '.' || quote_ident(r.stxname);
    END LOOP;
END $$`)
	db.exec(t, `DO $$
DECLARE r record;
BEGIN
    FOR r IN SELECT DISTINCT t.tgname, t.tgrelid::regclass AS relname
             FROM pg_trigger AS t
             JOIN pg_depend AS d ON d.objid = t.oid AND d.classid = 'pg_trigger'::regclass
             JOIN pg_attribute AS a ON a.attrelid = d.refobjid AND a.attnum = d.refobjsubid
             WHERE NOT t.tgisinternal
               AND t.tgparentid = 0
               AND a.attname = 'payload'
               AND (
                   t.tgrelid = 'public.fact_records'::regclass
                   OR t.tgrelid IN (
                       SELECT inhrelid FROM pg_inherits WHERE inhparent = 'public.fact_records'::regclass
                   )
               )
    LOOP
        EXECUTE 'DROP TRIGGER IF EXISTS ' || quote_ident(r.tgname) || ' ON ' || r.relname;
    END LOOP;
END $$`)
	db.exec(t, `DO $$
DECLARE r record;
BEGIN
    FOR r IN SELECT DISTINCT view_schema, view_name
             FROM information_schema.view_column_usage
             WHERE table_schema = 'public' AND table_name = 'fact_records'
               AND column_name = 'payload'
    LOOP
        EXECUTE 'DROP VIEW IF EXISTS ' || quote_ident(r.view_schema) || '.' || quote_ident(r.view_name) || ' CASCADE';
    END LOOP;
END $$`)
	db.exec(t, `DO $$
DECLARE r record;
BEGIN
    FOR r IN SELECT idx.indexname
             FROM pg_indexes AS idx
             JOIN pg_class AS c ON c.relname = idx.tablename
             JOIN pg_namespace AS n ON n.oid = c.relnamespace AND n.nspname = idx.schemaname
             WHERE idx.schemaname = 'public'
               AND idx.indexdef LIKE '%payload%'
               AND (
                   c.oid = 'public.fact_records'::regclass
                   OR c.oid IN (
                       SELECT inhrelid FROM pg_inherits WHERE inhparent = 'public.fact_records'::regclass
                   )
               )
             ORDER BY (c.oid = 'public.fact_records'::regclass) DESC, idx.indexname
    LOOP
        EXECUTE 'DROP INDEX IF EXISTS public.' || quote_ident(r.indexname);
    END LOOP;
END $$`)
	db.exec(t, `ALTER TABLE fact_records ALTER COLUMN payload TYPE public.jsonb USING payload::text`)

	pool, err := sql.Open("pgx", db.roleDSN(reader, "auto"))
	if err != nil {
		t.Fatalf("open reader pool: %v", err)
	}
	defer func() { _ = pool.Close() }()
	report, err := pgpools.ProbeRead(db.ctx, pool)
	if err != nil {
		t.Fatalf("Probe over the shadow-domain database: %v", err)
	}
	// Since L-CIMG the dropped container view is itself a census
	// object, so the verdict files absent (that view) alongside the
	// mis-shaped payload column; before L-CIMG it filed
	// incompatible. Either way the payload column must be named and
	// the verdict must not be compatible.
	if report.Verdict == pgpools.VerdictCompatible {
		t.Errorf("Probe verdict = %q (missing %v), want a non-compatible verdict for a payload column of domain public.jsonb", report.Verdict, report.Missing)
	}
	if !slices.Contains(report.Missing, "fact_records.payload SELECT") {
		t.Errorf("Probe missing = %v, want it to name fact_records.payload", report.Missing)
	}
	for _, m := range report.Missing {
		if m != "schema public" && !strings.HasPrefix(m, "table ") && !strings.Contains(m, ".") {
			t.Errorf("Probe missing entry %q leaves the closed census vocabulary", m)
		}
	}

	b, logs := bootRetireLane(t, supplyLiveEnv(db.roleDSN(reader, "auto"), nil))
	if strings.Contains(logs.String(), `"store_ready":true`) {
		t.Fatalf("shadow-domain boot wired store-ready; logs:\n%s", logs.String())
	}
	if rec := bootServeScanner(b.api, "key"); rec.Code != http.StatusOK {
		t.Errorf("scanner over the shadow-domain database = %d, want the local 200", rec.Code)
	}
	for _, target := range []string{
		"/api/v0/supply-chain/advisories?limit=10",
		"/api/v0/supply-chain/vulnerabilities/CVE-2024-0001",
	} {
		if rec := bootScannerIdentical(b.handler, "key", target, ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s over the shadow-domain database = %d %q, want the boot-time local 503", target, rec.Code, rec.Body.String())
		}
	}
}

// requireSupplyFactStarDomainFamily proves SELECT (domain_family) is
// required for supplyread's Graph-wired runtime-environment evidence
// path (SELECT fact.* FROM fact_records AS fact): with the full
// census the star-select succeeds; revoking SELECT (domain_family)
// denies SELECT fact.* with 42501 and flips supplyread.Probe
// incompatible naming only fact_records.domain_family.
func requireSupplyFactStarDomainFamily(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	const factStarQuery = `SELECT fact.* FROM fact_records AS fact LIMIT 0`
	if got := db.sqlStateAs(t, reader, factStarQuery); got != "" {
		t.Fatalf("full-census SELECT fact.* = %s, want success", got)
	}
	db.exec(t, `REVOKE SELECT (domain_family) ON TABLE public.fact_records FROM "`+reader.name+`"`)
	t.Cleanup(func() {
		db.exec(t, `GRANT SELECT (domain_family) ON TABLE public.fact_records TO "`+reader.name+`"`)
	})
	if got := db.sqlStateAs(t, reader, factStarQuery); got != sqlStateDenied {
		t.Fatalf("revoked domain_family SELECT fact.* = %q, want %s", got, sqlStateDenied)
	}
	pool, err := sql.Open("pgx", db.roleDSN(reader, "auto"))
	if err != nil {
		t.Fatalf("open reader pool: %v", err)
	}
	defer func() { _ = pool.Close() }()
	report, err := pgpools.ProbeRead(db.ctx, pool)
	if err != nil {
		t.Fatalf("Probe with revoked domain_family: %v", err)
	}
	if report.Verdict != pgpools.VerdictIncompatible || !slices.Equal(report.Missing, []string{"fact_records.domain_family SELECT"}) {
		t.Fatalf("Probe with revoked domain_family = (%s, %v), want incompatible naming only fact_records.domain_family", report.Verdict, report.Missing)
	}
}

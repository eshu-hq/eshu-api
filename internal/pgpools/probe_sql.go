// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

// probeQuery is the single statement every role probe runs over its
// own session. Inputs are census constants only:
//
//	$1-$4   (schema, table, column, privilege) quadruples; an empty
//	        column is a table-level row judged by has_table_privilege.
//	$5-$7   (schema, function, identity-arguments) function rows.
//	$8-$9   (schema, sequence) sequence rows.
//	$10-$12 (schema, table, privilege) forbidden sentinel rows.
//	$13     arbiter table names (AdminWrite only).
//
// It returns (kind, name, present, granted, shaped) rows: one per
// schema, table, quadruple, function, and sequence, then the excess
// block. Display names stay unqualified in public and qualify with
// the schema anywhere else.
//
// Table shape: relkind 'r'/'p', with exactly one exception --
// container_image_identity_current_supports in public must be a
// security-invoker view (relkind 'v'), because only then do the
// reader's own underlying grants gate the read. The branches are
// name-exclusive. Tables named in $13 must additionally carry the
// ON CONFLICT arbiter unique index the suppression upsert needs: a
// live, ready, immediate, non-partial 2-key unique index on
// (domain_family, fact_id) for fact_records, single-key on
// work_item_id for fact_work_items, single-key on scope_id for the
// rest. Column shape: payload and winning_row columns, and
// kubernetes_live_objects_current.labels (the one labels column
// jsonb operators read; work_items_current.labels is text[]), must
// be pg_catalog.jsonb (the namespace check keeps a same-named user
// domain from passing and failing later on jsonb operators).
//
// Every object resolves through pg_catalog joins to an OID and the
// privilege functions take that OID: on PostgreSQL 18 the text forms
// raise "permission denied for schema" without USAGE and raise on an
// absent object, which would file a failed probe where the Report
// contract names the missing piece (#712).
//
// The excess block judges, per census table: SELECT/INSERT/UPDATE on
// a non-census column, DELETE not in the census, TRUNCATE, MAINTAIN,
// and owner membership; per census schema CREATE; the nine role rows
// (five pg_roles attributes over the member closure, fail-closed,
// four predefined escalation memberships); and one row per forbidden
// sentinel check. Privileges count held directly or through any
// member role, inherited or not, so a NOINHERIT group reachable by
// SET ROLE files excess. That is what enforces zero write grants on
// Read, zero UPDATE/DELETE on governance_audit_events everywhere
// (neither is ever censused), and DELETE only where censused
// (identity_local_auth_attempts on AuthWrite).
const probeQuery = `
WITH want AS (
    SELECT w.schema_name, w.table_name, w.column_name, w.privilege_name
    FROM unnest($1::text[], $2::text[], $3::text[], $4::text[]) AS w(schema_name, table_name, column_name, privilege_name)
),
rel AS (
    SELECT DISTINCT want.schema_name, want.table_name, c.oid AS relid, c.relkind, c.reloptions, c.relowner
    FROM want
    LEFT JOIN pg_catalog.pg_namespace AS n ON n.nspname = want.schema_name
    LEFT JOIN pg_catalog.pg_class AS c ON c.relnamespace = n.oid AND c.relname = want.table_name
),
all_schemas AS (
    SELECT schema_name FROM want
    UNION SELECT f.schema_name FROM unnest($5::text[]) AS f(schema_name)
    UNION SELECT q.schema_name FROM unnest($8::text[]) AS q(schema_name)
),
forb AS (
    SELECT f.schema_name, f.table_name, f.privilege_name, c.oid AS relid
    FROM unnest($10::text[], $11::text[], $12::text[]) AS f(schema_name, table_name, privilege_name)
    LEFT JOIN pg_catalog.pg_namespace AS n ON n.nspname = f.schema_name
    LEFT JOIN pg_catalog.pg_class AS c ON c.relnamespace = n.oid AND c.relname = f.table_name
)
SELECT DISTINCT 'schema', s.schema_name, TRUE,
       COALESCE((SELECT has_schema_privilege(n.oid, 'USAGE') FROM pg_catalog.pg_namespace AS n WHERE n.nspname = s.schema_name), FALSE), TRUE
FROM all_schemas AS s
UNION ALL
SELECT 'table',
       CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END,
       rel.relid IS NOT NULL, TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            WHEN rel.schema_name = 'public' AND rel.table_name = 'container_image_identity_current_supports'
                 THEN rel.relkind = 'v' AND 'security_invoker=true' = ANY(COALESCE(rel.reloptions, '{}'::text[]))
            ELSE rel.relkind IN ('r', 'p')
                 AND (rel.table_name <> ALL($13::text[]) OR CASE rel.table_name
                     WHEN 'fact_records' THEN EXISTS (
                         SELECT 1 FROM pg_catalog.pg_index AS i
                         WHERE i.indrelid = rel.relid AND i.indisunique AND i.indisvalid AND i.indisready
                           AND i.indimmediate AND i.indpred IS NULL AND i.indnkeyatts = 2
                           AND ((i.indkey[0] = (SELECT a.attnum FROM pg_catalog.pg_attribute AS a WHERE a.attrelid = rel.relid AND a.attname = 'domain_family' AND NOT a.attisdropped)
                                 AND i.indkey[1] = (SELECT a.attnum FROM pg_catalog.pg_attribute AS a WHERE a.attrelid = rel.relid AND a.attname = 'fact_id' AND NOT a.attisdropped))
                             OR (i.indkey[0] = (SELECT a.attnum FROM pg_catalog.pg_attribute AS a WHERE a.attrelid = rel.relid AND a.attname = 'fact_id' AND NOT a.attisdropped)
                                 AND i.indkey[1] = (SELECT a.attnum FROM pg_catalog.pg_attribute AS a WHERE a.attrelid = rel.relid AND a.attname = 'domain_family' AND NOT a.attisdropped))))
                     ELSE EXISTS (
                         SELECT 1 FROM pg_catalog.pg_index AS i
                         WHERE i.indrelid = rel.relid AND i.indisunique AND i.indisvalid AND i.indisready
                           AND i.indimmediate AND i.indpred IS NULL AND i.indnkeyatts = 1
                           AND i.indkey[0] = (SELECT a.attnum FROM pg_catalog.pg_attribute AS a
                                              WHERE a.attrelid = rel.relid AND NOT a.attisdropped
                                                AND a.attname = CASE rel.table_name WHEN 'fact_work_items' THEN 'work_item_id' ELSE 'scope_id' END))
                 END)
       END
FROM rel
UNION ALL
SELECT 'column',
       (CASE WHEN want.schema_name = 'public' THEN want.table_name ELSE want.schema_name || '.' || want.table_name END)
           || (CASE WHEN want.column_name = '' THEN '' ELSE '.' || want.column_name END) || ' ' || want.privilege_name,
       CASE WHEN want.column_name = '' THEN rel.relid IS NOT NULL ELSE a.attnum IS NOT NULL END,
       CASE WHEN want.column_name = '' THEN COALESCE(has_table_privilege(rel.relid, want.privilege_name), FALSE)
            WHEN a.attnum IS NULL THEN FALSE
            ELSE has_column_privilege(rel.relid, a.attnum, want.privilege_name) END,
       CASE WHEN want.column_name NOT IN ('payload', 'winning_row', 'labels') THEN TRUE
            WHEN want.column_name = 'labels' AND want.table_name <> 'kubernetes_live_objects_current' THEN TRUE
            ELSE COALESCE(t.typname = 'jsonb' AND t.typnamespace = 'pg_catalog'::regnamespace, FALSE) END
FROM want
JOIN rel ON rel.schema_name = want.schema_name AND rel.table_name = want.table_name
LEFT JOIN pg_catalog.pg_attribute AS a ON a.attrelid = rel.relid AND a.attname = want.column_name AND NOT a.attisdropped
LEFT JOIN pg_catalog.pg_type AS t ON t.oid = a.atttypid
UNION ALL
SELECT 'function', f.func_name, p.oid IS NOT NULL,
       CASE WHEN p.oid IS NULL THEN FALSE ELSE has_function_privilege(p.oid, 'EXECUTE') END, TRUE
FROM unnest($5::text[], $6::text[], $7::text[]) AS f(schema_name, func_name, func_args)
LEFT JOIN pg_catalog.pg_namespace AS n ON n.nspname = f.schema_name
LEFT JOIN pg_catalog.pg_proc AS p ON p.pronamespace = n.oid AND p.proname = f.func_name
    AND pg_catalog.pg_get_function_identity_arguments(p.oid) = f.func_args
UNION ALL
SELECT 'sequence', q.seq_name, c.oid IS NOT NULL,
       CASE WHEN c.oid IS NULL THEN FALSE ELSE has_sequence_privilege(c.oid, 'USAGE') END,
       COALESCE(c.relkind = 'S', FALSE)
FROM unnest($8::text[], $9::text[]) AS q(schema_name, seq_name)
LEFT JOIN pg_catalog.pg_namespace AS n ON n.nspname = q.schema_name
LEFT JOIN pg_catalog.pg_class AS c ON c.relnamespace = n.oid AND c.relname = q.seq_name
UNION ALL
SELECT 'excess', 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' SELECT', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE ELSE EXISTS (
           SELECT 1 FROM pg_catalog.pg_attribute AS ea
           WHERE ea.attrelid = rel.relid AND ea.attnum > 0 AND NOT ea.attisdropped
             AND (has_column_privilege(rel.relid, ea.attnum, 'SELECT') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_column_privilege(mr.oid, rel.relid, ea.attnum, 'SELECT')))
             AND NOT EXISTS (SELECT 1 FROM want AS w WHERE w.schema_name = rel.schema_name AND w.table_name = rel.table_name AND w.column_name = ea.attname AND w.privilege_name = 'SELECT')
       ) END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' INSERT', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE ELSE EXISTS (
           SELECT 1 FROM pg_catalog.pg_attribute AS ea
           WHERE ea.attrelid = rel.relid AND ea.attnum > 0 AND NOT ea.attisdropped
             AND (has_column_privilege(rel.relid, ea.attnum, 'INSERT') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_column_privilege(mr.oid, rel.relid, ea.attnum, 'INSERT')))
             AND NOT EXISTS (SELECT 1 FROM want AS w WHERE w.schema_name = rel.schema_name AND w.table_name = rel.table_name AND w.column_name = ea.attname AND w.privilege_name = 'INSERT')
       ) END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' UPDATE', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE ELSE EXISTS (
           SELECT 1 FROM pg_catalog.pg_attribute AS ea
           WHERE ea.attrelid = rel.relid AND ea.attnum > 0 AND NOT ea.attisdropped
             AND (has_column_privilege(rel.relid, ea.attnum, 'UPDATE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_column_privilege(mr.oid, rel.relid, ea.attnum, 'UPDATE')))
             AND NOT EXISTS (SELECT 1 FROM want AS w WHERE w.schema_name = rel.schema_name AND w.table_name = rel.table_name AND w.column_name = ea.attname AND w.privilege_name = 'UPDATE')
       ) END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' DELETE', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE (has_table_privilege(rel.relid, 'DELETE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'DELETE')))
                 AND NOT EXISTS (SELECT 1 FROM want AS w WHERE w.schema_name = rel.schema_name AND w.table_name = rel.table_name AND w.privilege_name = 'DELETE')
       END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' TRUNCATE', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'TRUNCATE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'TRUNCATE'))
       END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END) || ' MAINTAIN', TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE
            ELSE has_table_privilege(rel.relid, 'MAINTAIN') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, rel.relid, 'MAINTAIN'))
       END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'owner table ' || (CASE WHEN rel.schema_name = 'public' THEN rel.table_name ELSE rel.schema_name || '.' || rel.table_name END), TRUE,
       CASE WHEN rel.relid IS NULL THEN FALSE ELSE COALESCE(pg_has_role(rel.relowner, 'MEMBER'), FALSE) END, TRUE
FROM rel
UNION ALL
SELECT 'excess', 'schema ' || s.schema_name || ' CREATE', TRUE,
       COALESCE((SELECT has_schema_privilege(n.oid, 'CREATE') OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_schema_privilege(mr.oid, n.oid, 'CREATE')) FROM pg_catalog.pg_namespace AS n WHERE n.nspname = s.schema_name), FALSE), TRUE
FROM all_schemas AS s
UNION ALL
SELECT 'excess', 'role rolsuper', TRUE,
       COALESCE((SELECT bool_or(r.rolsuper) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess', 'role rolcreaterole', TRUE,
       COALESCE((SELECT bool_or(r.rolcreaterole) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess', 'role rolcreatedb', TRUE,
       COALESCE((SELECT bool_or(r.rolcreatedb) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess', 'role rolreplication', TRUE,
       COALESCE((SELECT bool_or(r.rolreplication) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess', 'role rolbypassrls', TRUE,
       COALESCE((SELECT bool_or(r.rolbypassrls) FROM pg_catalog.pg_roles AS r WHERE pg_has_role(r.oid,'MEMBER')), TRUE), TRUE
UNION ALL
SELECT 'excess', 'role pg_write_all_data', TRUE, COALESCE(pg_has_role('pg_write_all_data', 'MEMBER'), FALSE), TRUE
UNION ALL
SELECT 'excess', 'role pg_read_all_data', TRUE, COALESCE(pg_has_role('pg_read_all_data', 'MEMBER'), FALSE), TRUE
UNION ALL
SELECT 'excess', 'role pg_write_server_files', TRUE, COALESCE(pg_has_role('pg_write_server_files', 'MEMBER'), FALSE), TRUE
UNION ALL
SELECT 'excess', 'role pg_execute_server_program', TRUE, COALESCE(pg_has_role('pg_execute_server_program', 'MEMBER'), FALSE), TRUE
UNION ALL
SELECT 'excess', 'forbidden table ' || forb.table_name || ' ' || forb.privilege_name, TRUE,
       CASE WHEN forb.relid IS NULL THEN FALSE
            ELSE has_table_privilege(forb.relid, forb.privilege_name)
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, forb.relid, forb.privilege_name))
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute AS ea
                            WHERE ea.attrelid = forb.relid AND ea.attnum > 0 AND NOT ea.attisdropped
                              AND (has_column_privilege(forb.relid, ea.attnum, forb.privilege_name) OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_column_privilege(mr.oid, forb.relid, ea.attnum, forb.privilege_name))))
       END, TRUE
FROM forb WHERE forb.privilege_name <> 'DELETE'
UNION ALL
SELECT 'excess', 'forbidden table ' || forb.table_name || ' ' || forb.privilege_name, TRUE,
       CASE WHEN forb.relid IS NULL THEN FALSE
            ELSE has_table_privilege(forb.relid, 'DELETE')
                 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS mr WHERE pg_has_role(mr.oid,'MEMBER') AND has_table_privilege(mr.oid, forb.relid, 'DELETE'))
       END, TRUE
FROM forb WHERE forb.privilege_name = 'DELETE'
`

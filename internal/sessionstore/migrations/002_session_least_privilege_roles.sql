-- SPDX-License-Identifier: MIT
-- Copyright (c) 2025-2026 eshu-hq
--
-- 002: least-privilege session/identity/token roles for eshu-api.
--
-- Refs eshu-hq/eshu-api#447 (ADR-0002 P5 wiring). Run out-of-band
-- (advisory-locked one-shot job or migration harness), NEVER from the
-- serving pods: runtime roles hold no DDL, and the pods never carry
-- owner credentials. Idempotent: safe to re-apply. Ordered AFTER
-- 001: every GRANT below names a table 001 creates.
--
-- Pool arithmetic (ADR-0002, global not per-pod):
--   PerReplicaMaxConns x (MaxReplicas + SurgeReplicas)
--     + CoreAPIBudget + Headroom <= ServerMaxConnections
-- Validate the same formula independently for the primary line
-- (rw pool + core-api budget) and the replica line (ro pool).
-- Worked example at ops-qa scale (replicas=1, surge=1, no HPA):
--   10 x (1 + 1) + 40 + 10 = 70 <= 100.
--
-- Secret hygiene: pods mount per-role DSNs from secret references
-- (e.g. eshu_api_session_rw_dsn / eshu_api_session_ro_dsn keys);
-- never reuse the postgres/superuser or replication passwords, never
-- bake a value into this file.

BEGIN;

-- QUARANTINE-GUARD-BEGIN (eshu-hq/eshu-api#482 Q1; identical in 001-005)
DO $quarantine$
DECLARE
    foreign_rel text;
    foreign_col text;
BEGIN
    IF left(current_database(), 23) <> 'eshu_api_n2_quarantine_' THEN
        RAISE EXCEPTION 'eshu-api N2/N5 migrations are quarantined (eshu-hq/eshu-api#482): database % is not a dedicated eshu_api_n2_quarantine_* fixture database', current_database()
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    SELECT format('%I.%I', n.nspname, c.relname) INTO foreign_rel
      FROM pg_catalog.pg_class c
      JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
     WHERE c.relkind IN ('r', 'p')
       AND n.nspname <> 'information_schema'
       AND left(n.nspname, 3) <> 'pg_'
       AND NOT (n.nspname = 'public' AND c.relname IN
                ('browser_sessions', 'identity_api_tokens', 'identity_subjects', 'login_states'))
     ORDER BY 1
     LIMIT 1;
    IF foreign_rel IS NOT NULL THEN
        RAISE EXCEPTION 'eshu-api N2/N5 migrations are quarantined (eshu-hq/eshu-api#482): database % holds foreign table %; core owns that schema', current_database(), foreign_rel
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    SELECT a.attname INTO foreign_col
      FROM pg_catalog.pg_attribute a
     WHERE a.attrelid = pg_catalog.to_regclass('public.browser_sessions')
       AND a.attnum > 0 AND NOT a.attisdropped
       AND a.attname NOT IN ('session_hash', 'csrf_token_hash', 'subject_id_hash', 'tenant_id',
                             'workspace_id', 'all_scopes', 'issued_at', 'last_seen_at',
                             'idle_expires_at', 'absolute_expires_at', 'revoked_at')
     ORDER BY 1
     LIMIT 1;
    IF foreign_col IS NOT NULL THEN
        RAISE EXCEPTION 'eshu-api N2/N5 migrations are quarantined (eshu-hq/eshu-api#482): browser_sessions carries core column %', foreign_col
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$quarantine$;
-- QUARANTINE-GUARD-END

-- Least-privilege roles. LOGIN: the serving pools authenticate AS
-- these roles with per-role passwords granted out-of-band via the
-- secret store (never baked into this file). NOLOGIN would refuse
-- password authentication and fail the serving pods at startup.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'eshu_api_session_rw') THEN
        CREATE ROLE eshu_api_session_rw WITH LOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'eshu_api_session_ro') THEN
        CREATE ROLE eshu_api_session_ro WITH LOGIN;
    END IF;
END
$$;

-- Belt and braces: the session surface starts from no access.
-- REVOKE ALL covers existing objects only, so the bare ALTER
-- DEFAULT PRIVILEGES lines below (which bind the role running this
-- migration — the one-shot owner job) close the future-table gap:
-- tables or sequences created later grant nothing to these roles
-- even if a wider default_privileges change lands elsewhere.
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM eshu_api_session_rw, eshu_api_session_ro;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM eshu_api_session_rw, eshu_api_session_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM eshu_api_session_rw, eshu_api_session_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM eshu_api_session_rw, eshu_api_session_ro;
REVOKE ALL ON SCHEMA public FROM eshu_api_session_rw, eshu_api_session_ro;
GRANT USAGE ON SCHEMA public TO eshu_api_session_rw, eshu_api_session_ro;

-- Read-write role (PRIMARY only): the exact surface the store uses.
-- SELECT/INSERT/UPDATE on sessions and tokens, SELECT on the identity
-- profile columns. No DELETE anywhere (revocation is a revoked_at
-- UPDATE); no TRUNCATE, no DDL, no sequence ownership.
GRANT SELECT, INSERT, UPDATE ON browser_sessions TO eshu_api_session_rw;
GRANT SELECT, INSERT, UPDATE ON identity_api_tokens TO eshu_api_session_rw;
GRANT SELECT ON identity_subjects TO eshu_api_session_rw;

-- Read-only role (replica-eligible metadata lists only): SELECT on the
-- three tables, nothing else. It must never serve ResolveBrowserSession
-- (a write) or read-your-writes flows; the Store defaults those to
-- the primary and only WithReplica opts lists into the replica.
GRANT SELECT ON browser_sessions TO eshu_api_session_ro;
GRANT SELECT ON identity_api_tokens TO eshu_api_session_ro;
GRANT SELECT ON identity_subjects TO eshu_api_session_ro;

-- Server-side guardrails per role: a runaway list cannot hold a
-- connection past the dispatch budget (main.go ReadTimeout 10s).
ALTER ROLE eshu_api_session_rw SET statement_timeout = '8s';
ALTER ROLE eshu_api_session_ro SET statement_timeout = '8s';

COMMIT;

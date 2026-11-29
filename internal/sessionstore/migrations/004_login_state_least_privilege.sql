-- SPDX-License-Identifier: MIT
-- Copyright (c) 2025-2026 eshu-hq
--
-- 004: least-privilege grants for the single-use login-state table.
--
-- Refs eshu-hq/eshu-api#450 (ADR-0002 P5 wiring). Run out-of-band
-- (advisory-locked one-shot job or migration harness), NEVER from the
-- serving pods: runtime roles hold no DDL, and the pods never carry
-- owner credentials. Idempotent: safe to re-apply. Ordered AFTER
-- 003: every GRANT below names the table 003 creates.
--
-- Consume is a write (it stamps consumed_at) on read-your-writes
-- rows, so only the PRIMARY read-write role is granted: the
-- read-only replica role holds no grant on login_states. No DELETE
-- anywhere (consumed and expired rows are retained as replay
-- evidence); no TRUNCATE, no DDL.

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

-- The 002 default-privilege revocation already closes future tables;
-- re-assert the table grant surface explicitly for this table.
GRANT SELECT, INSERT, UPDATE ON login_states TO eshu_api_session_rw;

COMMIT;

-- SPDX-License-Identifier: MIT
-- Copyright (c) 2025-2026 eshu-hq
--
-- 003: single-use login-state table for the OIDC/GitHub/SAML sign-in
-- flows.
--
-- Refs eshu-hq/eshu-api#450 (ADR-0002 P5 wiring). Run out-of-band
-- (advisory-locked one-shot job or migration harness), NEVER from the
-- serving pods: runtime roles hold no DDL, and the pods never carry
-- owner credentials. Idempotent: safe to re-apply (IF NOT EXISTS
-- throughout). Ordered BEFORE 004: the 004 GRANTs fail with
-- 'relation does not exist' on a fresh database without this table.
-- Every column below is referenced by exactly the queries in
-- loginstate.go; no wider surface.
--
-- Column contracts the queries rely on:
--   login_states: state_hash primary key, hash-only storage (the
--     plaintext state/nonce/RelayState stay with the caller; only
--     their hashes reach the store). provider_kind is CHECKed to the
--     three sign-in flows. secondary_hash carries the SAML
--     RelayState hash and stays '' for OIDC/GitHub; nonce_hash
--     carries the OIDC nonce hash and stays '' for GitHub (plain
--     OAuth2, no nonce) and SAML. return_to_path is the caller's
--     already-sanitized same-origin path; the store never validates
--     redirect policy. issued_at/expires_at default NOW() pairs only
--     as fallbacks: callers set both and the CHECK rejects a dead
--     window. consumed_at stays NULL until the single atomic consume
--     stamps it; expiry is enforced by the consume predicate, not by
--     deletion — consumed and expired rows are retained as replay
--     evidence until a future out-of-band owner job purges them
--     (tracked in eshu-hq/eshu-api#462; must land before or with G7
--     handler wiring, after which unauthenticated callers can grow
--     this table on every login attempt).
--   No expires_at index: the primary-key row lock (not a scan) is
--     the consume contention domain, and no serving sweeper exists
--     to use one.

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

CREATE TABLE IF NOT EXISTS login_states (
    state_hash         TEXT PRIMARY KEY,
    provider_kind      TEXT NOT NULL CHECK (provider_kind IN ('oidc', 'github', 'saml')),
    provider_config_id TEXT NOT NULL,
    tenant_id          TEXT NOT NULL DEFAULT '',
    workspace_id       TEXT NOT NULL DEFAULT '',
    secondary_hash     TEXT NOT NULL DEFAULT '',
    nonce_hash         TEXT NOT NULL DEFAULT '',
    return_to_path     TEXT NOT NULL DEFAULT '',
    issued_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at         TIMESTAMPTZ NOT NULL,
    consumed_at        TIMESTAMPTZ,
    CHECK (expires_at > issued_at)
);

COMMIT;

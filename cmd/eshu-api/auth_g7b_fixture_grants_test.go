// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"
)

// g7bNow returns a truncated fixture clock.
func g7bNow(t *testing.T) time.Time {
	t.Helper()
	return time.Now().UTC().Truncate(time.Microsecond)
}

// authG7bGrantLine parses one census column GRANT of
// authG7bOAuthLoginGrants.
var authG7bGrantLine = regexp.MustCompile(`GRANT (INSERT|UPDATE|SELECT) \(([^)]*)\)\s+ON\s+(\w+)\s+TO`)

// TestAuthG7bCensusGrantCounts pins the live 216-column grant SQL shape
// without needing a live PostgreSQL instance (eshu-hq/eshu-api#642): 23
// column GRANT statements, 62 INSERT / 37 UPDATE / 117 SELECT = 216 unique
// (privilege, table, column) tuples.
func TestAuthG7bCensusGrantCounts(t *testing.T) {
	t.Parallel()
	grants := authG7bGrantLine.FindAllStringSubmatch(authG7bOAuthLoginGrants, -1)
	if len(grants) != authG7bCensusGrantLines {
		t.Fatalf("census grant lines = %d, want %d", len(grants), authG7bCensusGrantLines)
	}
	seen := make(map[string]bool, authG7bCensusColumns)
	var inserts, updates, selects int
	for _, g := range grants {
		for _, col := range strings.Split(g[2], ",") {
			col = strings.TrimSpace(col)
			key := g[1] + ":" + g[3] + "." + col
			if seen[key] {
				t.Errorf("duplicate census grant %s", key)
			}
			seen[key] = true
			switch g[1] {
			case "INSERT":
				inserts++
			case "UPDATE":
				updates++
			case "SELECT":
				selects++
			}
		}
	}
	if inserts != authG7bCensusInsertColumns || updates != authG7bCensusUpdateColumns || selects != authG7bCensusSelectColumns {
		t.Fatalf("census modes = %d/%d/%d, want %d/%d/%d", inserts, updates, selects,
			authG7bCensusInsertColumns, authG7bCensusUpdateColumns, authG7bCensusSelectColumns)
	}
	if total := inserts + updates + selects; total != authG7bCensusColumns {
		t.Fatalf("census total = %d, want %d", total, authG7bCensusColumns)
	}
	if authG7bCensusColumns != 216 {
		t.Fatalf("authG7bCensusColumns = %d, want 216", authG7bCensusColumns)
	}
}

// TestFixture_AuthG7bNegativeGrants pins least privilege on the live
// 216-column oauth_login role (eshu-hq/eshu-api#642). The role holds
// exactly the 216 census column privileges (62 INSERT, 37 UPDATE, 117
// SELECT; every one live, none extra) and no table-level privilege; every
// census SELECT column is readable. Every statement outside the census is
// refused with 42501: ungranted provider-config/revision columns and
// handles, refresh-only tables (identity_external_subjects,
// identity_users) and scope policy_revision_hash, writes outside the
// census columns (including browser_sessions.session_hash update,
// browser_sessions.created_at read, non-verification sign-in policy
// updates), DELETE or TRUNCATE anywhere; anything on
// governance_audit_events, the local credential, MFA, bootstrap, and token
// tables. The role is a member of no role. A sibling role holding the
// census minus one upsert ON CONFLICT column (an arbiter column, or the
// index predicate column tombstoned_at) runs the library's OIDC state
// create statement verbatim and is refused, so the arbiter and predicate
// SELECTs are load-bearing, not slack.
func TestFixture_AuthG7bNegativeGrants(t *testing.T) {
	f := newG7bFixture(t)
	ctx := context.Background()
	var roleOID uint32
	if err := f.owner.QueryRowContext(ctx, "SELECT oid FROM pg_roles WHERE rolname = $1", f.oauthRole).Scan(&roleOID); err != nil {
		t.Fatalf("role oid: %v", err)
	}
	grants := authG7bGrantLine.FindAllStringSubmatch(authG7bOAuthLoginGrants, -1)
	if len(grants) != authG7bCensusGrantLines {
		t.Fatalf("census grant lines = %d, want %d", len(grants), authG7bCensusGrantLines)
	}
	var inserts, updates, selects int
	for _, g := range grants {
		for _, col := range strings.Split(g[2], ",") {
			col = strings.TrimSpace(col)
			var ok bool
			if err := f.owner.QueryRowContext(ctx, "SELECT has_column_privilege($1, $2, $3, $4)", f.oauthRole, g[3], col, g[1]).Scan(&ok); err != nil || !ok {
				t.Errorf("census %s (%s) ON %s = %v %v, want held", g[1], col, g[3], ok, err)
			}
			switch g[1] {
			case "INSERT":
				inserts++
			case "UPDATE":
				updates++
			case "SELECT":
				selects++
			}
		}
	}
	if inserts != authG7bCensusInsertColumns || updates != authG7bCensusUpdateColumns || selects != authG7bCensusSelectColumns {
		t.Fatalf("census modes = %d/%d/%d, want %d/%d/%d", inserts, updates, selects,
			authG7bCensusInsertColumns, authG7bCensusUpdateColumns, authG7bCensusSelectColumns)
	}
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM pg_attribute a, aclexplode(a.attacl) x WHERE x.grantee = $1`, roleOID); n != authG7bCensusColumns {
		t.Errorf("column privileges held = %d, want exactly the %d census columns", n, authG7bCensusColumns)
	}
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM pg_class c, aclexplode(c.relacl) x WHERE x.grantee = $1`, roleOID); n != 0 {
		t.Errorf("table-level privileges = %d, want none", n)
	}
	db := g7bRoleDB(t, f.oauthDSN)
	for _, g := range grants {
		if g[1] != "SELECT" {
			continue
		}
		cols := strings.Join(strings.Fields(g[2]), " ")
		if _, err := db.ExecContext(ctx, "SELECT "+cols+" FROM "+g[3]+" LIMIT 1"); err != nil {
			t.Errorf("census read of %s (%s) = %v, want allowed", g[3], cols, err)
		}
	}
	for _, stmt := range []string{
		"SELECT configuration_hash FROM identity_provider_config_revisions",
		"SELECT metadata_handle FROM identity_provider_config_revisions",
		"SELECT credential_handle FROM identity_provider_config_revisions",
		"INSERT INTO identity_provider_config_revisions (provider_config_id) VALUES ('x')",
		"SELECT metadata_url_hash FROM identity_provider_configs",
		"SELECT entity_id_hash FROM identity_provider_configs",
		"SELECT credential_handle FROM identity_provider_configs",
		"SELECT user_id FROM identity_external_subjects",
		"SELECT user_id FROM identity_users",
		"SELECT policy_revision_hash FROM identity_role_scope_targets",
		"SELECT created_at FROM browser_sessions",
		"UPDATE browser_sessions SET session_hash = 'x'",
		"DELETE FROM browser_sessions",
		"UPDATE identity_sign_in_policies SET require_sso = true",
		"DELETE FROM identity_sign_in_policies",
		"SELECT password_hash FROM identity_local_credentials",
		"SELECT secret_credential_handle FROM identity_mfa_factors",
		"SELECT sealed_credential FROM identity_bootstrap_credentials",
		"SELECT token_hash FROM scoped_api_tokens",
		"SELECT token_hash FROM identity_token_metadata",
		"SELECT * FROM governance_audit_events",
		"INSERT INTO governance_audit_events (event_id) VALUES ('x')",
		"DELETE FROM governance_audit_events",
		"DELETE FROM identity_oidc_login_states",
		"DELETE FROM identity_github_login_states",
		"DELETE FROM identity_provider_configs",
		"TRUNCATE identity_oidc_login_states",
		"UPDATE identity_provider_configs SET duplicate_of_provider_config_id = 'x'",
		"UPDATE identity_provider_configs SET active_revision_id = 'x'",
		"UPDATE identity_oidc_login_states SET nonce_hash = 'x'",
		"UPDATE identity_github_login_states SET redirect_uri_hash = 'x'",
	} {
		g7bDenied(t, db, stmt)
	}
}

// TestFixture_AuthG7bSiblingMinusArbiterIsRefused pins that the census
// SELECTs on the upsert arbiter and predicate are load-bearing: a sibling
// role holding the census minus the ON CONFLICT arbiter column
// provider_key_hash runs the library's OIDC state create verbatim and is
// refused, and a sibling minus the predicate column tombstoned_at is
// refused the same way.
func TestFixture_AuthG7bSiblingMinusArbiterIsRefused(t *testing.T) {
	f := newG7bFixture(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		drop string
	}{
		{"minus arbiter column", "provider_key_hash"},
		{"minus predicate column", "tombstoned_at"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			role := f.oauthRole + "_sib"
			mustExec(t, f.owner, "CREATE ROLE "+role+" LOGIN PASSWORD '"+g2FixturePassword+"' NOSUPERUSER NOINHERIT")
			t.Cleanup(func() {
				_, _ = f.owner.ExecContext(ctx, "DROP OWNED BY "+role)
				_, _ = f.owner.ExecContext(ctx, "DROP ROLE IF EXISTS "+role)
			})
			for _, g := range authG7bGrantLine.FindAllStringSubmatch(authG7bOAuthLoginGrants, -1) {
				var cols []string
				for _, col := range strings.Split(g[2], ",") {
					if col = strings.TrimSpace(col); col != tc.drop {
						cols = append(cols, col)
					}
				}
				if len(cols) == 0 {
					continue
				}
				mustExec(t, f.owner, "GRANT "+g[1]+" ("+strings.Join(cols, ", ")+") ON "+g[3]+" TO "+role)
			}
			db := g7bRoleDB(t, dsnWith(t, f.base, f.scratch, role, g2FixturePassword))
			now := g7bNow(t)
			g7bDenied(t, db, g7bCreateOIDCState,
				"st-sib-"+tc.drop, "nh-sib", "pc-sib-"+tc.drop, "pkh-sib", "iss-sib", "cid-sib",
				"t-active", "w-1", "rh-sib", "", now.Add(time.Hour), now.Add(2*time.Hour), now)
		})
	}
}

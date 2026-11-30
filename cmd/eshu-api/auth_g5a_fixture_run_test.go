// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" // #nosec G505 -- RFC 6238 TOTP is HMAC-SHA1; the fixture computes the code the library verifies.
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// The G5a answers carry one-time secrets (session and CSRF cookies, the
// CSRF token, a TOTP secret and its otpauth URI). The fixtures never log a
// body or a header value: a failure names the status, the byte lengths,
// the first differing offset, and a digest, never the bytes themselves.

// g5aDo runs one case on h and returns its comparable answer (body and
// Set-Cookie normalized for per-request randomness) with the audit rows it
// appended on owner, which it then deletes.
func g5aDo(t *testing.T, h http.Handler, owner *sql.DB, c g4Case) g2Answer {
	t.Helper()
	rec := g4Raw(h, c)
	a := g2Answer{status: rec.Code, headers: map[string][]string{}, body: normalizeG5a(rec.Body.String())}
	for _, k := range g2Headers {
		if v := rec.Header().Values(k); len(v) > 0 {
			out := make([]string, len(v))
			for i, s := range v {
				out[i] = normalizeG4Cookie(s)
			}
			a.headers[k] = out
		}
	}
	a.audit = g3AppendedAudit(t, owner)
	return a
}

var g5aMinted = regexp.MustCompile(`"(secret|factor_id|otpauth_uri)":"[^"]+"`)

// normalizeG5a is normalizeG4 (session, CSRF and API token secrets, minted
// token ids, wall-clock times) plus the TOTP begin's minted factor id,
// secret, and provisioning URI.
func normalizeG5a(body string) string {
	return g5aMinted.ReplaceAllString(normalizeG4(body), `"$1":"<minted>"`)
}

// g5aRedact describes a body without revealing it.
func g5aRedact(s string) string {
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("<%d bytes sha256:%x>", len(s), sum[:6])
}

// g5aDiff is diffG2 with every body and header value redacted.
func g5aDiff(got, want g2Answer) string {
	if got.status != want.status {
		return fmt.Sprintf("status %d, reference %d (body %s vs %s)", got.status, want.status, g5aRedact(got.body), g5aRedact(want.body))
	}
	if got.body != want.body {
		at := 0
		for at < len(got.body) && at < len(want.body) && got.body[at] == want.body[at] {
			at++
		}
		return fmt.Sprintf("body %s, reference %s, first difference at byte %d", g5aRedact(got.body), g5aRedact(want.body), at)
	}
	if g, w := fmt.Sprint(got.headers), fmt.Sprint(want.headers); g != w {
		var names []string
		for k := range got.headers {
			if fmt.Sprint(got.headers[k]) != fmt.Sprint(want.headers[k]) {
				names = append(names, k)
			}
		}
		for k := range want.headers {
			if _, ok := got.headers[k]; !ok {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		return fmt.Sprintf("headers %v differ (%s vs %s)", names, g5aRedact(g), g5aRedact(w))
	}
	if g, w := strings.Join(got.audit, "\n"), strings.Join(want.audit, "\n"); g != w {
		return fmt.Sprintf("audit rows\n%s\nreference\n%s", g, w)
	}
	return ""
}

// g5aState is a comparable digest of the tables the G5a routes write,
// identity-free and clock-free: one line per row, sorted.
func g5aState(t *testing.T, owner *sql.DB) string {
	t.Helper()
	ctx := context.Background()
	var lines []string
	for _, query := range []string{
		`SELECT concat_ws('|', 'credential', user_id, status, must_change_password, revoked_at IS NOT NULL) FROM identity_local_credentials`,
		`SELECT concat_ws('|', 'attempts', user_id, failed_attempts, locked_until IS NOT NULL) FROM identity_local_auth_attempts`,
		`SELECT concat_ws('|', 'factor', user_id, factor_kind, status, CASE WHEN factor_id LIKE 'f-%' THEN factor_id ELSE '<minted>' END,
secret_credential_handle IS NOT NULL) FROM identity_mfa_factors`,
		`SELECT concat_ws('|', 'recovery', user_id, recovery_code_hash, status, used_at IS NOT NULL) FROM identity_mfa_recovery_codes`,
		`SELECT concat_ws('|', 'bootstrap', tenant_id, subject_id_hash, sealed_credential = '', consumed_at IS NOT NULL) FROM identity_bootstrap_credentials`,
		`SELECT concat_ws('|', 'break_glass', recovery_id, used_at IS NOT NULL) FROM identity_break_glass_windows`,
		`SELECT concat_ws('|', 'session', tenant_id, workspace_id, subject_id_hash, policy_revision_hash, subject_class, all_scopes,
role_ids, revoked_at IS NOT NULL) FROM browser_sessions`,
	} {
		rows, err := owner.QueryContext(ctx, query)
		if err != nil {
			t.Fatalf("state query: %v", err)
		}
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				_ = rows.Close()
				t.Fatalf("state scan: %v", err)
			}
			lines = append(lines, line)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("state rows: %v", err)
		}
		_ = rows.Close()
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// g5aLoginBody is a login body; recovery or totp may be empty.
func g5aLoginBody(login, password, recovery, totp string) string {
	return g5aJSON(map[string]string{"login_id": login, "password": password, "recovery_code": recovery, "totp_code": totp})
}

// g5aRotateBody is a password rotation body; recovery may be empty.
func g5aRotateBody(login, current, next, recovery string) string {
	return g5aJSON(map[string]string{"login_id": login, "current_password": current, "new_password": next, "recovery_code": recovery})
}

// g5aBreakGlassBody is a break-glass session body.
func g5aBreakGlassBody(code string) string {
	return g5aJSON(map[string]string{"break_glass_code": code})
}

// g5aConfirmBody is a TOTP confirm body.
func g5aConfirmBody(factorID, code string) string {
	return g5aJSON(map[string]string{"factor_id": factorID, "code": code})
}

func g5aJSON(fields map[string]string) string {
	out := map[string]string{}
	for k, v := range fields {
		if v != "" {
			out[k] = v
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

const (
	g5aLoginPath      = "/api/v0/auth/local/login"
	g5aRotatePath     = "/api/v0/auth/local/password/rotate"
	g5aBreakGlassPath = "/api/v0/auth/local/break-glass/session"
	g5aBeginPath      = "/api/v0/auth/local/mfa/totp/begin"
	g5aConfirmPath    = "/api/v0/auth/local/mfa/totp/confirm"
)

// g5aPost is a POST case on path with body and credential apply.
func g5aPost(name, path, body string, apply func(*http.Request)) g4Case {
	return g4Case{name: name, method: http.MethodPost, path: path, body: body, apply: apply}
}

func g5aNoCred(*http.Request) {}

// g5aBegun is the factor id and secret of a TOTP begin answer.
func g5aBegun(t *testing.T, rec *httptest.ResponseRecorder) (factorID string, secret []byte) {
	t.Helper()
	var body struct {
		FactorID string `json:"factor_id"`
		Secret   string `json:"secret"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusCreated || body.FactorID == "" || body.Secret == "" {
		t.Fatalf("TOTP begin = %d (decode err %v), want 201 with a factor id and a secret", rec.Code, err)
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(body.Secret)
	if err != nil {
		t.Fatalf("TOTP begin secret is not unpadded base32: %v", err)
	}
	return body.FactorID, raw
}

// g5aTOTPCode is the RFC 6238 code (HMAC-SHA1, 30s step, 6 digits, the
// library's defaults) of secret at now.
func g5aTOTPCode(secret []byte, now time.Time) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(now.Unix()/30)) // #nosec G115 -- wall clock after 1970.
	mac := hmac.New(sha1.New, secret)
	_, _ = mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", code%1_000_000)
}

// g5aSessionOf returns the minted session cookie and CSRF token of a
// login, rotate, or break-glass 200.
func g5aSessionOf(t *testing.T, rec *httptest.ResponseRecorder) (*http.Cookie, string) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("session answer = %d %s, want 200", rec.Code, g5aRedact(rec.Body.String()))
	}
	return g4SessionCookie(t, rec)
}

// g5aRows counts rows matching query on db.
func g5aRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	return g4Scalar(t, db, query, args...)
}

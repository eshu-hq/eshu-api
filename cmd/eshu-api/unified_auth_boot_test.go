// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

var sqlPlaceholderRe = regexp.MustCompile(`\$([0-9]+)`)

func startStandaloneUnifiedFakePG(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "pguni")
	if err != nil {
		t.Fatalf("socket dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, ".s.PGSQL.5432"))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveStandaloneUnifiedPGConn(c)
		}
	}()
	return dir
}

func serveStandaloneUnifiedPGConn(c net.Conn) {
	defer func() { _ = c.Close() }()
	be := pgproto3.NewBackend(c, c)
	for {
		m, err := be.ReceiveStartupMessage()
		if err != nil {
			return
		}
		switch m.(type) {
		case *pgproto3.SSLRequest, *pgproto3.GSSEncRequest:
			if _, err := c.Write([]byte("N")); err != nil {
				return
			}
			continue
		}
		break
	}
	be.Send(&pgproto3.AuthenticationOk{})
	be.Send(&pgproto3.ParameterStatus{Name: "is_superuser", Value: "off"})
	be.Send(&pgproto3.BackendKeyData{ProcessID: 1, SecretKey: []byte{0, 0, 0, 1}})
	be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	if err := be.Flush(); err != nil {
		return
	}
	stmts := map[string]string{}
	portals := map[string]string{}
	for {
		m, err := be.Receive()
		if err != nil {
			return
		}
		switch msg := m.(type) {
		case *pgproto3.Query:
			sqlText := strings.TrimSpace(msg.String)
			if sqlText == "" || sqlText == ";" {
				be.Send(&pgproto3.EmptyQueryResponse{})
				be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
				break
			}
			val := "1"
			switch {
			case strings.Contains(sqlText, "pg_is_in_recovery"):
				val = "f"
			case strings.Contains(sqlText, "transaction_read_only"):
				val = "off"
			}
			be.Send(&pgproto3.RowDescription{Fields: []pgproto3.FieldDescription{
				{Name: []byte("c"), DataTypeOID: pgtype.TextOID, DataTypeSize: -1, TypeModifier: -1},
			}})
			be.Send(&pgproto3.DataRow{Values: [][]byte{[]byte(val)}})
			be.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")})
			be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		case *pgproto3.Parse:
			stmts[msg.Name] = msg.Query
			be.Send(&pgproto3.ParseComplete{})
		case *pgproto3.Describe:
			q := stmts[msg.Name]
			if msg.ObjectType == 'P' {
				q = portals[msg.Name]
			}
			maxParam := 0
			for _, match := range sqlPlaceholderRe.FindAllStringSubmatch(q, -1) {
				if n, err := strconv.Atoi(match[1]); err == nil && n > maxParam {
					maxParam = n
				}
			}
			if msg.ObjectType == 'S' {
				be.Send(&pgproto3.ParameterDescription{ParameterOIDs: make([]uint32, maxParam)})
			}
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "SELECT") {
				be.Send(&pgproto3.RowDescription{Fields: []pgproto3.FieldDescription{
					{Name: []byte("col"), DataTypeOID: pgtype.TextOID, DataTypeSize: -1, TypeModifier: -1},
				}})
			} else {
				be.Send(&pgproto3.NoData{})
			}
		case *pgproto3.Bind:
			portals[msg.DestinationPortal] = stmts[msg.PreparedStatement]
			be.Send(&pgproto3.BindComplete{})
		case *pgproto3.Execute:
			q := strings.ToUpper(strings.TrimSpace(portals[msg.Portal]))
			if strings.HasPrefix(q, "INSERT") {
				be.Send(&pgproto3.CommandComplete{CommandTag: []byte("INSERT 0 1")})
			} else if strings.HasPrefix(q, "UPDATE") {
				be.Send(&pgproto3.CommandComplete{CommandTag: []byte("UPDATE 0")})
			} else {
				be.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 0")})
			}
		case *pgproto3.Sync:
			be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		case *pgproto3.Terminate:
			return
		}
		if err := be.Flush(); err != nil {
			return
		}
	}
}

func writeUnifiedBootScopedTokensFile(t *testing.T, rawToken string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(rawToken))
	doc := fmt.Sprintf(`{"version":1,"tokens":[{"token_sha256":%q,"tenant_id":"t-unified","workspace_id":"w-unified","all_scopes":false,"allowed_repository_ids":["repo-1"]}]}`,
		hex.EncodeToString(sum[:]))
	path := filepath.Join(t.TempDir(), "unified-scoped-tokens.json")
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatalf("write scoped tokens file: %v", err)
	}
	return path
}

func TestUnifiedAuthRunRequiresCoreBaseURLOnlyWhenOff(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("off_requires_core_base_url", func(t *testing.T) {
		t.Setenv(api.UnifiedAuthEnvVar, "")
		err := run([]string{}, quiet)
		if err == nil || !strings.Contains(err.Error(), "--core-base-url is required") {
			t.Fatalf("run() with unified auth off = %v, want --core-base-url is required", err)
		}
	})

	t.Run("on_allows_empty_core_base_url_and_reaches_unified_preconditions", func(t *testing.T) {
		t.Setenv(api.UnifiedAuthEnvVar, "1")
		t.Setenv(api.AuthComputeEnvVar, "0")
		err := run([]string{}, quiet)
		if err == nil {
			t.Fatal("run() with unified auth on and auth compute off = nil, want boot refusal")
		}
		if strings.Contains(err.Error(), "--core-base-url is required") {
			t.Fatalf("run() with unified auth on unexpectedly rejected empty --core-base-url: %v", err)
		}
		if !strings.Contains(err.Error(), api.AuthComputeEnvVar) {
			t.Fatalf("run() error = %v, want %s precondition failure", err, api.AuthComputeEnvVar)
		}
	})
}

func TestUnifiedAuthBootPreconditionsFailClosed(t *testing.T) {
	t.Run("missing_auth_compute", func(t *testing.T) {
		t.Setenv(api.UnifiedAuthEnvVar, "1")
		t.Setenv(api.AuthComputeEnvVar, "")
		t.Setenv(authwrite.SessionDSNEnv, "")
		t.Setenv(authwrite.AuditDSNEnv, "")
		srv := newServer("", "secret-key", slog.New(slog.NewTextHandler(io.Discard, nil)))
		_, err := srv.build()
		if err == nil || !strings.Contains(err.Error(), api.AuthComputeEnvVar) {
			t.Fatalf("build() without %s = %v, want refusal naming %s", api.AuthComputeEnvVar, err, api.AuthComputeEnvVar)
		}
	})

	t.Run("missing_session_or_audit_pool", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			session bool
			audit   bool
		}{
			{name: "no_session_no_audit", session: false, audit: false},
			{name: "no_session", session: false, audit: true},
			{name: "no_audit", session: true, audit: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				vars := g2BootEnv(t, map[string]string{api.UnifiedAuthEnvVar: "true"})
				pools := g2TestPools(t, tc.session, tc.audit)
				_, lib, _, err := g2Apply(t, "", vars, pools)
				if err == nil {
					t.Fatalf("applyAuthComputeWith(%s) succeeded (lib=%+v), want fail-closed error", tc.name, lib)
				}
				if !strings.Contains(err.Error(), api.UnifiedAuthEnvVar) {
					t.Fatalf("error = %v, want mention of %s", err, api.UnifiedAuthEnvVar)
				}
			})
		}
	})

	t.Run("missing_enforcement_source", func(t *testing.T) {
		vars := g2BootEnv(t, map[string]string{api.UnifiedAuthEnvVar: "1"})
		pools := g2TestPools(t, true, true)
		_, _, _, err := g2ApplyKey(t, "", "", vars, pools)
		if err == nil || !strings.Contains(err.Error(), api.UnifiedAuthEnvVar) {
			t.Fatalf("applyAuthComputeWith without enforcement source = %v, want fail-closed refusal", err)
		}
	})
}

func TestUnifiedAuthBootLiftsOIDCAudienceRefusalAndSharesChain(t *testing.T) {
	restoreOtelGlobal(t)
	vars := g2BootEnv(t, map[string]string{
		api.UnifiedAuthEnvVar:     " 1 ",
		oidcBearerAudienceEnv:     "https://eshu.example/api",
		"ESHU_AUTH_COOKIE_SECURE": "auto",
	})
	pools := g2TestPools(t, true, true)
	srv, lib, _, err := g2ApplyKey(t, "", "shared-key", vars, pools)
	if err != nil {
		t.Fatalf("unified auth boot with %s refused: %v", oidcBearerAudienceEnv, err)
	}
	if lib == nil || lib.g2 == nil || lib.chain == nil {
		t.Fatalf("unified auth boot left wiring incomplete: lib=%+v", lib)
	}
	if !lib.chain.scoped.EnforcementConfigured {
		t.Fatal("scoped.EnforcementConfigured = false, want true")
	}

	b := &boot{api: srv, libraryAuth: lib, authPools: pools}
	if err := applyUnifiedAuthBoot(b, srv, bootEnv(vars), "shared-key", lib, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("applyUnifiedAuthBoot: %v", err)
	}
	if b.unifiedAuth == nil {
		t.Fatal("b.unifiedAuth = nil, want populated")
	}
	if b.unifiedAuth.sessions != lib.chain.sessions || b.unifiedAuth.audit != lib.chain.audit {
		t.Fatal("b.unifiedAuth did not reuse exact lib.chain sessions/audit")
	}
}

func TestUnifiedAuthStandaloneBootThreadsChainAndLanes(t *testing.T) {
	restoreOtelGlobal(t)
	const scopedToken = "unified-boot-scoped-token"
	tokenFile := writeUnifiedBootScopedTokensFile(t, scopedToken)
	pgDir := startStandaloneUnifiedFakePG(t)

	t.Setenv(api.UnifiedAuthEnvVar, "true")
	t.Setenv(api.AuthComputeEnvVar, "1")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	t.Setenv(authwrite.SessionDSNEnv, "postgres://g2sess_uni@/eshu?sslmode=disable&host="+pgDir)
	t.Setenv(authwrite.AuditDSNEnv, "postgres://g2aud_uni@/eshu?sslmode=disable&host="+pgDir)
	t.Setenv(scopedTokensFileEnv, tokenFile)
	t.Setenv(api.CapabilitiesComputeEnvVar, "1")
	t.Setenv(api.SurfaceInventoryComputeEnvVar, "1")
	t.Setenv(api.CollectorExtractionReadinessComputeEnvVar, "1")
	t.Setenv(api.WaveComputeEnvVar(api.WaveLaneFactSchemaVersions), "1")
	t.Setenv(api.WaveComputeEnvVar(api.WaveLaneAnswerQualityScore), "1")

	srv := newServer("", "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	b, err := srv.build()
	if err != nil {
		t.Fatalf("standalone unified build() with empty coreBaseURL & empty API key failed: %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, srv.log) })

	if b.unifiedAuth == nil || !b.unifiedAuth.scoped.EnforcementConfigured {
		t.Fatalf("b.unifiedAuth = %+v, want enforcing unified chain", b.unifiedAuth)
	}
	// Verify zero extra DB pools opened beyond auth_library_pools (+ OTEL closer).
	authClosers := 0
	for _, p := range b.closers() {
		if p.name == "auth_library_pools" {
			authClosers++
		}
	}
	if authClosers != 1 {
		t.Fatalf("auth_library_pools closers = %d, want 1", authClosers)
	}

	// Unauthenticated protected route returns 401 locally (never relays, never dev-open).
	unauthRec := httptest.NewRecorder()
	b.handler.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/v0/capabilities unauth = %d, want 401; body=%s", unauthRec.Code, unauthRec.Body.String())
	}

	// Scoped token from ESHU_SCOPED_TOKENS_FILE succeeds natively on allowlisted storeless routes
	// even with empty ESHU_API_KEY and nil core origin!
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodGet, path: "/api/v0/capabilities"},
		{method: http.MethodGet, path: "/api/v0/surface-inventory"},
		{method: http.MethodGet, path: "/api/v0/collector-extraction-readiness"},
		{method: http.MethodGet, path: "/api/v0/fact-schema-versions"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+scopedToken)
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden || rec.Code == http.StatusServiceUnavailable {
			t.Fatalf("%s %s with scoped token = %d %q, want non-auth-denial / non-503 response", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// Non-allowlisted routes (including MountAnswerQualityScore via WrapCoreAuth
	// and tuning-report) fail closed locally with 403 for scoped tokens.
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodGet, path: "/api/v0/admin/shared-projection/tuning-report"},
		{method: http.MethodPost, path: "/api/v0/answer-quality/score", body: `{"version":"answer-quality-scorecard/v1","run_id":"boot-test","prompts":[{"id":"p1","family":"code_topic","prompt":"auth","expected_truth_class":"deterministic","required_surfaces":["api"],"results":[{"surface":"api","useful":true,"supported":true,"answer_summary":"ok","truth_class":"deterministic","freshness":"fresh","citation_handles":["h1"]}]}]}`},
	} {
		deniedReq := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		deniedReq.Header.Set("Authorization", "Bearer "+scopedToken)
		if tc.body != "" {
			deniedReq.Header.Set("Content-Type", "application/json")
		}
		deniedRec := httptest.NewRecorder()
		b.handler.ServeHTTP(deniedRec, deniedReq)
		if deniedRec.Code != http.StatusForbidden {
			t.Fatalf("%s %s with scoped token = %d, want 403; body=%s", tc.method, tc.path, deniedRec.Code, deniedRec.Body.String())
		}
	}

	// Public probe routes stay public without credentials.
	healthRec := httptest.NewRecorder()
	b.handler.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if healthRec.Code != http.StatusOK {
		t.Fatalf("GET /health = %d, want 200", healthRec.Code)
	}
	docsRec := httptest.NewRecorder()
	b.handler.ServeHTTP(docsRec, httptest.NewRequest(http.MethodGet, "/api/v0/docs", nil))
	if docsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v0/docs = %d, want 200", docsRec.Code)
	}

	// /readyz pings authPools cleanly (200 against fake PG, 503 when local check fails).
	okReadyRec := httptest.NewRecorder()
	b.handler.ServeHTTP(okReadyRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if okReadyRec.Code != http.StatusOK {
		t.Fatalf("GET /readyz against live fake PG = %d %q, want 200", okReadyRec.Code, okReadyRec.Body.String())
	}
	b.api.WithLocalReadyCheck(func(context.Context) error { return fmt.Errorf("db down") })
	deadReadyRec := httptest.NewRecorder()
	b.handler.ServeHTTP(deadReadyRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if deadReadyRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz against failing local check = %d, want 503", deadReadyRec.Code)
	}
}

func TestUnifiedAuthSessionOutageReturns503Not401(t *testing.T) {
	restoreOtelGlobal(t)
	tokenFile := writeUnifiedBootScopedTokensFile(t, "tok-outage")
	t.Setenv(api.UnifiedAuthEnvVar, "1")
	t.Setenv(api.AuthComputeEnvVar, "1")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))
	t.Setenv(authwrite.SessionDSNEnv, g2SessionTestDSN)
	t.Setenv(authwrite.AuditDSNEnv, g2AuditTestDSN)
	t.Setenv(scopedTokensFileEnv, tokenFile)
	t.Setenv(api.CapabilitiesComputeEnvVar, "1")

	srv := newServer("", "shared-key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	b, err := srv.build()
	if err != nil {
		t.Fatalf("build(): %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, srv.log) })

	req := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	req.Header.Set("Authorization", "Bearer tok-outage")
	rec := httptest.NewRecorder()
	b.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /api/v0/capabilities with dead session DB = %d %q, want 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got == "" {
		t.Fatal("GET /api/v0/capabilities 503 missing Retry-After header")
	}
}

// TestUnifiedAuthBearerHTTPClientWiredIntoBuildAuthLibraryChain pins the
// v0.9.5 ScopedTokenDeps.HTTPClient contract (#11945): under
// ESHU_API_UNIFIED_AUTH=1 with ESHU_AUTH_RESOURCE_URI set,
// buildAuthLibraryChain passes the non-nil guarded idpegress client so
// BuildScopedTokenAuth boots cleanly, and fails closed when
// authBearerNewHTTPClient yields nil.
func TestUnifiedAuthBearerHTTPClientWiredIntoBuildAuthLibraryChain(t *testing.T) {
	restoreOtelGlobal(t)
	vars := g2BootEnv(t, map[string]string{
		api.UnifiedAuthEnvVar:     "1",
		oidcBearerAudienceEnv:     "https://eshu.example/api",
		"ESHU_AUTH_COOKIE_SECURE": "auto",
	})

	t.Run("default_idpegress_client_boots_cleanly", func(t *testing.T) {
		var built *http.Client
		prev := authBearerNewHTTPClient
		authBearerNewHTTPClient = func() *http.Client {
			built = prev()
			return built
		}
		t.Cleanup(func() { authBearerNewHTTPClient = prev })

		pools := g2TestPools(t, true, true)
		_, lib, _, err := g2ApplyKey(t, "", "shared-key", vars, pools)
		if err != nil {
			t.Fatalf("boot with %s and default idpegress bearer client failed: %v", oidcBearerAudienceEnv, err)
		}
		if lib == nil || lib.chain == nil || !lib.chain.scoped.EnforcementConfigured {
			t.Fatalf("boot left chain incomplete: lib=%+v", lib)
		}
		if built == nil || built.CheckRedirect == nil {
			t.Fatalf("authBearerNewHTTPClient returned unguarded/nil client: %+v", built)
		}
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://169.254.169.254/latest/meta-data/", nil)
		if err != nil {
			t.Fatalf("new metadata request: %v", err)
		}
		if _, err := built.Do(req); err == nil {
			t.Fatal("bearer client allowed link-local metadata dial, want SSRF refusal")
		}
	})

	t.Run("nil_http_client_fails_closed", func(t *testing.T) {
		prev := authBearerNewHTTPClient
		authBearerNewHTTPClient = func() *http.Client { return nil }
		t.Cleanup(func() { authBearerNewHTTPClient = prev })

		pools := g2TestPools(t, true, true)
		if _, _, _, err := g2ApplyKey(t, "", "shared-key", vars, pools); err == nil {
			t.Fatal("boot with nil HTTPClient and ESHU_AUTH_RESOURCE_URI succeeded, want fail-closed error")
		}
	})
}

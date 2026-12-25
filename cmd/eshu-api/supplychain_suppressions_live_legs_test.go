// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	localauth "github.com/eshu-hq/eshu-api/internal/auth"
	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// requireSuppressionAuthLegs pins the moved auth judgment at the
// library boundary: a limited scoped token (AllScopes false) is
// 403'd by core's handler itself, byte-identically through dest's
// own mux builder over the writer role and through the reference
// mux over the owner; a cookie-only caller and a credential-less
// caller get identical answers on both builds; and through the
// full dest stack the limited token never reaches the library
// (the dest gate's 401, exactly the flag-OFF shape). A true
// browser-session 403 needs a session resolver neither build
// carries — the chain dest builds produces no browser-session
// context, so the cookie leg pins identity of outcome, and the
// handler's browser rejection itself is pinned by core's own
// tests and the digest pin on suppression_mutation.go.
func requireSuppressionAuthLegs(t *testing.T, db *retireLiveDB, writer liveRole, ownerDB *sql.DB, dest http.Handler) {
	t.Helper()
	const limitedToken = "supp-limited-token"
	sum := sha256.Sum256([]byte(limitedToken))
	doc := fmt.Sprintf(`{"version":1,"tokens":[{"token_sha256":%q,"tenant_id":"t-supp","workspace_id":"w-supp","all_scopes":false,"allowed_scope_ids":["git-repository-scope:acme/widgets"],"allowed_repository_ids":["repo://acme/widgets"]}]}`,
		hex.EncodeToString(sum[:]))
	path := filepath.Join(t.TempDir(), "scoped-tokens.json")
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatalf("write scoped-token registry: %v", err)
	}
	env := bootEnv(map[string]string{scopedTokensFileEnv: path})
	scoped, err := buildSupplyChainChain(env, "key", discardLog())
	if err != nil || scoped == nil {
		t.Fatalf("build chain = (%v, %v), want an enforced chain", scoped, err)
	}
	writerDB, err := sql.Open("pgx", db.roleDSN(writer, "auto"))
	if err != nil {
		t.Fatalf("open writer pool: %v", err)
	}
	t.Cleanup(func() { _ = writerDB.Close() })
	destMux, err := buildSupplyChainMuxForFlag(scoped, env, "key", writerDB, nil, discardLog(), "supply-chain suppression")
	if err != nil {
		t.Fatalf("build dest writer mux: %v", err)
	}
	refScoped, err := localauth.BuildScopedTokenChain(context.Background(), localauth.ScopedTokenDeps{Getenv: env, APIKey: "key", Logger: discardLog()})
	if err != nil {
		t.Fatalf("build reference chain: %v", err)
	}
	refMux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        ownerDB,
		Getenv:                    env,
		APIKey:                    "key",
		ScopedTokenResolver:       refScoped.Resolver,
		AuthEnforcementConfigured: refScoped.EnforcementConfigured,
		Governance:                localquery.GovernanceStatusConfigFromEnv(env, true),
		Logger:                    discardLog(),
	})
	if err != nil {
		t.Fatalf("build reference mux: %v", err)
	}
	skip := map[string]bool{"X-Correlation-Id": true}
	post := func(handler http.Handler, auth, cookie string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, suppLivePath, strings.NewReader(suppBody("auth-1", "auth")))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Correlation-ID", "boot-parity")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	for name, leg := range map[string]struct {
		auth, cookie string
		want         int
	}{
		"limited scoped token": {"Bearer " + limitedToken, "", http.StatusForbidden},
		"cookie only":          {"", "eshu_session=sess_123", http.StatusUnauthorized},
		"credential-less":      {"", "", http.StatusUnauthorized},
	} {
		suppReset(t, db)
		got := post(destMux, leg.auth, leg.cookie)
		want := post(refMux, leg.auth, leg.cookie)
		if want.Code != leg.want {
			t.Errorf("%s: reference = %d %q, want %d (leg mis-specified)", name, want.Code, want.Body.String(), leg.want)
			continue
		}
		assertBootScannerParity(t, "auth "+name, got, want, skip)
	}
	if g, _, _ := suppCounts(t, db); g != 0 {
		t.Errorf("auth legs wrote %d generations, want 0 (every leg denied before the store)", g)
	}
	if rec := post(dest, "Bearer "+limitedToken, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("limited token through the dest stack = %d, want the dest gate 401 (the flag-OFF shape)", rec.Code)
	}
}

// requireSuppressionContention proves the scope-row-lock
// serialization under parallel replicas of the dest handler:
// concurrent identical upserts produce exactly one 201 and the
// rest 200 on the same generation; concurrent distinct upserts
// all land as serialized chained generations with no deadlock.
func requireSuppressionContention(t *testing.T, db *retireLiveDB, handler http.Handler) {
	t.Helper()
	const workers = 8
	type result struct {
		code int
		gen  string
		body string
	}
	burst := func(bodyFor func(int) string) []result {
		start := make(chan struct{})
		out := make(chan result, workers)
		var wg sync.WaitGroup
		for i := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				rec := suppPostLive(handler, "key", suppLivePath, bodyFor(i), "")
				r := result{code: rec.Code, body: rec.Body.String()}
				var parsed struct {
					GenerationID string `json:"generation_id"`
				}
				if json.Unmarshal(rec.Body.Bytes(), &parsed) == nil {
					r.gen = parsed.GenerationID
				}
				out <- r
			}()
		}
		close(start)
		wg.Wait()
		close(out)
		var results []result
		for r := range out {
			results = append(results, r)
		}
		return results
	}

	suppReset(t, db)
	deadBefore := db.deadlocks(t)
	same := burst(func(int) string { return suppBody("conc-same", "burst") })
	created, unchanged := 0, 0
	gen := ""
	for _, r := range same {
		switch r.code {
		case http.StatusCreated:
			created++
		case http.StatusOK:
			unchanged++
		default:
			t.Errorf("identical burst: status = %d %q, want 201 or 200", r.code, r.body)
		}
		if gen == "" {
			gen = r.gen
		} else if r.gen != gen {
			t.Errorf("identical burst: generation %q differs from %q, want one generation", r.gen, gen)
		}
	}
	if created != 1 || unchanged != workers-1 {
		t.Fatalf("identical burst: %d created, %d unchanged, want exactly 1 and %d", created, unchanged, workers-1)
	}
	if g, _, w := suppCounts(t, db); g != 1 || w != 1 {
		t.Fatalf("identical burst counts = %d generations, %d work items, want 1/1", g, w)
	}

	distinct := burst(func(i int) string { return suppBody(fmt.Sprintf("conc-%d", i), "burst") })
	gens := map[string]bool{}
	for _, r := range distinct {
		if r.code != http.StatusCreated {
			t.Errorf("distinct burst: status = %d %q, want 201 for every distinct suppression", r.code, r.body)
		}
		gens[r.gen] = true
	}
	if len(gens) != workers {
		t.Fatalf("distinct burst generations = %d, want %d serialized chained generations", len(gens), workers)
	}
	if g, _, w := suppCounts(t, db); g != 1+workers || w != 1+workers {
		t.Fatalf("distinct burst counts = %d generations, %d work items, want %d/%d", g, w, 1+workers, 1+workers)
	}
	// The newest generation carries the full set: conc-same plus
	// the eight distinct suppressions.
	var newest string
	if err := db.admin.QueryRow(db.ctx, `SELECT generation_id FROM scope_generations WHERE scope_id = $1 ORDER BY ingested_at DESC, generation_id DESC LIMIT 1`, suppLiveScope).Scan(&newest); err != nil {
		t.Fatalf("read newest generation: %v", err)
	}
	if n := db.count(t, `SELECT count(*) FROM fact_records WHERE scope_id = $1 AND generation_id = $2`, suppLiveScope, newest); n != 1+workers {
		t.Fatalf("facts in newest generation = %d, want the full chained set of %d", n, 1+workers)
	}
	if d := db.deadlocks(t); d != deadBefore {
		t.Fatalf("deadlocks = %d, want %d (no deadlock under contention)", d, deadBefore)
	}
}

// TestSupplyChainSuppressionsArbiterProbeLive proves the probe's
// ON CONFLICT arbiter half on a live schema. A writer role over
// the full census probes compatible; dropping the
// projector_scope_claim_fences primary key — the scope-insert
// trigger's ON CONFLICT (scope_id) arbiter — keeps the old
// relkind-only shape passing (the red leg: without the arbiter
// check the schema probes compatible and only 500s at request
// time) while the probe files incompatible naming the table. The
// fences table carries no foreign-key references (migration 130
// forbids them), so the drop is fixture-safe on this test's own
// scratch database; nothing is re-granted afterwards.
func TestSupplyChainSuppressionsArbiterProbeLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the suppression arbiter probe leg needs a live database")
	}
	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "sarb", pgpools.AdminWriteGrants(false))
	roleDB, err := sql.Open("pgx", db.roleDSN(role, "auto"))
	if err != nil {
		t.Fatalf("open probe role pool: %v", err)
	}
	t.Cleanup(func() { _ = roleDB.Close() })
	if report, err := pgpools.ProbeAdminWrite(context.Background(), roleDB, false); err != nil || report.Verdict != pgpools.VerdictCompatible {
		t.Fatalf("full-manifest probe = (%v, %v), want compatible before the arbiter drop", report, err)
	}
	db.exec(t, `ALTER TABLE projector_scope_claim_fences DROP CONSTRAINT projector_scope_claim_fences_pkey`)
	const relkindOnly = `SELECT EXISTS (
	    SELECT 1
	    FROM pg_catalog.pg_class AS c
	    JOIN pg_catalog.pg_namespace AS n ON n.oid = c.relnamespace
	    WHERE n.nspname = 'public'
	      AND c.relname = 'projector_scope_claim_fences'
	      AND c.relkind IN ('r', 'p')
	)`
	var relkindOK bool
	if err := roleDB.QueryRow(relkindOnly).Scan(&relkindOK); err != nil || !relkindOK {
		t.Fatalf("relkind-only shape = (%v, %v), want true: the red leg needs the pre-arbiter check to pass the dropped-arbiter schema", relkindOK, err)
	}
	report, err := pgpools.ProbeAdminWrite(context.Background(), roleDB, false)
	if err != nil {
		t.Fatalf("arbiter-dropped probe error = %v, want a verdict", err)
	}
	if report.Verdict != pgpools.VerdictIncompatible || !slices.Equal(report.Missing, []string{"table projector_scope_claim_fences"}) {
		t.Fatalf("arbiter-dropped probe = (%s, %v), want incompatible naming only the arbiter-less table", report.Verdict, report.Missing)
	}
}

// requireSuppressionLeastPrivilege pins the two roles against
// each other and against their own censuses with direct SQL.
func requireSuppressionLeastPrivilege(t *testing.T, db *retireLiveDB, writer, reader liveRole) {
	t.Helper()
	writerGranted := []string{
		`SELECT payload FROM fact_records`,
		`SELECT scope_id FROM projector_scope_claim_fences`,
		`SELECT generation_id, status FROM scope_generations`,
		`SELECT scope_id, status, active_generation_id FROM ingestion_scopes`,
	}
	writerDenied := []string{
		// Cohesive admin writer (#889): no auth-table writes, the
		// audit table stays append-only, and no TRUNCATE or DDL
		// rides any census.
		`INSERT INTO identity_users DEFAULT VALUES`,
		`UPDATE browser_sessions SET tenant_id = tenant_id`,
		`UPDATE governance_audit_events SET event_id = event_id`,
		`DELETE FROM governance_audit_events`,
		`TRUNCATE fact_records`,
		`CREATE TABLE public.suppression_live_probe (i int)`,
	}
	readerGranted := []string{`SELECT payload FROM fact_records`}
	readerDenied := []string{
		`INSERT INTO fact_records DEFAULT VALUES`,
		`INSERT INTO scope_generations DEFAULT VALUES`,
		`INSERT INTO fact_work_items DEFAULT VALUES`,
		`UPDATE ingestion_scopes SET status = status`,
	}
	for _, q := range writerGranted {
		if got := db.sqlStateAs(t, writer, q); got != "" {
			t.Errorf("granted writer read %.60q = %s, want success", q, got)
		}
	}
	for _, q := range writerDenied {
		if got := db.sqlStateAs(t, writer, q); got != sqlStateDenied {
			t.Errorf("%s as writer = %q, want %s", q, got, sqlStateDenied)
		}
	}
	for _, q := range readerGranted {
		if got := db.sqlStateAs(t, reader, q); got != "" {
			t.Errorf("granted reader read %.60q = %s, want success", q, got)
		}
	}
	for _, q := range readerDenied {
		if got := db.sqlStateAs(t, reader, q); got != sqlStateDenied {
			t.Errorf("%s as reader = %q, want %s (the reader role can never write)", q, got, sqlStateDenied)
		}
	}
}

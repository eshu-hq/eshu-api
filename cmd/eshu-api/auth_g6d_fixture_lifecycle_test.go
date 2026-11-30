// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
)

// g6dConfigState is a config's status and the status of its active
// revision, read on owner.
func g6dConfigState(t *testing.T, owner *sql.DB, id string) (status, activeRev string) {
	t.Helper()
	if err := owner.QueryRow(`SELECT status, COALESCE(active_revision_id, '') FROM identity_provider_configs
WHERE provider_config_id = $1`, id).Scan(&status, &activeRev); err != nil {
		t.Fatalf("read config %s: %v", id, err)
	}
	return status, activeRev
}

// TestFixture_AuthG6dEnableRejectsStaleRevision pins enable's
// compare-and-swap (G6/G7 ruling section 6; core
// query/admin/provider/config/mutations.go:383-401,
// storage/postgres/identity_provider_config_status_writes.go:30-66): the
// mock IdP parks enable's connection-test discovery request after the
// library has read the active revision, an update commits a new revision
// in that window (through the dest's own G6b mux on provider_write), and
// the released enable answers 409 because the revision it tested is no
// longer active. The config stays draft on the new revision, and the next
// enable tests and activates it. The reference mux runs the same
// choreography on its own database and answers the same bytes.
func TestFixture_AuthG6dEnableRejectsStaleRevision(t *testing.T) {
	core, calls := failingCore(t)
	p := newG6dPair(t, core.URL)
	dest, _, _ := g6dDest(t, core.URL, g6dWithProviderWrite(t, p.dest, g6dFixtureEnv(t, p.dest)))
	var stale []g2Answer
	for _, side := range []struct {
		name  string
		h     http.Handler
		owner *sql.DB
	}{{"dest", dest, p.dest.owner}, {"reference", p.refH, p.ref.owner}} {
		_, before := g6dConfigState(t, side.owner, g6dRace)
		held, release := p.idp.holdDiscovery()
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- g6dEnable(side.h, g6dRace) }()
		<-held
		update := g4Raw(side.h, g6bCase(g6dBase+g6dRace, g6dOIDCBody(t, "", p.idp.srv.URL, "cid-g6d-race-2", "g6d-stale-secret", true),
			g4Case{apply: g6dAdmin}))
		release()
		enable := <-done
		if update.Code != http.StatusOK {
			t.Fatalf("%s: update inside the probe window = %d, want 200", side.name, update.Code)
		}
		if enable.Code != http.StatusConflict {
			t.Errorf("%s: enable of the stale tested revision = %d, want 409", side.name, enable.Code)
		}
		stale = append(stale, g2Answer{status: enable.Code, body: normalizeG6b(enable.Body.String()), headers: map[string][]string{}})
		status, after := g6dConfigState(t, side.owner, g6dRace)
		if status != "draft" || after == before {
			t.Errorf("%s: after the stale enable the config is %s on the seeded revision %v, want draft on the new one", side.name, status, after == before)
		}
		if rec := g6dEnable(side.h, g6dRace); rec.Code != http.StatusOK {
			t.Errorf("%s: enable of the fresh revision = %d, want 200", side.name, rec.Code)
		}
		if status, now := g6dConfigState(t, side.owner, g6dRace); status != "active" || now != after {
			t.Errorf("%s: after the fresh enable the config is %s (same revision %v), want active on the updated revision", side.name, status, now == after)
		}
	}
	if d := diffG6b(stale[0], stale[1]); d != "" {
		t.Errorf("stale enable: %s", d)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// TestFixture_AuthG6dReadYourWrites pins read-your-writes across two dest
// replicas and across the pools of one boot (every auth library pool is
// primary-pinned): each replica mounts G6b (provider_write) beside G6d
// (provider_probe). A config created with a minted id on replica A is
// tested by the very next request on replica B and enabled on A; an update
// on B is tested on A and enabled on B, each answering on the state the
// previous request committed; and after every G6d request the governance
// audit row it appended on the audit pool is already visible to the owner.
func TestFixture_AuthG6dReadYourWrites(t *testing.T) {
	core, calls := failingCore(t)
	idp := newG6dIdP(t, "")
	f := newG6dFixture(t, testDEK(t), idp)
	env := g6dWithProviderWrite(t, f, g6dFixtureEnv(t, f))
	a, _, _ := g6dDest(t, core.URL, env)
	b, _, _ := g6dDest(t, core.URL, maps.Clone(env))
	audits := g4Scalar(t, f.owner, `SELECT count(*) FROM governance_audit_events`)
	audited := func(what string) {
		t.Helper()
		n := g4Scalar(t, f.owner, `SELECT count(*) FROM governance_audit_events`)
		if n <= audits {
			t.Fatalf("%s: no audit row visible right after the request (%d rows before, %d after)", what, audits, n)
		}
		audits = n
	}
	admin := g4Case{apply: g6dAdmin}
	created := g6bMustWrite(t, a, "create on A", g6bCase("/api/v0/auth/admin/provider-configs",
		g6dOIDCBody(t, "", idp.srv.URL, "cid-g6d-ryw", "g6d-ryw-secret-1", true), admin))
	audited("create on A")
	id := created.ProviderConfigID
	if r := g6dProbe(t, b, id); !r.OK {
		t.Fatalf("test-connection on B right after the create: ok=false (%s)", r.Detail)
	}
	audited("test-connection on B")
	if rec := g6dEnable(a, id); rec.Code != http.StatusOK {
		t.Fatalf("enable on A right after the test = %d, want 200", rec.Code)
	}
	audited("enable on A")
	updated := g6bMustWrite(t, b, "update on B", g6bCase(g6dBase+id,
		g6dOIDCBody(t, "", idp.srv.URL, "cid-g6d-ryw-2", "g6d-ryw-secret-2", true), admin))
	audited("update on B")
	if updated.RevisionID == created.RevisionID || updated.Status != "draft" {
		t.Fatalf("update on B = revision changed %v, status %q; want a new revision in draft", updated.RevisionID != created.RevisionID, updated.Status)
	}
	if r := g6dProbe(t, a, id); !r.OK {
		t.Fatalf("test-connection on A right after the update: ok=false (%s)", r.Detail)
	}
	audited("test-connection on A")
	if rec := g6dEnable(b, id); rec.Code != http.StatusOK {
		t.Fatalf("enable on B right after the update = %d, want 200 (a stale read would answer 409)", rec.Code)
	}
	audited("enable on B")
	if status, rev := g6dConfigState(t, f.owner, id); status != "active" || rev != updated.RevisionID {
		t.Fatalf("final state: the config is %s (on the updated revision %v), want active on it", status, rev == updated.RevisionID)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// TestFixture_AuthG6dProbeUsesTheSealedSecret proves the probe opens the
// stored sealed secret with the DEK (ESHU_AUTH_SECRET_ENC_KEY) on the
// provider_probe pool: with the seeding DEK, the dest's test-connection
// passes for an OIDC, a SAML (inline metadata) and a GitHub config against
// the in-process mock IdP; a dest booted on the same database with a
// different DEK reaches the IdP (discovery runs before the open) and then
// answers the library's decrypt failure, as does the owner-backed
// reference with that DEK, byte for byte; and that dest's enable answers
// the failed-test 400 on both sides, leaving the config draft.
func TestFixture_AuthG6dProbeUsesTheSealedSecret(t *testing.T) {
	core, calls := failingCore(t)
	idp := newG6dIdP(t, "")
	f := newG6dFixture(t, testDEK(t), idp)
	env := g6dFixtureEnv(t, f)
	dest, _, _ := g6dDest(t, core.URL, env)
	otherEnv := maps.Clone(env)
	otherEnv["ESHU_AUTH_SECRET_ENC_KEY"] = testDEK(t)
	if otherEnv["ESHU_AUTH_SECRET_ENC_KEY"] == f.dek {
		t.Fatal("testDEK returned the same key twice")
	}
	other, _, _ := g6dDest(t, core.URL, otherEnv)
	otherRef := g2Reference(t, f.owner, otherEnv)
	for _, id := range []string{g6dOIDC, g6dSAMLInline, g6dGitHub} {
		if r := g6dProbe(t, dest, id); !r.OK {
			t.Errorf("%s with the seeding DEK: ok=false (%s), want a pass", id, r.Detail)
		}
		hits := idp.discovery.Load() + idp.github.Load()
		got, want := g6dProbe(t, other, id), g6dProbe(t, otherRef, id)
		if got.OK || got.Detail != "stored secret failed to decrypt" {
			t.Errorf("%s with another DEK: ok=%v detail %q, want the library's decrypt failure", id, got.OK, got.Detail)
		}
		if got != want {
			t.Errorf("%s with another DEK: dest %+v, reference %+v", id, got, want)
		}
		if id != g6dSAMLInline && idp.discovery.Load()+idp.github.Load() < hits+2 {
			t.Errorf("%s with another DEK: the IdP saw no probe; the decrypt failure is not after the outbound call", id)
		}
	}
	for _, h := range []http.Handler{other, otherRef} {
		if rec := g6dEnable(h, g6dOIDC); rec.Code != http.StatusBadRequest {
			t.Errorf("enable with another DEK = %d, want the failed-test 400", rec.Code)
		}
	}
	if status, _ := g6dConfigState(t, f.owner, g6dOIDC); status != "draft" {
		t.Errorf("after the refused enables the config is %s, want draft", status)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("dest contacted core %d times, want 0", n)
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

import (
	"database/sql"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
)

// observation is one connect-failure callback.
type observation struct {
	pool   Pool
	reason string
}

// recorder collects observations; the callback may run on the
// database/sql opener goroutine, so it locks.
type recorder struct {
	mu  sync.Mutex
	got []observation
}

func (r *recorder) observe(pool Pool, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, observation{pool, reason})
}

func (r *recorder) all() []observation {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.got)
}

// openBoth opens the session and audit pools on two logins against the
// given socket hosts.
func openBoth(t *testing.T, sessionHost, auditHost string) *Pools {
	t.Helper()
	cfg, err := LoadConfig(envMap(map[string]string{
		SessionDSNEnv: "postgres://u_obs_s:pw@/db?sslmode=disable&host=" + sessionHost,
		AuditDSNEnv:   "postgres://u_obs_a:pw@/db?sslmode=disable&host=" + auditHost,
	}))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	return pools
}

func mustDB(t *testing.T, pools *Pools, pool Pool) *sql.DB {
	t.Helper()
	db, ok := pools.DB(pool)
	if !ok {
		t.Fatalf("%s pool missing", pool)
	}
	return db
}

// TestConnectObserverSeesEachFailedConnectOnce pins the seam
// (eshu-hq/eshu-api#523): every failed connect reaches the observer
// exactly once, labeled with its own pool and the same closed reason the
// returned ConnectError carries. The server's accept count is the
// independent dial count, so a retried or background dial the caller
// never saw would still have to match. The audit pool, healthy, reports
// nothing while the session pool fails.
func TestConnectObserverSeesEachFailedConnectOnce(t *testing.T) {
	refusing := newFakePG(t, "f", "off", "off", withAuthCode("28P01"))
	healthy := newFakePG(t, "f", "off", "off")
	pools := openBoth(t, refusing.host(), healthy.host())
	var rec recorder
	pools.SetConnectObserver(rec.observe)

	const attempts = 3
	for range attempts {
		_, err := connect(t, mustDB(t, pools, Session))
		if err == nil {
			t.Fatal("session connect succeeded, want the 28P01 refusal")
		}
	}
	c, err := connect(t, mustDB(t, pools, Audit))
	if err != nil {
		t.Fatalf("audit connect: %v", err)
	}
	_ = c.Close()

	got := rec.all()
	if len(got) != attempts || refusing.accepts.Load() != attempts {
		t.Fatalf("observations = %v, dials = %d, want %d of each", got, refusing.accepts.Load(), attempts)
	}
	for _, o := range got {
		if o != (observation{Session, adminwrite.ReasonAuth}) || !slices.Contains(ConnectReasons(), o.reason) {
			t.Fatalf("observation = %+v, want {session auth} from the closed set", o)
		}
	}

	// A pin refusal is a connect failure too, on the pool that saw it.
	super := newFakePG(t, "f", "off", "on")
	pinned := openBoth(t, healthy.host(), super.host())
	var pinRec recorder
	pinned.SetConnectObserver(pinRec.observe)
	if _, err := connect(t, mustDB(t, pinned, Audit)); err == nil {
		t.Fatal("superuser audit connect succeeded, want the pin refusal")
	}
	if got := pinRec.all(); !slices.Equal(got, []observation{{Audit, adminwrite.ReasonSuperuser}}) {
		t.Fatalf("pin observations = %v, want one {audit superuser}", got)
	}
}

// TestConnectObserverSilentOnSuccess pins the negative: successful
// connects, held so each is a fresh dial, never call the observer. It
// also pins the absent and replaced observer, and the nil receiver.
func TestConnectObserverSilentOnSuccess(t *testing.T) {
	healthy := newFakePG(t, "f", "off", "off")
	refusing := newFakePG(t, "f", "off", "off", withAuthCode("28000"))
	pools := openBoth(t, healthy.host(), refusing.host())
	var rec recorder
	pools.SetConnectObserver(rec.observe)
	for range 2 {
		c, err := connect(t, mustDB(t, pools, Session))
		if err != nil {
			t.Fatalf("session connect: %v", err)
		}
		defer func() { _ = c.Close() }()
	}
	if healthy.accepts.Load() != 2 {
		t.Fatalf("dials = %d, want 2 fresh connects", healthy.accepts.Load())
	}
	if got := rec.all(); len(got) != 0 {
		t.Fatalf("observations after successful connects = %v, want none", got)
	}

	// Positive control on the same pools: a failure is seen.
	if _, err := connect(t, mustDB(t, pools, Audit)); err == nil {
		t.Fatal("audit connect succeeded, want the 28000 refusal")
	}
	if got := rec.all(); !slices.Equal(got, []observation{{Audit, adminwrite.ReasonAuth}}) {
		t.Fatalf("observations = %v, want one {audit auth}", got)
	}

	// A replaced observer gets later failures; the old one does not.
	var next recorder
	pools.SetConnectObserver(next.observe)
	_, _ = connect(t, mustDB(t, pools, Audit))
	if len(rec.all()) != 1 || len(next.all()) != 1 {
		t.Fatalf("old = %v, new = %v, want the failure on the new observer only", rec.all(), next.all())
	}

	// No observer: the failure still returns its ConnectError.
	pools.SetConnectObserver(nil)
	_, err := connect(t, mustDB(t, pools, Audit))
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason() != adminwrite.ReasonAuth {
		t.Fatalf("err = %v, want the auth ConnectError", err)
	}
	if len(next.all()) != 1 {
		t.Fatalf("cleared observer still saw %v", next.all())
	}

	var none *Pools
	none.SetConnectObserver(rec.observe) // must not panic
	(&Pools{}).SetConnectObserver(rec.observe)
	(&Pools{}).connectFailed(Session, adminwrite.ReasonAuth)
}

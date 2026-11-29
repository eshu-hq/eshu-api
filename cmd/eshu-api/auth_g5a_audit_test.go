// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// TestAuthG5aAuditAppendSurvivesExpiredRequest pins the G5a wiring's
// GovernanceAudit (G5 ruling section 7): the five routes append on every
// outcome (every anonymous failed login included) through the wiring audit
// store with the raw request context, which the lane budget may already
// have ended. The G5a class must use the G4 decorated audit-pool store,
// unchanged: a decorator around an AUDIT-pool store (never a store over
// identity_login) that shares the chain's one audit counter, appends on a
// live context bounded by core's 500ms, and counts a failed (dropped)
// append on result=error. The handlers run on the identity_login pool.
func TestAuthG5aAuditAppendSurvivesExpiredRequest(t *testing.T) {
	pools := g5aTestPools(t, true, true, true)
	_, lib, _, err := g2Apply(t, "https://core:8443", g2BootEnv(t, nil), pools)
	if err != nil || lib.chain == nil {
		t.Fatalf("applyAuthComputeWith() = %v (chain built %v)", err, lib != nil && lib.chain != nil)
	}
	identityLogin, _ := pools.DB(authwrite.IdentityLogin)
	in := authLibraryInputs{getenv: bootEnv(g2BootEnv(t, nil)), apiKey: "key", pools: pools, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	class, err := authG5aMuxClass(lib, in, identityLogin)
	if err != nil {
		t.Fatalf("authG5aMuxClass() = %v", err)
	}
	if class.wave != "auth-G5a" || class.db != identityLogin {
		t.Fatalf("G5a class = wave %q, db is identity_login %v; want auth-G5a over the identity_login pool", class.wave, class.db == identityLogin)
	}
	store, ok := class.audit.(*authG4AuditStore)
	if !ok {
		t.Fatalf("G5a wiring GovernanceAudit = %T, want the G4 decorated audit-pool store", class.audit)
	}
	shared := lib.chain.audit.(*countingAuditAppender)
	if store.counted.counter != shared.counter {
		t.Fatal("the G5a audit decorator registered its own counter, want the chain's one shared series")
	}
	if _, isAppender := store.counted.next.(*countingAuditAppender); isAppender {
		t.Fatal("the G5a audit decorator wraps the chain appender, want the raw audit-pool store")
	}

	inner := &ctxStore{}
	store.counted.next = inner
	expired, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-expired.Done()
	if err := store.Append(expired, make([]coreserve.GovernanceAuditEvent, 1)); err != nil {
		t.Fatalf("Append on an expired request = %v", err)
	}
	if inner.appends != 1 || inner.ctxErr != nil {
		t.Fatalf("store appends = %d ctx err = %v, want one append on a live context", inner.appends, inner.ctxErr)
	}
	if !inner.hadCancel || inner.deadline <= 0 || inner.deadline > authG4AuditAppendTimeout {
		t.Fatalf("append deadline in %s (set %v), want within %s", inner.deadline, inner.hadCancel, authG4AuditAppendTimeout)
	}
	before := auditCounter(t, lib, "error")
	inner.err = errors.New("audit pool saturated")
	if err := store.Append(expired, make([]coreserve.GovernanceAuditEvent, 3)); err == nil {
		t.Fatal("failed append = nil, want the inner error")
	}
	if got := auditCounter(t, lib, "error"); got != before+3 {
		t.Fatalf("audit counter result=error = %v after a dropped 3-event append, want %v: drops must be counted", got, before+3)
	}

	if _, err := authG5aMuxClass(lib, authLibraryInputs{pools: g5aTestPools(t, true, false, true), log: in.log}, identityLogin); err == nil {
		t.Fatal("authG5aMuxClass without the audit pool = nil error, want a refusal")
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// Collector-failures acknowledgements query flag-gated local compute
// (satellite eshu-hq/eshu-api#321, epic #69). The route keeps its D3
// wave entry (api/d3_wave.go) and the wave registration loop
// (api/router.go); only the terminal behind the untouched D3 wave gate
// changes, through d3WaveTerminal (api/d3_wave_terminal.go).
//
// Flag OFF (default) is byte-for-byte today's behavior: the terminal is
// serveD3Terminated (the terminated local 503), and the store is never
// touched.
// Flag ON serves the shared-key class locally: the pinned apilib
// ServeAcknowledgementsQueryGated over internal/failureread, which wraps
// coreserve's reader. apilib gives core's answer order (nil store 503,
// bad JSON 400, 403 with core's text, then the store). ON never falls
// back to core (ADR-0002 binary ownership). apilib's {error, detail} bodies are core's shape for
// this route, so the lane writes no bytes of its own except the standing
// not-configured 503.
//
// Foreign credential classes fail closed locally at d3ReadGate (the gate
// 401, zero core contact; unifiedAuth ON judges them locally through
// coreserve.WrapCoreAuth, never relaying), exactly as on every sibling
// lane; the census claim covers the shared-key class only.
//
// Named divergences, each pinned by a test and recorded in
// docs/decisions/admin-p0-census.md (#321 block): a standby answers the
// not-configured 503; a hosted-sensitive acknowledgement on an instance
// whose projection is not current answers the fixed 500 where core
// answers 200; the 30 s budget answers the fixed 500 on expiry;
// relay-path headers are classified in the live proof; the pinned core
// vocabulary can lag a newer deployed core.

// adminCollectorAcksQueryPath is the route path the D3 wave carries.
const adminCollectorAcksQueryPath = "/api/v0/admin/collector-failures/acknowledgements/query"

// CollectorAcksRequestBudget bounds one local query end to end. It
// equals dispatchTimeout and stays under the server write
// timeout (45 s); an expiry answers the fixed 500.
const CollectorAcksRequestBudget = 30 * time.Second

// WithCollectorAckStore attaches store behind the local lane, wrapped
// in the per-request observer, and returns the server for chaining. A
// nil store leaves the lane unconfigured: calls answer the apilib
// not-configured 503. Pass a nil interface, never a typed-nil store.
func (s *Server) WithCollectorAckStore(store apilibadmin.TerminalFailureAckReader) *Server {
	if store == nil {
		s.collectorAcks = nil
		return s
	}
	s.collectorAcks = observedCollectorAckStore{inner: store}
	return s
}

// serveAdminCollectorAcksLocal terminates one shared-key
// acknowledgements query locally with zero core contact.
func (s *Server) serveAdminCollectorAcksLocal(w http.ResponseWriter, r *http.Request) {
	s.serveAdminCollectorAcksLocalAs(w, r, true)
}

// serveAdminCollectorAcksLocalAs is the testable core of the local lane;
// allScopes is the resolved caller scope (always true behind the wave
// gate today; allowed under unifiedAuth, which judges locally). Order:
// the family authorizer judgment (observed, then handed to apilib as
// the gate so the 403 lands where the library answers it), the request
// budget, then the apilib handler with the store-error hook. The
// dispatch outcome is filed from the answer actually written.
func (s *Server) serveAdminCollectorAcksLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	allowed := s.unifiedAuth || authorizeD3SharedKey(allScopes)
	if tel := s.telemetry; tel != nil {
		decision := decisionAllow
		if !allowed {
			decision = decisionDeny
		}
		tel.observeAuthorizer(classifyFamily(r.URL.Path), decision)
	}
	ctx, cancel := context.WithTimeout(r.Context(), CollectorAcksRequestBudget)
	defer cancel()
	note := &terminalFailureReadNote{}
	sw := &terminalFailureStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		apilibadmin.ServeAcknowledgementsQueryGated(sw, r.WithContext(withTerminalFailureNote(ctx, note)),
			s.collectorAcks, collectorAcksStoreError,
			func(*http.Request) bool { return allowed })
	})
	elapsed := time.Since(start)
	note.finish(sw.status)
	s.fileTerminalFailureReadOutcome(r, sw.status, elapsed)
	s.telemetry.observeTerminalFailureRead(r, sw, note, terminalFailureOpAcknowledgementsQuery, elapsed)
}

// collectorAcksStoreError is the lane's store-error hook. A standby
// refusal answers the not-configured 503 through the same apilib handler
// with a nil store (no hand-copied bytes) and claims the answer; every
// other failure is classified on the note and left to apilib's fixed 500
// or 499.
var collectorAcksStoreError = terminalFailureStoreErrorHook(func(w http.ResponseWriter, r *http.Request) {
	apilibadmin.ServeAcknowledgementsQueryGated(w, r, nil, nil, nil)
})

// ackNotCurrentInstance is the structural view of the reader's
// not-current refusal (internal/failureread ProjectionNotCurrentError). It
// carries the request's trimmed selectors, not core's refused instance,
// so each is empty when the filter did not pin it.
type ackNotCurrentInstance interface {
	ProjectionCollectorKind() string
	ProjectionInstanceID() string
}

// observedCollectorAckStore records each read on the request note: the
// record count on success, and the selectors carried by
// failureread.ProjectionNotCurrentError on a not-current refusal. It
// copies no selector from the filter itself, so a selector reaches a log
// only when core refused a record that selector matched.
type observedCollectorAckStore struct {
	inner apilibadmin.TerminalFailureAckReader
}

func (o observedCollectorAckStore) ListTerminalFailureAcks(ctx context.Context, filter apilibadmin.TerminalFailureAckListFilter) ([]apilibadmin.TerminalFailureAckRecord, error) {
	records, err := o.inner.ListTerminalFailureAcks(ctx, filter)
	note := terminalFailureNoteFrom(ctx)
	if note == nil {
		return records, err
	}
	if err == nil {
		note.items = len(records)
		return records, nil
	}
	var refused ackNotCurrentInstance
	if errors.As(err, &refused) {
		note.kind, note.instance = refused.ProjectionCollectorKind(), refused.ProjectionInstanceID()
	}
	return records, err
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"
)

// Admin mutation lane host (satellite eshu-hq/eshu-api#497, S3 of the
// admin mutations plan, epic #69). The thirteen existing admin mutation
// routes keep their registrations, their RequireAuth shared-key gate,
// and their write-through handlers; only the terminal inside the gate
// changes, through adminMutationTerminal, at the registration sites in
// api/router.go and api/native_singles.go (precedent: d3TrioTerminal).
//
// Each operation has its own flag, read once at boot. OFF (default) is
// byte-for-byte today's write-through. ON runs the operation handler a
// leaf wires through WithAdminMutationHandler, with core's shared auth
// context injected through WithAdminMutationAuthContext, and makes zero
// core calls. ON without either piece answers a local 503 with reason
// unconfigured and never forwards (ADR-0002 binary ownership).
//
// The host holds no lock, dedup cache, single-flight, admission cap,
// retry, or deadline: ledger, serialization, and audit stay inside the
// core handlers the leaves mount (contracts/d7-admin-four.md). Leaves
// add their own files only; this table, the server field, and the
// route edits are owned here.

// AdminMutationOp names one admin mutation operation in the closed
// lane table. Values are stable: they form the flag names and the
// operation label of eshu_api_admin_mutation_lane_total.
type AdminMutationOp string

// The closed admin mutation operation set, one per existing route.
const (
	AdminMutationWorkflowRetireUnclaimed      AdminMutationOp = "workflow_retire_unclaimed"
	AdminMutationCollectorFailuresAcknowledge AdminMutationOp = "collector_failures_acknowledge"
	AdminMutationReplay                       AdminMutationOp = "replay"
	AdminMutationReopen                       AdminMutationOp = "reopen"
	AdminMutationRefinalize                   AdminMutationOp = "refinalize"
	AdminMutationRecoverGenerations           AdminMutationOp = "recover_generations"
	AdminMutationBackfill                     AdminMutationOp = "backfill"
	AdminMutationDeadLetter                   AdminMutationOp = "dead_letter"
	AdminMutationSkip                         AdminMutationOp = "skip"
	AdminMutationReindex                      AdminMutationOp = "reindex"
	AdminMutationRepositoryRetirements        AdminMutationOp = "repository_retirements"
	AdminMutationScopeRetirements             AdminMutationOp = "scope_retirements"
	AdminMutationNVDBaselineTripClose         AdminMutationOp = "nvd_baseline_trip_close"
)

// adminMutationTable maps each operation to the route it hosts, in
// boot, exposition, and documentation order.
var adminMutationTable = [...]struct {
	op    AdminMutationOp
	route string
}{
	{AdminMutationWorkflowRetireUnclaimed, retireUnclaimedRoute},
	{AdminMutationCollectorFailuresAcknowledge, terminalFailureRoute},
	{AdminMutationReplay, recoveryReplayRoute},
	{AdminMutationReopen, recoveryReopenRoute},
	{AdminMutationRefinalize, recoveryRefinalizeRoute},
	{AdminMutationRecoverGenerations, recoveryRecoverGenerationsRoute},
	{AdminMutationBackfill, d7BackfillRoute},
	{AdminMutationDeadLetter, d7DeadLetterRoute},
	{AdminMutationSkip, d7SkipRoute},
	{AdminMutationReindex, d7ReindexRoute},
	{AdminMutationRepositoryRetirements, retirementRoute},
	{AdminMutationScopeRetirements, scopeRetirementRoute},
	{AdminMutationNVDBaselineTripClose, nvdBaselineTripCloseRoute},
}

// AdminMutationOps returns the closed operation set in table order. The
// slice is a copy.
func AdminMutationOps() []AdminMutationOp {
	ops := make([]AdminMutationOp, len(adminMutationTable))
	for i, entry := range adminMutationTable {
		ops[i] = entry.op
	}
	return ops
}

// adminMutationIndex returns op's table position.
func adminMutationIndex(op AdminMutationOp) (int, bool) {
	for i, entry := range adminMutationTable {
		if entry.op == op {
			return i, true
		}
	}
	return 0, false
}

// adminMutationRoute returns the route pattern op hosts.
func adminMutationRoute(op AdminMutationOp) (string, bool) {
	i, ok := adminMutationIndex(op)
	if !ok {
		return "", false
	}
	return adminMutationTable[i].route, true
}

const (
	// adminMutationLongWriteBudget is the 360s execution window for the
	// long-running ledger mutations (#327 recover-generations, #328
	// refinalize, #333 repository-retirements).
	adminMutationLongWriteBudget = 360 * time.Second
	// adminMutationWriteHeadroom matches serverWriteTimeout (45s) minus
	// dispatchTimeout (30s) so socket writes have room beyond execution.
	adminMutationWriteHeadroom = 15 * time.Second
	// AdminMutationLongWriteDeadline is the derived socket write bound
	// (360s execution + 15s write headroom) for long-running ledger mutations
	// (#327 recover-generations, #328 refinalize, #333 repository-retirements).
	AdminMutationLongWriteDeadline = adminMutationLongWriteBudget + adminMutationWriteHeadroom
)

// AdminMutationLongWriteEnabled reports whether any long-running admin mutation
// compute lane (#327, #328, #333) is enabled in getenv.
func AdminMutationLongWriteEnabled(getenv func(string) string) bool {
	return AdminMutationComputeEnabled(AdminMutationRecoverGenerations, getenv) ||
		AdminMutationComputeEnabled(AdminMutationRefinalize, getenv) ||
		AdminMutationComputeEnabled(AdminMutationRepositoryRetirements, getenv)
}

func adminMutationWriteBudget(op AdminMutationOp) time.Duration {
	switch op {
	case AdminMutationRecoverGenerations, AdminMutationRefinalize, AdminMutationRepositoryRetirements:
		return adminMutationLongWriteBudget
	default:
		return dispatchTimeout
	}
}

// adminMutationOpForRoute returns the operation hosting route.
func adminMutationOpForRoute(route string) (AdminMutationOp, bool) {
	for _, entry := range adminMutationTable {
		if entry.route == route {
			return entry.op, true
		}
	}
	return "", false
}

// AdminMutationComputeEnvVar returns op's flag name,
// ESHU_API_ADMIN_MUTATION_<OP>_COMPUTE, or "" for an op outside the
// table. There is no master flag.
func AdminMutationComputeEnvVar(op AdminMutationOp) string {
	if _, ok := adminMutationIndex(op); !ok {
		return ""
	}
	return "ESHU_API_ADMIN_MUTATION_" + strings.ToUpper(string(op)) + "_COMPUTE"
}

// AdminMutationComputeEnabled reports whether op's flag is on: "1" or
// "true", trimmed, case-insensitive. Anything else, and any op outside
// the table, is off. A nil getenv reads the process environment.
func AdminMutationComputeEnabled(op AdminMutationOp, getenv func(string) string) bool {
	flag := AdminMutationComputeEnvVar(op)
	if flag == "" {
		return false
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(flag))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// adminMutationLane is one operation's boot-time state.
type adminMutationLane struct {
	on      bool
	handler http.Handler
}

// adminMutationHost is the server's lane state. It is written at boot
// only and read-only while serving, so it needs no lock.
type adminMutationHost struct {
	lanes [len(adminMutationTable)]adminMutationLane
	// authContext injects core's shared auth context ({Mode: shared,
	// SubjectClass: shared_token, AllScopes: true}) into the request
	// context before the operation handler runs. Nil is unconfigured.
	// The binary wires coreserve.ContextWithSharedAuthContext
	// (cmd/eshu-api/admin_mutation_pools.go, eshu-hq/eshu-api#336).
	authContext func(context.Context) context.Context
}

// mustAdminMutationIndex returns op's position or panics: an unknown op
// at boot is a programmer error.
func mustAdminMutationIndex(op AdminMutationOp) int {
	i, ok := adminMutationIndex(op)
	if !ok {
		panic("eshu-api: unknown admin mutation operation " + string(op))
	}
	return i
}

// WithAdminMutationCompute switches op's lane flag and returns the
// server for chaining. It panics on an op outside the table.
func (s *Server) WithAdminMutationCompute(op AdminMutationOp, on bool) *Server {
	s.adminMutation.lanes[mustAdminMutationIndex(op)].on = on
	return s
}

// WithAdminMutationHandler attaches h as op's local operation handler
// and returns the server for chaining. A nil h leaves the lane
// unconfigured. It panics on an op outside the table.
func (s *Server) WithAdminMutationHandler(op AdminMutationOp, h http.Handler) *Server {
	s.adminMutation.lanes[mustAdminMutationIndex(op)].handler = h
	return s
}

// WithAdminMutationAuthContext attaches the shared auth-context
// injector every ON lane runs before its handler, and returns the
// server for chaining. Nil leaves every lane unconfigured.
func (s *Server) WithAdminMutationAuthContext(fn func(context.Context) context.Context) *Server {
	s.adminMutation.authContext = fn
	return s
}

// adminMutationTerminal picks the terminal behind RequireAuth for one
// mutation route: a table route gets the per-request flag switch, any
// other route keeps legacy.
func (s *Server) adminMutationTerminal(route string, legacy http.HandlerFunc) http.HandlerFunc {
	op, ok := adminMutationOpForRoute(route)
	if !ok {
		return legacy
	}
	return s.adminMutationTerminalForOp(op, legacy)
}

// adminMutationTerminalForOp is adminMutationTerminal for a route the
// table cannot name: the scope-retirements GET shares the POST lane's
// flag, handler, and fail-closed legacy, but the table holds one route
// per operation.
func (s *Server) adminMutationTerminalForOp(op AdminMutationOp, legacy http.HandlerFunc) http.HandlerFunc {
	i := mustAdminMutationIndex(op)
	return func(w http.ResponseWriter, r *http.Request) {
		if s.adminMutation.lanes[i].on {
			s.serveAdminMutationLocal(w, r, op)
			return
		}
		legacy(w, r)
	}
}

// serveAdminMutationLocal is the ON lane for op, with zero core
// contact. Order: unconfigured origin (legacy bytes), unconfigured lane
// (no handler or no auth context), the family authorizer allow, then
// the handler on the injected context with the request otherwise
// untouched. The handler runs under local panic containment
// (eshu-hq/eshu-api#702), so a panic before headers are written answers
// the standard 500 JSON error envelope, counts as failed, and files
// outcome="local_error" instead of dropping the connection.
func (s *Server) serveAdminMutationLocal(w http.ResponseWriter, r *http.Request, op AdminMutationOp) {
	start := time.Now()
	sw := &adminMutationStatusWriter{ResponseWriter: w}
	result := adminMutationResultFailed
	defer func() {
		s.fileAdminMutationOutcome(r, sw, op, result, time.Since(start))
	}()
	lane := s.adminMutation.lanes[mustAdminMutationIndex(op)]
	inject := s.adminMutation.authContext
	switch {
	case lane.handler == nil || (!s.unifiedAuth && inject == nil):
		result = adminMutationResultUnconfigured
		writeError(sw, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: admin mutation lane is not configured")
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(classifyFamily(r.URL.Path), decisionAllow)
	}
	budget := adminMutationWriteBudget(op)
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(budget + adminMutationWriteHeadroom))
	targetReq := r
	if !s.unifiedAuth {
		targetReq = r.WithContext(inject(r.Context()))
	}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.handler.ServeHTTP(sw, targetReq)
	})
	result = adminMutationResultFor(sw.status)
}

// adminMutationStatusWriter sniffs the status and the Retry-After
// header the lane writes, without buffering the body.
type adminMutationStatusWriter struct {
	http.ResponseWriter
	status     int
	retryAfter bool
}

// WriteHeader records the first status and Retry-After, then forwards.
func (w *adminMutationStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write defaults the status to 200 like net/http, then forwards.
func (w *adminMutationStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the wrapped writer to http.ResponseController, so a
// leaf can flush or extend deadlines through the lane.
func (w *adminMutationStatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

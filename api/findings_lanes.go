// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
)

// Findings flag-gated local compute (epic #69, findings drive; census
// docs/decisions/secrets-iam-census.md, its binding arbiter ruling,
// and docs/decisions/terraform-drift-census.md). One coreserve library
// mux (built by cmd/eshu-api/findings_boot.go over the shared findings
// reader pool, internal/findingsread) serves five read families:
// documentation, secrets/IAM, IaC, Terraform config-vs-state drift,
// and AWS runtime-drift findings (#369). Six flags, default OFF and
// read once at boot, switch them: one per family (including
// ESHU_API_TERRAFORM_DRIFT_COMPUTE for #444 and
// ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE for #369), plus a separate flag
// for POST /api/v0/iac/dead.
//
// Each family owns its routes through its own selector in its own file
// (api/secretsiam_compute.go, api/findings_documentation.go,
// api/findings_iac.go, api/findings_terraform_drift.go,
// api/aws_runtime_drift_compute.go): one case per route, no all-routes
// switch. A route reaches the lane only when a selector claims it.
// Five selectors are wired: w8aWaveTerminal (api/status_compute.go)
// asks findingsTerminal for the five secrets/IAM GETs, POST
// /api/v0/terraform/config-state-drift/findings, and POST
// /api/v0/aws/runtime-drift/findings; the documentation case of
// d4FamilyTerminal (api/d4_family_terminal.go)
// asks the documentation selector for the six documentation GETs
// through documentationWaveTerminal; and iacWriteThrough (api/iac.go),
// inside RequireAuth, asks the IaC selector by r.Pattern for all six IaC
// routes (five behind ESHU_API_IAC_COMPUTE plus POST /api/v0/iac/dead
// behind ESHU_API_IAC_DEAD_COMPUTE). The wave gates and RequireAuth stay untouched: on the wave
// routes foreign credential classes still relay and credential-less
// calls keep the standing 401 with zero core contact; on the IaC
// routes every credential but the shared key keeps RequireAuth's 401.
//
// Flag OFF is byte-for-byte today's behavior: the routed terminal
// calls the wave's own forward and the library is never touched. Flag
// ON serves the shared-key class locally: the request reaches the
// library mux with its credential intact (the wave gate already judged
// the shared key, and the library's auth chain re-judges it
// identically). ON never falls back to core: a missing library, an
// unprobed reader on a PG-legged route, or an unready graph on a
// graph-legged route answers the local not-configured 503 before the
// library is touched — a DB-nil library answers 500, which no sibling
// lane exposes. Later families add selector entries and routed
// terminals in their own files; the state below and its setters are
// shared, so they never touch api/server.go or cmd/eshu-api/boot.go.

// The six findings compute flags. Each is read once at boot by
// cmd/eshu-api; unset or any value other than "1" or "true" (trimmed,
// any case) keeps that family on its core forwards. Rollback for a
// family is its one boolean, with no data migration.
const (
	// DocumentationComputeEnvVar switches the documentation family.
	DocumentationComputeEnvVar = "ESHU_API_DOCUMENTATION_COMPUTE"
	// SecretsIAMComputeEnvVar switches the secrets/IAM family.
	SecretsIAMComputeEnvVar = "ESHU_API_SECRETS_IAM_COMPUTE"
	// IaCComputeEnvVar switches the IaC family, except POST
	// /api/v0/iac/dead.
	IaCComputeEnvVar = "ESHU_API_IAC_COMPUTE"
	// IaCDeadComputeEnvVar switches POST /api/v0/iac/dead alone.
	IaCDeadComputeEnvVar = "ESHU_API_IAC_DEAD_COMPUTE"
	// TerraformDriftComputeEnvVar switches POST
	// /api/v0/terraform/config-state-drift/findings alone.
	TerraformDriftComputeEnvVar = "ESHU_API_TERRAFORM_DRIFT_COMPUTE"
	// AWSRuntimeDriftComputeEnvVar switches POST
	// /api/v0/aws/runtime-drift/findings alone (#369).
	AWSRuntimeDriftComputeEnvVar = "ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE"
)

// FindingsFlags is the boot reading of the six findings flags.
type FindingsFlags struct {
	Documentation   bool
	SecretsIAM      bool
	IaC             bool
	IaCDead         bool
	TerraformDrift  bool
	AWSRuntimeDrift bool
}

// Any reports whether at least one findings flag is on: the boot opens
// the findings reader and builds the mux only then.
func (f FindingsFlags) Any() bool {
	return f.Documentation || f.SecretsIAM || f.IaC || f.IaCDead || f.TerraformDrift || f.AWSRuntimeDrift
}

// FindingsFlagsFromEnv reads the six flags. A nil getenv reads the
// process environment. Default off: today's behavior.
func FindingsFlagsFromEnv(getenv func(string) string) FindingsFlags {
	if getenv == nil {
		getenv = os.Getenv
	}
	on := func(name string) bool {
		switch strings.ToLower(strings.TrimSpace(getenv(name))) {
		case "1", "true":
			return true
		default:
			return false
		}
	}
	return FindingsFlags{
		Documentation:   on(DocumentationComputeEnvVar),
		SecretsIAM:      on(SecretsIAMComputeEnvVar),
		IaC:             on(IaCComputeEnvVar),
		IaCDead:         on(IaCDeadComputeEnvVar),
		TerraformDrift:  on(TerraformDriftComputeEnvVar),
		AWSRuntimeDrift: on(AWSRuntimeDriftComputeEnvVar),
	}
}

// FindingsRequestBudget bounds one local findings library call end to
// end. It equals the relay dispatch timeout and stays under the server
// write timeout (45 s), the sibling lanes' choice; the PG legs carry no
// handler timeout of their own (census "Time bounds").
const FindingsRequestBudget = 30 * time.Second

// findingsBudgetRetryAfter is the Retry-After the expiry 503 carries.
const findingsBudgetRetryAfter = "1"

// findingsBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const findingsBudgetMessage = "eshu-api: the findings compute library did not answer within the request budget; retry"

// findingsLanes is the findings compute state, embedded in Server. The
// boot writes it once; serving only reads it.
type findingsLanes struct {
	// findingsFlags are the six family flags. Zero value: all off.
	findingsFlags FindingsFlags
	// findingsLibrary is the shared library mux. Nil is the
	// unconfigured lane: flag-ON calls answer the local 503.
	findingsLibrary http.Handler
	// findingsDBReady reports whether the library was built over a
	// probed findings reader pool, so PG-legged routes may reach it.
	findingsDBReady bool
	// findingsGraphReady reports whether the library was built over an
	// opened graph source, so graph-legged routes (secrets/IAM
	// posture-summary, IaC resources) may reach it.
	findingsGraphReady bool
	// findingsBudget bounds one library call. Zero is the
	// FindingsRequestBudget default; tests shorten it.
	findingsBudget time.Duration
}

// WithFindingsFlags sets the six findings flags and returns the server
// for chaining. The zero value is all off: the core forwards.
func (s *Server) WithFindingsFlags(flags FindingsFlags) *Server {
	s.findingsFlags = flags
	return s
}

// WithFindingsLibrary attaches h as the shared findings library mux and
// returns the server for chaining. A nil h is the unconfigured lane.
func (s *Server) WithFindingsLibrary(h http.Handler) *Server {
	s.findingsLibrary = h
	return s
}

// WithFindingsDBReady reports whether the attached library was built
// over a probed findings reader pool and returns the server for
// chaining. Default not ready: PG-legged calls answer the local 503.
func (s *Server) WithFindingsDBReady(ready bool) *Server {
	s.findingsDBReady = ready
	return s
}

// WithFindingsGraphReady reports whether the attached library was
// built over an opened graph source and returns the server for
// chaining. Default not ready: graph-legged calls answer the local 503.
func (s *Server) WithFindingsGraphReady(ready bool) *Server {
	s.findingsGraphReady = ready
	return s
}

// findingsRequestBudget is the budget this server applies.
func (s *Server) findingsRequestBudget() time.Duration {
	if s.findingsBudget > 0 {
		return s.findingsBudget
	}
	return FindingsRequestBudget
}

// findingsTerminal returns the routed terminal of the family selector
// that claims path, or nil when none does (the wave keeps its own
// terminal). Each family's selector is one case per flipped route.
func (s *Server) findingsTerminal(path string) http.HandlerFunc {
	for _, pick := range []func(string) http.HandlerFunc{
		s.secretsIAMTerminal,
		s.documentationTerminal,
		s.iacTerminal,
		s.terraformDriftTerminal,
		s.awsRuntimeDriftTerminal,
	} {
		if h := pick(path); h != nil {
			return h
		}
	}
	return nil
}

// serveFindingsLocalAs is the testable core of the findings local
// lane; allScopes is the resolved caller scope (always true behind the
// wave gates), needsDB marks a PG-legged route, needsGraph a
// graph-legged one. Order mirrors the sibling lanes: unconfigured
// origin, the W8a family authorizer, the readiness gate, then the
// library under the request budget. The dispatch outcome is filed from
// the answer actually written.
func (s *Server) serveFindingsLocalAs(w http.ResponseWriter, r *http.Request, allScopes, needsDB, needsGraph bool) {
	start := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeW8aSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			w8aFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	library := s.findingsLibrary
	if library == nil || (needsDB && !s.findingsDBReady) || (needsGraph && !s.findingsGraphReady) {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: findings compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.findingsRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		library.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the budget
		// expired: answer the retryable 503 instead of filing
		// local_ok on an implicit empty 200.
		sw.Header().Set("Retry-After", findingsBudgetRetryAfter)
		writeBackendUnavailable(sw, r, findingsBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}

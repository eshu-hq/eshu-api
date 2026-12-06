// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// Ask boot (epic #69, issue #338, census docs/decisions/ask-census.md).
// POST /api/v0/ask is an orchestrated read-only agent endpoint with zero
// direct PostgreSQL handles, zero direct Neo4j handles, and zero
// poolbudget terms. When ESHU_API_ASK_COMPUTE is ON, boot builds core's
// Ask handler via coreserve.BuildAsk with:
//   - a deferred InProcessHandler resolved to Server.Handler once built,
//   - an allowlisted + collision-guarded askGateGetenv exposing only the
//     5 static Ask keys plus at most 1 safe credential Handle env var.
//
// The built handler is attached even when ESHU_ASK_ENABLED is unset or
// false so shared-key POST /api/v0/ask answers core's exact default-off
// 503 JSON locally with zero core-origin contact.

const (
	askEnabledEnvVar          = "ESHU_ASK_ENABLED"
	askNarrationEnabledEnvVar = "ESHU_ASK_NARRATION_ENABLED"
	askMaxIterationsEnvVar    = "ESHU_ASK_MAX_ITERATIONS"
	askMaxToolCallsPerTurnVar = "ESHU_ASK_MAX_TOOL_CALLS_PER_TURN"
	askProviderProfilesEnvVar = "ESHU_SEMANTIC_PROVIDER_PROFILES_JSON"
	askSourceClassAgentReason = "agent_reasoning"
	askCredKindEnvVar         = "environment_variable"
)

// askStaticEnvAllowlist is the exact closed set of 5 static Ask keys
// forwarded from the process environment into coreserve.BuildAsk.
var askStaticEnvAllowlist = map[string]struct{}{
	askEnabledEnvVar:          {},
	askNarrationEnabledEnvVar: {},
	askMaxIterationsEnvVar:    {},
	askMaxToolCallsPerTurnVar: {},
	askProviderProfilesEnvVar: {},
}

// askBlockedHandlePrefixes rejects credential_source.handle values that
// collide with eshu-api, core, store, telemetry, or cloud runtime
// secrets, flags, or DSNs (checked case-insensitively).
var askBlockedHandlePrefixes = []string{
	"ESHU_",
	"PG",
	"DATABASE_",
	"DB_",
	"POSTGRES_",
	"NEO4J_",
	"OTEL_",
	"AWS_",
	"AZURE_",
	"GCP_",
	"GOOGLE_",
	"GITHUB_",
	"GH_",
	"KUBERNETES_",
	"VAULT_",
	"SSH_",
	"LD_",
	"DYLD_",
	"SSL_",
	"TLS_",
}

// askBlockedHandleExact rejects standard process/environment variables
// that must never be exfiltrated as outbound provider credentials
// (checked case-insensitively).
var askBlockedHandleExact = map[string]struct{}{
	"PATH":        {},
	"HOME":        {},
	"USER":        {},
	"LOGNAME":     {},
	"SHELL":       {},
	"TERM":        {},
	"PWD":         {},
	"TMPDIR":      {},
	"TZ":          {},
	"LANG":        {},
	"LC_ALL":      {},
	"HOSTNAME":    {},
	"KUBECONFIG":  {},
	"GOPATH":      {},
	"GOROOT":      {},
	"GOCACHE":     {},
	"HTTP_PROXY":  {},
	"HTTPS_PROXY": {},
	"NO_PROXY":    {},
	"ALL_PROXY":   {},
}

// deferredHandler holds an http.Handler wired after Server.Handler is
// constructed at the end of boot. Calls before set fail closed with 503
// instead of panicking on a nil handler.
type deferredHandler struct {
	target atomic.Pointer[http.Handler]
}

func (d *deferredHandler) set(h http.Handler) {
	if h == nil {
		return
	}
	d.target.Store(&h)
}

func (d *deferredHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p := d.target.Load(); p != nil && *p != nil {
		(*p).ServeHTTP(w, r)
		return
	}
	http.Error(w, "eshu-api: in-process ask handler is not initialized", http.StatusServiceUnavailable)
}

// askBootBuild holds the single coreserve.BuildAsk construction shared
// between the status answer-narration lane (#282, CoreServeDeps.NarrationPosture)
// and the Ask compute lane (#338, POST /api/v0/ask). Built once before
// status_boot whenever either ESHU_API_STATUS_COMPUTE or ESHU_API_ASK_COMPUTE
// is ON; nil when both flags are OFF.
type askBootBuild struct {
	result   coreserve.AskResult
	deferred *deferredHandler
	built    bool
}

// buildAskOnceWith constructs coreserve.BuildAsk at most once at boot
// when either ESHU_API_STATUS_COMPUTE or ESHU_API_ASK_COMPUTE is
// enabled. When both flags are OFF, it skips BuildAsk completely and
// returns nil.
func buildAskOnceWith(getenv func(string) string, apiKey string, log *slog.Logger, builder func(coreserve.AskDeps) coreserve.AskResult) *askBootBuild {
	if !api.StatusComputeEnabled(getenv) && !api.AskComputeEnabled(getenv) {
		return nil
	}
	return buildAskDirect(getenv, apiKey, log, builder)
}

func buildAskDirect(getenv func(string) string, apiKey string, log *slog.Logger, builder func(coreserve.AskDeps) coreserve.AskResult) *askBootBuild {
	if builder == nil {
		builder = coreserve.BuildAsk
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	deferred := &deferredHandler{}
	gated := askGateGetenv(getenv, log)
	res := builder(coreserve.AskDeps{
		Getenv:           gated,
		InProcessHandler: deferred,
		APIKey:           apiKey,
		Logger:           log,
	})
	return &askBootBuild{
		result:   res,
		deferred: deferred,
		built:    true,
	}
}

// applyAskCompute reads ESHU_API_ASK_COMPUTE once at boot and wires the
// local Ask lane when ON:
//   - OFF (default): reads ONLY ESHU_API_ASK_COMPUTE, builds nothing,
//     returns nil, and leaves POST /api/v0/ask on serveLeafBTerminated.
//   - ON: builds core's Ask handler via coreserve.BuildAsk using
//     askGateGetenv and a deferredHandler, attaches res.Handler even
//     when ESHU_ASK_ENABLED is unset/false (default-off 503 parity),
//     and returns the deferredHandler for the caller to bind to
//     Server.Handler once built.
func applyAskCompute(srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) *deferredHandler {
	return applyAskComputeBuilt(srv, getenv, apiKey, nil, nil, log)
}

// applyAskComputeBuilt wires the local Ask lane from a prebuilt
// askBootBuild (constructed once before status_boot when either
// ESHU_API_STATUS_COMPUTE or ESHU_API_ASK_COMPUTE is ON).
//   - When ESHU_API_ASK_COMPUTE is OFF: leaves POST /api/v0/ask relaying
//     to core (srv.WithAskCompute(false)) and returns nil even when built
//     is non-nil (for example STATUS=1, ASK=0).
//   - When ESHU_API_ASK_COMPUTE is ON: mounts built.result.Handler
//     without rebuilding, or builds once via buildAskDirect using builder
//     (defaulting to coreserve.BuildAsk only when builder is nil) if built
//     is nil.
func applyAskComputeBuilt(srv *api.Server, getenv func(string) string, apiKey string, built *askBootBuild, builder func(coreserve.AskDeps) coreserve.AskResult, log *slog.Logger) *deferredHandler {
	return applyAskComputeBuiltUnified(srv, getenv, apiKey, built, builder, nil, log)
}

func applyAskComputeBuiltUnified(srv *api.Server, getenv func(string) string, apiKey string, built *askBootBuild, builder func(coreserve.AskDeps) coreserve.AskResult, unified *unifiedAuthBoot, log *slog.Logger) *deferredHandler {
	on := api.AskComputeEnabled(getenv)
	srv.WithAskCompute(on)
	if !on {
		return nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if built == nil || !built.built {
		built = buildAskDirect(getenv, apiKey, log, builder)
	}
	srv.WithAskHandler(wrapCoreAuthWithUnified(unified, built.result.Handler))
	log.Info("ask compute lane wired",
		"flag", api.AskComputeEnvVar,
		"adapter_ready", built.result.AdapterReady(),
		"socket_write_timeout_ms", api.AskSocketWriteTimeout.Milliseconds())
	return built.deferred
}

// askGateGetenv returns an allowlisted + collision-guarded getenv for
// coreserve.BuildAsk. It permits ONLY:
//  1. The 5 static Ask environment variables in askStaticEnvAllowlist
//     (unless explicitly targeted by a rejected credential_source.handle).
//  2. At most 1 collision-guarded credential_source.handle env var name
//     parsed from the selected agent_reasoning profile in
//     ESHU_SEMANTIC_PROVIDER_PROFILES_JSON when kind == "environment_variable".
//
// Any non-allowlisted key (or any handle rejected by the collision
// guard, including collisions with static Ask keys) returns "" without
// invoking the underlying getenv.
func askGateGetenv(getenv func(string) string, log *slog.Logger) func(string) string {
	if getenv == nil {
		return func(string) string { return "" }
	}
	var (
		once           sync.Once
		allowedHandle  string
		rejectedHandle string
		rejected       bool
	)
	resolve := func() {
		raw := getenv(askProviderProfilesEnvVar)
		handle, rejHandle, rej := resolveAllowedAskCredentialHandle(raw)
		if rej && log != nil {
			log.Warn("ask: credential_source.handle rejected by collision guard",
				"flag", api.AskComputeEnvVar)
		}
		allowedHandle = handle
		rejectedHandle = rejHandle
		rejected = rej
	}
	return func(key string) string {
		once.Do(resolve)
		if rejected && strings.EqualFold(key, rejectedHandle) {
			return ""
		}
		if _, ok := askStaticEnvAllowlist[key]; ok {
			return getenv(key)
		}
		if allowedHandle != "" && key == allowedHandle {
			return getenv(key)
		}
		return ""
	}
}

type askProfileRecord struct {
	SourceClasses    []string `json:"source_classes"`
	CredentialSource struct {
		Kind   string `json:"kind"`
		Handle string `json:"handle"`
	} `json:"credential_source"`
}

type askProfilesEnvelope struct {
	Profiles []askProfileRecord `json:"profiles"`
}

// resolveAllowedAskCredentialHandle extracts the credential_source.handle
// of the first agent_reasoning profile in raw when its kind is
// "environment_variable". It returns (handle, "", false) when safe,
// ("", candidate, true) when a handle was present (or empty under
// environment_variable) and rejected by the collision guard, and
// ("", "", false) when no environment_variable agent_reasoning profile
// is configured.
func resolveAllowedAskCredentialHandle(raw string) (allowedHandle, rejectedHandle string, rejected bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	var profiles []askProfileRecord
	if strings.HasPrefix(raw, "[") {
		if err := json.Unmarshal([]byte(raw), &profiles); err != nil {
			return "", "", false
		}
	} else {
		var env askProfilesEnvelope
		if err := json.Unmarshal([]byte(raw), &env); err != nil {
			return "", "", false
		}
		profiles = env.Profiles
	}
	for _, p := range profiles {
		if !hasAgentReasoningClass(p.SourceClasses) {
			continue
		}
		if strings.TrimSpace(p.CredentialSource.Kind) != askCredKindEnvVar {
			return "", "", false
		}
		candidate := strings.TrimSpace(p.CredentialSource.Handle)
		if !isSafeAskCredentialHandle(candidate) {
			return "", candidate, true
		}
		return candidate, "", false
	}
	return "", "", false
}

func hasAgentReasoningClass(classes []string) bool {
	for _, c := range classes {
		if strings.TrimSpace(c) == askSourceClassAgentReason {
			return true
		}
	}
	return false
}

// isSafeAskCredentialHandle validates that handle is a well-formed
// environment variable identifier that does not collide (case-insensitively)
// with eshu-api, core, store, telemetry, cloud, or standard process
// environment variables.
func isSafeAskCredentialHandle(handle string) bool {
	if !isValidEnvVarName(handle) {
		return false
	}
	upper := strings.ToUpper(handle)
	if _, blocked := askBlockedHandleExact[upper]; blocked {
		return false
	}
	for _, prefix := range askBlockedHandlePrefixes {
		if strings.HasPrefix(upper, prefix) {
			return false
		}
	}
	return true
}

func isValidEnvVarName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isLetter := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

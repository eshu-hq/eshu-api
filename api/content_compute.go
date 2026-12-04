// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"time"

	"go.opentelemetry.io/otel/trace"
)

// Content local-compute host (epic eshu-hq/eshu-api#69, content
// section #400-#406; binding design ruling on #69, comment
// 7397169629). The seven content POSTs keep their wave entries
// (api/content_wave.go, api/content_search_wave.go), their wave gates,
// and their OFF terminals; only the terminal behind each gate can
// change, and only in the route switches
// (contentTerminatedHandler, contentSearchTerminatedHandler), one
// line per route, by the leaf that flips it.
//
// Each route has its own flag, read once at boot. OFF (default) is
// byte-for-byte today's forward. ON serves the shared-key class
// locally through the one coreserve.NewCoreServeMux the boot builds
// over the content reader pool (cmd/eshu-api/content_boot.go) and
// makes zero core calls; a missing piece answers the local 503 and
// never forwards (ADR-0002 binary ownership). A flag whose leaf has
// not merged serves nothing locally: its route switch line still names the
// forward. Rollback for every route is its one boolean.
//
// The host holds no lock, cache, or retry: the library owns the
// reads, and this table, the server field, and the switch seam are
// owned here. Leaves add their own files only.

// The seven canonical content compute flags, pinned by
// TestContentComputeFlagsAreCanonical. "1" or "true" (trimmed, any
// case) arms the route; anything else keeps the forward.
const (
	// ContentFilesReadComputeEnvVar gates POST /api/v0/content/files/read.
	ContentFilesReadComputeEnvVar = "ESHU_API_CONTENT_FILES_READ_COMPUTE"
	// ContentFilesLinesComputeEnvVar gates POST /api/v0/content/files/lines.
	ContentFilesLinesComputeEnvVar = "ESHU_API_CONTENT_FILES_LINES_COMPUTE"
	// ContentEntitiesReadComputeEnvVar gates POST
	// /api/v0/content/entities/read.
	ContentEntitiesReadComputeEnvVar = "ESHU_API_CONTENT_ENTITIES_READ_COMPUTE"
	// ContentFilesSearchComputeEnvVar gates POST
	// /api/v0/content/files/search.
	ContentFilesSearchComputeEnvVar = "ESHU_API_CONTENT_FILES_SEARCH_COMPUTE"
	// ContentEntitiesSearchComputeEnvVar gates POST
	// /api/v0/content/entities/search.
	ContentEntitiesSearchComputeEnvVar = "ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE"
	// ContentDockerfileInstallsSearchComputeEnvVar gates POST
	// /api/v0/content/dockerfile-installs/search.
	ContentDockerfileInstallsSearchComputeEnvVar = "ESHU_API_CONTENT_DOCKERFILE_INSTALLS_SEARCH_COMPUTE"
	// ContentPHPConfigSearchComputeEnvVar gates POST
	// /api/v0/content/php-config/search.
	ContentPHPConfigSearchComputeEnvVar = "ESHU_API_CONTENT_PHP_CONFIG_SEARCH_COMPUTE"
)

// ContentRequestBudget bounds one local content library call end to
// end. It equals the relay dispatch timeout and the code dark-lane
// budget, and stays under the server write timeout. The library's own
// content search budget (2000 ms default) runs inside it.
const ContentRequestBudget = codeFlowLocalBudget

// contentComputeRoute is one entry of the closed content compute table.
type contentComputeRoute struct {
	// op is the closed operation label used in fixed messages.
	op string
	// path is the exact wave route path.
	path string
	// envVar is the route's compute flag.
	envVar string
	// search marks a W4 search-wave route: it takes the search lane's
	// authorizer and deny text.
	search bool
	// semantic marks a route whose rerank reads the semantic embedder:
	// governed provider profiles with no local embedder refuse it
	// locally.
	semantic bool
}

// contentComputeRoutes is the closed table, in wave order.
// TestContentComputeRoutesMatchTheWaves pins it against the two wave
// tables.
var contentComputeRoutes = [...]contentComputeRoute{
	{op: "files read", path: contentFilesReadPath, envVar: ContentFilesReadComputeEnvVar},
	{op: "files lines", path: contentFilesLinesPath, envVar: ContentFilesLinesComputeEnvVar},
	{op: "entities read", path: contentEntitiesReadPath, envVar: ContentEntitiesReadComputeEnvVar},
	{op: "files search", path: contentFilesSearchPath, envVar: ContentFilesSearchComputeEnvVar, search: true, semantic: true},
	{op: "entities search", path: contentEntitiesSearchPath, envVar: ContentEntitiesSearchComputeEnvVar, search: true, semantic: true},
	{op: "dockerfile-installs search", path: contentDockerfileInstallsSearchPath, envVar: ContentDockerfileInstallsSearchComputeEnvVar, search: true},
	{op: "php-config search", path: contentPHPConfigSearchPath, envVar: ContentPHPConfigSearchComputeEnvVar, search: true},
}

// Content search route paths. The W4 wave table spells the same
// literals; TestContentComputeRoutesMatchTheWaves keeps them equal.
const (
	contentFilesSearchPath              = "/api/v0/content/files/search"
	contentEntitiesSearchPath           = "/api/v0/content/entities/search"
	contentDockerfileInstallsSearchPath = "/api/v0/content/dockerfile-installs/search"
	contentPHPConfigSearchPath          = "/api/v0/content/php-config/search"
)

// ContentComputeEnvVars returns the seven canonical flags in table
// order. The slice is a copy.
func ContentComputeEnvVars() []string {
	out := make([]string, len(contentComputeRoutes))
	for i, r := range contentComputeRoutes {
		out[i] = r.envVar
	}
	return out
}

// AnyContentComputeEnabled reports whether any content compute flag is
// on. The boot reads it once: all OFF opens nothing and builds no mux.
// With any ON, a valid embedder, a blank or production query profile and
// a shared key, the boot asks for the shared content reader; the pool
// opens only with a set DSN, and the mux is built only after a
// compatible probe.
func AnyContentComputeEnabled(getenv func(string) string) bool {
	for _, r := range contentComputeRoutes {
		if codeFlowComputeEnabled(getenv, r.envVar) {
			return true
		}
	}
	return false
}

// contentComputeHost is the per-route content lane state. The zero
// value is every route OFF with no library. The boot wires it once; it
// is read-only while serving.
type contentComputeHost struct {
	// on holds each route's flag, in table order.
	on [len(contentComputeRoutes)]bool
	// library is the coreserve.NewCoreServeMux the boot built over the
	// content pool. Nil is the unconfigured lane: flipped ON routes
	// answer the local 503 and never forward; an unflipped route keeps
	// the forward.
	library http.Handler
	// providerProfiles reports that the boot found governed semantic
	// provider profiles with the local embedder unset or blank: the
	// flipped ON semantic search routes then answer the local 503 (the
	// mux never sees the profiles); an unflipped route keeps the forward.
	providerProfiles bool
	// budget overrides ContentRequestBudget when positive (tests).
	budget time.Duration
	// tracerProvider overrides the otel global tracer provider for the
	// content span when non-nil (tests).
	tracerProvider trace.TracerProvider
}

// contentComputeIndex returns the table position of path.
func contentComputeIndex(path string) (int, bool) {
	for i, r := range contentComputeRoutes {
		if r.path == path {
			return i, true
		}
	}
	return 0, false
}

// enabled reports whether the route at path is armed.
func (h *contentComputeHost) enabled(path string) bool {
	i, ok := contentComputeIndex(path)
	return ok && h.on[i]
}

// requestBudget returns the local call budget.
func (h *contentComputeHost) requestBudget() time.Duration {
	if h.budget > 0 {
		return h.budget
	}
	return ContentRequestBudget
}

// WithContentComputeFlags reads every content compute flag once from
// getenv (nil reads the process environment) and arms each route from
// its own flag. It returns the server for chaining.
func (s *Server) WithContentComputeFlags(getenv func(string) string) *Server {
	for i, r := range contentComputeRoutes {
		s.contentCompute.on[i] = codeFlowComputeEnabled(getenv, r.envVar)
	}
	return s
}

// WithContentLibrary attaches h as the content library mux and returns
// the server for chaining. A nil h is the unconfigured lane. Pass a nil
// interface, never a typed-nil handler.
func (s *Server) WithContentLibrary(h http.Handler) *Server {
	s.contentCompute.library = h
	return s
}

// WithContentProviderProfiles records whether the boot refused the
// semantic searches (governed provider profiles configured with the
// local embedder unset or blank; cmd/eshu-api decides) and returns the
// server for chaining. True keeps flipped ON semantic search routes
// on the local 503; an unflipped route keeps the forward.
func (s *Server) WithContentProviderProfiles(present bool) *Server {
	s.contentCompute.providerProfiles = present
	return s
}

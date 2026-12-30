// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package routes

import (
	"fmt"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/workloadid"
)

// Capability is the contract capability for route-to-caller tracing.
const Capability = "call_graph.route_to_caller"

// Request describes one route-to-caller lookup: an endpoint path with an
// optional HTTP method, bounded to one repository, service, or service
// name, with the traversal depth and row limits. It decodes from the
// route's JSON body unchanged from its codequery home; codequery keeps a
// type alias so every existing spelling still resolves.
type Request struct {
	RepoID      string `json:"repo_id"`
	ServiceID   string `json:"service_id"`
	ServiceName string `json:"service_name"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	MaxDepth    int    `json:"max_depth"`
	Limit       int    `json:"limit"`
	Offset      int    `json:"offset"`
}

// MaxOffset caps zero-based route-to-caller pagination offset.
const MaxOffset = 10000

// Normalize trims the selectors, upper-cases the method, and floors and
// caps the depth and row limits to the handler's bounds.
func (r *Request) Normalize() {
	r.RepoID = strings.TrimSpace(r.RepoID)
	r.ServiceID = strings.TrimSpace(r.ServiceID)
	r.ServiceName = strings.TrimSpace(r.ServiceName)
	r.Method = strings.ToUpper(strings.TrimSpace(r.Method))
	r.Path = strings.TrimSpace(r.Path)
	if r.MaxDepth <= 0 {
		r.MaxDepth = 2
	}
	if r.MaxDepth > 5 {
		r.MaxDepth = 5
	}
	if r.Limit <= 0 {
		r.Limit = 25
	}
	if r.Limit > 100 {
		r.Limit = 100
	}
}

// Validate rejects requests with no path or no repository/service
// selector.
func (r Request) Validate() error {
	if r.Offset < 0 {
		return fmt.Errorf("offset must be >= 0")
	}
	if r.Offset > MaxOffset {
		return fmt.Errorf("offset must be <= %d", MaxOffset)
	}
	if r.Path == "" {
		return fmt.Errorf("path is required")
	}
	if r.RepoID == "" && r.ServiceID == "" && r.ServiceName == "" {
		return fmt.Errorf("repo_id, service_id, or service_name is required")
	}
	return nil
}

// AllowedByScope reports whether the request's repository selector falls
// inside the caller's grant. A grantless caller sees nothing; an empty
// request selector is allowed through so the read itself resolves to no
// rows rather than leaking which endpoints exist.
func AllowedByScope(access querycontract.RepositoryAccessFilter, req Request) bool {
	if access.Empty() {
		return false
	}
	return req.RepoID == "" || access.AllowsRepositoryID(req.RepoID)
}

// Route is one resolved endpoint with its HANDLES_ROUTE handler, shaped
// from a joined endpoint/handler row.
type Route struct {
	EndpointID  string
	WorkloadID  string
	Path        string
	RepoID      string
	Method      string
	Framework   string
	HandlerID   string
	HandlerName string
	FilePath    string
	Language    string
	StartLine   int
	EndLine     int
}

// RouteFromRow shapes one joined endpoint/handler row into a Route.
func RouteFromRow(row map[string]any) Route {
	return Route{
		EndpointID:  querycontract.StringVal(row, "endpoint_id"),
		WorkloadID:  querycontract.StringVal(row, "workload_id"),
		Path:        querycontract.StringVal(row, "path"),
		RepoID:      querycontract.StringVal(row, "repo_id"),
		Method:      querycontract.StringVal(row, "http_method"),
		Framework:   querycontract.StringVal(row, "framework"),
		HandlerID:   querycontract.StringVal(row, "handler_id"),
		HandlerName: querycontract.StringVal(row, "handler_name"),
		FilePath:    querycontract.StringVal(row, "handler_file_path"),
		Language:    querycontract.StringVal(row, "handler_language"),
		StartLine:   querycontract.IntVal(row, "handler_start_line"),
		EndLine:     querycontract.IntVal(row, "handler_end_line"),
	}
}

// canonicalWorkloadEndpointMarker is the fragment a canonical
// repo-scoped workload id (workload:repository:<repo>:<name>) leaves in
// an endpoint id built from it; the legacy shadow endpoint carries the
// un-scoped workload:<name> form instead.
const canonicalWorkloadEndpointMarker = "workload:repository:"

const legacyWorkloadEndpointMarker = "workload:"

// HasMultipleEndpoints reports whether rows span more than one distinct
// endpoint node. The handler uses it to gate the workload-id enrichment
// read so single-endpoint ambiguities (two handlers on one endpoint) incur
// zero extra graph queries.
func HasMultipleEndpoints(rows []map[string]any) bool {
	seen := map[string]struct{}{}
	for _, row := range rows {
		route := RouteFromRow(row)
		key := route.EndpointID
		if key == "" {
			key = route.RepoID + "\x00" + route.Path
		}
		seen[key] = struct{}{}
		if len(seen) > 1 {
			return true
		}
	}
	return false
}

// isCanonicalWorkloadRoute reports whether route belongs to a canonical
// repo-scoped workload (workload:<repo_id>:<name>). Production :Endpoint
// nodes carry SHA-256 endpoint ids (endpoint:<24-hex>) and identify their
// workload via workload_id; synthetic fixtures may embed the workload id
// directly in endpoint_id, so both shapes are recognized (#13600).
func isCanonicalWorkloadRoute(route Route) bool {
	if route.WorkloadID != "" {
		return workloadid.ClassifyWorkloadSelector(route.WorkloadID) == workloadid.SelectorKindFullID
	}
	return strings.Contains(route.EndpointID, canonicalWorkloadEndpointMarker)
}

// extractEndpointWorkloadName extracts the workload name segment from a
// synthetic endpoint_id when workload_id is absent:
//   - canonical: "...workload:repository:<repo>:<name>[:...]" (or "...workload:repository:repository:<repo>:<name>[:...]")
//   - legacy:    "...workload:<name>[:...]" (without "workload:repository:")
//
// When canonical is true and expectedRepoID is non-empty, the extracted <repo>
// segment must match expectedRepoID (or its bare suffix after "repository:").
// Returns "" if the expected segment cannot be parsed cleanly or starts with "/".
func extractEndpointWorkloadName(endpointID, expectedRepoID string, canonical bool) string {
	if canonical {
		idx := strings.Index(endpointID, canonicalWorkloadEndpointMarker)
		if idx < 0 {
			return ""
		}
		rest := endpointID[idx+len(canonicalWorkloadEndpointMarker):]
		parts := strings.Split(rest, ":")
		// Strip optional redundant "repository" segment if present.
		if len(parts) > 0 && parts[0] == "repository" {
			if len(parts) < 3 {
				return ""
			}
			parts = parts[1:]
		}
		// Need <repo>:<name> where both are non-empty and name is not a path.
		if len(parts) < 2 {
			return ""
		}
		repoSeg := strings.TrimSpace(parts[0])
		name := strings.TrimSpace(parts[1])
		if repoSeg == "" || name == "" || name == "repository" || strings.HasPrefix(name, "/") {
			return ""
		}
		if expectedRepoID != "" {
			bareExpected := strings.TrimPrefix(expectedRepoID, "repository:")
			if repoSeg != expectedRepoID && repoSeg != bareExpected {
				return ""
			}
		}
		return name
	}
	if strings.Contains(endpointID, canonicalWorkloadEndpointMarker) {
		return ""
	}
	idx := strings.Index(endpointID, legacyWorkloadEndpointMarker)
	if idx < 0 {
		return ""
	}
	rest := endpointID[idx+len(legacyWorkloadEndpointMarker):]
	name, _, _ := strings.Cut(rest, ":")
	name = strings.TrimSpace(name)
	if name == "" || name == "repository" || strings.HasPrefix(name, "/") {
		return ""
	}
	return name
}

// isLegacyWorkloadShadowOf reports whether candidate is the pre-#5385
// unscoped workload:<name> twin of canonical on the same (repo_id, path).
// When workload_id is populated, the check proves exact twin identity via
// workloadid.NewWorkloadID(canonical.RepoID, legacyName) == canonical.WorkloadID
// so two distinct workloads in the same repository never collapse. When
// workload_id is absent (synthetic fixtures embedding workload ids in
// endpoint_id), both workload names must parse and match exactly.
func isLegacyWorkloadShadowOf(candidate, canonical Route) bool {
	if candidate.RepoID != canonical.RepoID || candidate.Path != canonical.Path {
		return false
	}
	if canonical.WorkloadID != "" {
		if workloadid.ClassifyWorkloadSelector(candidate.WorkloadID) != workloadid.SelectorKindHandle {
			return false
		}
		legacyName := workloadid.StripWorkloadHandlePrefix(candidate.WorkloadID)
		if legacyName == "" {
			return false
		}
		return workloadid.NewWorkloadID(canonical.RepoID, legacyName).String() == canonical.WorkloadID
	}
	if candidate.WorkloadID != "" {
		return false
	}
	canonicalName := extractEndpointWorkloadName(canonical.EndpointID, canonical.RepoID, true)
	legacyName := extractEndpointWorkloadName(candidate.EndpointID, "", false)
	return canonicalName != "" && legacyName != "" && canonicalName == legacyName
}

// dropLegacyWorkloadShadowRows removes legacy un-scoped workload
// shadow endpoints when exactly one canonical repo-scoped endpoint
// describes the same (repo_id, path) route (#13600). The shadow and
// the canonical node are one logical endpoint materialized twice, so
// preferring the canonical row is deterministic rather than a guess.
// Any other multi-endpoint shape (two canonical endpoints, a legacy
// endpoint from a different workload, a legacy shadow carrying a
// handler binding that the canonical node lacks or disagrees with, or
// an endpoint with no shadow relation) is returned untouched so the
// caller still answers ambiguous.
func dropLegacyWorkloadShadowRows(rows []map[string]any) []map[string]any {
	canonical := map[string]Route{}
	for _, row := range rows {
		route := RouteFromRow(row)
		if isCanonicalWorkloadRoute(route) {
			if existing, ok := canonical[route.EndpointID]; !ok || (existing.HandlerID == "" && route.HandlerID != "") {
				canonical[route.EndpointID] = route
			}
		}
	}
	if len(canonical) != 1 {
		return rows
	}
	var keep Route
	for _, route := range canonical {
		keep = route
	}
	filtered := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		route := RouteFromRow(row)
		if route.EndpointID == keep.EndpointID {
			filtered = append(filtered, row)
			continue
		}
		if !isLegacyWorkloadShadowOf(route, keep) {
			return rows
		}
		if route.HandlerID != "" && route.HandlerID != keep.HandlerID {
			return rows
		}
	}
	return filtered
}

// SelectRoute picks the single route the joined rows describe: the row
// carrying a handler wins, else the first endpoint row. More than one
// distinct endpoint or handler is ambiguous; no rows is not found. A
// legacy workload shadow endpoint beside its canonical counterpart is
// dropped first (dropLegacyWorkloadShadowRows).
func SelectRoute(rows []map[string]any) (Route, string, bool) {
	if len(rows) == 0 {
		return Route{}, "not_found", false
	}
	rows = dropLegacyWorkloadShadowRows(rows)
	var selected Route
	endpoints := map[string]struct{}{}
	handlers := map[string]struct{}{}
	for _, row := range rows {
		route := RouteFromRow(row)
		endpointKey := route.EndpointID
		if endpointKey == "" {
			endpointKey = route.RepoID + "\x00" + route.Path
		}
		endpoints[endpointKey] = struct{}{}
		if route.HandlerID != "" {
			handlers[route.HandlerID] = struct{}{}
			selected = route
		} else if selected.EndpointID == "" {
			selected = route
		}
	}
	if len(endpoints) > 1 || len(handlers) > 1 {
		return Route{}, "ambiguous", false
	}
	return selected, "ok", true
}

// RouteMap renders the endpoint half of the response route object.
func (r Route) RouteMap() map[string]any {
	return map[string]any{
		"endpoint_id": r.EndpointID,
		"repo_id":     r.RepoID,
		"method":      r.Method,
		"path":        r.Path,
		"framework":   r.Framework,
	}
}

// HandlerMap renders the handler half of the response route object.
func (r Route) HandlerMap() map[string]any {
	return map[string]any{
		"entity_id":   r.HandlerID,
		"name":        r.HandlerName,
		"file_path":   r.FilePath,
		"language":    r.Language,
		"repo_id":     r.RepoID,
		"start_line":  r.StartLine,
		"end_line":    r.EndLine,
		"truth_edge":  "HANDLES_ROUTE",
		"truth_level": "exact",
	}
}

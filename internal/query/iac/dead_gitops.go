// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iac

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/eshu-hq/eshu-api/internal/iacreachability"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// Graph-backed GitOps reachability for the dead-IaC content fallback
// (Refs eshu-hq/eshu#13454, #13460). When Handler.Graph is present, the
// kustomize family is enabled, and the requested scope contains a
// kustomization file, the fallback:
//   - loads catalog RepoMetadata (name, slug, remote URL) for cross-repo
//     ArgoCD repoURL resolution;
//   - discovers external GitOps control repositories (capped, grant-filtered)
//     and streams their non-Compose YAML via AddFile only (evidence, never
//     artifacts);
//   - suppresses kustomize cleanup findings for overlays the graph proves
//     reached via DEPLOYS_FROM/RECONCILES_FROM + transitive EXTENDS_BASE.
// Requests without kustomize files keep the zero-graph PG-only read shape.

const (
	// maxDeadIaCControlRepos caps how many graph-discovered GitOps control
	// repositories one dead-IaC request may stream as reachability
	// evidence. The same bound is the discovery query's LIMIT, so the cap
	// costs no extra graph rows.
	maxDeadIaCControlRepos = 10

	// deadIaCGitOpsFailedMessage is the fixed body for a failed GitOps
	// reachability pre-read (catalog metadata or graph); the backend error
	// is recorded on the handler span, never written to the client.
	deadIaCGitOpsFailedMessage = "read dead-IaC GitOps reachability failed"

	// Span attributes recording the GitOps pre-read outcome on the
	// dead-IaC handler span: how many control repositories were admitted
	// as evidence and how many overlays the graph proved reached.
	deadIaCControlReposAttr      = "eshu.query.dead_iac.control_repos"
	deadIaCGraphReachedCountAttr = "eshu.query.dead_iac.graph_reached_overlays"
)

// deadGitOpsControlReposCypher finds external repositories owning an
// ArgoCDApplicationSet or ArgoCDApplication that references a requested
// repository, either structurally (DEPLOYS_FROM / DISCOVERS_CONFIG_IN into
// the Repository node) or via comma-separated source-repo properties matching
// the repository's normalized/raw remote URL (case-insensitive, ignoring a
// trailing "/" and ".git") or its "/<repo_slug>" / ":<repo_slug>" suffix.
// Self-referencing repositories are excluded before ORDER BY + LIMIT $limit.
const deadGitOpsControlReposCypher = `
MATCH (r:Repository)
WHERE r.id IN $repo_ids
MATCH (a)
WHERE (a:ArgoCDApplicationSet OR a:ArgoCDApplication)
  AND a.repo_id IS NOT NULL AND a.repo_id <> ''
  AND NOT a.repo_id IN $repo_ids
  AND (NOT $enforce_grant OR a.repo_id IN $allowed_repo_ids)
WITH a, r,
  EXISTS { MATCH (a)-[:DEPLOYS_FROM|DISCOVERS_CONFIG_IN]->(r) } AS structural,
  [u IN split(coalesce(a.source_repos, ''), ',') +
        split(coalesce(a.generator_source_repos, ''), ',') +
        split(coalesce(a.template_source_repos, ''), ',') +
        split(coalesce(a.source_repo, ''), ',')
   WHERE trim(u) <> '' | toLower(trim(u))] AS raw_urls,
  toLower(coalesce(r.normalized_remote_url, '')) AS repo_normalized,
  toLower(coalesce(r.remote_url, '')) AS repo_remote,
  toLower(coalesce(r.repo_slug, '')) AS repo_slug
WITH a, structural, repo_slug,
  [u IN raw_urls | CASE WHEN u ENDS WITH '/' THEN substring(u, 0, size(u) - 1) ELSE u END] AS slash_trimmed,
  CASE WHEN repo_normalized ENDS WITH '/' THEN substring(repo_normalized, 0, size(repo_normalized) - 1) ELSE repo_normalized END AS norm_trimmed,
  CASE WHEN repo_remote ENDS WITH '/' THEN substring(repo_remote, 0, size(repo_remote) - 1) ELSE repo_remote END AS remote_trimmed
WITH a, structural, repo_slug,
  [u IN slash_trimmed | CASE WHEN u ENDS WITH '.git' THEN substring(u, 0, size(u) - 4) ELSE u END] AS urls,
  CASE WHEN norm_trimmed ENDS WITH '.git' THEN substring(norm_trimmed, 0, size(norm_trimmed) - 4) ELSE norm_trimmed END AS repo_normalized,
  CASE WHEN remote_trimmed ENDS WITH '.git' THEN substring(remote_trimmed, 0, size(remote_trimmed) - 4) ELSE remote_trimmed END AS repo_remote
WHERE structural
  OR any(u IN urls WHERE (repo_normalized <> '' AND u = repo_normalized)
       OR (repo_remote <> '' AND u = repo_remote)
       OR (repo_slug <> '' AND (u ENDS WITH ('/' + repo_slug) OR u ENDS WITH (':' + repo_slug))))
RETURN DISTINCT a.repo_id AS repo_id
ORDER BY repo_id
LIMIT $limit`

// deadGitOpsKustomizeReachedCypher returns every KustomizeOverlay in the
// requested repositories that a GitOps source deploys or reconciles from,
// transitively through EXTENDS_BASE (depth-bounded like the analyzer's own
// base propagation). Prefers ov.relative_path over ov.path (which may hold a
// container-absolute checkout path) and includes src.repo_id so scoped callers
// only accept reachability from repositories inside their grant.
const deadGitOpsKustomizeReachedCypher = `
MATCH (src)-[:DEPLOYS_FROM|RECONCILES_FROM]->(root:KustomizeOverlay)
WHERE ('ArgoCDApplicationSet' IN labels(src) OR 'ArgoCDApplication' IN labels(src) OR 'FluxKustomization' IN labels(src))
MATCH (root)-[:EXTENDS_BASE*0..6]->(ov:KustomizeOverlay)
WHERE ov.repo_id IN $repo_ids
RETURN DISTINCT ov.repo_id AS repo_id, coalesce(ov.relative_path, ov.path) AS path, src.repo_id AS src_repo_id`

// deadKustomizeArtifactRef keys one graph-reached Kustomize overlay by
// repository and clean directory.
type deadKustomizeArtifactRef struct {
	repoID string
	dir    string
}

// errDeadIaCGitOpsFailed marks a failed GitOps reachability pre-read
// (catalog metadata or graph) so the handler answers the fixed GitOps
// read-failure body instead of the file-read one.
var errDeadIaCGitOpsFailed = errors.New("read dead-IaC GitOps reachability failed")

// deadGitOpsInputs carries the handler's graph port plus the lazily
// populated GitOps reachability state for one dead-IaC content fallback.
// repos starts empty and is the same map instance StreamAnalyzer holds,
// so resolveKustomize populates requested and control repository identity
// metadata only when the kustomize family is enabled and the requested
// scope contains a kustomization file.
type deadGitOpsInputs struct {
	repos          map[string]iacreachability.RepoMetadata
	graph          querycontract.GraphQuery
	controlRepoIDs []string
	graphReached   map[deadKustomizeArtifactRef]struct{}
}

// resolveKustomize loads catalog identity metadata for the requested
// repositories and, when graph is wired, runs the two bounded graph reads
// (control-repository discovery and KustomizeOverlay reachability),
// merges admitted control-repository metadata into repos, and records the
// outcome counts on the request span. Callers invoke it only when the
// kustomize family is enabled and the requested scope contains a
// kustomization file, keeping non-kustomize scopes free of catalog and
// graph reads. A failed read fails closed: with kustomize artifacts in
// scope, findings computed without GitOps metadata or graph evidence
// would report deployed overlays as dead.
func (g *deadGitOpsInputs) resolveKustomize(
	ctx context.Context,
	content querycontract.ContentStore,
	repoIDs []string,
) error {
	repos, err := deadRepoMetadata(ctx, content, repoIDs)
	if err != nil {
		return err
	}
	for repoID, metadata := range repos {
		g.repos[repoID] = metadata
	}
	if g.graph == nil {
		return nil
	}
	controlRepoIDs, err := discoverDeadGitOpsControlRepos(ctx, g.graph, repoIDs)
	if err != nil {
		return err
	}
	g.controlRepoIDs = controlRepoIDs
	graphReached, err := deadGraphKustomizeReached(ctx, g.graph, repoIDs)
	if err != nil {
		return err
	}
	g.graphReached = graphReached
	if len(controlRepoIDs) > 0 {
		controlRepos, err := deadRepoMetadata(ctx, content, controlRepoIDs)
		if err != nil {
			return err
		}
		for repoID, metadata := range controlRepos {
			g.repos[repoID] = metadata
		}
	}
	trace.SpanFromContext(ctx).SetAttributes(
		attribute.Int(deadIaCControlReposAttr, len(g.controlRepoIDs)),
		attribute.Int(deadIaCGraphReachedCountAttr, len(g.graphReached)),
	)
	return nil
}

// plansContainKustomization reports whether any planned repository
// holds a kustomization file, i.e. whether artifact discovery produced
// at least one Kustomize artifact in scope. It gates the GitOps graph
// reads: with no kustomize artifact there is no kustomize finding for
// graph evidence to change.
func plansContainKustomization(plans []deadIaCRepoPlan) bool {
	for i := range plans {
		for _, relPath := range plans[i].otherPaths {
			base := path.Base(relPath)
			if strings.EqualFold(base, "kustomization.yaml") || strings.EqualFold(base, "kustomization.yml") {
				return true
			}
		}
	}
	return false
}

// discoverDeadGitOpsControlRepos runs the bounded control-repository
// discovery query and admits at most maxDeadIaCControlRepos repositories:
// requested repositories are excluded (their files are already streamed
// with artifact discovery) and every survivor must pass the caller's
// repository grant, widened with WithCanonicalScopeRepositories so a
// scope-granted caller is judged on the canonical repository id its scope
// names. A control repository outside the grant is dropped before any
// content read, so a scoped caller never reads another tenant's GitOps
// YAML.
func discoverDeadGitOpsControlRepos(
	ctx context.Context,
	graph querycontract.GraphQuery,
	repoIDs []string,
) ([]string, error) {
	access := querycontract.RepositoryAccessFilterFromContext(ctx).WithCanonicalScopeRepositories()
	if access.Empty() {
		return nil, nil
	}
	allowedRepoIDs := deadGitOpsAllowedRepoIDs(access)
	rows, err := graph.Run(ctx, deadGitOpsControlReposCypher, map[string]any{
		"repo_ids":         append([]string(nil), repoIDs...),
		"enforce_grant":    access.Scoped(),
		"allowed_repo_ids": allowedRepoIDs,
		"limit":            maxDeadIaCControlRepos,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: discover GitOps control repositories: %w", errDeadIaCGitOpsFailed, err)
	}
	requested := make(map[string]struct{}, len(repoIDs))
	for _, repoID := range repoIDs {
		requested[repoID] = struct{}{}
	}
	seen := make(map[string]struct{}, len(rows))
	admitted := make([]string, 0, len(rows))
	for _, row := range rows {
		repoID := strings.TrimSpace(querycontract.StringVal(row, "repo_id"))
		if repoID == "" {
			continue
		}
		if _, ok := requested[repoID]; ok {
			continue
		}
		if _, ok := seen[repoID]; ok {
			continue
		}
		seen[repoID] = struct{}{}
		if !access.AllowsRepositoryID(repoID) {
			continue
		}
		admitted = append(admitted, repoID)
	}
	sort.Strings(admitted)
	if len(admitted) > maxDeadIaCControlRepos {
		admitted = admitted[:maxDeadIaCControlRepos]
	}
	return admitted, nil
}

// deadGitOpsAllowedRepoIDs collects the sorted union of granted repository
// and scope IDs for scoped callers so discovery filters grants before LIMIT.
func deadGitOpsAllowedRepoIDs(access querycontract.RepositoryAccessFilter) []string {
	if !access.Scoped() {
		return []string{}
	}
	set := make(map[string]struct{}, len(access.Allowed)+len(access.AllowedRepositoryIDs)+len(access.AllowedScopeIDs))
	add := func(id string) {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			set[trimmed] = struct{}{}
		}
	}
	for id := range access.Allowed {
		add(id)
	}
	for _, id := range access.AllowedRepositoryIDs {
		add(id)
	}
	for _, id := range access.AllowedScopeIDs {
		add(id)
	}
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// deadGraphKustomizeReached returns the (repository, clean directory) set
// of Kustomize overlays the graph proves deployed for the requested
// repositories, filtering out evidence owned by repositories outside the
// caller's grant.
func deadGraphKustomizeReached(
	ctx context.Context,
	graph querycontract.GraphQuery,
	repoIDs []string,
) (map[deadKustomizeArtifactRef]struct{}, error) {
	rows, err := graph.Run(ctx, deadGitOpsKustomizeReachedCypher, map[string]any{
		"repo_ids": append([]string(nil), repoIDs...),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: read graph Kustomize reachability: %w", errDeadIaCGitOpsFailed, err)
	}
	access := querycontract.RepositoryAccessFilterFromContext(ctx).WithCanonicalScopeRepositories()
	reached := make(map[deadKustomizeArtifactRef]struct{}, len(rows))
	for _, row := range rows {
		srcRepoID := strings.TrimSpace(querycontract.StringVal(row, "src_repo_id"))
		if srcRepoID == "" || !access.AllowsRepositoryID(srcRepoID) {
			continue
		}
		repoID := strings.TrimSpace(querycontract.StringVal(row, "repo_id"))
		dir := normalizeDeadKustomizeDir(querycontract.StringVal(row, "path"))
		if repoID == "" || dir == "" {
			continue
		}
		reached[deadKustomizeArtifactRef{repoID: repoID, dir: dir}] = struct{}{}
	}
	return reached, nil
}

// normalizeDeadKustomizeDir reduces a Kustomize overlay path to the clean
// directory the analyzer keys artifacts by: a kustomization file path
// loses its final element, a directory path is kept as its path.Clean
// form.
func normalizeDeadKustomizeDir(raw string) string {
	cleaned := path.Clean(strings.TrimSpace(raw))
	if cleaned == "." {
		return ""
	}
	switch base := path.Base(cleaned); {
	case strings.EqualFold(base, "kustomization.yaml"),
		strings.EqualFold(base, "kustomization.yml"),
		strings.EqualFold(base, "Kustomization"):
		dir := path.Dir(cleaned)
		if dir == "." {
			return ""
		}
		return dir
	default:
		return cleaned
	}
}

// deadRepoMetadata loads analyzer repository identity metadata for the
// given repositories from the content catalog. Entries outside the
// requested set are ignored so the analyzer only resolves repoURLs to
// repositories this request actually streams.
func deadRepoMetadata(
	ctx context.Context,
	content querycontract.ContentStore,
	repoIDs []string,
) (map[string]iacreachability.RepoMetadata, error) {
	if content == nil || len(repoIDs) == 0 {
		return nil, nil
	}
	entries, err := content.ListRepositories(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: list repository metadata: %w", errDeadIaCGitOpsFailed, err)
	}
	wanted := make(map[string]struct{}, len(repoIDs))
	for _, repoID := range repoIDs {
		wanted[repoID] = struct{}{}
	}
	repos := make(map[string]iacreachability.RepoMetadata, len(repoIDs))
	for _, entry := range entries {
		if _, ok := wanted[entry.ID]; !ok {
			continue
		}
		repos[entry.ID] = iacreachability.RepoMetadata{
			Name:      entry.Name,
			RepoSlug:  entry.RepoSlug,
			RemoteURL: entry.RemoteURL,
		}
	}
	return repos, nil
}

// filterGraphReachedDeadIaCFindings drops kustomize cleanup findings for
// overlays the graph proved deployed. Other families pass through
// untouched: the graph read only speaks for Kustomize overlays.
func filterGraphReachedDeadIaCFindings(
	findings []deadIaCFinding,
	reached map[deadKustomizeArtifactRef]struct{},
) []deadIaCFinding {
	if len(reached) == 0 {
		return findings
	}
	kept := findings[:0]
	for _, finding := range findings {
		if finding.Family == "kustomize" {
			ref := deadKustomizeArtifactRef{
				repoID: finding.RepoID,
				dir:    normalizeDeadKustomizeDir(finding.Artifact),
			}
			if _, ok := reached[ref]; ok {
				continue
			}
		}
		kept = append(kept, finding)
	}
	return kept
}

// streamDeadGitOpsControlRepos streams each admitted control repository's
// YAML files into the analyzer as reachability evidence. Streaming goes
// through stream.AddFile only -- never stream.DiscoverPath -- so no
// artifact is ever discovered in a control repository and none of its
// overlays can appear as a finding. Compose definitions are excluded for
// the same reason: a control repository contributes GitOps evidence, not
// artifacts. The per-repository file limit and the shared content byte
// budget apply exactly as for requested repositories (fail closed, never
// truncate): a partial evidence set could report deployed overlays dead.
func streamDeadGitOpsControlRepos(
	ctx context.Context,
	content querycontract.ContentStore,
	controlRepoIDs []string,
	stream *iacreachability.StreamAnalyzer,
	contentBytes *int64,
) error {
	for _, repoID := range controlRepoIDs {
		plan, err := planDeadGitOpsControlRepo(ctx, content, repoID)
		if err != nil {
			return err
		}
		if len(plan.otherPaths) == 0 {
			continue
		}
		err = streamRepoPaths(ctx, content, &plan, plan.otherPaths, contentBytes, func(file iacreachability.File) error {
			if err := stream.AddFile(ctx, file); err != nil {
				return fmt.Errorf("%w: %w", errDeadIaCAnalyzeFailed, err)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// planDeadGitOpsControlRepo lists one control repository's YAML paths
// (preferring the narrow index-only ListRepoFilePaths read) under the
// same deadFileLimit bound as a requested repository.
func planDeadGitOpsControlRepo(
	ctx context.Context,
	content querycontract.ContentStore,
	repoID string,
) (deadIaCRepoPlan, error) {
	plan := deadIaCRepoPlan{repoID: repoID}
	if err := ctx.Err(); err != nil {
		return plan, fmt.Errorf("list GitOps files for %q: %w", repoID, err)
	}
	if pathLister, ok := content.(deadIaCPathLister); ok {
		paths, err := pathLister.ListRepoFilePaths(ctx, repoID, deadFileLimit+1)
		if err != nil {
			return plan, fmt.Errorf("list GitOps files for %q: %w", repoID, err)
		}
		if len(paths) > deadFileLimit {
			return plan, fmt.Errorf("%w: more than %d files in %q", errDeadIaCFileLimitExceeded, deadFileLimit, repoID)
		}
		for _, relPath := range paths {
			if isDeadGitOpsYAMLPath(relPath) {
				plan.otherPaths = append(plan.otherPaths, relPath)
			}
		}
		return plan, nil
	}
	files, err := content.ListRepoFiles(ctx, repoID, deadFileLimit+1)
	if err != nil {
		return plan, fmt.Errorf("list GitOps files for %q: %w", repoID, err)
	}
	if len(files) > deadFileLimit {
		return plan, fmt.Errorf("%w: more than %d files in %q", errDeadIaCFileLimitExceeded, deadFileLimit, repoID)
	}
	for _, file := range files {
		if !isDeadGitOpsYAMLPath(file.RelativePath) {
			continue
		}
		if strings.TrimSpace(file.Content) != "" {
			if plan.inlineBodies == nil {
				plan.inlineBodies = map[string]string{}
			}
			plan.inlineBodies[file.RelativePath] = file.Content
		}
		plan.otherPaths = append(plan.otherPaths, file.RelativePath)
	}
	return plan, nil
}

// isDeadGitOpsYAMLPath reports whether a control-repository path is YAML
// evidence worth streaming: a .yaml/.yml file that is not a Compose
// definition (Compose streaming discovers service artifacts, which a
// control repository must never contribute).
func isDeadGitOpsYAMLPath(relPath string) bool {
	lower := strings.ToLower(relPath)
	if !strings.HasSuffix(lower, ".yaml") && !strings.HasSuffix(lower, ".yml") {
		return false
	}
	return !iacreachability.IsComposePath(relPath)
}

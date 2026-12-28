// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iac

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
)

// dead_gitops_test.go pins graph-backed GitOps reachability for POST /api/v0/iac/dead.

const (
	deadGitOpsTargetRepoID  = "repository:r_target"
	deadGitOpsControlRepoID = "repository:r_control"

	deadGitOpsProdOverlay   = "argocd/addons/overlays/prod"
	deadGitOpsBaseOverlay   = "argocd/addons/base"
	deadGitOpsOrphanOverlay = "argocd/orphan/overlays/dev"
)

const deadGitOpsApplicationSet = `apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
metadata:
  name: cluster-addons
spec:
  goTemplate: true
  generators:
    - matrix:
        generators:
          - git:
              repoURL: https://github.com/org/cluster-addons.git
              files:
                - path: argocd/addons/overlays/*/config.yaml
          - clusters: {}
  template:
    metadata:
      name: 'addons-{{.environment}}'
    spec:
      source:
        repoURL: https://github.com/org/cluster-addons.git
        path: argocd/addons/overlays/{{.environment}}
`

// deadGitOpsContent serves the dead-IaC content fallback for the GitOps
// fixtures: ListRepoFilePaths/ListRepoFiles return paths with no bodies and
// GetFileContents loads them, mirroring production. listed counts every
// per-repository listing so a test can prove an unauthorized control
// repository was never read.
type deadGitOpsContent struct {
	content.FakePortContentStore
	files  map[string]map[string]string
	listed map[string]int
}

func (s deadGitOpsContent) ListRepoFilePaths(_ context.Context, repoID string, limit int) ([]string, error) {
	s.listed[repoID]++
	return s.sortedPaths(repoID, limit), nil
}

func (s deadGitOpsContent) ListRepoFiles(_ context.Context, repoID string, limit int) ([]querycontract.FileContent, error) {
	s.listed[repoID]++
	paths := s.sortedPaths(repoID, limit)
	listed := make([]querycontract.FileContent, 0, len(paths))
	for _, relPath := range paths {
		listed = append(listed, querycontract.FileContent{RepoID: repoID, RelativePath: relPath})
	}
	return listed, nil
}

func (s deadGitOpsContent) GetFileContents(_ context.Context, repoID string, relativePaths []string) ([]querycontract.FileContent, error) {
	out := make([]querycontract.FileContent, 0, len(relativePaths))
	for _, relPath := range relativePaths {
		body, ok := s.files[repoID][relPath]
		if !ok {
			continue
		}
		out = append(out, querycontract.FileContent{RepoID: repoID, RelativePath: relPath, Content: body})
	}
	return out, nil
}

func (s deadGitOpsContent) sortedPaths(repoID string, limit int) []string {
	paths := make([]string, 0, len(s.files[repoID]))
	for relPath := range s.files[repoID] {
		paths = append(paths, relPath)
	}
	sort.Strings(paths)
	if limit > 0 && len(paths) > limit {
		paths = paths[:limit]
	}
	return paths
}

// deadGitOpsGraph answers the two dead-IaC GitOps graph reads from fixed
// rows, routing on a distinctive Cypher fragment per read.
type deadGitOpsGraph struct {
	controlRepoIDs []string
	reached        []map[string]any
	cyphers        []string
	params         []map[string]any
}

func (g *deadGitOpsGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	g.cyphers = append(g.cyphers, cypher)
	g.params = append(g.params, params)
	switch {
	case strings.Contains(cypher, "EXTENDS_BASE"):
		return append([]map[string]any(nil), g.reached...), nil
	case strings.Contains(cypher, "DISCOVERS_CONFIG_IN"):
		enforceGrant, _ := params["enforce_grant"].(bool)
		allowed := map[string]struct{}{}
		if rawAllowed, ok := params["allowed_repo_ids"].([]string); ok {
			for _, id := range rawAllowed {
				allowed[id] = struct{}{}
			}
		}
		limit, _ := params["limit"].(int)
		rows := make([]map[string]any, 0, len(g.controlRepoIDs))
		for _, repoID := range g.controlRepoIDs {
			if enforceGrant {
				if _, ok := allowed[repoID]; !ok {
					continue
				}
			}
			rows = append(rows, map[string]any{"repo_id": repoID})
			if limit > 0 && len(rows) >= limit {
				break
			}
		}
		return rows, nil
	default:
		return nil, nil
	}
}

func (g *deadGitOpsGraph) RunSingle(context.Context, string, map[string]any) (map[string]any, error) {
	return map[string]any{}, nil
}

func deadGitOpsCatalog() []querycontract.RepositoryCatalogEntry {
	return []querycontract.RepositoryCatalogEntry{
		{
			ID: deadGitOpsTargetRepoID, Name: "cluster-addons",
			RepoSlug: "org/cluster-addons", RemoteURL: "https://github.com/org/cluster-addons.git",
		},
		{
			ID: deadGitOpsControlRepoID, Name: "gitops-control",
			RepoSlug: "org/gitops-control", RemoteURL: "https://github.com/org/gitops-control.git",
		},
	}
}

func deadGitOpsTargetFiles() map[string]string {
	return map[string]string{
		"argocd/addons/base/kustomization.yaml":             "resources:\n  - deployment.yaml\n",
		"argocd/addons/overlays/prod/kustomization.yaml":    "resources:\n  - ../../base\n",
		"argocd/addons/overlays/prod/config.yaml":           "environment: prod\n",
		"argocd/orphan/overlays/dev/kustomization.yaml":     "resources:\n  - deployment.yaml\n",
		"argocd/orphan/overlays/dev/deployment.yaml":        "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: orphan\n",
		"argocd/addons/base/deployment.yaml":                "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: addons\n",
		"argocd/addons/overlays/prod/deployment.yaml":       "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: addons-prod\n",
		"argocd/addons/overlays/prod/patch/deployment.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: addons-patch\n",
	}
}

func newDeadGitOpsStore(includeControl bool) deadGitOpsContent {
	files := map[string]map[string]string{
		deadGitOpsTargetRepoID: deadGitOpsTargetFiles(),
	}
	if includeControl {
		files[deadGitOpsControlRepoID] = map[string]string{
			"appsets/cluster-addons.yaml": deadGitOpsApplicationSet,
			"README.md":                   "# gitops control\n",
		}
	}
	return deadGitOpsContent{
		FakePortContentStore: content.FakePortContentStore{Repositories: deadGitOpsCatalog()},
		files:                files,
		listed:               map[string]int{},
	}
}

type deadGitOpsResponse struct {
	RepoIDs  []string `json:"repo_ids"`
	Findings []struct {
		Family       string `json:"family"`
		RepoID       string `json:"repo_id"`
		Artifact     string `json:"artifact"`
		Reachability string `json:"reachability"`
		Finding      string `json:"finding"`
	} `json:"findings"`
	TotalFindingsCount int `json:"total_findings_count"`
}

func serveDeadIaCGitOps(
	t *testing.T,
	h *Handler,
	authCtx *auth.AuthContext,
	body string,
) (*httptest.ResponseRecorder, deadGitOpsResponse) {
	t.Helper()
	mux := http.NewServeMux()
	h.Mount(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/v0/iac/dead", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if authCtx != nil {
		req = req.WithContext(auth.ContextWithAuthContext(req.Context(), *authCtx))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var payload deadGitOpsResponse
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode dead-IaC response: %v; body = %s", err, rec.Body.String())
		}
	}
	return rec, payload
}

func deadGitOpsFindingArtifacts(payload deadGitOpsResponse) []string {
	artifacts := make([]string, 0, len(payload.Findings))
	for _, finding := range payload.Findings {
		artifacts = append(artifacts, finding.Artifact)
	}
	sort.Strings(artifacts)
	return artifacts
}

func TestHandleDeadIaCGitOpsControlRepoMarksDeployedOverlaysUsed(t *testing.T) {
	t.Parallel()

	store := newDeadGitOpsStore(true)
	graph := &deadGitOpsGraph{controlRepoIDs: []string{deadGitOpsControlRepoID}}
	h := &Handler{Content: store, Graph: graph}

	rec, payload := serveDeadIaCGitOps(t, h, nil, `{"repo_id":"`+deadGitOpsTargetRepoID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if len(payload.RepoIDs) != 1 || payload.RepoIDs[0] != deadGitOpsTargetRepoID {
		t.Fatalf("repo_ids = %#v, want only the requested repository", payload.RepoIDs)
	}
	if store.listed[deadGitOpsControlRepoID] == 0 {
		t.Fatal("control repository was never listed; discovery did not stream its GitOps YAML")
	}
	for _, finding := range payload.Findings {
		if finding.RepoID != deadGitOpsTargetRepoID {
			t.Fatalf("finding repo_id = %q, want only %q (control repository leaked a finding)",
				finding.RepoID, deadGitOpsTargetRepoID)
		}
	}
	got := deadGitOpsFindingArtifacts(payload)
	want := []string{deadGitOpsOrphanOverlay}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("finding artifacts = %#v, want %#v (findings = %#v)", got, want, payload.Findings)
	}
	if payload.Findings[0].Finding != "candidate_dead_iac" || payload.Findings[0].Family != "kustomize" {
		t.Fatalf("orphan finding = %#v, want a kustomize candidate_dead_iac", payload.Findings[0])
	}
}

func TestHandleDeadIaCGraphKustomizeReachabilityFiltersFindings(t *testing.T) {
	t.Parallel()

	store := newDeadGitOpsStore(false)
	graph := &deadGitOpsGraph{
		reached: []map[string]any{
			{"repo_id": deadGitOpsTargetRepoID, "path": deadGitOpsProdOverlay + "/kustomization.yaml", "src_repo_id": deadGitOpsControlRepoID},
			{"repo_id": deadGitOpsTargetRepoID, "path": deadGitOpsBaseOverlay, "src_repo_id": deadGitOpsControlRepoID},
		},
	}
	h := &Handler{Content: store, Graph: graph}

	rec, payload := serveDeadIaCGitOps(t, h, nil, `{"repo_id":"`+deadGitOpsTargetRepoID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	got := deadGitOpsFindingArtifacts(payload)
	want := []string{deadGitOpsOrphanOverlay}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("finding artifacts = %#v, want %#v (findings = %#v)", got, want, payload.Findings)
	}
}

func TestHandleDeadIaCGitOpsControlRepoScopedCallerCannotReadControl(t *testing.T) {
	t.Parallel()

	store := newDeadGitOpsStore(true)
	graph := &deadGitOpsGraph{controlRepoIDs: []string{deadGitOpsControlRepoID}}
	h := &Handler{Content: store, Graph: graph}
	scoped := auth.AuthContext{
		Mode:                 auth.AuthModeScoped,
		TenantID:             "tenant-a",
		WorkspaceID:          "workspace-a",
		AllowedRepositoryIDs: []string{deadGitOpsTargetRepoID},
	}

	rec, payload := serveDeadIaCGitOps(t, h, &scoped, `{"repo_id":"`+deadGitOpsTargetRepoID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if store.listed[deadGitOpsControlRepoID] != 0 {
		t.Fatalf("control repository listed %d times for a caller without its grant, want 0",
			store.listed[deadGitOpsControlRepoID])
	}
	got := deadGitOpsFindingArtifacts(payload)
	want := []string{deadGitOpsBaseOverlay, deadGitOpsProdOverlay, deadGitOpsOrphanOverlay}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("finding artifacts = %#v, want %#v (findings = %#v)", got, want, payload.Findings)
	}
	for _, finding := range payload.Findings {
		if finding.Finding != "candidate_dead_iac" {
			t.Fatalf("finding = %#v, want candidate_dead_iac for every overlay", finding)
		}
	}
}

// TestHandleDeadIaCGraphReachedFiltersUnauthorizedSourceRepo proves that a
// scoped caller ignores graph reachability rows whose GitOps source lives in a
// repository outside the caller's grant, while still honoring rows from an
// authorized repository.
func TestHandleDeadIaCGraphReachedFiltersUnauthorizedSourceRepo(t *testing.T) {
	t.Parallel()

	store := newDeadGitOpsStore(false)
	graph := &deadGitOpsGraph{
		reached: []map[string]any{
			{
				"repo_id":     deadGitOpsTargetRepoID,
				"path":        deadGitOpsProdOverlay + "/kustomization.yaml",
				"src_repo_id": deadGitOpsControlRepoID, // outside caller's grant
			},
			{
				"repo_id":     deadGitOpsTargetRepoID,
				"path":        deadGitOpsOrphanOverlay + "/kustomization.yaml",
				"src_repo_id": "", // unattributed source fails closed
			},
			{
				"repo_id":     deadGitOpsTargetRepoID,
				"path":        deadGitOpsBaseOverlay + "/kustomization.yaml",
				"src_repo_id": deadGitOpsTargetRepoID, // inside caller's grant
			},
		},
	}
	h := &Handler{Content: store, Graph: graph}
	scoped := auth.AuthContext{
		Mode:                 auth.AuthModeScoped,
		TenantID:             "tenant-a",
		WorkspaceID:          "workspace-a",
		AllowedRepositoryIDs: []string{deadGitOpsTargetRepoID},
	}

	rec, payload := serveDeadIaCGitOps(t, h, &scoped, `{"repo_id":"`+deadGitOpsTargetRepoID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	got := deadGitOpsFindingArtifacts(payload)
	want := []string{deadGitOpsProdOverlay, deadGitOpsOrphanOverlay}
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("finding artifacts = %#v, want %#v (findings = %#v)", got, want, payload.Findings)
	}
}

// TestDeadGitOpsCypherShapes pins critical live-Neo4j contract properties on
// the two GitOps Cypher statements: source_repos properties are comma-separated
// strings (split, not list-concatenated), self-referencing repositories are
// excluded before deterministic ORDER BY + LIMIT, and KustomizeOverlay paths
// prefer relative_path over container-absolute path.
func TestDeadGitOpsCypherShapes(t *testing.T) {
	t.Parallel()

	for _, want := range []string{
		"AND NOT a.repo_id IN $repo_ids",
		"AND (NOT $enforce_grant OR a.repo_id IN $allowed_repo_ids)",
		"split(coalesce(a.source_repos, ''), ',')",
		"split(coalesce(a.generator_source_repos, ''), ',')",
		"split(coalesce(a.template_source_repos, ''), ',')",
		"split(coalesce(a.source_repo, ''), ',')",
		"ORDER BY repo_id",
		"LIMIT $limit",
	} {
		if !strings.Contains(deadGitOpsControlReposCypher, want) {
			t.Errorf("deadGitOpsControlReposCypher missing %q", want)
		}
	}
	for _, want := range []string{
		"coalesce(ov.relative_path, ov.path) AS path",
		"src.repo_id AS src_repo_id",
	} {
		if !strings.Contains(deadGitOpsKustomizeReachedCypher, want) {
			t.Errorf("deadGitOpsKustomizeReachedCypher missing %q", want)
		}
	}
}

type deadGitOpsFailingCatalogStore struct {
	deadGitOpsContent
	listErr error
}

func (s deadGitOpsFailingCatalogStore) ListRepositories(context.Context) ([]querycontract.RepositoryCatalogEntry, error) {
	return nil, s.listErr
}

// TestHandleDeadIaCNonKustomizeSkipsRepoMetadata proves that non-kustomize
// content-fallback scopes do not require the catalog ListRepositories read
// (avoiding availability regressions when catalog metadata is unavailable),
// while kustomize scopes still fail closed.
func TestHandleDeadIaCNonKustomizeSkipsRepoMetadata(t *testing.T) {
	t.Parallel()

	tfStore := deadGitOpsFailingCatalogStore{
		deadGitOpsContent: deadGitOpsContent{
			files: map[string]map[string]string{
				deadGitOpsTargetRepoID: {
					"modules/orphan/main.tf": "resource \"null_resource\" \"orphan\" {}\n",
				},
			},
			listed: map[string]int{},
		},
		listErr: errors.New("catalog unavailable"),
	}
	h := &Handler{Content: tfStore, Graph: &deadGitOpsGraph{}}
	rec, payload := serveDeadIaCGitOps(t, h, nil, `{"repo_id":"`+deadGitOpsTargetRepoID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("terraform-only status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if len(payload.Findings) != 1 || payload.Findings[0].Artifact != "modules/orphan" {
		t.Fatalf("terraform-only findings = %#v, want [modules/orphan]", payload.Findings)
	}

	kustStore := deadGitOpsFailingCatalogStore{
		deadGitOpsContent: newDeadGitOpsStore(false),
		listErr:           errors.New("catalog unavailable"),
	}
	hKust := &Handler{Content: kustStore, Graph: &deadGitOpsGraph{}}
	recKust, _ := serveDeadIaCGitOps(t, hKust, nil, `{"repo_id":"`+deadGitOpsTargetRepoID+`"}`)
	if recKust.Code != http.StatusInternalServerError || !strings.Contains(recKust.Body.String(), deadIaCGitOpsFailedMessage) {
		t.Fatalf("kustomize status = %d %q, want 500 %q", recKust.Code, recKust.Body.String(), deadIaCGitOpsFailedMessage)
	}
}

// TestHandleDeadIaCGitOpsControlRepoGrantPushedBeforeLimit proves that more
// than maxDeadIaCControlRepos unauthorized control repositories sorting ahead
// of a granted control repository do not starve the granted repository out of
// LIMIT $limit because grant filtering is pushed into Cypher parameters.
func TestHandleDeadIaCGitOpsControlRepoGrantPushedBeforeLimit(t *testing.T) {
	t.Parallel()

	controlRepos := make([]string, 0, maxDeadIaCControlRepos+3)
	for i := range maxDeadIaCControlRepos + 2 {
		controlRepos = append(controlRepos, "repository:r_aaa_ungranted_"+string(rune('a'+i)))
	}
	controlRepos = append(controlRepos, deadGitOpsControlRepoID) // sorts after r_aaa_*

	store := newDeadGitOpsStore(true)
	graph := &deadGitOpsGraph{controlRepoIDs: controlRepos}
	h := &Handler{Content: store, Graph: graph}
	scoped := auth.AuthContext{
		Mode:                 auth.AuthModeScoped,
		TenantID:             "tenant-a",
		WorkspaceID:          "workspace-a",
		AllowedRepositoryIDs: []string{deadGitOpsTargetRepoID, deadGitOpsControlRepoID},
	}

	rec, payload := serveDeadIaCGitOps(t, h, &scoped, `{"repo_id":"`+deadGitOpsTargetRepoID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if store.listed[deadGitOpsControlRepoID] == 0 {
		t.Fatal("granted control repository was starved by ungranted rows before LIMIT")
	}
	got := deadGitOpsFindingArtifacts(payload)
	want := []string{deadGitOpsOrphanOverlay}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("finding artifacts = %#v, want %#v", got, want)
	}
}

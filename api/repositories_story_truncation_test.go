// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"testing"
)

// Repositories L6 story truncation parity (epic #69,
// repositories wave, census docs/decisions/repositories-
// census.md L6): every bound the story serve discloses,
// pinned in parity on all three legs — the 500-row string
// window (501 workload names cap with story_rows_truncated),
// the 5,001-entity/file sentinels (clip with the semantic and
// file-window reasons) vs exactly-5,000 complete, and the
// 12,000 candidate budget with the 5,000 related-list window
// on the budget seed. Exact-threshold behavior is covered
// implicitly by pin parity.

// TestRepositoriesStoryRowsTruncationParity pins the
// story_rows window on the 501-workload world: the serve
// clips to exactly 500 names and discloses
// story_rows_truncated, still 200 on all three legs.
func TestRepositoriesStoryRowsTruncationParity(t *testing.T) {
	t.Parallel()
	seed := repositoriesStoryRowsSeed()
	rows, names := repositoriesStoryRowsGraph()
	fake := repositoriesStoryGraph(t, seed, rows...)
	fake.storyWorkloads["repo-storyrows"] = names["repo-storyrows"]
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	runRepositoriesStoryDifferential(t, "repositories-storyrows",
		[]repositoriesParityInput{
			{"rows window clips", "/api/v0/repositories/repo-storyrows/story", ""},
			{"rows window clips envelope", "/api/v0/repositories/repo-storyrows/story", EnvelopeMIME},
		}, library)

	rec := serveRepositoriesIdentical(library, "/api/v0/repositories/repo-storyrows/story", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("story rows = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"story_rows_truncated"`,
		`"truncated":true`,
		`"workload_count":500`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("story rows lacks %s (window never clipped?): %.600q", want, rec.Body.String())
		}
	}
	if strings.Contains(rec.Body.String(), `"wl-last"`) {
		t.Errorf("story rows carries the 501st name past the cap: %.600q", rec.Body.String())
	}
}

// TestRepositoriesStorySentinelParity pins the 5,000
// sentinel windows: repo-capover (5,001 entities and files)
// clips both with the semantic and file-window reasons and
// reports truncated, while repo-capfull (exactly 5,000 each)
// serves complete with no truncation disclosed.
func TestRepositoriesStorySentinelParity(t *testing.T) {
	t.Parallel()
	seed := repositoriesStoryCapSeed()
	rows, workloads, platforms := repositoriesStoryCapGraph()
	fake := repositoriesStoryGraph(t, seed, rows...)
	for repo, names := range workloads {
		fake.storyWorkloads[repo] = names
	}
	for repo, names := range platforms {
		fake.storyPlatforms[repo] = names
	}
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	runRepositoriesStoryDifferential(t, "repositories-storycap",
		[]repositoriesParityInput{
			{"over clips", "/api/v0/repositories/repo-capover/story", ""},
			{"over clips envelope", "/api/v0/repositories/repo-capover/story", EnvelopeMIME},
			{"full complete", "/api/v0/repositories/repo-capfull/story", ""},
		}, library)

	rec := serveRepositoriesIdentical(library, "/api/v0/repositories/repo-capover/story", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("story capover = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"repository_semantic_read_truncated_at_5000"`,
		`"truncated":true`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("story capover lacks %s (sentinel never bit?): %.600q", want, rec.Body.String())
		}
	}
	rec = serveRepositoriesIdentical(library, "/api/v0/repositories/repo-capfull/story", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("story capfull = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"repository_semantic_read_truncated_at_5000"`) {
		t.Errorf("story capfull discloses truncation at exactly 5000: %.600q", rec.Body.String())
	}
}

// TestRepositoriesStoryInfraTruncationParity pins the
// infrastructure 5,000 window: over a world with 5,001
// infrastructure-typed entities the type read clips with
// infrastructure_truncated (and the semantic window clips
// with its own reason), still 200 on all three legs.
func TestRepositoriesStoryInfraTruncationParity(t *testing.T) {
	t.Parallel()
	seed := repositoriesStoryInfraSeed()
	rows, workloads, platforms := repositoriesStoryInfraGraph()
	fake := repositoriesStoryGraph(t, seed, rows...)
	fake.storyWorkloads["repo-infraover"] = workloads["repo-infraover"]
	fake.storyPlatforms["repo-infraover"] = platforms["repo-infraover"]
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	runRepositoriesStoryDifferential(t, "repositories-storyinfra",
		[]repositoriesParityInput{
			{"infra clips", "/api/v0/repositories/repo-infraover/story", ""},
			{"infra clips envelope", "/api/v0/repositories/repo-infraover/story", EnvelopeMIME},
		}, library)

	rec := serveRepositoriesIdentical(library, "/api/v0/repositories/repo-infraover/story", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("story infraover = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"infrastructure_truncated"`,
		`"repository_semantic_read_truncated_at_5000"`,
		`"truncated":true`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("story infraover lacks %s (window never clipped?): %.600q", want, rec.Body.String())
		}
	}
}

// TestRepositoriesStoryMixedInfraTruncationParity pins the
// type-filtered infrastructure window over a mixed-type
// world: 3,000 Function plus 3,000 TerraformResource
// entities. Live SQL serves the type-filtered read 3,000
// rows (under the 5,000 bound, nothing disclosed) while the
// untyped semantic window still clips over all 6,000 — still
// 200 on all three legs. A fake that ignores the $2 type
// set serves 6,000 rows to the type-filtered read and
// discloses infrastructure_truncated, failing this test.
func TestRepositoriesStoryMixedInfraTruncationParity(t *testing.T) {
	t.Parallel()
	seed := repositoriesStoryMixedInfraSeed()
	rows, workloads, platforms := repositoriesStoryMixedInfraGraph()
	fake := repositoriesStoryGraph(t, seed, rows...)
	fake.storyWorkloads["repo-inframixed"] = workloads["repo-inframixed"]
	fake.storyPlatforms["repo-inframixed"] = platforms["repo-inframixed"]
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	runRepositoriesStoryDifferential(t, "repositories-storyinframixed",
		[]repositoriesParityInput{
			{"mixed types clip semantic only", "/api/v0/repositories/repo-inframixed/story", ""},
			{"mixed types clip semantic only envelope", "/api/v0/repositories/repo-inframixed/story", EnvelopeMIME},
		}, library)

	rec := serveRepositoriesIdentical(library, "/api/v0/repositories/repo-inframixed/story", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("story inframixed = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"repository_semantic_read_truncated_at_5000"`) {
		t.Errorf("story inframixed lacks the semantic truncation reason: %.600q", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"infrastructure_truncated"`) {
		t.Errorf("story inframixed discloses infrastructure_truncated over 3,000 infra rows: %.600q", rec.Body.String())
	}
}

// TestRepositoriesStoryArtifactBudgetParity pins the
// deployment-artifact bounds: over a world with 15,001
// content-less candidates across the anchor and two related
// repositories, the load hydrates exactly the 12,150 draw
// (50 floor per repository plus the 12,000 request budget)
// and leaves 2,850 unhydrated, discloses
// deployment_artifacts_candidates_budget_reached, and
// discloses the related 5,000-file window clip — still 200
// on all three legs.
func TestRepositoriesStoryArtifactBudgetParity(t *testing.T) {
	t.Parallel()
	seed := repositoriesStoryBudgetSeed(5000, 5000, 5001)
	rows, edges := repositoriesStoryBudgetGraph()
	fake := repositoriesStoryGraph(t, seed, rows...)
	fake.edges = edges
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
	runRepositoriesStoryDifferential(t, "repositories-storybudget",
		[]repositoriesParityInput{
			{"budget bites", "/api/v0/repositories/repo-budget/story", ""},
			{"budget bites envelope", "/api/v0/repositories/repo-budget/story", EnvelopeMIME},
		}, library)

	rec := serveRepositoriesIdentical(library, "/api/v0/repositories/repo-budget/story", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("story budget = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`"deployment_artifacts_candidates_budget_reached"`,
		`"deployment_artifacts_related_file_list_truncated_at_5000"`,
		`"truncated":true`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("story budget lacks %s (bound never bit?): %.600q", want, rec.Body.String())
		}
	}
}

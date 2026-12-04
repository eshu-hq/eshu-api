// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Content assertions for the #249 dependencies cursor window. The parity
// corpus only compares the two legs to each other over one shared graph
// fake, so a wrong keyset emulation would pass both. The expected ids
// here are derived by hand from the seeded corpus and the pinned
// library's DependenciesCypher keyset predicate:
//
//	$after_version_id = '' OR d.version_id > $after_version_id
//	OR (d.version_id = $after_version_id AND d.uid > $after_dependency_id)
//
// ordered by (version_id, uid).
//
// The corpus holds a later-version row (dep:app0:z) whose dependency id
// sorts below the earlier version's ids, so a keyset that compares the
// dependency id before the version id drops it and these lists fail.

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

type packageRegistryDependenciesPageBody struct {
	Dependencies []struct {
		DependencyID string `json:"dependency_id"`
	} `json:"dependencies"`
	Truncated  bool `json:"truncated"`
	NextCursor *struct {
		AfterVersionID    string `json:"after_version_id"`
		AfterDependencyID string `json:"after_dependency_id"`
	} `json:"next_cursor"`
}

func (p packageRegistryDependenciesPageBody) ids() []string {
	ids := []string{}
	for _, d := range p.Dependencies {
		ids = append(ids, d.DependencyID)
	}
	return ids
}

func servePackageRegistryDependenciesPage(t *testing.T, handler http.Handler, target string) packageRegistryDependenciesPageBody {
	t.Helper()
	rec := servePackageRegistryIdentical(handler, target, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%s = %d %q, want 200", target, rec.Code, rec.Body.String())
	}
	var page packageRegistryDependenciesPageBody
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("%s body is not the page JSON: %v: %q", target, err, rec.Body.String())
	}
	return page
}

// TestPackageRegistryDependenciesCursorPageContent pins the exact rows
// each cursor request returns, independent of the shared emulation.
func TestPackageRegistryDependenciesCursorPageContent(t *testing.T) {
	t.Parallel()
	graph := newPackageRegistryDependenciesGraph(packageRegistryDependenciesCorpus())
	library, _ := packageRegistryDependenciesLibrary(t, newPackageRegistryPGWorld(packageRegistryCollectorKind), graph)
	const app = packageRegistryDependenciesTarget + "?package_id=pkg:npm/app"
	for _, tc := range []struct {
		name      string
		target    string
		want      []string
		truncated bool
		next      string
	}{
		{"cursor next page", app + "&limit=2&after_version_id=ver:app@1.0.0&after_dependency_id=dep:app1:b", []string{"dep:app1:c", "dep:app0:z"}, true, "dep:app0:z"},
		{"cursor across versions", app + "&limit=5&after_version_id=ver:app@1.0.0&after_dependency_id=dep:app1:c", []string{"dep:app0:z", "dep:app2:a", "dep:app2:b"}, false, ""},
		{"cursor single row", app + "&limit=1&after_version_id=ver:app@1.0.0&after_dependency_id=dep:app1:a", []string{"dep:app1:b"}, true, "dep:app1:b"},
		{"cursor past the end", packageRegistryDependenciesTarget + "?package_id=pkg:pypi/web&limit=5&after_version_id=ver:web@0.1&after_dependency_id=dep:web1:a", []string{}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			page := servePackageRegistryDependenciesPage(t, library, tc.target)
			if got := page.ids(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ids = %q, want %q", got, tc.want)
			}
			if page.Truncated != tc.truncated {
				t.Errorf("truncated = %v, want %v", page.Truncated, tc.truncated)
			}
			switch {
			case tc.next == "" && page.NextCursor != nil:
				t.Errorf("next_cursor = %+v, want none", *page.NextCursor)
			case tc.next != "" && (page.NextCursor == nil || page.NextCursor.AfterDependencyID != tc.next):
				t.Errorf("next_cursor = %+v, want after_dependency_id %q", page.NextCursor, tc.next)
			}
		})
	}
}

// TestPackageRegistryDependenciesCursorPageWalk follows next_cursor to
// exhaustion and requires every corpus row of the package exactly once,
// in (version_id, uid) order, at several page sizes.
func TestPackageRegistryDependenciesCursorPageWalk(t *testing.T) {
	t.Parallel()
	graph := newPackageRegistryDependenciesGraph(packageRegistryDependenciesCorpus())
	library, _ := packageRegistryDependenciesLibrary(t, newPackageRegistryPGWorld(packageRegistryCollectorKind), graph)
	want := []string{"dep:app1:a", "dep:app1:b", "dep:app1:c", "dep:app0:z", "dep:app2:a", "dep:app2:b"}
	for _, limit := range []string{"1", "2", "3", "5"} {
		t.Run("limit "+limit, func(t *testing.T) {
			t.Parallel()
			target := packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=" + limit
			var seen []string
			for pages := 0; ; pages++ {
				if pages > len(want) {
					t.Fatalf("walk did not terminate after %d pages: %q", pages, seen)
				}
				page := servePackageRegistryDependenciesPage(t, library, target)
				seen = append(seen, page.ids()...)
				if page.NextCursor == nil {
					break
				}
				if !page.Truncated {
					t.Fatalf("next_cursor on a page not marked truncated: %+v", page)
				}
				target = packageRegistryDependenciesTarget + "?package_id=pkg:npm/app&limit=" + limit +
					"&after_version_id=" + page.NextCursor.AfterVersionID +
					"&after_dependency_id=" + page.NextCursor.AfterDependencyID
			}
			if !reflect.DeepEqual(seen, want) {
				t.Errorf("walk visited %q, want each row once in order %q", seen, want)
			}
		})
	}
}

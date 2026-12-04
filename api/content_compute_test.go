// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"slices"
	"testing"
)

// TestContentComputeFlagsAreCanonical pins the seven content compute
// flags, their route binding, and their order (the wave order: the three
// point reads, then the four searches). Only these exact literals arm a
// route; the list is the one the boot's any-on gate reads.
func TestContentComputeFlagsAreCanonical(t *testing.T) {
	t.Parallel()

	want := []struct{ env, method, path string }{
		{"ESHU_API_CONTENT_FILES_READ_COMPUTE", "POST", "/api/v0/content/files/read"},
		{"ESHU_API_CONTENT_FILES_LINES_COMPUTE", "POST", "/api/v0/content/files/lines"},
		{"ESHU_API_CONTENT_ENTITIES_READ_COMPUTE", "POST", "/api/v0/content/entities/read"},
		{"ESHU_API_CONTENT_FILES_SEARCH_COMPUTE", "POST", "/api/v0/content/files/search"},
		{"ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE", "POST", "/api/v0/content/entities/search"},
		{"ESHU_API_CONTENT_DOCKERFILE_INSTALLS_SEARCH_COMPUTE", "POST", "/api/v0/content/dockerfile-installs/search"},
		{"ESHU_API_CONTENT_PHP_CONFIG_SEARCH_COMPUTE", "POST", "/api/v0/content/php-config/search"},
	}
	if len(contentComputeRoutes) != len(want) {
		t.Fatalf("content compute table has %d routes, want %d", len(contentComputeRoutes), len(want))
	}
	var envs []string
	for i, w := range want {
		got := contentComputeRoutes[i]
		if got.envVar != w.env || got.path != w.path || w.method != "POST" {
			t.Errorf("route %d = {%s %s}, want {%s %s}", i, got.envVar, got.path, w.env, w.path)
		}
		envs = append(envs, w.env)
	}
	if got := ContentComputeEnvVars(); !slices.Equal(got, envs) {
		t.Errorf("ContentComputeEnvVars() = %v, want %v", got, envs)
	}
	got := ContentComputeEnvVars()
	got[0] = "mutated"
	if ContentComputeEnvVars()[0] == "mutated" {
		t.Error("ContentComputeEnvVars must return a copy")
	}
	for i, c := range []string{
		ContentFilesReadComputeEnvVar, ContentFilesLinesComputeEnvVar, ContentEntitiesReadComputeEnvVar,
		ContentFilesSearchComputeEnvVar, ContentEntitiesSearchComputeEnvVar,
		ContentDockerfileInstallsSearchComputeEnvVar, ContentPHPConfigSearchComputeEnvVar,
	} {
		if c != envs[i] {
			t.Errorf("exported constant %d = %q, want %q", i, c, envs[i])
		}
	}
}

// TestContentComputeRoutesMatchTheWaves pins that the table covers
// exactly the routes of the two frozen content waves: no route outside
// them can ever be armed, and no wave route is missing a flag.
func TestContentComputeRoutesMatchTheWaves(t *testing.T) {
	t.Parallel()

	var wave []string
	for _, e := range contentWave {
		wave = append(wave, e.Method+" "+e.Path)
	}
	for _, e := range contentSearchWave {
		wave = append(wave, e.Method+" "+e.Path)
	}
	var table []string
	for _, r := range contentComputeRoutes {
		table = append(table, "POST "+r.path)
	}
	if !slices.Equal(wave, table) {
		t.Fatalf("content compute table %v, want the wave routes %v", table, wave)
	}
}

// TestAnyContentComputeEnabled pins the flag parse and the any-on gate:
// "1" or "true" (trimmed, any case) arms; everything else is off.
func TestAnyContentComputeEnabled(t *testing.T) {
	t.Parallel()

	if AnyContentComputeEnabled(contentEnvOf(nil)) {
		t.Fatal("no flag set must be off")
	}
	for _, env := range ContentComputeEnvVars() {
		for _, v := range []string{"1", "true", " TRUE ", "True"} {
			if !AnyContentComputeEnabled(contentEnvOf(map[string]string{env: v})) {
				t.Errorf("%s=%q must arm the content lane", env, v)
			}
		}
		for _, v := range []string{"", "0", "false", "yes", "on", "2"} {
			if AnyContentComputeEnabled(contentEnvOf(map[string]string{env: v})) {
				t.Errorf("%s=%q must stay off", env, v)
			}
		}
	}
	if AnyContentComputeEnabled(contentEnvOf(map[string]string{"ESHU_API_CONTENT_COMPUTE": "1"})) {
		t.Error("a non-canonical flag name must not arm the lane")
	}
}

// TestWithContentComputeFlagsReadsEachRoute pins that the boot arms
// each route from its own flag only.
func TestWithContentComputeFlagsReadsEachRoute(t *testing.T) {
	t.Parallel()

	for i, route := range contentComputeRoutes {
		srv := NewServer("", skeletonTestKey).WithContentComputeFlags(contentEnvOf(map[string]string{route.envVar: "1"}))
		for j, other := range contentComputeRoutes {
			if got := srv.contentCompute.enabled(other.path); got != (i == j) {
				t.Errorf("flag %s: route %s enabled = %v, want %v", route.envVar, other.path, got, i == j)
			}
		}
	}
	srv := NewServer("", skeletonTestKey).WithContentComputeFlags(nil)
	if srv.contentCompute.enabled(contentFilesReadPath) {
		t.Error("nil getenv with an unset process env must leave every route off")
	}
	if srv.contentCompute.enabled("/api/v0/content/files/read/x") {
		t.Error("a path outside the table is never enabled")
	}
}

// contentEnvOf returns a getenv over vars.
func contentEnvOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

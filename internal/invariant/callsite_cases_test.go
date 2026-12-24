// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package invariant

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestInvariantNameCallsiteFixtures proves the scanner fires on every evasion
// shape and stays silent on the exempt and legitimate shapes.
func TestInvariantNameCallsiteFixtures(t *testing.T) {
	t.Parallel()
	const prodImport = "import \"github.com/eshu-hq/eshu-api/internal/invariant\"\n"
	const realName = "NameSemanticQueueAttemptCountMonotonic"
	tests := []struct {
		name      string
		files     map[string]string
		allowed   map[string]bool
		wants     []string // every substring must appear in the findings; empty means clean
		wantCalls int
	}{
		{
			name: "constant call site is clean",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Check(ok bool) {\n\tinvariant.Always(ok, invariant.NameSemanticQueueAttemptCountMonotonic)\n}\n",
			},
			allowed:   invariantFixtureAllowed(realName),
			wantCalls: 1,
		},
		{
			name: "parenthesized callee with constant is clean",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Check(ok bool) {\n\t(invariant.Always)(ok, (invariant.NameSemanticQueueAttemptCountMonotonic))\n}\n",
			},
			allowed:   invariantFixtureAllowed(realName),
			wantCalls: 1,
		},
		{
			name: "dot import constant is clean",
			files: map[string]string{
				"p/p.go": "package p\n\nimport . \"github.com/eshu-hq/eshu-api/internal/invariant\"\n\nfunc Check(ok bool) {\n\tAlways(ok, NameSemanticQueueAttemptCountMonotonic)\n}\n",
			},
			allowed:   invariantFixtureAllowed(realName),
			wantCalls: 1,
		},
		{
			name: "Name conversion fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Check(ok bool) {\n\tinvariant.Always(ok, invariant.Name(\"typo.undocumented\"))\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				"p/p.go:6 calls invariant.Name(...) conversion",
				"p/p.go:6 passes call expression to invariant.Always",
			},
		},
		{
			name: "raw literal to Always fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Check(ok bool) {\n\tinvariant.Always(ok, \"semanticqueue.attempt_count_monotonic\")\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				`p/p.go:6 passes raw string literal "semanticqueue.attempt_count_monotonic" to invariant.Always`,
			},
		},
		{
			name: "raw literal to Never fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Check(bad bool) {\n\tinvariant.Never(bad, \"typo.undocumented\")\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				"p/p.go:6 passes raw string literal",
			},
		},
		{
			name: "aliased import fires",
			files: map[string]string{
				"p/p.go": "package p\n\nimport inv \"github.com/eshu-hq/eshu-api/internal/invariant\"\n\nfunc Check(ok bool) {\n\tinv.Always(ok, \"typo.undocumented\")\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				"p/p.go:6 passes raw string literal",
			},
		},
		{
			name: "aliased Name conversion fires",
			files: map[string]string{
				"p/p.go": "package p\n\nimport inv \"github.com/eshu-hq/eshu-api/internal/invariant\"\n\nfunc Check(ok bool) {\n\tinv.Always(ok, inv.Name(\"typo.undocumented\"))\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				"p/p.go:6 calls inv.Name(...) conversion",
				"p/p.go:6 passes call expression to inv.Always",
			},
		},
		{
			name: "dot import fires",
			files: map[string]string{
				"p/p.go": "package p\n\nimport . \"github.com/eshu-hq/eshu-api/internal/invariant\"\n\nfunc Check(ok bool) {\n\tAlways(ok, \"typo.undocumented\")\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				"p/p.go:6 passes raw string literal",
			},
		},
		{
			name: "typed const outside registry fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nconst ProbeBad invariant.Name = \"typo.undocumented\"\n\nfunc Check(ok bool) {\n\tinvariant.Always(ok, ProbeBad)\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				`p/p.go:8 passes identifier "ProbeBad" to invariant.Always`,
			},
		},
		{
			name: "untyped string const fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nconst probeName = \"typo.undocumented\"\n\nfunc Check(ok bool) {\n\tinvariant.Always(ok, probeName)\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				`p/p.go:8 passes identifier "probeName" to invariant.Always`,
			},
		},
		{
			name: "typed var fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nvar probeVar invariant.Name = \"typo.undocumented\"\n\nfunc Check(ok bool) {\n\tinvariant.Always(ok, probeVar)\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				`p/p.go:8 passes identifier "probeVar" to invariant.Always`,
			},
		},
		{
			name: "wrapper func param fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Wrap(ok bool, name invariant.Name) {\n\tinvariant.Always(ok, name)\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				`p/p.go:6 passes identifier "name" to invariant.Always`,
			},
		},
		{
			name: "parenthesized literal fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Check(ok bool) {\n\tinvariant.Always(ok, (\"typo.undocumented\"))\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				`p/p.go:6 passes raw string literal "typo.undocumented" to invariant.Always`,
			},
		},
		{
			name: "concatenated literal fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Check(ok bool) {\n\tinvariant.Always(ok, \"typo.\"+\"undocumented\")\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				"p/p.go:6 passes binary expression to invariant.Always",
			},
		},
		{
			name: "parenthesized callee with literal fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Check(ok bool) {\n\t(invariant.Always)(ok, \"typo.undocumented\")\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				"p/p.go:6 passes raw string literal",
			},
		},
		{
			name: "selector on other package fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nimport other \"example.com/other\"\n\nfunc Check(ok bool) {\n\tinvariant.Always(ok, other.SomeConst)\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				`p/p.go:8 passes selector "other.SomeConst" from another package to invariant.Always`,
			},
		},
		{
			name: "undeclared invariant selector fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Check(ok bool) {\n\tinvariant.Always(ok, invariant.NotARealName)\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				`p/p.go:6 passes undeclared invariant name "NotARealName" to invariant.Always`,
			},
		},
		{
			name: "function value alias fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Check(ok bool) {\n\ta := invariant.Always\n\ta(ok, \"typo.undocumented\")\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				"p/p.go:6 takes function value of invariant.Always",
			},
		},
		{
			name: "invariant.Name type positions are clean",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "var _ invariant.Name\n\ntype holder struct {\n\tname invariant.Name\n}\n\nfunc Check(ok bool, _ invariant.Name) {\n\tinvariant.Always(ok, invariant.NameSemanticQueueAttemptCountMonotonic)\n}\n",
			},
			allowed:   invariantFixtureAllowed(realName),
			wantCalls: 1,
		},
		{
			name: "invariant.Name value alias still fires",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Check(ok bool) {\n\tconv := invariant.Name\n\t_ = conv\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				"p/p.go:6 takes function value of invariant.Name",
			},
		},
		{
			name: "dot import alias fires",
			files: map[string]string{
				"p/p.go": "package p\n\nimport . \"github.com/eshu-hq/eshu-api/internal/invariant\"\n\nfunc Check(ok bool) {\n\ta := Always\n\ta(ok, \"typo.undocumented\")\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				"p/p.go:6 takes function value of Always",
			},
		},
		{
			name: "test file with conversions is exempt",
			files: map[string]string{
				"p/p.go":      "package p\n",
				"p/p_test.go": "package p\n\n" + prodImport + "\nfunc Check(ok bool) {\n\tinvariant.Always(ok, invariant.Name(\"invariant.test_probe\"))\n\tinvariant.Never(!ok, \"invariant.test_probe\")\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
		},
		{
			name: "invariant package itself is exempt",
			files: map[string]string{
				"internal/invariant/extra.go": "package invariant\n\n" + prodImport + "\nfunc Wrap(ok bool, name Name) {\n\tinvariant.Always(ok, name)\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
		},
		{
			name: "invariant subpackage is not exempt",
			files: map[string]string{
				"internal/invariant/sub/extra.go": "package sub\n\n" + prodImport + "\nfunc Check(ok bool) {\n\tinvariant.Always(ok, \"typo.undocumented\")\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
			wants: []string{
				"internal/invariant/sub/extra.go:6 passes raw string literal",
			},
		},
		{
			name: "other package Name method is clean",
			files: map[string]string{
				"p/p.go": "package p\n\nimport other \"example.com/other\"\n\nfunc Check(ok bool) {\n\t_ = other.Name(\"x\")\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
		},
		{
			name: "reporter wiring is clean",
			files: map[string]string{
				"p/p.go": "package p\n\n" + prodImport + "\nfunc Wire() {\n\tinvariant.SetViolationReporter(nil)\n}\n",
			},
			allowed: invariantFixtureAllowed(realName),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			findings, used, err := invariantCallsiteProblems(writeInvariantTree(t, tt.files), tt.allowed)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(findings, "\n")
			for _, want := range tt.wants {
				if !strings.Contains(got, want) {
					t.Errorf("findings = %q, want it to contain %q", got, want)
				}
			}
			if len(tt.wants) == 0 && got != "" {
				t.Errorf("findings = %q, want none", got)
			}
			if len(used) != tt.wantCalls {
				t.Errorf("used identifiers = %v, want %d call sites", used, tt.wantCalls)
			}
		})
	}
}

// TestInvariantNameCallsitesClosedSet enforces the closed Name set at every
// production call site: an invariant.Always/Never name argument must be a
// declared Name constant identifier, and every other form is a finding. The
// observed identifier set must equal the declared identifier set: a declared
// constant with no call site fails here, and so does a call site using an
// undeclared name. Adding a declared-but-unused constant on purpose (for
// example ahead of its call site) needs a deliberate update to this test;
// until then the failure is the point.
func TestInvariantNameCallsitesClosedSet(t *testing.T) {
	t.Parallel()
	idents := declaredNameIdents(t, filepath.Join(invariantRepoRoot, "internal/invariant"))
	allowed := map[string]bool{}
	for ident := range idents {
		allowed[ident] = true
	}
	if len(allowed) == 0 {
		t.Fatal("no Name constants declared; the declaration scan matched nothing")
	}
	findings, used, err := invariantCallsiteProblems(invariantRepoRoot, allowed)
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range findings {
		t.Error(finding)
	}
	if len(used) == 0 {
		t.Error("no production invariant call sites found in eshu-api")
	}
	for ident := range used {
		if !allowed[ident] {
			t.Errorf("call site uses %q, which is not a declared Name constant", ident)
		}
	}
	t.Logf("observed %d call-site identifiers with %d findings", len(used), len(findings))
}

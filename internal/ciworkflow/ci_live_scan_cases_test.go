// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package ciworkflow

import (
	"slices"
	"testing"
)

// TestLiveEnvOwners pins how checkLiveProofRegistration attributes a mention
// of a live-lane env to a top-level declaration. A mention outside every
// function body (package-level var, const, func literal) must come back as ""
// even when it sits after a Live test; comments must never count.
func TestLiveEnvOwners(t *testing.T) {
	t.Parallel()

	const env = "ESHU_TEST_NEO4J_URI"
	cases := []struct {
		name string
		src  string
		want []string
	}{
		{
			name: "string inside a Live test",
			src:  "package p\n\nfunc TestLiveRead(t *testing.T) {\n\t_ = os.Getenv(\"ESHU_TEST_NEO4J_URI\")\n}\n",
			want: []string{"TestLiveRead"},
		},
		{
			name: "raw string and closure inside a Test",
			src:  "package p\n\nfunc TestLiveRead(t *testing.T) {\n\tt.Run(\"x\", func(t *testing.T) {\n\t\t_ = `ESHU_TEST_NEO4J_URI`\n\t})\n}\n",
			want: []string{"TestLiveRead"},
		},
		{
			name: "package-level var after a Live test",
			src:  "package p\n\nfunc TestLiveRead(t *testing.T) {}\n\nvar uri = os.Getenv(\"ESHU_TEST_NEO4J_URI\")\n",
			want: []string{""},
		},
		{
			name: "package-level const after a Live test",
			src:  "package p\n\nfunc TestLiveRead(t *testing.T) {}\n\nconst envName = \"ESHU_TEST_NEO4J_URI\"\n",
			want: []string{""},
		},
		{
			name: "grouped var after a Live test",
			src:  "package p\n\nfunc TestLiveRead(t *testing.T) {}\n\nvar (\n\ta = 1\n\turi = os.Getenv(\"ESHU_TEST_NEO4J_URI\")\n)\n",
			want: []string{""},
		},
		{
			name: "func literal assigned at package level after a Live test",
			src:  "package p\n\nfunc TestLiveRead(t *testing.T) {}\n\nvar read = func() string {\n\treturn os.Getenv(\"ESHU_TEST_NEO4J_URI\")\n}\n",
			want: []string{""},
		},
		{
			name: "package-level var before any function",
			src:  "package p\n\nvar uri = os.Getenv(\"ESHU_TEST_NEO4J_URI\")\n\nfunc TestLiveRead(t *testing.T) {}\n",
			want: []string{""},
		},
		{
			name: "init after a Live test",
			src:  "package p\n\nfunc TestLiveRead(t *testing.T) {}\n\nfunc init() {\n\t_ = os.Getenv(\"ESHU_TEST_NEO4J_URI\")\n}\n",
			want: []string{"init"},
		},
		{
			name: "helper function",
			src:  "package p\n\nfunc dialURI() string {\n\treturn os.Getenv(\"ESHU_TEST_NEO4J_URI\")\n}\n",
			want: []string{"dialURI"},
		},
		{
			name: "method is not a Test function",
			src:  "package p\n\nfunc (s *suite) TestLive(t *testing.T) {\n\t_ = os.Getenv(\"ESHU_TEST_NEO4J_URI\")\n}\n",
			want: []string{"(method) TestLive"},
		},
		{
			name: "comments naming the env are ignored",
			src: "package p\n\n// ESHU_TEST_NEO4J_URI is read below.\nfunc TestLiveRead(t *testing.T) {\n" +
				"\t// ESHU_TEST_NEO4J_URI\n\t/* ESHU_TEST_NEO4J_URI */\n}\n\n// var x = \"ESHU_TEST_NEO4J_URI\"\n",
			want: nil,
		},
		{
			name: "one entry per mention, in source order",
			src: "package p\n\nfunc TestLiveA(t *testing.T) { _ = \"ESHU_TEST_NEO4J_URI\" }\n\n" +
				"var uri = \"ESHU_TEST_NEO4J_URI\"\n\nfunc TestLiveB(t *testing.T) { _ = \"ESHU_TEST_NEO4J_URI\" }\n",
			want: []string{"TestLiveA", "", "TestLiveB"},
		},
		{
			name: "env name inside a longer literal",
			src:  "package p\n\nfunc TestLiveRead(t *testing.T) {\n\tt.Setenv(\"ESHU_TEST_NEO4J_URI=bolt://x\", \"\")\n}\n",
			want: []string{"TestLiveRead"},
		},
		{
			name: "other env is not a mention",
			src:  "package p\n\nvar x = \"ESHU_TEST_PG_DSN\"\n",
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := liveEnvOwners("x_test.go", []byte(tc.src), env)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("owners = %q, want %q", got, tc.want)
			}
		})
	}
	if _, err := liveEnvOwners("bad_test.go", []byte("package p\nfunc ("), env); err == nil {
		t.Error("an unparseable test file must be an error, not a silent pass")
	}
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq
//
// Command eshu-api-l2-preflight runs the auth-G2 L2 preflight
// (eshu-hq/eshu-api#525) over a rendered manifest set given as JSON, from
// -f or stdin. Pipe the render through `kubectl apply --dry-run=client -o
// json -f -` or `yq -o=json`, and name the core-api and eshu-api workloads
// and containers:
//
//	helm template ... | kubectl apply --dry-run=client -o json -f - |
//	  eshu-api-l2-preflight -core Deployment/core-api -core-container core-api \
//	    -dest Deployment/eshu-api -dest-container eshu-api
//
// It prints one row per check (variable, side, source kind, PASS, FAIL or
// UNKNOWN, reason) and a verdict line, and never a value, namespace, object
// name, image or host. Exit status: 0 when every row passes, 1 on any FAIL
// or UNKNOWN, 2 on a usage or input error. The checks live in
// internal/l2preflight; the binary links only the standard library.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/l2preflight"
)

const (
	exitPass  = 0
	exitCheck = 1
	exitUsage = 2
)

// parseTarget splits a Kind/name workload reference. The error never
// echoes the argument.
func parseTarget(flagName, ref, namespace, container string) (l2preflight.Target, error) {
	kind, name, ok := strings.Cut(ref, "/")
	if !ok || kind == "" || name == "" || strings.Contains(name, "/") {
		return l2preflight.Target{}, fmt.Errorf("-%s must be Kind/name", flagName)
	}
	if container == "" {
		return l2preflight.Target{}, fmt.Errorf("-%s-container is required", flagName)
	}
	return l2preflight.Target{Kind: kind, Name: name, Namespace: namespace, Container: container}, nil
}

// run is the testable body of main: it returns the exit status.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("eshu-api-l2-preflight", flag.ContinueOnError)
	flags.SetOutput(stderr)
	file := flags.String("f", "-", "rendered objects as JSON; - reads stdin")
	coreRef := flags.String("core", "", "core-api workload as Kind/name")
	coreNS := flags.String("core-namespace", "", "core-api workload namespace, when the name is not unique")
	coreCtr := flags.String("core-container", "", "core-api container name")
	destRef := flags.String("dest", "", "eshu-api workload as Kind/name")
	destNS := flags.String("dest-namespace", "", "eshu-api workload namespace, when the name is not unique")
	destCtr := flags.String("dest-container", "", "eshu-api container name")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	fail := func(err error) int {
		// A failed diagnostic write to stderr has no other channel to report on.
		_, _ = fmt.Fprintf(stderr, "eshu-api-l2-preflight: %v\n", err)
		return exitUsage
	}
	if flags.NArg() > 0 {
		return fail(errors.New("unexpected positional arguments"))
	}
	core, err := parseTarget("core", *coreRef, *coreNS, *coreCtr)
	if err != nil {
		return fail(err)
	}
	dest, err := parseTarget("dest", *destRef, *destNS, *destCtr)
	if err != nil {
		return fail(err)
	}
	in := stdin
	if *file != "-" {
		f, err := os.Open(*file)
		if err != nil {
			// The path can carry an organization's naming; say only
			// that the open failed.
			return fail(errors.New("cannot open the -f render file"))
		}
		// Read-only file: a close failure cannot lose data.
		defer func() { _ = f.Close() }()
		in = f
	}
	render, err := l2preflight.ParseRender(in)
	if err != nil {
		return fail(err)
	}
	report, err := l2preflight.Check(render, core, dest)
	if err != nil {
		return fail(err)
	}
	if err := report.WriteText(stdout); err != nil {
		return fail(errors.New("cannot write the report"))
	}
	if report.Verdict() != l2preflight.Pass {
		return exitCheck
	}
	return exitPass
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

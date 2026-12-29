// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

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

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package ciworkflow holds the contract tests for .github/workflows/ci.yml,
// .github/workflows/release.yml, and Dockerfile: the lane bodies live in the
// pinned eshu-hq/.github reusable, and these tests pin the classifier,
// parity lane, split-coverage floors, live PostgreSQL and Neo4j proof
// registrations, auth fixture lanes, release guards, and cross-compile
// Dockerfile guarantees.
package ciworkflow

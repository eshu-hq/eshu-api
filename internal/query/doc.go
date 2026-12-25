// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package query owns Eshu's HTTP read surface and the read models behind API,
// MCP, and CLI query workflows.
//
// The package mounts /api/v0 routes, serves the OpenAPI specification from
// github.com/eshu-hq/eshu-api/openapi, negotiates the canonical {data, truth, error}
// response envelope, and enforces capability gates for each runtime profile.
// Handlers read through ports such as GraphQuery and ContentStore rather than
// concrete Neo4j or Postgres drivers: Neo4j driver ownership stays confined to
// internal/graphread, and auth middleware/handlers stay in internal/authhttp.
package query

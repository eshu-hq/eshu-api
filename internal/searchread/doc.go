// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package searchread owns the semantic search reader pool and the least-privilege
// grant manifest of its role (eshu-hq/eshu-api#441, record
// docs/decisions/semantic-search-census.md): one pool for
// POST /api/v0/search/semantic, handed to the pinned coreserve.NewCoreServeMux
// as CoreServeDeps.DB, which builds core's semantic search handler, BM25 lexical
// index store, local persisted vector hybrid engine, and search-vector-ready
// watermark store from it. No boot wiring lives here: the boot step is
// cmd/eshu-api/search_boot.go and cmd/eshu-api/search_reader_boot.go.
//
// It opens this pool only when ESHU_API_SEMANTIC_SEARCH_COMPUTE is enabled,
// ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER is valid, ESHU_QUERY_PROFILE is blank or
// production, a shared key is configured, the provider-profiles guard does not
// block the lane, and the DSN is set. Before opening it, the boot checks the
// fifteenth poolbudget term (validating the fifteen-term prefix ahead of the
// sixteenth work-item evidence reader, the seventeenth service-catalog reader,
// the eighteenth Wave 2 manifest reader, the nineteenth Wave 2 correlations
// reader, the twentieth Wave 2 incident reader, the twenty-first codeowners
// reader, and the twenty-second and final compare reader; 71 of 124 across all
// twenty-two consumers, 53 spare, 894 of 1000 on 1+1 replicas, 965 of 1000 on
// 2+1 replicas); after opening it, the boot probes the role and
// builds the mux only after a compatible probe. This package serves only behind
// that flag, dark by default.
//
// What the host owns here:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened through
//     adminwrite.OpenPinnedWith, enforcing non-superuser primary writes=read-write
//     and search_path=public. Every statement emits one "search read"
//     postgresql/read span via codeflowread.WrapConnectorWithName. Connect errors
//     return a redacted *ConnectError carrying a closed adminwrite reason.
//   - The grant manifest (Grants) and boot probe (Probe). Grants spans USAGE on
//     public and column-level SELECT across the exact 10 tables read by core's
//     SemanticSearchHandler (including the 64-way hash-partitioned
//     eshu_search_index_terms, relkind = 'p'). Probe inspects pg_catalog and
//     never reads eshu_schema_migrations. grants_pin_test.go SHA-256 pins the 37
//     upstream search, embedder runtime, router adapter, postgres search store,
//     and core table/partition DDL migration files at the pinned go/coreserve
//     version so module bumps fail here until re-censused.
package searchread

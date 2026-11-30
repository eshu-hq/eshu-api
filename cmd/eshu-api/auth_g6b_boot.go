// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Auth-G6b boot (G6/G7 ruling section 9, L1-prep eshu-hq/eshu-api#593):
// the G6b L1 leaf builds the coreserve NewCoreServeMux over the provider_write
// pool here and hands it to the G6 seam (api/auth_g6_seam.go). Until
// then both hooks below are no-ops: the build list in auth_library_boot.go
// calls them, nothing is built, nothing mounts, and nothing is logged.

// buildAuthG6b builds the G6b library mux onto lib when its
// preconditions hold, and leaves lib.g6b nil otherwise. It runs after
// buildAuthG2 (which builds the chain). It builds nothing until the G6b
// L1 leaf lands.
func buildAuthG6b(*libraryAuth, authLibraryInputs) error { return nil }

// authG6bLogAttrs returns the G6b key-value pairs for the library
// wiring info line. Nil until the G6b L1 leaf lands, so the line keeps
// its pre-G6b keys.
func (lib *libraryAuth) authG6bLogAttrs() []any { return nil }

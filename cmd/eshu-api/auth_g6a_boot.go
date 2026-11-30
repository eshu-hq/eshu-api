// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Auth-G6a boot (G6/G7 ruling section 9, L1-prep eshu-hq/eshu-api#593):
// the G6a L1 leaf builds the coreserve NewCoreServeMux over the admin_write
// pool here and hands it to the G6 seam (api/auth_g6_seam.go). Until
// then both hooks below are no-ops: the build list in auth_library_boot.go
// calls them, nothing is built, nothing mounts, and nothing is logged.

// buildAuthG6a builds the G6a library mux onto lib when its
// preconditions hold, and leaves lib.g6a nil otherwise. It runs after
// buildAuthG2 (which builds the chain). It builds nothing until the G6a
// L1 leaf lands.
func buildAuthG6a(*libraryAuth, authLibraryInputs) error { return nil }

// authG6aLogAttrs returns the G6a key-value pairs for the library
// wiring info line. Nil until the G6a L1 leaf lands, so the line keeps
// its pre-G6a keys.
func (lib *libraryAuth) authG6aLogAttrs() []any { return nil }

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Auth-G7a boot (G6/G7 ruling section 9, L1-prep eshu-hq/eshu-api#593):
// the G7a L1 leaf builds the coreserve NewCoreServeMux over the saml_login
// pool here and hands it to the G7 seam (api/auth_g7_seam.go). Until
// then both hooks below are no-ops: the build list in auth_library_boot.go
// calls them, nothing is built, nothing mounts, and nothing is logged.

// buildAuthG7a builds the G7a library mux onto lib when its
// preconditions hold, and leaves lib.g7a nil otherwise. It runs after
// buildAuthG2 (which builds the chain). It builds nothing until the G7a
// L1 leaf lands.
func buildAuthG7a(*libraryAuth, authLibraryInputs) error { return nil }

// authG7aLogAttrs returns the G7a key-value pairs for the library
// wiring info line. Nil until the G7a L1 leaf lands, so the line keeps
// its pre-G7a keys.
func (lib *libraryAuth) authG7aLogAttrs() []any { return nil }

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Auth-G5b boot (G5 ruling section 10): the G5b L1 leaf builds the
// coreserve NewCoreServeMux over the identity_write pool here and hands it to
// the G5 seam (api/auth_g5_seam.go). Until then both hooks below are
// no-ops: the build list in auth_library_boot.go calls them, nothing is
// built, nothing mounts, and nothing is logged.

// buildAuthG5b builds the G5b library mux onto lib when its
// preconditions hold, and leaves lib.g5b nil otherwise. It runs after
// buildAuthG2 (which builds the chain). It builds nothing until the G5b
// L1 leaf lands.
func buildAuthG5b(*libraryAuth, authLibraryInputs) error { return nil }

// authG5bLogAttrs returns the G5b key-value pairs for the library
// wiring info line. Nil until the G5b L1 leaf lands, so the line keeps
// its pre-G5 keys.
func (lib *libraryAuth) authG5bLogAttrs() []any { return nil }

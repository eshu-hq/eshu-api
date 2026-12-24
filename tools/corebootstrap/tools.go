// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package corebootstrap isolates the github.com/eshu-hq/eshu/go/coreserve
// test-schema bootstrap tool dependency in a nested module so live PostgreSQL
// tests can run github.com/eshu-hq/eshu/go/coreserve/internal/corebootstrap
// without requiring github.com/eshu-hq/eshu/go in the root eshu-api go.mod.
package corebootstrap

import _ "github.com/eshu-hq/eshu/go/coreserve"

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package corebootstrap isolates the pinned github.com/eshu-hq/eshu/go module
// requirement for live PostgreSQL test bootstrapping in a nested module.
//
// cmd/corebootstrap reads the pinned core module's embedded migration SQL from
// the module cache, so go.mod must keep that requirement even though no
// compiled package imports it. tools.go carries the requirement for
// go mod tidy; its build tag keeps it out of every normal build, so the core
// telemetry dependency tree is never compiled.
package corebootstrap

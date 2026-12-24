// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// The shared-login refusal this file pinned through the per-lane
// adminwrite pools now lives in the cohesive pgpools config loader
// (#889): internal/pgpools refuses two configured roles that share a
// login identity, and its own tests cover the refusal. The admin
// mutation lanes no longer load pool config in prepare.

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

//go:build race

package main

// g5bRaceBuild reports a -race build, where the race detector slows the
// library's bcrypt about 11x (TestFixture_AuthG5bContention sizes its
// bcrypt-heavy legs by it).
const g5bRaceBuild = true

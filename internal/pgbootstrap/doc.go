// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package pgbootstrap resolves and executes the disposable PostgreSQL schema
// bootstrap strategy for eshu-api live database tests.
//
// Three modes are supported in precedence order:
//  1. ESHU_TEST_PG_TEMPLATE_DB: clones a pre-bootstrapped template database
//     via CREATE DATABASE <scratch> TEMPLATE <template> and skips running any
//     external bootstrap command.
//  2. ESHU_BOOTSTRAP_BIN: invokes a prebuilt bootstrap binary directly with
//     -disposable and ESHU_POSTGRES_DSN.
//  3. Default (tools/corebootstrap): runs
//     github.com/eshu-hq/eshu-api/tools/corebootstrap/cmd/corebootstrap from
//     the isolated nested module at <repoRoot>/tools/corebootstrap with
//     GOFLAGS=-mod=readonly. That command applies the migrations embedded in
//     the pinned github.com/eshu-hq/eshu/go module, decoupling live tests from
//     the root eshu-api go.mod.
package pgbootstrap

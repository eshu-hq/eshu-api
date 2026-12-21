// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import "strings"

// Operation names one admin mutation route family. The set is closed and
// frozen here so no leaf PR edits a shared file to add a name.
type Operation string

// The thirteen mutation operations, with the satellite or core issue that
// owns each route.
const (
	// WorkflowRetireUnclaimed is eshu-hq/eshu-api#336.
	WorkflowRetireUnclaimed Operation = "workflow_retire_unclaimed"
	// CollectorFailuresAcknowledge is eshu-hq/eshu-api#320.
	CollectorFailuresAcknowledge Operation = "collector_failures_acknowledge"
	// Replay is eshu-hq/eshu-api#331.
	Replay Operation = "replay"
	// Reopen is eshu-hq/eshu-api#330.
	Reopen Operation = "reopen"
	// Refinalize is eshu-hq/eshu-api#328.
	Refinalize Operation = "refinalize"
	// RecoverGenerations is eshu-hq/eshu-api#327.
	RecoverGenerations Operation = "recover_generations"
	// Backfill is eshu-hq/eshu-api#318.
	Backfill Operation = "backfill"
	// DeadLetter is eshu-hq/eshu-api#323.
	DeadLetter Operation = "dead_letter"
	// Skip is eshu-hq/eshu-api#334.
	Skip Operation = "skip"
	// Reindex is eshu-hq/eshu-api#329.
	Reindex Operation = "reindex"
	// RepositoryRetirements is eshu-hq/eshu-api#333.
	RepositoryRetirements Operation = "repository_retirements"
	// ScopeRetirements is eshu-hq/eshu-api#878 (core eshu#12770/#13057).
	ScopeRetirements Operation = "scope_retirements"
	// NVDBaselineTripClose is core eshu#11135/#13131 (coreserve v0.9.26).
	NVDBaselineTripClose Operation = "nvd_baseline_trip_close"
)

var operations = [...]Operation{
	WorkflowRetireUnclaimed, CollectorFailuresAcknowledge, Replay, Reopen,
	Refinalize, RecoverGenerations, Backfill, DeadLetter, Skip, Reindex,
	RepositoryRetirements, ScopeRetirements, NVDBaselineTripClose,
}

// Operations returns the closed set in stable order. The slice is a copy.
func Operations() []Operation {
	return append([]Operation(nil), operations[:]...)
}

// Valid reports whether o is one of the thirteen operations.
func (o Operation) Valid() bool {
	for _, known := range operations {
		if o == known {
			return true
		}
	}
	return false
}

// DSNEnv is the environment variable that carries the operation's DSN.
func (o Operation) DSNEnv() string {
	return envPrefix + strings.ToUpper(string(o)) + "_DSN"
}

// MaxConnsEnv is the environment variable that carries the operation's
// pool ceiling.
func (o Operation) MaxConnsEnv() string {
	return envPrefix + strings.ToUpper(string(o)) + "_MAX_CONNS"
}

const envPrefix = "ESHU_API_ADMIN_WRITE_"

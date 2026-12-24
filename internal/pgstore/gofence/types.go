// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gofence

import (
	"regexp"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// GoReachabilityScopePrefix is the canonical scope-id prefix for derived
// go-reachability scopes.
const GoReachabilityScopePrefix = "go-reachability://"

var canonicalRepositoryIDPattern = regexp.MustCompile(`^repository:r_[0-9a-f]{8}$`)

// ParseGoReachabilityScopeID returns the repository id inside a Go reachability
// scope id. It reports false for every other scope id.
func ParseGoReachabilityScopeID(scopeID string) (string, bool) {
	repositoryID, ok := strings.CutPrefix(scopeID, GoReachabilityScopePrefix)
	if !ok || !canonicalRepositoryIDPattern.MatchString(repositoryID) {
		return "", false
	}
	return repositoryID, true
}

// StaleEvidenceFence names one active go-reachability generation to retract: a
// scope and the generation read as active.
type StaleEvidenceFence struct {
	ScopeID      string
	GenerationID string
}

// StaleEvidenceFenceResult is what one pass of the fence did. It stays valid
// alongside an error, because each fence commits on its own.
type StaleEvidenceFenceResult struct {
	// Fenced counts generations actually retracted.
	Fenced int
	// HoldersReopened counts the holder scopes asked to re-derive, in the same
	// transactions as those retractions.
	HoldersReopened int
}

// SupplyChainImpactGoEvidenceExclusiveLockQuery is the exclusive advisory lock
// the Go-modules fence takes for the go scope it is about to retract, before
// any other lock.
const SupplyChainImpactGoEvidenceExclusiveLockQuery = `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`

// SupplyChainImpactGoEvidenceLockKey is the advisory-lock key text for one go
// scope. It matches the derivation used by the supply-chain impact pass's
// shared advisory lock.
func SupplyChainImpactGoEvidenceLockKey(goScopeID string) string {
	return "supply_chain_impact_go_evidence\x1f" + goScopeID
}

// Store retracts stale go-reachability generations and reopens their holders.
type Store struct {
	database              db.Queryer
	reopenHolder          HolderReopener
	observeGoEvidenceLock GoEvidenceLockObserver
}

// NewStore returns a Store over one queryer (which must also implement
// db.Beginner when calling FenceStaleGoEvidence).
func NewStore(database db.Queryer) Store {
	return Store{database: database}
}

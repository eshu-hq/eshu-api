// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

type deltaUnionCommits struct {
	Baseline  string
	UnionBase string
}

func deltaUnionCommitsFor(baseline, unionBase string) deltaUnionCommits {
	baseline, unionBase = strings.TrimSpace(baseline), strings.TrimSpace(unionBase)
	if unionBase == "" {
		unionBase = baseline
	}
	return deltaUnionCommits{Baseline: baseline, UnionBase: unionBase}
}

// DeltaBaseMissingError reports a delta generation whose projected base full
// generation is absent or pruned.
type DeltaBaseMissingError struct {
	ScopeID            string
	GenerationID       string
	BaselineCommitSHA  string
	UnionBaseCommitSHA string
}

func (e *DeltaBaseMissingError) Error() string {
	return fmt.Sprintf("delta base missing for scope %s generation %s (baseline=%s union_base=%s)", e.ScopeID, e.GenerationID, e.BaselineCommitSHA, e.UnionBaseCommitSHA)
}

func retentionHashID(kind, value string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + value))
	return hex.EncodeToString(sum[:])
}

const deltaUnionTargetQuery = `
SELECT is_delta,
       COALESCE(delta_baseline_commit_sha, ''),
       COALESCE(delta_union_base_commit_sha, '')
FROM scope_generations
WHERE scope_id = $1
  AND generation_id = $2
`

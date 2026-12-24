// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package adminmutstore implements PostgreSQL persistence for admin mutations:
// collector terminal-failure acknowledgements and projected lists, never-claimed
// workflow item retirement, dead-letter recovery and refinalize, repository
// retirement mark-and-fence, standalone scope retirement mark-and-fence,
// delta-union active snapshots, repository catalog matching, and Go-evidence
// holder reopens.
package adminmutstore

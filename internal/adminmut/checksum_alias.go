// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut

type checksumAliasKey struct {
	path    string
	variant string
}

type checksumAliasEntry struct {
	shipped string
	aliases map[string]bool
}

// supersededChecksums lists narrow checksum aliases accepted in place of a
// shipped migration's current checksum, keyed by (path, normalized variant).
// Ported verbatim from eshu/go/internal/storage/postgres/migrations/checksum_alias.go.
var supersededChecksums = map[checksumAliasKey]checksumAliasEntry{
	{path: "go/internal/storage/postgres/migrations/093_cross_scope_completion_queue.sql", variant: "full"}: {
		shipped: "c95cae2762bd4d0d42da4720eb0ad5545d2d032914bded15a65ab01acb92ce42",
		aliases: map[string]bool{
			"6cdb3e58545d3cbf13649402549ee7c1e577f99666bc2a5e0e87c1b9d0735e50": true,
			"7f73153be9a782875b054085c6eafa9d7e6723507b343e2e5ec43b307168473c": true,
		},
	},
	{path: "go/internal/storage/postgres/migrations/004_content_store.sql", variant: "deferred"}: {
		shipped: "3d8ef124d1e6b5641f5d84fe581ede18046fcde70f6aad5adb3934611562f5f3",
		aliases: map[string]bool{
			"027b3563ab35a7824f5add728209998f530497a1ed3a7293844bd5e4ad53fdf4": true,
		},
	},
}

// IsSupersededChecksum reports whether recorded is an accepted alias for the
// (path, variant) application of a migration whose current shipped checksum is
// current.
func IsSupersededChecksum(path, variant, recorded, current string) bool {
	entry, ok := supersededChecksums[checksumAliasKey{path: path, variant: variant}]
	if !ok {
		return false
	}
	if current != entry.shipped {
		return false
	}
	return entry.aliases[recorded]
}

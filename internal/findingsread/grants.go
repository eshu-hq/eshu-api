// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	"cmp"
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// The findings reader role serves five read families (documentation,
// secrets/IAM, IaC, Terraform config-vs-state drift, and AWS
// runtime-drift) through one pool, so its manifest is the column
// union of the three grant manifest files (grants_secretsiam.go,
// grants_documentation.go, and grants_iac.go today — the Terraform
// config-vs-state drift and AWS runtime-drift lanes reuse the IaC
// manifest with zero grant delta), each with its own digest-pin
// test, and join the union by one entry in familyManifests. coreserve
// v0.8.2 exports no findings-read manifest, so the rows are
// dest-authored — but in core's own grant vocabulary: rendering goes
// through coreserve.AdminMutationGrant.Statement, so no GRANT text is
// written here.
//
// The role also holds the schema probe's own rows
// (coreserve.AdminMutationSchemaProbeGrants: USAGE plus SELECT on
// eshu_schema_migrations), granted by the live fixture exactly as the
// sibling reader lanes grant them. Nothing on this lane reads
// eshu_schema_migrations; the dest probe needs only USAGE (its
// presence reads ride pg_catalog).

// familyManifest is one family's census rows.
type familyManifest struct {
	name   string
	grants []coreserve.AdminMutationGrant
}

// familyManifests lists the landed family manifests in a fixed order.
// The order does not change the union (unionGrants sorts), only the
// test names that report on it.
func familyManifests() []familyManifest {
	return []familyManifest{
		{name: "secrets-iam", grants: secretsIAMGrants},
		{name: "documentation", grants: documentationGrants},
		{name: "iac", grants: iacGrants},
	}
}

// grants is the role manifest: the deterministic column union of every
// landed family manifest. Probe judges exactly these rows.
var grants = func() []coreserve.AdminMutationGrant {
	var all [][]coreserve.AdminMutationGrant
	for _, f := range familyManifests() {
		all = append(all, f.grants)
	}
	return unionGrants(all...)
}()

// unionGrants merges manifests into one: rows on the same object and
// privilege (kind, schema, table, privilege) merge into one row whose
// columns are the sorted, de-duplicated union; schema rows sort first,
// then tables by schema, table, and privilege. The result is independent
// of manifest order and shares no storage with its inputs.
func unionGrants(manifests ...[]coreserve.AdminMutationGrant) []coreserve.AdminMutationGrant {
	type key struct {
		kind      coreserve.AdminMutationObjectKind
		schema    string
		table     string
		privilege coreserve.AdminMutationPrivilege
	}
	merged := map[key]coreserve.AdminMutationGrant{}
	for _, m := range manifests {
		for _, g := range m {
			k := key{g.Kind, g.Schema, g.Table, g.Privilege}
			row, ok := merged[k]
			if !ok {
				row = g
				row.Columns = nil
			}
			row.Columns = append(row.Columns, g.Columns...)
			merged[k] = row
		}
	}
	out := make([]coreserve.AdminMutationGrant, 0, len(merged))
	for _, row := range merged {
		if len(row.Columns) > 0 {
			slices.Sort(row.Columns)
			row.Columns = slices.Compact(row.Columns)
		}
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b coreserve.AdminMutationGrant) int {
		aTable, bTable := a.Kind == coreserve.AdminMutationObjectTable, b.Kind == coreserve.AdminMutationObjectTable
		if aTable != bTable {
			if aTable {
				return 1
			}
			return -1
		}
		return cmp.Or(
			cmp.Compare(a.Schema, b.Schema),
			cmp.Compare(a.Table, b.Table),
			cmp.Compare(string(a.Privilege), string(b.Privilege)),
		)
	})
	return out
}

// Grants returns the reader role's least-privilege manifest: the column
// union of every landed family manifest. The boot probes the role
// against exactly these rows — Probe checks censusColumns (the
// table/column pairs flattened from this manifest) and nothing else;
// the schema-probe rows the fixture also grants
// (AdminMutationSchemaProbeGrants) are not probed here. The live fixture
// builds the role from this manifest plus those probe rows. It returns a
// deep copy.
func Grants() []coreserve.AdminMutationGrant { return cloneGrants(grants) }

// cloneGrants deep-copies rows, so no caller shares column storage
// with the census the probe reads.
func cloneGrants(rows []coreserve.AdminMutationGrant) []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(rows))
	for i, g := range rows {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}

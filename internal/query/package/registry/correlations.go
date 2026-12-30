// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgstore/array"
	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	payloadstore "github.com/eshu-hq/eshu-api/internal/pgstore/facts/payload"
	"github.com/eshu-hq/eshu-api/internal/query/decode"
)

// These three kinds are GOVERNED reducer-derived facts per the #4784 ADR
// (docs/internal/design/4784-reducer-derived-fact-governance.md — "W1 governs
// all three package correlation kinds together"). Governance landed in full
// (#5461): sdk/go/factschema/reducerderived/v1/package_correlations.go holds
// the typed structs, the generated JSON Schemas exist under
// sdk/go/factschema/schema/, and go/internal/reducer/packages/correlation/writer.go
// is the typed writer. decodePackageRegistryCorrelationRow below decodes each
// kind through the typed factschema seam
// (factschema_decode_package_correlations.go) rather than a raw payload map
// read.
const (
	packageOwnershipCorrelationFactKind   = "reducer_package_ownership_correlation"
	packageConsumptionCorrelationFactKind = "reducer_package_consumption_correlation"
	packagePublicationCorrelationFactKind = "reducer_package_publication_correlation"
)

// CorrelationStore reads reducer-owned package correlations.
//
// filter.Limit is the caller's requested VISIBLE row count (never pre-add a
// "+1" lookahead the way earlier callers used to): the store fetches one
// extra fact beyond Limit internally so CorrelationPage's
// Truncated and NextCursorCorrelationID are derived from the raw fetched fact
// count/fact_id sequence, never from len(Rows) (#5816 finding on #5461).
type CorrelationStore interface {
	ListPackageRegistryCorrelations(
		context.Context,
		CorrelationFilter,
	) (CorrelationPage, error)
}

// CorrelationFilter bounds package correlation reads to one
// package or repository, with optional relationship-kind and cursor filters.
//
// PackageIDs anchors a single bounded read to a set of packages
// (payload package_id IN PackageIDs). It is the batched companion to the
// scalar PackageID anchor and exists so the repo-scoped dependency-chain
// resolver can fetch publication/ownership correlations for every package a
// repository consumes in one round trip instead of one round trip per package.
//
// RelationshipKinds restricts the read to a specific set of relationship kinds
// (payload relationship_kind IN RelationshipKinds) when non-empty. The
// dependency-chain phase-2 read uses this to fetch only publisher kinds
// (publication, ownership) before the LIMIT page, ensuring popular packages
// with many consumer rows do not push publisher rows off the bounded page.
type CorrelationFilter struct {
	PackageID            string
	PackageIDs           []string
	RepositoryID         string
	RelationshipKind     string
	RelationshipKinds    []string
	AfterCorrelationID   string
	AllowedRepositoryIDs []string
	AllowedScopeIDs      []string
	// Limit is the caller's requested VISIBLE row count. Do not pre-add a "+1"
	// lookahead here: PostgresCorrelationStore fetches one
	// extra fact internally and derives CorrelationPage's
	// Truncated/NextCursorCorrelationID from that raw fetch, never from
	// len(Rows) (#5816 finding on #5461).
	Limit int
}

// CorrelationRow is one durable package ownership, publication,
// or consumption row decoded from reducer fact payloads.
type CorrelationRow struct {
	CorrelationID          string
	RelationshipKind       string
	PackageID              string
	VersionID              string
	Version                string
	PublishedAt            string
	Ecosystem              string
	PackageName            string
	RepositoryID           string
	RepositoryName         string
	SourceURL              string
	CandidateRepositoryIDs []string
	RelativePath           string
	ManifestSection        string
	DependencyRange        string
	Outcome                string
	Reason                 string
	ProvenanceOnly         bool
	CanonicalWrites        int
	EvidenceFactIDs        []string
}

// CorrelationQueryer is the minimal Postgres surface the
// correlation read model needs. It is exported so root's compatibility
// constructor can forward any caller-supplied queryer -- a *sql.DB, a *sql.Tx,
// or a wrapper -- rather than narrowing the parameter to *sql.DB (#6060).
type CorrelationQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// PostgresCorrelationStore reads reducer package correlation
// facts from Postgres with package/repository scoped filters.
type PostgresCorrelationStore struct {
	DB     CorrelationQueryer
	reader db.Queryer
}

// NewPostgresCorrelationStore creates the Postgres-backed
// package correlation read model.
func NewPostgresCorrelationStore(db CorrelationQueryer) PostgresCorrelationStore {
	return PostgresCorrelationStore{DB: db}
}

// NewPostgresCorrelationStoreWithReadStore routes correlation reads through a
// guarded query-only connection.
func NewPostgresCorrelationStoreWithReadStore(reader db.Queryer) PostgresCorrelationStore {
	return PostgresCorrelationStore{reader: reader}
}

type sqlCorrelationQueryer struct{ inner CorrelationQueryer }

func (q sqlCorrelationQueryer) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	return q.inner.QueryContext(ctx, query, args...)
}

func (s PostgresCorrelationStore) queryer() db.Queryer {
	if s.reader != nil {
		return s.reader
	}
	return sqlCorrelationQueryer{inner: s.DB}
}

// ListPackageRegistryCorrelations returns a bounded page of active reducer
// package ownership, publication, or consumption correlation facts.
// filter.Limit is the caller's requested VISIBLE row count; this fetches one
// extra fact beyond it (the "+1" lookahead) so the returned
// CorrelationPage's Truncated and NextCursorCorrelationID
// reflect the RAW fetched fact count/fact_id sequence rather than how many
// facts in the window survived typed decode (#5816 finding on #5461: a
// malformed or unsupported-version fact inside the window must not make a
// truncated page report itself complete).
func (s PostgresCorrelationStore) ListPackageRegistryCorrelations(
	ctx context.Context,
	filter CorrelationFilter,
) (CorrelationPage, error) {
	if s.DB == nil && s.reader == nil {
		return CorrelationPage{}, fmt.Errorf("package registry correlation database is required")
	}
	if filter.PackageID == "" && filter.RepositoryID == "" && len(filter.PackageIDs) == 0 {
		return CorrelationPage{}, fmt.Errorf("package_id, package_ids, or repository_id is required")
	}
	if filter.Limit <= 0 || filter.Limit > packageRegistryMaxLimit {
		return CorrelationPage{}, fmt.Errorf("limit must be between 1 and %d", packageRegistryMaxLimit)
	}
	fetchLimit := filter.Limit + 1

	query, args := buildListPackageRegistryCorrelationsQuery(filter, fetchLimit)
	rows, err := s.queryer().QueryContext(ctx, query, args...)
	if err != nil {
		return CorrelationPage{}, fmt.Errorf("list package registry correlations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	facts := make([]packageRegistryCorrelationFactRow, 0, fetchLimit)
	for rows.Next() {
		var factID string
		var factKind string
		var schemaVersion string
		var payloadBytes []byte
		if err := rows.Scan(&factID, &factKind, &schemaVersion, &payloadBytes); err != nil {
			return CorrelationPage{}, fmt.Errorf("list package registry correlations: %w", err)
		}
		facts = append(facts, packageRegistryCorrelationFactRow{
			FactID:        factID,
			FactKind:      factKind,
			SchemaVersion: schemaVersion,
			Payload:       payloadBytes,
		})
	}
	if err := rows.Err(); err != nil {
		return CorrelationPage{}, fmt.Errorf("list package registry correlations: %w", err)
	}
	page, err := buildPackageRegistryCorrelationPage(facts, fetchLimit)
	if err != nil {
		return CorrelationPage{}, err
	}
	return page, nil
}

func quoteSQLStringLiterals(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
	}
	return strings.Join(quoted, ", ")
}

// buildListPackageRegistryCorrelationsQuery constructs the bounded correlation
// SQL dynamically with literal closed-set fact kinds derived directly from
// packageRegistryCorrelationFactKinds(), package_registry/reducer scope
// narrowing, and only the active caller filters so PostgreSQL stays on the
// selective (scope_id, generation_id, fact_kind) index instead of collapsing
// onto a generic plan across all active ingestion scopes (#13599).
func buildListPackageRegistryCorrelationsQuery(filter CorrelationFilter, fetchLimit int) (string, []any) {
	clauses := []string{
		"fact.fact_kind IN (" + quoteSQLStringLiterals(packageRegistryCorrelationFactKinds()) + ")",
		"fact.domain_family = 'reducer_derived'",
		"fact.is_tombstone = FALSE",
		"scope.collector_kind IN ('package_registry', 'reducer')",
		"generation.status = 'active'",
	}
	args := make([]any, 0, 8)
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.PackageID != "" {
		clauses = append(clauses, "fact.payload->>'package_id' = "+addArg(filter.PackageID))
	}
	if filter.RepositoryID != "" {
		clauses = append(clauses, "fact.payload->>'repository_id' = "+addArg(filter.RepositoryID))
	}
	if filter.RelationshipKind != "" {
		clauses = append(clauses, "fact.payload->>'relationship_kind' = "+addArg(filter.RelationshipKind))
	}
	if filter.AfterCorrelationID != "" {
		clauses = append(clauses, "fact.fact_id > "+addArg(filter.AfterCorrelationID))
	}
	if len(filter.PackageIDs) > 0 {
		clauses = append(clauses, "fact.payload->>'package_id' = ANY("+addArg(array.Of(filter.PackageIDs))+"::text[])")
	}
	if len(filter.RelationshipKinds) > 0 {
		clauses = append(clauses, "fact.payload->>'relationship_kind' = ANY("+addArg(array.Of(filter.RelationshipKinds))+"::text[])")
	}
	if len(filter.AllowedRepositoryIDs) > 0 || len(filter.AllowedScopeIDs) > 0 {
		authArms := make([]string, 0, 3)
		if len(filter.AllowedRepositoryIDs) > 0 {
			repoArg := addArg(array.Of(filter.AllowedRepositoryIDs))
			authArms = append(authArms,
				"fact.payload->>'repository_id' = ANY("+repoArg+"::text[])",
				"fact.payload->'candidate_repository_ids' ?| "+repoArg+"::text[]",
			)
		}
		if len(filter.AllowedScopeIDs) > 0 {
			scopeArg := addArg(array.Of(filter.AllowedScopeIDs))
			authArms = append(authArms, "fact.scope_id = ANY("+scopeArg+"::text[])")
		}
		clauses = append(clauses, "("+strings.Join(authArms, " OR ")+")")
	}
	limitArg := addArg(fetchLimit)
	// #nosec G201 -- interpolates only fixed column predicate fragments and
	// integer placeholder indices; all caller values are bound as parameters.
	query := fmt.Sprintf(`
SELECT fact.fact_id, fact.fact_kind, fact.schema_version, fact.payload
FROM fact_records AS fact
JOIN ingestion_scopes AS scope
  ON scope.scope_id = fact.scope_id
 AND scope.active_generation_id = fact.generation_id
JOIN scope_generations AS generation
  ON generation.scope_id = fact.scope_id
 AND generation.generation_id = fact.generation_id
WHERE %s
ORDER BY fact.fact_id ASC
LIMIT %s
`, strings.Join(clauses, "\n  AND "), limitArg)
	return query, args
}

// packageRegistryCorrelationFactKinds lists every reducer fact kind the
// correlation read binds: package ownership, consumption, and publication.
func packageRegistryCorrelationFactKinds() []string {
	return []string{
		packageOwnershipCorrelationFactKind,
		packageConsumptionCorrelationFactKind,
		packagePublicationCorrelationFactKind,
	}
}

// decodePackageRegistryCorrelationRow decodes one scanned fact row into a
// CorrelationRow through the typed factschema seam matching
// its fact kind (factschema_decode_package_correlations.go). ok is false and
// err is nil when the fact fails ANY classified decode — a *decode.Error,
// logged at debug level — so the caller drops the row rather than emitting a
// wrong-looking row. The motivating case is the fact's required identity
// field (package_id) missing or null, but the same drop path also covers any
// other classified decode failure: sdk/go/factschema/decode_map.go's
// assignField does a strict type assertion per field kind with no coercion
// (for example the reflect.String case rejects any non-string raw value with
// "want string, got %T"), so a plain field-type mismatch on any named field —
// not only package_id — also yields a classified *factschema.DecodeError and
// is dropped the same way. err is non-nil only for a structurally malformed
// payload (invalid JSON) or an unrecognized fact kind, both of which abort
// the whole list call: packageRegistryCorrelationFactKinds bounds the SQL
// read to exactly these three kinds, so an unrecognized kind here signals a
// query/decode drift bug, not a per-fact data-quality issue.
func decodePackageRegistryCorrelationRow(
	factID string,
	factKind string,
	schemaVersion string,
	payloadBytes []byte,
) (CorrelationRow, bool, error) {
	payload, err := payloadstore.UnmarshalFactPayload(payloadBytes)
	if err != nil {
		return CorrelationRow{}, false, fmt.Errorf("decode package registry correlation: %w", err)
	}
	in := packageCorrelationDecodeInput{FactID: factID, SchemaVersion: schemaVersion, Payload: payload}

	switch factKind {
	case packageOwnershipCorrelationFactKind:
		correlation, err := decodeReducerPackageOwnershipCorrelation(in)
		if err != nil {
			logPackageRegistryCorrelationDecodeDrop(err)
			return CorrelationRow{}, false, nil
		}
		return CorrelationRow{
			CorrelationID:          factID,
			RelationshipKind:       decode.DerefString(correlation.RelationshipKind),
			PackageID:              correlation.PackageID,
			VersionID:              decode.DerefString(correlation.VersionID),
			RepositoryID:           decode.DerefString(correlation.RepositoryID),
			RepositoryName:         decode.DerefString(correlation.RepositoryName),
			SourceURL:              decode.DerefString(correlation.SourceURL),
			CandidateRepositoryIDs: correlation.CandidateRepositoryIDs,
			Outcome:                decode.DerefString(correlation.Outcome),
			Reason:                 decode.DerefString(correlation.Reason),
			ProvenanceOnly:         derefBool(correlation.ProvenanceOnly),
			CanonicalWrites:        packageCorrelationDerefInt(correlation.CanonicalWrites),
			EvidenceFactIDs:        correlation.EvidenceFactIDs,
		}, true, nil

	case packageConsumptionCorrelationFactKind:
		correlation, err := decodeReducerPackageConsumptionCorrelation(in)
		if err != nil {
			logPackageRegistryCorrelationDecodeDrop(err)
			return CorrelationRow{}, false, nil
		}
		return CorrelationRow{
			CorrelationID:    factID,
			RelationshipKind: decode.DerefString(correlation.RelationshipKind),
			PackageID:        correlation.PackageID,
			Ecosystem:        decode.DerefString(correlation.Ecosystem),
			PackageName:      decode.DerefString(correlation.PackageName),
			RepositoryID:     decode.DerefString(correlation.RepositoryID),
			RepositoryName:   decode.DerefString(correlation.RepositoryName),
			RelativePath:     decode.DerefString(correlation.RelativePath),
			ManifestSection:  decode.DerefString(correlation.ManifestSection),
			DependencyRange:  decode.DerefString(correlation.DependencyRange),
			Outcome:          decode.DerefString(correlation.Outcome),
			Reason:           decode.DerefString(correlation.Reason),
			ProvenanceOnly:   derefBool(correlation.ProvenanceOnly),
			CanonicalWrites:  packageCorrelationDerefInt(correlation.CanonicalWrites),
			EvidenceFactIDs:  correlation.EvidenceFactIDs,
		}, true, nil

	case packagePublicationCorrelationFactKind:
		correlation, err := decodeReducerPackagePublicationCorrelation(in)
		if err != nil {
			logPackageRegistryCorrelationDecodeDrop(err)
			return CorrelationRow{}, false, nil
		}
		return CorrelationRow{
			CorrelationID:          factID,
			RelationshipKind:       decode.DerefString(correlation.RelationshipKind),
			PackageID:              correlation.PackageID,
			VersionID:              decode.DerefString(correlation.VersionID),
			Version:                decode.DerefString(correlation.Version),
			PublishedAt:            decode.DerefString(correlation.PublishedAt),
			RepositoryID:           decode.DerefString(correlation.RepositoryID),
			RepositoryName:         decode.DerefString(correlation.RepositoryName),
			SourceURL:              decode.DerefString(correlation.SourceURL),
			CandidateRepositoryIDs: correlation.CandidateRepositoryIDs,
			Outcome:                decode.DerefString(correlation.Outcome),
			Reason:                 decode.DerefString(correlation.Reason),
			ProvenanceOnly:         derefBool(correlation.ProvenanceOnly),
			CanonicalWrites:        packageCorrelationDerefInt(correlation.CanonicalWrites),
			EvidenceFactIDs:        correlation.EvidenceFactIDs,
		}, true, nil

	default:
		return CorrelationRow{}, false, fmt.Errorf("decode package registry correlation: unrecognized fact kind %q", factKind)
	}
}

// logPackageRegistryCorrelationDecodeDrop logs one dropped package
// correlation fact at debug level, naming the fact id, fact kind, and missing
// field so an operator can locate the malformed row in fact_records. Mirrors
// internal/query/decode/workitem/drop.go's LogEvidenceDecodeDrop.
func logPackageRegistryCorrelationDecodeDrop(err error) {
	var decodeErr *decode.Error
	if !errors.As(err, &decodeErr) {
		slog.Debug("package registry correlation fact dropped from list: decode error", slog.String("error", err.Error()))
		return
	}
	attrs := []any{
		slog.String("fact_id", decodeErr.FactID),
		slog.String("fact_kind", decodeErr.FactKind),
		slog.String("classification", decodeErr.Classification),
	}
	if decodeErr.Field != "" {
		attrs = append(attrs, slog.String("missing_field", decodeErr.Field))
	}
	slog.Debug("package registry correlation fact dropped from list", attrs...)
}

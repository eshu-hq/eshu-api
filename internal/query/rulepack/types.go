// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack

import (
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

const (
	// ListCapability identifies the rule-pack list capability.
	ListCapability = "rule_pack.list"
	// DetailCapability identifies the single rule-pack detail capability.
	DetailCapability = "rule_pack.detail"
	// DiffCapability identifies the read-only shadow-plan diff capability.
	DiffCapability = "rule_pack.diff"

	// DefaultLimit is the default page size for GET /api/v0/rule-packs.
	DefaultLimit = 100
	// MaxLimit is the maximum page size for GET /api/v0/rule-packs.
	MaxLimit = 500
	// MaxNameBytes bounds the {name} path parameter on detail reads.
	MaxNameBytes = 256
	// MaxFilterBytes bounds query filter strings on list reads.
	MaxFilterBytes = 256

	// DefaultDiffMaxFacts is the default fact-row cap for POST /api/v0/rule-packs/diff.
	DefaultDiffMaxFacts = 10000
	// HardDiffMaxFacts is the maximum fact-row cap accepted on POST /api/v0/rule-packs/diff.
	HardDiffMaxFacts = 50000
	// DiffMaxOutputItems caps each diff bucket (added/removed/changed intents and decisions).
	DiffMaxOutputItems = 500
	// DiffMaxPackYAMLBytes caps each YAML payload submitted to POST /api/v0/rule-packs/diff.
	DiffMaxPackYAMLBytes = 256 * 1024
	// DetailMaxListItems caps detail collection arrays (inputs, rules).
	DetailMaxListItems = 500

	listTruthReason   = "resolved from Postgres rule_pack_registry"
	detailTruthReason = "resolved from Postgres rule_pack_registry and admission_decisions"
	diffTruthReason   = "evaluated deterministically over a read-only repeatable-read Postgres fact snapshot"
)

// Support returns the per-profile capability support contract for rule-pack
// endpoints: backed by authoritative Postgres storage (production / full-stack).
func Support() querycontract.CapabilitySupport {
	localAuthoritativeMax := querycontract.TruthLevelExact
	localFullStackMax := querycontract.TruthLevelExact
	productionMax := querycontract.TruthLevelExact
	return querycontract.CapabilitySupport{
		LocalAuthoritativeMax: &localAuthoritativeMax,
		LocalFullStackMax:     &localFullStackMax,
		ProductionMax:         &productionMax,
		RequiredProfile:       querycontract.ProfileLocalAuthoritative,
	}
}

// ListFilter carries the validated query filters and pagination bounds for
// GET /api/v0/rule-packs.
type ListFilter struct {
	Source string
	Domain string
	Status string
	Limit  int
	Offset int
}

// RegistryRow is one row read from public.rule_pack_registry.
type RegistryRow struct {
	Name             string
	Domain           string
	Source           string
	Version          string
	PackDigest       string
	EvidenceSource   string
	WorkerLane       string
	ProvenancePrefix string
	GrantedOutputs   []byte
	PackMetadata     []byte
	Status           string
	RegisteredAt     *time.Time
	UpdatedAt        *time.Time
	RetiredAt        *time.Time
}

// PackInputMetadata describes one declared fact input from pack_metadata.
type PackInputMetadata struct {
	Name          string `json:"name"`
	FactKind      string `json:"fact_kind"`
	SchemaVersion string `json:"schema_version,omitempty"`
	Scope         string `json:"scope,omitempty"`
}

// PackRuleMetadata describes one declared rule step from pack_metadata.
type PackRuleMetadata struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// PackMetadata is the JSON shape persisted in rule_pack_registry.pack_metadata.
type PackMetadata struct {
	Description    string              `json:"description,omitempty"`
	ReadinessPhase string              `json:"readiness_phase,omitempty"`
	Inputs         []PackInputMetadata `json:"inputs"`
	Rules          []PackRuleMetadata  `json:"rules"`
}

// RulePackSummary is the wire summary emitted per pack in GET /api/v0/rule-packs
// and embedded in detail/diff responses.
type RulePackSummary struct {
	Name             string  `json:"name"`
	Domain           string  `json:"domain"`
	Source           string  `json:"source"`
	Version          string  `json:"version"`
	PackDigest       string  `json:"pack_digest"`
	EvidenceSource   string  `json:"evidence_source"`
	WorkerLane       string  `json:"worker_lane"`
	ProvenancePrefix string  `json:"provenance_prefix"`
	GrantedOutputs   any     `json:"granted_outputs"`
	Status           string  `json:"status"`
	Description      string  `json:"description,omitempty"`
	RegisteredAt     *string `json:"registered_at,omitempty"`
	UpdatedAt        *string `json:"updated_at"`
	RetiredAt        *string `json:"retired_at,omitempty"`
}

// RulePackListResponse is the bounded, paginated response for GET /api/v0/rule-packs.
type RulePackListResponse struct {
	RulePacks  []RulePackSummary   `json:"rule_packs"`
	Count      int                 `json:"count"`
	TotalCount int                 `json:"total_count"`
	Limit      int                 `json:"limit"`
	Offset     int                 `json:"offset"`
	Truncated  bool                `json:"truncated"`
	NextOffset *int                `json:"next_offset"`
	Pagination pagination.Metadata `json:"pagination"`
}

// RulePackDetailResponse is the response for GET /api/v0/rule-packs/{name}.
type RulePackDetailResponse struct {
	Name             string         `json:"name"`
	Domain           string         `json:"domain"`
	Source           string         `json:"source"`
	Version          string         `json:"version"`
	PackDigest       string         `json:"pack_digest"`
	EvidenceSource   string         `json:"evidence_source"`
	WorkerLane       string         `json:"worker_lane"`
	ProvenancePrefix string         `json:"provenance_prefix"`
	GrantedOutputs   any            `json:"granted_outputs"`
	Status           string         `json:"status"`
	Description      string         `json:"description,omitempty"`
	CreatedAt        *string        `json:"created_at"`
	RegisteredAt     *string        `json:"registered_at,omitempty"`
	UpdatedAt        *string        `json:"updated_at"`
	RetiredAt        *string        `json:"retired_at,omitempty"`
	ReadinessPhase   string         `json:"readiness_phase"`
	RuleCount        int            `json:"rule_count"`
	Grants           any            `json:"grants"`
	Inputs           []any          `json:"inputs"`
	Rules            []any          `json:"rules"`
	DecisionCounts   map[string]int `json:"decision_counts"`
}

// DiffRequest is the POST payload accepted by POST /api/v0/rule-packs/diff.
// Field names match eshu-cli's RemoteDiffRequest verbatim.
type DiffRequest struct {
	PackYAML     string `json:"pack_yaml"`
	PackName     string `json:"pack_name,omitempty"`
	PackDigest   string `json:"pack_digest,omitempty"`
	BaselineYAML string `json:"baseline_yaml,omitempty"`
	ScopeID      string `json:"scope_id,omitempty"`
	MaxFacts     int    `json:"max_facts,omitempty"`
}

// DiffPackSummary summarizes one evaluated rule pack in a diff report.
type DiffPackSummary struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Digest    string `json:"digest"`
	Decisions int    `json:"decisions"`
	Intents   int    `json:"intents"`
}

// DiffSummary holds deterministic added/removed/changed/unchanged counts.
type DiffSummary struct {
	AddedIntents       int `json:"added_intents"`
	RemovedIntents     int `json:"removed_intents"`
	ChangedIntents     int `json:"changed_intents"`
	UnchangedIntents   int `json:"unchanged_intents"`
	AddedDecisions     int `json:"added_decisions"`
	RemovedDecisions   int `json:"removed_decisions"`
	ChangedDecisions   int `json:"changed_decisions"`
	UnchangedDecisions int `json:"unchanged_decisions"`
}

// DiffIntentEntry is the deterministic wire projection of one evaluator.Intent.
type DiffIntentEntry struct {
	Key            string              `json:"key"`
	Kind           string              `json:"kind"`
	ID             string              `json:"id,omitempty"`
	Label          string              `json:"label,omitempty"`
	From           string              `json:"from,omitempty"`
	FromKeys       map[string]string   `json:"from_keys,omitempty"`
	To             string              `json:"to,omitempty"`
	ToKeys         map[string]string   `json:"to_keys,omitempty"`
	Properties     map[string]string   `json:"properties,omitempty"`
	ListProperties map[string][]string `json:"list_properties,omitempty"`
	State          string              `json:"state,omitempty"`
	TruthLevel     string              `json:"truth_level,omitempty"`
	RetractionKey  string              `json:"retraction_key,omitempty"`
	MatchedRules   []string            `json:"matched_rules,omitempty"`
}

// DiffIntentChange records a before/after pair for one modified intent key.
type DiffIntentChange struct {
	Key    string          `json:"key"`
	Before DiffIntentEntry `json:"before"`
	After  DiffIntentEntry `json:"after"`
}

// DiffIntentSet groups bounded added, removed, and changed intents.
type DiffIntentSet struct {
	Added     []DiffIntentEntry  `json:"added"`
	Removed   []DiffIntentEntry  `json:"removed"`
	Changed   []DiffIntentChange `json:"changed"`
	Truncated bool               `json:"truncated"`
}

// DiffDecisionEntry is the deterministic wire projection of one evaluator.Decision.
type DiffDecisionEntry struct {
	ID            string            `json:"id"`
	Rule          string            `json:"rule"`
	State         string            `json:"state"`
	Reason        string            `json:"reason,omitempty"`
	Confidence    float64           `json:"confidence"`
	Key           string            `json:"key,omitempty"`
	LeftFactID    string            `json:"left_fact_id,omitempty"`
	RightFactID   string            `json:"right_fact_id,omitempty"`
	TruthLevel    string            `json:"truth_level,omitempty"`
	TruthClamped  bool              `json:"truth_clamped,omitempty"`
	RetractionKey string            `json:"retraction_key,omitempty"`
	MatchedRules  []string          `json:"matched_rules,omitempty"`
	CompetingWith []string          `json:"competing_with,omitempty"`
	Explanation   map[string]string `json:"explanation,omitempty"`
}

// DiffDecisionChange records a before/after pair for one modified decision ID.
type DiffDecisionChange struct {
	ID     string            `json:"id"`
	Before DiffDecisionEntry `json:"before"`
	After  DiffDecisionEntry `json:"after"`
}

// DiffDecisionSet groups bounded added, removed, and changed decisions.
type DiffDecisionSet struct {
	Added     []DiffDecisionEntry  `json:"added"`
	Removed   []DiffDecisionEntry  `json:"removed"`
	Changed   []DiffDecisionChange `json:"changed"`
	Truncated bool                 `json:"truncated"`
}

// DiffResponse is the read-only shadow-plan diff response for
// POST /api/v0/rule-packs/diff.
type DiffResponse struct {
	Mode               string           `json:"mode"`
	ReadOnly           bool             `json:"read_only"`
	Facts              int              `json:"facts"`
	FactsTruncated     bool             `json:"facts_truncated"`
	FactLimit          int              `json:"fact_limit"`
	ScopeID            string           `json:"scope_id,omitempty"`
	Candidate          DiffPackSummary  `json:"candidate"`
	Baseline           *DiffPackSummary `json:"baseline,omitempty"`
	BaselineSource     string           `json:"baseline_source"`
	ActiveRegistryPack *RulePackSummary `json:"active_registry_pack,omitempty"`
	Summary            DiffSummary      `json:"summary"`
	Intents            DiffIntentSet    `json:"intents"`
	Decisions          DiffDecisionSet  `json:"decisions"`
}

// FactSnapshotRequest bounds the read-only fact read for POST /api/v0/rule-packs/diff.
type FactSnapshotRequest struct {
	FactKinds []string
	ScopeID   string
	Access    querycontract.RepositoryAccessFilter
	MaxFacts  int
}

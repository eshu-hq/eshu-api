// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package openapi

import (
	"net/http"
	"strings"
	"sync"

	"github.com/eshu-hq/eshu-api/openapi/paths/auth"
	"github.com/eshu-hq/eshu-api/openapi/paths/catalog"
	"github.com/eshu-hq/eshu-api/openapi/paths/cicd"
	"github.com/eshu-hq/eshu-api/openapi/paths/cli"
	"github.com/eshu-hq/eshu-api/openapi/paths/cloud"
	"github.com/eshu-hq/eshu-api/openapi/paths/code"
	dead "github.com/eshu-hq/eshu-api/openapi/paths/code/dead"
	deployconfig "github.com/eshu-hq/eshu-api/openapi/paths/deploy/config"
	"github.com/eshu-hq/eshu-api/openapi/paths/evidence"
	"github.com/eshu-hq/eshu-api/openapi/paths/freshness"
	"github.com/eshu-hq/eshu-api/openapi/paths/iac"
	"github.com/eshu-hq/eshu-api/openapi/paths/impact"
	"github.com/eshu-hq/eshu-api/openapi/paths/infrastructure"
	"github.com/eshu-hq/eshu-api/openapi/paths/repository"
	"github.com/eshu-hq/eshu-api/openapi/paths/search"
	"github.com/eshu-hq/eshu-api/openapi/paths/security"
	"github.com/eshu-hq/eshu-api/openapi/paths/service"
	"github.com/eshu-hq/eshu-api/openapi/paths/status"
	supplychain "github.com/eshu-hq/eshu-api/openapi/paths/supply/chain"
)

// SpecVersion names the native-spec contract: v0 serves exactly the
// families whose OpenAPI fragments have landed in this repository
// (sign-in-policy first, retirement second, terminal-failure third,
// admin-identity mutations fourth, admin-identity reads fifth,
// provider-config mutations sixth, admin-recovery seventh, suppression
// eighth, then the D2 Leaf B Native-now wave: capabilities, CLI
// support, ask, service intelligence, auth providers,
// provider-config reads, and the served-spec self entry, then the D3
// admin/identity/recovery reads wave: the admin query POSTs and the
// invitations list GET that shares its key with the relay-only create
// POST, then the D3 Gap 02 trio: the delta-union completeness,
// reindex progress, and shared-projection tuning-report GETs, then
// the D4 Native-next wave: CICD, Documentation, Infra,
// PackageRegistry, Repositories, Evidence, InvestigationWorkflows, and
// Playbooks, then the D6 Status + SupplyChain reads wave: the
// snapshot-pure Status GETs and the 17 SupplyChain read GETs plus the
// phase-2 extra-port Status legs (the remaining extra-port Status
// aspects, the impact packet, and the suppressions mutation stay
// relay) plus the gap-04 Compare POST termination (mounted native;
// its fragment ports in the follow-up, so its key stays disclosed
// out of the served document), then the D7 admin-four tier-C clone
// lane: the
// backfill, dead-letter, reindex, and skip POSTs (dispatch only, not
// termination), then the D8 session-resolver tier-C clone lane: the
// browser-session lifecycle, session-list, profile, local-identity,
// API-token, and TOTP routes (dispatch only, not termination), then
// the D9 OIDC-login tier-C clone lane: the OIDC login start and
// callback GETs (dispatch only, not termination), then the D9
// GitHub-login tier-C clone lane: the GitHub login start and callback
// GETs (dispatch only, not termination), then the retire-unclaimed
// writer lane: the never-claimed workflow retirement POST.
// It advances as family lanes port their fragments; the served family
// set is pinned by the Spec tests. The full-surface lane closes the
// set: every CUTOVER route resolves in the served document.
const SpecVersion = "v0"

// specPrefix opens the served document: the protocol version, the
// destination identity, the served prefix mounts, and the tags the landed
// fragments use. Family path entries concatenate after the open "paths"
// object; the shared components block closes it (see Spec).
const specPrefix = `{
  "openapi": "3.0.3",
  "info": {
    "title": "Eshu API",
    "description": "Native-dispatch satellite surface. This document serves exactly the families whose OpenAPI fragments have landed in this repository (sign-in-policy, retirement, terminal-failure, admin-identity mutations, admin-identity reads, provider-config mutations, admin-recovery, suppression, plus the D2 Leaf B Native-now wave: capabilities, CLI support, ask, service intelligence, auth providers, provider-config reads, and the served-spec self entry, plus the D3 admin/identity/recovery reads wave: the admin query POSTs and the invitations list GET, plus the D3 Gap 02 trio: the delta-union completeness, reindex progress, and shared-projection tuning-report GETs, plus the D4 Native-next wave: CICD, Documentation, Infra, PackageRegistry, Repositories, Evidence, InvestigationWorkflows, and Playbooks, plus the D6 Status + SupplyChain reads wave: the snapshot-pure Status GETs and the 17 SupplyChain read GETs plus the phase-2 extra-port Status legs, plus the D7 admin-four tier-C clone lane: the backfill, dead-letter, reindex, and skip POSTs (dispatch only, not termination), plus the D8 session-resolver tier-C clone lane: the browser-session lifecycle, session-list, profile, local-identity, API-token, and TOTP routes (dispatch only, not termination), plus the D9 OIDC-login tier-C clone lane: the OIDC login start and callback GETs (dispatch only, not termination), plus the D9 GitHub-login tier-C clone lane: the GitHub login start and callback GETs (dispatch only, not termination), plus the retire-unclaimed writer lane: the never-claimed workflow retirement POST); the document now covers the full CUTOVER route surface.",
    "version": "` + SpecVersion + `",
    "contact": {
      "name": "Eshu"
    }
  },
  "servers": [
    {
      "url": "/api/v0",
      "description": "API v0 prefix"
    },
    {
      "url": "/api/v1",
      "description": "API v1 prefix"
    }
  ],
  "tags": [
    {"name": "auth", "description": "Browser session and CSRF-safe dashboard authentication routes"},
    {"name": "admin", "description": "Operator administration routes"}
  ],
  "paths": {
`

// rawFamilyPaths renders the landed path fragments before closing the open
// "paths" object. Every fragment file ends its last entry with a
// separator comma for the next fragment in concatenation order (the core
// convention), so only the final fragment in landing order has its
// trailing comma trimmed before the close. A fragment that stops ending
// in a comma breaks the served JSON and the Spec tests fail closed.
// The D2 Leaf B wave appends the Native-now fragments after the
// suppression lane in wave-table order (capabilities, CLI support, ask,
// service intelligence, auth providers, provider-config reads, then the
// served-spec self entry last); the D4 Native-next wave appends after
// the provider-config reads in ruling family order (CICD,
// Documentation, Infra, PackageRegistry, Repositories, Evidence,
// InvestigationWorkflows, Playbooks); the D6 Status + SupplyChain
// reads wave appends after the D4 entries in wave-table order (Status
// reads, then the phase-2 extra-port Status legs, then SupplyChain
// reads, with the Wave-1 Freshness drilldown reads (ChangedSince,
// Generations, ServiceChangedSince) appended right after the freshness
// causality entry inside that block; the D7 admin-four tier-C clone lane
// appends after the D6 entries (AdminD7); the D8 session-resolver tier-C
// clone lane appends after the D7 entries (BrowserSessions, SessionList,
// AuthProfile, AdminInvitations-carrying-the-invitations-POST,
// LocalIdentity, Tokens, TOTP); the D9 OIDC-login tier-C clone lane
// appends after the D8 entries (OIDCLogin); the D9 GitHub-login tier-C
// clone lane appends after the OIDC entry (GitHubLogin); the D9
// SAML-login tier-C clone lane appends after the GitHub entry
// (SAMLLogin); the retire-unclaimed writer lane appends after the
// SAML entry (WorkflowRetireUnclaimed); the full-surface lane appends
// after the retire-unclaimed entry (Setup, ComponentExtensions,
// SurfaceInventory, the CloudInventory reads, Code, DeadCode, the
// Investigation packets, WorkItem, IaC, Impact, the remaining Infra
// reads, Dependencies, RepositoryStory, Entities, Semantic,
// ServiceCatalog, the remaining Status reads, and the remaining
// SupplyChain reads), and the served-spec self entry keeps the trim
// last.
func rawFamilyPaths() string {
	return strings.TrimSpace(auth.SignInPolicy) + "\n" +
		strings.TrimSpace(status.RepositoryRetirement) + "\n" +
		strings.TrimSpace(status.ScopeRetirement) + "\n" +
		strings.TrimSpace(status.CollectorTerminalFailureAcknowledgement) + "\n" +
		strings.TrimSpace(auth.AdminMutations) + "\n" +
		strings.TrimSpace(auth.AdminReads) + "\n" +
		strings.TrimSpace(auth.AdminInvitations) + "\n" +
		strings.TrimSpace(auth.AdminProviderConfigMutations) + "\n" +
		strings.TrimSpace(status.AdminRecovery) + "\n" +
		strings.TrimSpace(status.AdminRecoveryQueries) + "\n" +
		strings.TrimSpace(status.AdminReads) + "\n" +
		strings.TrimSpace(status.DeltaUnionCompleteness) + "\n" +
		strings.TrimSpace(status.ReindexProgress) + "\n" +
		strings.TrimSpace(status.AdminTuningReport) + "\n" +
		strings.TrimSpace(supplychain.SuppressionMutation) + "\n" +
		strings.TrimSpace(catalog.Capabilities) + "\n" +
		strings.TrimSpace(cli.Score) + "\n" +
		strings.TrimSpace(cli.Render) + "\n" +
		strings.TrimSpace(cli.Capture) + "\n" +
		strings.TrimSpace(cli.Validate) + "\n" +
		strings.TrimSpace(cli.Compose) + "\n" +
		strings.TrimSpace(search.Ask) + "\n" +
		strings.TrimSpace(search.ContentPointReads) + "\n" +
		strings.TrimSpace(search.ContentSearch) + "\n" +
		strings.TrimSpace(service.IntelligenceReport) + "\n" +
		strings.TrimSpace(auth.AuthProviders) + "\n" +
		strings.TrimSpace(auth.AdminProviderConfigReads) + "\n" +
		strings.TrimSpace(cicd.Routes) + "\n" +
		strings.TrimSpace(cicd.RunCorrelationAggregate) + "\n" +
		strings.TrimSpace(cicd.RunsAndDeployments) + "\n" +
		strings.TrimSpace(evidence.Documentation) + "\n" +
		strings.TrimSpace(evidence.DocumentationFindingAggregate) + "\n" +
		strings.TrimSpace(cloud.Routes) + "\n" +
		strings.TrimSpace(cloud.DNSRecords) + "\n" +
		strings.TrimSpace(infrastructure.Routes) + "\n" +
		strings.TrimSpace(infrastructure.Relationships) + "\n" +
		strings.TrimSpace(infrastructure.ResourceAggregate) + "\n" +
		strings.TrimSpace(repository.PackageRegistry) + "\n" +
		strings.TrimSpace(repository.PackageRegistryAggregate) + "\n" +
		strings.TrimSpace(repository.Branches) + "\n" +
		strings.TrimSpace(repository.StatsAndCoverage) + "\n" +
		strings.TrimSpace(repository.Freshness) + "\n" +
		strings.TrimSpace(repository.RepositoryRoutes) + "\n" +
		strings.TrimSpace(repository.Context) + "\n" +
		strings.TrimSpace(evidence.EvidenceRoutes) + "\n" +
		strings.TrimSpace(evidence.Bundle) + "\n" +
		strings.TrimSpace(evidence.DeployableUnitPacket) + "\n" +
		strings.TrimSpace(evidence.InvestigationWorkflows) + "\n" +
		strings.TrimSpace(catalog.Playbooks) + "\n" +
		strings.TrimSpace(status.StatusReads) + "\n" +
		strings.TrimSpace(status.StatusExtraReads) + "\n" +
		strings.TrimSpace(status.StatusIndexLegacy) + "\n" +
		strings.TrimSpace(status.Operations) + "\n" +
		strings.TrimSpace(status.CollectorReadiness) + "\n" +
		strings.TrimSpace(freshness.Causality) + "\n" +
		strings.TrimSpace(freshness.ChangedSince) + "\n" +
		strings.TrimSpace(freshness.Generations) + "\n" +
		strings.TrimSpace(freshness.ServiceChangedSince) + "\n" +
		strings.TrimSpace(status.OperatorControlPlane) + "\n" +
		strings.TrimSpace(status.Semantic) + "\n" +
		strings.TrimSpace(supplychain.AdvisoryCatalog) + "\n" +
		strings.TrimSpace(supplychain.AdvisoryEvidence) + "\n" +
		strings.TrimSpace(supplychain.ContainerImages) + "\n" +
		strings.TrimSpace(supplychain.ContainerImageIdentityAggregate) + "\n" +
		strings.TrimSpace(supplychain.ImpactFindings) + "\n" +
		strings.TrimSpace(supplychain.ImpactExplain) + "\n" +
		strings.TrimSpace(supplychain.ImpactAggregate) + "\n" +
		strings.TrimSpace(supplychain.SBOMAttestations) + "\n" +
		strings.TrimSpace(supplychain.SBOMAttestationAttachmentAggregate) + "\n" +
		strings.TrimSpace(supplychain.ReadModelRoutes) + "\n" +
		strings.TrimSpace(supplychain.SecurityAlerts) + "\n" +
		strings.TrimSpace(supplychain.SecurityAlertAggregate) + "\n" +
		strings.TrimSpace(supplychain.VulnerabilityScannerContract) + "\n" +
		strings.TrimSpace(status.AdminD7) + "\n" +
		strings.TrimSpace(auth.BrowserSessions) + "\n" +
		strings.TrimSpace(auth.SessionList) + "\n" +
		strings.TrimSpace(auth.AuthProfile) + "\n" +
		strings.TrimSpace(auth.LocalIdentity) + "\n" +
		strings.TrimSpace(auth.Tokens) + "\n" +
		strings.TrimSpace(auth.TOTP) + "\n" +
		strings.TrimSpace(auth.OIDCLogin) + "\n" +
		strings.TrimSpace(auth.GitHubLogin) + "\n" +
		strings.TrimSpace(auth.SAMLLogin) + "\n" +
		strings.TrimSpace(status.WorkflowRetireUnclaimed) + "\n" +
		strings.TrimSpace(status.NVDBaselineTrip) + "\n" +
		strings.TrimSpace(auth.Setup) + "\n" +
		strings.TrimSpace(catalog.ComponentExtensions) + "\n" +
		strings.TrimSpace(catalog.RulePacks) + "\n" +
		strings.TrimSpace(catalog.SurfaceInventory) + "\n" +
		strings.TrimSpace(cloud.Inventory) + "\n" +
		strings.TrimSpace(cloud.SSMHostInventory) + "\n" +
		strings.TrimSpace(cloud.RuntimeDrift) + "\n" +
		strings.TrimSpace(cloud.AWSRuntimeDrift) + "\n" +
		strings.TrimSpace(code.Routes) + "\n" +
		strings.TrimSpace(code.Compare) + "\n" +
		strings.TrimSpace(code.Complexity) + "\n" +
		strings.TrimSpace(code.Graph) + "\n" +
		strings.TrimSpace(code.Quality) + "\n" +
		strings.TrimSpace(code.Divergence) + "\n" +
		strings.TrimSpace(code.Security) + "\n" +
		strings.TrimSpace(dead.Scan) + "\n" +
		strings.TrimSpace(dead.Investigation) + "\n" +
		strings.TrimSpace(dead.CrossRepo) + "\n" +
		strings.TrimSpace(code.Symbols) + "\n" +
		strings.TrimSpace(code.Flow) + "\n" +
		strings.TrimSpace(code.Owners) + "\n" +
		strings.TrimSpace(code.OwnershipResolve) + "\n" +
		strings.TrimSpace(code.RouteToCaller) + "\n" +
		strings.TrimSpace(code.CodeGraph) + "\n" +
		strings.TrimSpace(evidence.IncidentContext) + "\n" +
		strings.TrimSpace(evidence.IncidentFleet) + "\n" +
		strings.TrimSpace(evidence.InvestigationPackets) + "\n" +
		strings.TrimSpace(evidence.WorkItem) + "\n" +
		strings.TrimSpace(evidence.VisualizationPackets) + "\n" +
		strings.TrimSpace(iac.Routes) + "\n" +
		strings.TrimSpace(iac.Resources) + "\n" +
		strings.TrimSpace(iac.TerraformConfigStateDrift) + "\n" +
		strings.TrimSpace(iac.TerraformCatalog) + "\n" +
		strings.TrimSpace(iac.ReplatformingSelectors) + "\n" +
		strings.TrimSpace(iac.ReplatformingRollups) + "\n" +
		strings.TrimSpace(iac.Replatforming) + "\n" +
		strings.TrimSpace(iac.ReplatformingOwnership) + "\n" +
		strings.TrimSpace(iac.ReplatformingPosture) + "\n" +
		strings.TrimSpace(impact.Routes) + "\n" +
		strings.TrimSpace(impact.Contract) + "\n" +
		strings.TrimSpace(impact.Rest) + "\n" +
		strings.TrimSpace(impact.Exposure) + "\n" +
		strings.TrimSpace(impact.HostBlastRadius) + "\n" +
		strings.TrimSpace(infrastructure.Kubernetes) + "\n" +
		strings.TrimSpace(infrastructure.KubernetesLive) + "\n" +
		strings.TrimSpace(infrastructure.ObservabilityCoverage) + "\n" +
		strings.TrimSpace(infrastructure.ObservabilityAssets) + "\n" +
		strings.TrimSpace(infrastructure.SecretsIAM) + "\n" +
		strings.TrimSpace(repository.Dependencies) + "\n" +
		strings.TrimSpace(repository.ManifestDependencies) + "\n" +
		strings.TrimSpace(repository.RepositoryStory) + "\n" +
		strings.TrimSpace(repository.DeployedInfrastructure) + "\n" +
		strings.TrimSpace(repository.WorkingContext) + "\n" +
		strings.TrimSpace(repository.RuntimeDeclarations) + "\n" +
		strings.TrimSpace(deployconfig.Routes) + "\n" +
		strings.TrimSpace(search.Entities) + "\n" +
		strings.TrimSpace(search.ServiceStory) + "\n" +
		strings.TrimSpace(search.GraphEntities) + "\n" +
		strings.TrimSpace(search.SemanticEvidence) + "\n" +
		strings.TrimSpace(search.Semantic) + "\n" +
		strings.TrimSpace(security.Routes) + "\n" +
		strings.TrimSpace(security.SGRulesRoutes) + "\n" +
		strings.TrimSpace(security.Wave3Routes) + "\n" +
		strings.TrimSpace(security.Wave2PostureRoutes) + "\n" +
		strings.TrimSpace(security.Wave2TriageRoutes) + "\n" +
		strings.TrimSpace(service.Catalog) + "\n" +
		strings.TrimSpace(status.AnswerNarration) + "\n" +
		strings.TrimSpace(status.CollectorExtractionReadiness) + "\n" +
		strings.TrimSpace(status.Compare) + "\n" +
		strings.TrimSpace(status.FactSchemaVersion) + "\n" +
		strings.TrimSpace(status.Governance) + "\n" +
		strings.TrimSpace(status.HostedReadiness) + "\n" +
		strings.TrimSpace(status.Metrics) + "\n" +
		strings.TrimSpace(supplychain.Images) + "\n" +
		strings.TrimSpace(supplychain.TagHistory) + "\n" +
		strings.TrimSuffix(strings.TrimSpace(status.OpenAPISpec), ",") + "\n"
}

var (
	assembledFamilyPathsOnce sync.Once
	assembledFamilyPaths     string
)

// familyPaths returns the assembled OpenAPI paths entries with the shared
// 405 MethodNotAllowed response reference attached to every operation.
func familyPaths() string {
	assembledFamilyPathsOnce.Do(func() {
		out, err := attachMethodNotAllowedResponses(rawFamilyPaths())
		if err != nil {
			panic("openapi: assemble family paths: " + err.Error())
		}
		assembledFamilyPaths = out
	})
	return assembledFamilyPaths
}

// Spec returns the dest-assembled OpenAPI 3.0 document for the landed
// families: the spec prefix, every ported family path fragment in landing
// order, then the minimal shared components block. The concatenation
// order is the compatibility surface the destination owns.
func Spec() string {
	return specPrefix +
		familyPaths() +
		"  },\n" +
		components +
		"\n"
}

// ServeSpec writes the assembled specification as JSON. Headers match the
// core mount at the provenance pin (go/internal/query/openapi/spec.go):
// JSON with charset, open CORS.
func ServeSpec(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(Spec()))
}

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

// Relationship evidence kinds classifying DEPLOYS_FROM directionality in the
// edge materialization gate (Seam 1: inlined as string constants so query/impact
// never pulls the HCL/Ansible/Packer relationship extractors).
const (
	evidenceKindArgoCDAppSource                    = "ARGOCD_APPLICATION_SOURCE"
	evidenceKindArgoCDApplicationSetTemplateSource = "ARGOCD_APPLICATIONSET_TEMPLATE_SOURCE"
	evidenceKindArgoCDApplicationSetDeploySource   = "ARGOCD_APPLICATIONSET_DEPLOY_SOURCE"
	evidenceKindCrossplanePackageInstall           = "CROSSPLANE_PACKAGE_INSTALL"
	evidenceKindDockerComposeBuildContext          = "DOCKER_COMPOSE_BUILD_CONTEXT"
	evidenceKindDockerComposeImage                 = "DOCKER_COMPOSE_IMAGE"
	evidenceKindDockerfileSourceLabel              = "DOCKERFILE_SOURCE_LABEL"
	evidenceKindFluxGitRepositorySource            = "FLUX_GIT_REPOSITORY_SOURCE"
	evidenceKindGitHubActionsLocalReusableWorkflow = "GITHUB_ACTIONS_LOCAL_REUSABLE_WORKFLOW"
	evidenceKindGitHubActionsReusableWorkflow      = "GITHUB_ACTIONS_REUSABLE_WORKFLOW"
	evidenceKindHelmChart                          = "HELM_CHART_REFERENCE"
	evidenceKindHelmValues                         = "HELM_VALUES_REFERENCE"
	evidenceKindKustomizeHelmChart                 = "KUSTOMIZE_HELM_CHART_REFERENCE"
	evidenceKindKustomizeImage                     = "KUSTOMIZE_IMAGE_REFERENCE"
	evidenceKindKustomizeResource                  = "KUSTOMIZE_RESOURCE_REFERENCE"
)

// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package artifacts

import (
	"strings"
	"testing"
)

func TestBuildRepositoryConfigArtifactsExtractsTerragruntServiceLevelFileAssetsFromNamedPathRelativeToInclude(t *testing.T) {
	t.Parallel()

	got := BuildConfigPaths("terragrunt-deployment", []File{
		{
			RelativePath: "accounts/example-dev/us-east-1/dev.network-us-east-1/services/terragrunt.hcl",
			Content: `include "root" {
  path = find_in_parent_folders("root.hcl")
}

locals {
  path_parts   = split("/", path_relative_to_include("root"))
  account_name = local.path_parts[1]  # example-dev
  region_name  = local.path_parts[2]  # us-east-1
  vpc_name     = local.path_parts[3]  # dev.network-us-east-1

  account_vars = yamldecode(file("${get_repo_root()}/tf-modules/terragrunt-deployment/accounts/${local.account_name}/account.yaml"))
  region_vars  = yamldecode(file("${get_repo_root()}/tf-modules/terragrunt-deployment/accounts/${local.account_name}/${local.region_name}/region.yaml"))
  vpc_vars     = yamldecode(file("${get_repo_root()}/tf-modules/terragrunt-deployment/accounts/${local.account_name}/${local.region_name}/${local.vpc_name}/vpc.yaml"))
}
`,
		},
	})
	if got == nil {
		t.Fatal("BuildConfigPaths() = nil, want config_paths")
	}

	configPaths := ConfigPathRows(got)
	if len(configPaths) != 5 {
		t.Fatalf("len(config_paths) = %d, want 5", len(configPaths))
	}

	pathCounts := map[string]int{}
	for _, row := range configPaths {
		pathCounts[stringValue(row, "path")]++
	}

	wantCounts := map[string]int{
		"accounts/example-dev/account.yaml":                             1,
		"accounts/example-dev/us-east-1/region.yaml":                    1,
		"accounts/example-dev/us-east-1/dev.network-us-east-1/vpc.yaml": 1,
		"root.hcl": 2,
	}
	for wantPath, wantCount := range wantCounts {
		if gotCount := pathCounts[wantPath]; gotCount != wantCount {
			t.Fatalf("pathCounts[%q] = %d, want %d", wantPath, gotCount, wantCount)
		}
	}
}

func TestBuildRepositoryConfigArtifactsExtractsTerragruntServiceLevelFileAssetsFromUnnamedPathRelativeToInclude(t *testing.T) {
	t.Parallel()

	got := BuildConfigPaths("terragrunt-deployment", []File{
		{
			RelativePath: "accounts/example-dev/us-east-1/dev.network-us-east-1/services/terragrunt.hcl",
			Content: `include "root" {
  path = find_in_parent_folders("root.hcl")
}

locals {
  path_parts   = split("/", path_relative_to_include())
  account_name = local.path_parts[1]
  region_name  = local.path_parts[2]
  vpc_name     = local.path_parts[3]

  account_vars = yamldecode(file("${get_repo_root()}/accounts/${local.account_name}/account.yaml"))
  region_vars  = yamldecode(file("${get_repo_root()}/accounts/${local.account_name}/${local.region_name}/region.yaml"))
  vpc_vars     = yamldecode(file("${get_repo_root()}/accounts/${local.account_name}/${local.region_name}/${local.vpc_name}/vpc.yaml"))
}
`,
		},
	})
	if got == nil {
		t.Fatal("BuildConfigPaths() = nil, want config_paths")
	}

	configPaths := ConfigPathRows(got)
	if len(configPaths) != 5 {
		t.Fatalf("len(config_paths) = %d, want 5", len(configPaths))
	}

	pathCounts := map[string]int{}
	for _, row := range configPaths {
		pathCounts[stringValue(row, "path")]++
	}

	wantCounts := map[string]int{
		"accounts/example-dev/account.yaml":                             1,
		"accounts/example-dev/us-east-1/region.yaml":                    1,
		"accounts/example-dev/us-east-1/dev.network-us-east-1/vpc.yaml": 1,
		"root.hcl": 2,
	}
	for wantPath, wantCount := range wantCounts {
		if gotCount := pathCounts[wantPath]; gotCount != wantCount {
			t.Fatalf("pathCounts[%q] = %d, want %d", wantPath, gotCount, wantCount)
		}
	}
}

func TestBuildRepositoryConfigArtifactsDoesNotPromoteTerragruntRemoteStateKeyAsConfigAsset(t *testing.T) {
	t.Parallel()

	got := BuildConfigPaths("terragrunt-deployment", []File{
		{
			RelativePath: "accounts/example-dev/us-east-1/dev.network-us-east-1/services/terragrunt.hcl",
			Content: `include "root" {
  path = find_in_parent_folders("root.hcl")
}

locals {
  path_parts   = split("/", path_relative_to_include("root"))
  account_name = local.path_parts[1]
  region_name  = local.path_parts[2]
  vpc_name     = local.path_parts[3]
}

remote_state {
  backend = "s3"
  config = {
    key = "${local.vpc_name}/services/${path_relative_to_include("root")}/terraform.tfstate"
  }
}
`,
		},
	})
	if got == nil {
		t.Fatal("BuildConfigPaths() = nil, want config_paths")
	}

	for _, row := range ConfigPathRows(got) {
		if strings.Contains(stringValue(row, "path"), "terraform.tfstate") {
			t.Fatalf("config_paths contains remote state key row = %#v, want omitted", row)
		}
	}
}

// assertNoConfigArtifactEvidenceKind guards reporting regressions where generic
// YAML config files are surfaced as stronger deployment evidence than they are.
func assertNoConfigArtifactEvidenceKind(t *testing.T, got map[string]any, evidenceKind string) {
	t.Helper()

	if got == nil {
		return
	}
	for _, row := range ConfigPathRows(got) {
		if row["evidence_kind"] == evidenceKind {
			t.Fatalf("unexpected config_paths row with evidence_kind %q: %#v", evidenceKind, row)
		}
	}
}

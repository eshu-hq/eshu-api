// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package groovymeta

import (
	"slices"
	"testing"
)

func TestPipelineMetadata(t *testing.T) {
	t.Parallel()

	src := `
@Library('shared-lib@v1') _
library identifier: 'extra-lib@main'
pipelineDeploy(
    entry_point: 'cmd/app',
    use_configd: true,
    pre_deploy: { sh 'ansible-playbook site.yml -i inv/prod' }
)
`
	meta := PipelineMetadata(src)
	if !slices.Equal(meta.SharedLibraries, []string{"shared-lib", "extra-lib"}) {
		t.Fatalf("SharedLibraries = %v", meta.SharedLibraries)
	}
	if !slices.Equal(meta.PipelineCalls, []string{"pipelineDeploy"}) {
		t.Fatalf("PipelineCalls = %v", meta.PipelineCalls)
	}
	if len(meta.AnsiblePlaybookHints) != 1 || meta.AnsiblePlaybookHints[0].Playbook != "site.yml" {
		t.Fatalf("AnsiblePlaybookHints = %+v", meta.AnsiblePlaybookHints)
	}
	if !slices.Equal(meta.EntryPoints, []string{"cmd/app"}) {
		t.Fatalf("EntryPoints = %v", meta.EntryPoints)
	}
	if meta.UseConfigd == nil || !*meta.UseConfigd {
		t.Fatalf("UseConfigd = %v, want true", meta.UseConfigd)
	}
	if !meta.HasPreDeploy {
		t.Fatal("HasPreDeploy = false, want true")
	}

	falseSrc := `pipelineRun(use_configd: false)`
	falseMeta := PipelineMetadata(falseSrc)
	if falseMeta.UseConfigd == nil || *falseMeta.UseConfigd {
		t.Fatalf("UseConfigd = %v, want false", falseMeta.UseConfigd)
	}
}

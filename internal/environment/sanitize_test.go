// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package environment

import "testing"

func TestSanitizeName(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "blank", raw: "   ", want: ""},
		{name: "plain_env", raw: "prod", want: "prod"},
		{name: "trimmed_compound_env", raw: "  us-east-prod  ", want: "us-east-prod"},
		{name: "yaml_filename", raw: "dev-service.yaml", want: ""},
		{name: "yml_uppercase", raw: "STAGING.YML", want: ""},
		{name: "json_filename", raw: "prod.json", want: ""},
		{name: "toml_filename", raw: "prod.toml", want: ""},
		{name: "tf_filename", raw: "prod.tf", want: ""},
		{name: "tfvars_filename", raw: "prod.tfvars", want: ""},
		{name: "hcl_filename", raw: "terragrunt.hcl", want: ""},
		{name: "tpl_filename", raw: "values.tpl", want: ""},
		{name: "helm_filename", raw: "chart.helm", want: ""},
		{name: "ini_filename", raw: "dev.ini", want: ""},
		{name: "conf_filename", raw: "dev.conf", want: ""},
		{name: "cfg_filename", raw: "dev.cfg", want: ""},
		{name: "xml_filename", raw: "dev.xml", want: ""},
		{name: "properties_filename", raw: "dev.properties", want: ""},
		{name: "forward_slash_path", raw: "overlays/prod", want: ""},
		{name: "backslash_path", raw: `overlays\prod`, want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := SanitizeName(tc.raw); got != tc.want {
				t.Fatalf("SanitizeName(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

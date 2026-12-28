# Local parity for the CI lanes lint/test/race. CI adds parity, shell,
# govulncheck, gosec, and actionlint; see .github/workflows/ci.yml.
# Needs: go (version in go.mod), golangci-lint v2.13.0
# (same binary Eshu uses), git (for the 500-line cap file list).
#
# Standalone Go module (eshu-hq/eshu-api#890 Wave 4): root go.mod is pure Go
# with zero github.com/eshu-hq/eshu/go or parser/CGo dependencies.
# tools/corebootstrap/ stays isolated under its own nested go.mod for live-PG
# test schema DDL bootstrap only.

# Split coverage floors (eshu-hq/eshu-api#890):
# - COVERAGE_FLOOR is the combined repo-wide floor checked by `lanes`
#   (go-collector-ci.yml) and `scripts/check-coverage-split.sh` (strict
#   monotonic ratchet — may only rise).
# - SATELLITE_COVERAGE_FLOOR preserves the original 96.5% guarantee on all
#   pre-Wave-2 satellite packages (immutable / may only rise).
# - MOVED_COVERAGE_FLOOR is the monotonic ratchet on packages ported from
#   eshu/go under #890 (may only rise).
COVERAGE_FLOOR ?= 78.3
SATELLITE_COVERAGE_FLOOR ?= 96.5
MOVED_COVERAGE_FLOOR ?= 76.4

SATELLITE_PKGS := ./api/... ./cmd/... ./openapi/... \
  ./internal/adminapi ./internal/adminread ./internal/authbrand ./internal/authread \
  ./internal/ciworkflow ./internal/failureread ./internal/graphread ./internal/idpegress ./internal/l2preflight \
  ./internal/otelsdk ./internal/pgbootstrap ./internal/pgpools ./internal/poolbudget \
  ./internal/samlkeys ./internal/storespans ./internal/telemetry

MOVED_PKGS := ./internal/adminmut/... ./internal/answerguardrail \
  ./internal/answernarration ./internal/answerquality ./internal/ask/... \
  ./internal/askwiring ./internal/auth ./internal/auth/declarative ./internal/authhttp \
  ./internal/authsafe ./internal/bootstrapauth ./internal/boundedset ./internal/capabilitycatalog \
  ./internal/cli/support/... ./internal/clock ./internal/cloudinventory \
  ./internal/component ./internal/content/... ./internal/contentrefs \
  ./internal/dockerfilemeta ./internal/doctruth ./internal/environment \
  ./internal/eol ./internal/evidencebundle ./internal/exposure \
  ./internal/extraction ./internal/factmeta/... ./internal/failureclass \
  ./internal/ghactionsref ./internal/githublogin \
  ./internal/graph/legacy/workload ./internal/groovymeta \
  ./internal/iacreachability ./internal/invariant ./internal/metricsenv \
  ./internal/nvdtrip ./internal/oci/registry ./internal/oidcbearer \
  ./internal/oidclogin ./internal/packageidentity ./internal/pgstore/... \
  ./internal/phpconfig ./internal/query/... ./internal/queue \
  ./internal/recovery ./internal/redact ./internal/relationships/tfstatebackend \
  ./internal/reportbundle ./internal/repositoryidentity ./internal/rubycontroller \
  ./internal/samlauth ./internal/scopedtoken ./internal/searchbench \
  ./internal/searchdecay ./internal/searchdocs ./internal/searchembed \
  ./internal/searchembedprovider ./internal/searchembedruntime \
  ./internal/searchhybrid ./internal/searchrerank ./internal/searchretrieval \
  ./internal/secret/detect ./internal/secretcrypto ./internal/security/... \
  ./internal/semanticguard ./internal/semanticpolicy ./internal/semanticprofile \
  ./internal/semanticqueue ./internal/serviceintel ./internal/serviceintelhttp \
  ./internal/sourcetool ./internal/ssmhost ./internal/terraformschema \
  ./internal/testutil/... ./internal/tfstate ./internal/totp \
  ./internal/urlredact ./internal/vulnsource ./internal/workflowimage \
  ./internal/workloadid ./pkg/log

.PHONY: ci parity lint test race pre-pr pre-push verify pr-status

ci: parity lint test race

# issue-driver names for the same full local gate set (eshu-hq/eshu-api#452).
# The split is when each runs, not which gates run: pre-push once per PR on
# the opening push; pre-pr for package moves, CI-red reproduction, or owner
# request. CI-only lanes (shell, image, govulncheck, gosec, actionlint) have
# no local target and are not claimed here; see .github/workflows/ci.yml.
pre-pr: ci
pre-push: ci

verify:
	@bash scripts/prepush-go-test.sh --with-fmt

pr-status:
	@bash scripts/pr-status.sh

parity:
	bash scripts/check-parity.sh
	bash scripts/check-parity-selftest.sh

lint:
	@set -e; if [ -f go.mod ]; then \
	  go vet ./...; \
	  golangci-lint run ./...; \
	  golangci-lint fmt --diff ./...; \
	  go mod tidy -diff; \
	  over=0; for f in $$(git ls-files '*.go'); do n=$$(wc -l < "$$f"); if [ "$$n" -gt 500 ]; then echo "$$f: $$n lines"; over=1; fi; done; test "$$over" -eq 0; \
	else echo "lint: no go.mod yet, dormant (Refs eshu-hq/eshu-api#1)"; fi

test:
	@set -e; if [ -f go.mod ]; then \
	  go build ./...; \
	  go test ./... -count=1; \
	else echo "test: no go.mod yet, dormant (Refs eshu-hq/eshu-api#1)"; fi

race:
	@set -e; if [ -f go.mod ]; then \
	  bash scripts/check-coverage-split.sh; \
	else echo "race: no go.mod yet, dormant (Refs eshu-hq/eshu-api#1)"; fi

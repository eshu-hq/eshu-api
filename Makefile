# Local parity for the CI lanes lint/test/race. CI adds parity, shell,
# govulncheck, gosec, and actionlint; see .github/workflows/ci.yml.
# Needs: go (version in go.mod), golangci-lint v2.12.2
# (same binary Eshu uses), git (for the 500-line cap file list).
#
# Skeleton state: go.mod has landed, so every Go target below runs for
# real. The contracts/upstream/ tree never reaches them: its nested go.mod
# marker keeps the module toolchain from loading parity evidence as build
# inputs.

# Measured total after the coverage-90 increment (eshu-hq/eshu-api#1): 96.5%
# of statements, past the 90% finish line. The floor may only rise.
COVERAGE_FLOOR ?= 96.5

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
	  go test ./... -race -count=1 -covermode=atomic -coverprofile=coverage.out; \
	  go tool cover -func=coverage.out; \
	  total=$$(go tool cover -func=coverage.out | awk '/^total:/ {gsub(/%/, "", $$3); print $$3}'); echo "statement coverage total=$${total}% floor=$(COVERAGE_FLOOR)%"; awk -v t="$$total" -v f="$(COVERAGE_FLOOR)" 'BEGIN { if (t + 0 < f + 0) { print "FAIL: coverage below floor"; exit 1 } }'; \
	else echo "race: no go.mod yet, dormant (Refs eshu-hq/eshu-api#1)"; fi

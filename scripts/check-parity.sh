#!/usr/bin/env bash
# Parity gate for the eshu-api seed (Refs eshu-hq/eshu#8872).
#
# Re-fetches each pinned source file from eshu-hq/eshu at the provenance
# commit and proves the vendored copies are byte-exact: full-file sha256
# for the verbatim files, line-presence for the wire-shape excerpt.
# Fails closed on any fetch error, hash mismatch, or missing line.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SRC_REPO="eshu-hq/eshu"
SRC_SHA="428790ab3ac0bff2eb28e50a26b3746a9b7dc8c5"
RAW="https://raw.githubusercontent.com/${SRC_REPO}/${SRC_SHA}"
# Per-family pins for seams that merged after SRC_SHA. Each family is
# fetched at the commit where its vendored files reached final form.
SRC_SHA_MAIN="ebaf4dfa0de672851bbec7a427e28fdb41344380"
SRC_SHA_SETUP="ba038ecaf20352f7dacac2fc6b5ace66497cfff1"
SRC_SHA_PROVIDERCONFIG="99381691b1ac49254e813e5a013cfb654d432491"
SRC_SHA_AUTHLOGIN="1e03478614fc54882b9616d37ea9103ea5ada6f4"
SRC_SHA_SAMLLOGIN="aac271ad78e328462dabc7518d5f7e5739bdc651"
SRC_SHA_RECOVERY="7c60583996d9a3ccc46288f40a38f614a4f28ea8"
SRC_SHA_D1="2c89a9d8b0a5efa1c4fbdd1d3e24de00012d1923"
SRC_SHA_D0="ec1643d67f"
SRC_SHA_WAVE="17feac86e089a6da208fe6c93b5d89b8fb7ef3cc"
SRC_SHA_D6="6b66e6b23efe226970b4571c955aed1dc42f987a"
SRC_SHA_STATUS_EXTRA="0ab602df5cda205dc326a44fae02c383c5a653b3"
SRC_SHA_D7="1b0fb89a56270036d213f257f5a1e99d0ffed3ab"
SRC_SHA_D8="aa58debdd8102042f6c7e8b8e2e2944805889ef3"
SRC_SHA_D9="40e88be128ca876f7333588137af5a780bf31b93"
SRC_SHA_D9_GITHUB="8c2324693320c8f69ef3e8078c795956b549d7ad"
SRC_SHA_D9_SAML="8c2324693320c8f69ef3e8078c795956b549d7ad"
SRC_SHA_GAP02="4a587431fdf748c0a231b60708131fbaa1f41064"
SRC_SHA_COMPARE="3870181f323dbac84496efb87f7498b19afe1bf4"
SRC_SHA_O2O6="14a5bf8a52c582360158f85abda4c9675b2ea2e6"
SRC_SHA_WAVE1="51b84b23a4d21fb1282c3a50f5f1530ad5853c51"
SRC_SHA_WAVE2_CONTENT="c987f7357be6e779676a4d922f456e788b068a3f"
SRC_SHA_W6A="e504e328a7b665d7a5b4358a2f8b2ce5201b1d72"
SRC_SHA_W8A="e504e328a7b665d7a5b4358a2f8b2ce5201b1d72"
SRC_SHA_W4="e504e328a7b665d7a5b4358a2f8b2ce5201b1d72"
SRC_SHA_DRIFT="d81bd1280212745a2a3215f988087e1b92bd828"
SRC_SHA_RETIREUNCLAIMED="bc150cc0c6ff38cc0752f8a588af2afb5fafa9ae"
SRC_SHA_W3SUPP="d9deb65433e8c3c2ed29a242aeaccec83a9c33e3"
SRC_SHA_DEAD="8b28c0dba5f12c3b1b11c90fac6b24cfe5d82875"
SRC_SHA_GRAPH="0fd6db6deb38beaa9327ba015af5bd279729f8ae"
SRC_SHA_DEADCODE="589d55ec024e0bdd7699176c04711b056b8af871"
SRC_SHA_DIVERGENCE="aa4937529ff43c524c946aa229602117253ecfbc"
SRC_SHA_RELATIONSHIPS="8ee32698669a6b83012dc63c1ccb7c4038230c13"
SRC_SHA_W8BNARROW="76240fda9fb363667faa140597066b0500086464"
SRC_SHA_W5ENTITYIMPACT="76240fda9fb363667faa140597066b0500086464"
SRC_SHA_W5ENTITY30="9bf29e5380e51e1c774122bfec22ab58898babd7"
SRC_SHA_REPOSITORIESREADS="d4df251f8d33de15fa851c4aa54b7a6720b530ed"
SRC_SHA_W6="dd4a32718aa47fbfb6fd435e4b3e5904580d0f6a"
SRC_SHA_COMP_EXT="9bf29e5380e51e1c774122bfec22ab58898babd7"
SRC_SHA_ROW7="901e44977c4ecdd8ce7203d8ac0e2ff299a91a80"
SRC_SHA_DELTAUNION="2d6bff996b379bfe4794ffa00d09e4a991ba2338"
SRC_SHA_V099="b0ace498de8c151045ab158a291a6fb1aaf901a6"
SRC_SHA_V0910="9f4dc03f254bc5ebb96f37d06bbb9857d6ddebe5"
SRC_SHA_V0911="fe7412f880edb59e513f3a8bef23fbc6e9d4479b"
SRC_SHA_V0914="5bbb7e7a89bd187424e00c3a80adbf2fefd5ea05"
SRC_SHA_V0920_WORKING_CONTEXT="b3d7889ec1ab584c56b9badbe28f18f5d405aeff"
SRC_SHA_V0920_WAVE_C="9689dd0a2706d25c58196b948393e101898b3539"
SRC_SHA_V0920_READMODELS="0b4b268b930b43d8d38b9d2f35bd3957b5b0e5d7"
SRC_SHA_V0922="40e6120c7afbf76ba10e0c8c2e46d8c106f8a2eb"
SRC_SHA_V0922_GOAL5="dabf57564bb7e3415a5b1db1487d9668d99fd208"
SRC_SHA_V0922_POSTURE="527a1f832f6835856a0ad645418cb14b0e2e48e5"
SRC_SHA_V0922_SECURITY_TRIAGE="41a6b4128aeb7222e62223bbe164ec6a4df64cd9"
SRC_SHA_V0924="2d6bff996b379bfe4794ffa00d09e4a991ba2338"
SRC_SHA_V0926="6ab398003d53c1841fc50cec05c055b64c072641"
tmpdir="$(mktemp -d)"
trap 'rm -rf "$tmpdir"' EXIT

# No-core-import proof (native-dispatch pilot, arbiter ruling (a)):
# the runtime module must not import eshu-hq/eshu core packages; dest
# dispatches over HTTP write-through. Two exemptions, per the P1
# shared-library GO (eshu-hq/eshu-api#456) and the G1 auth drive
# (eshu-hq/eshu-api#446 N1, first consumed by eshu-hq/eshu-api#191):
# the pinned github.com/eshu-hq/eshu/go/apilib v0.5.2 — versioned,
# stdlib-only, per-family mounts, no replace — and the pinned
# github.com/eshu-hq/eshu/go/coreserve v0.9.29 — versioned, per-handler
# mounts, no replace (re-pinned from v0.9.28 on parent 495ec0002259,
# 590 migrations (+3: 551-553 additive NVD baseline controls, repository
# retirement runner claim, and supply-chain carry enrichment anchor),
# carrying #13259 minimum-version ProbeAdminMutationSchema compatibility
# with AdminMutationFindingIncompatibleFloor /
# AdminMutationIncompatibleFloorVariant, #13258 go/internal/mcp
# retirement (-50 net closure packages: +4/-54), #13255-#13257 stranded
# collector retirements, #13260 retired eshu-local-api + headless
# core-api, #13252/#13253 & #10829/#13174 NVD baseline tuning +
# pause/resume controls, and #10822/#13242 S5 repository_retirements
# cutover slimming grants from 105 to 17 rows and 40 to 1 DELETE row;
# coreserve_want below
# holds the pinned version).
# Everything else under
# eshu-hq/eshu (go/internal
# query tree, sdk, any other sibling) stays banned, and a
# listing-tool failure is never proof. The direct-import ban below is
# necessary but not sufficient: the pinned transitive-closure golden
# after it proves the version-pinned libraries pull no wider eshu
# tree than recorded — neither growth (a new core package behind a
# bumped pin) nor shrinkage may land silently. (apilib's
# stdlib-only slimness is proven separately below.)
# $1 is the module root to prove; the gate passes REPO_ROOT. go list
# invocations run in subshells under $1 and the golden path is
# root-relative, so the self-test can drive the whole block against
# scratch modules carrying their own golden.
check_no_core_import() {
  local root="$1"
  local coreserve_want="v0.9.29"
  local closure_golden="scripts/coreserve-v0.9.29-closure.txt"
  if ! (cd "${root}" && go list -deps ./api/... ./internal/... ./cmd/...) >"${tmpdir}/deps" 2>"${tmpdir}/deps.err"; then
    echo "FAIL: go list -deps failed, no-core-import unproven" >&2
    cat "${tmpdir}/deps.err" >&2
    exit 1
  fi
  apilib_pin="$(cd "${root}" && go list -m -f '{{.Version}} {{if .Replace}}replaced{{else}}clean{{end}}' github.com/eshu-hq/eshu/go/apilib 2>"${tmpdir}/apilib.err")" || {
    echo "FAIL: go list -m apilib failed, apilib exemption unproven" >&2
    cat "${tmpdir}/apilib.err" >&2
    exit 1
  }
  if [ "${apilib_pin}" != "v0.5.2 clean" ]; then
    echo "FAIL: apilib exemption needs exactly v0.5.2 with no replace, got: ${apilib_pin}" >&2
    exit 1
  fi
  if ! (cd "${root}" && go list -deps 'github.com/eshu-hq/eshu/go/apilib/...') >"${tmpdir}/apilib.deps" 2>"${tmpdir}/apilib.deps.err"; then
    echo "FAIL: go list -deps apilib failed, apilib slimness unproven" >&2
    cat "${tmpdir}/apilib.deps.err" >&2
    exit 1
  fi
  awk -F/ '$1 ~ /\./' "${tmpdir}/apilib.deps" | grep -v '^github\.com/eshu-hq/eshu/go/apilib\(/\|$\)' >"${tmpdir}/apilib.extra" || true
  if [ -s "${tmpdir}/apilib.extra" ]; then
    echo "FAIL: pinned apilib closure is not stdlib-only (eshu-hq/eshu-api#456 slim rule)" >&2
    cat "${tmpdir}/apilib.extra" >&2
    exit 1
  fi
  coreserve_pin="$(cd "${root}" && go list -m -f '{{.Version}} {{if .Replace}}replaced{{else}}clean{{end}}' github.com/eshu-hq/eshu/go/coreserve 2>"${tmpdir}/coreserve.err")" || {
    echo "FAIL: go list -m coreserve failed, coreserve exemption unproven" >&2
    cat "${tmpdir}/coreserve.err" >&2
    exit 1
  }
  if [ "${coreserve_pin}" != "${coreserve_want} clean" ]; then
    echo "FAIL: coreserve exemption needs exactly ${coreserve_want} with no replace, got: ${coreserve_pin}" >&2
    exit 1
  fi
  if ! (cd "${root}" && go list -f '{{join .Imports "\n"}}' ./api/... ./internal/... ./cmd/...) >"${tmpdir}/direct" 2>"${tmpdir}/direct.err"; then
    echo "FAIL: go list direct imports failed, no-core-import unproven" >&2
    cat "${tmpdir}/direct.err" >&2
    exit 1
  fi
  { grep '^github\.com/eshu-hq/eshu\(/\|$\)' "${tmpdir}/direct" | grep -v '^github\.com/eshu-hq/eshu/go/apilib\(/\|$\)' | grep -v '^github\.com/eshu-hq/eshu/go/coreserve\(/\|$\)' || true; } >"${tmpdir}/core.deps"
  if [ -s "${tmpdir}/core.deps" ]; then
    echo "FAIL: runtime packages import eshu-hq/eshu code outside the pinned libraries (HTTP write-through or pinned apilib/coreserve only)" >&2
    cat "${tmpdir}/core.deps" >&2
    exit 1
  fi
  echo "OK: runtime packages import no eshu-hq/eshu code outside pinned go/apilib v0.5.2 and go/coreserve ${coreserve_want}"
  if [ ! -s "${root}/${closure_golden}" ]; then
    echo "FAIL: ${closure_golden} is missing or empty" >&2
    exit 1
  fi
  if ! (cd "${root}" && go list -deps ./api/... ./internal/... ./cmd/...) >"${tmpdir}/closure" 2>"${tmpdir}/closure.err"; then
    echo "FAIL: go list -deps failed, transitive closure unproven" >&2
    cat "${tmpdir}/closure.err" >&2
    exit 1
  fi
  { grep '^github\.com/eshu-hq/eshu/' "${tmpdir}/closure" | grep -v '^github\.com/eshu-hq/eshu-api/' | sort || true; } >"${tmpdir}/closure.actual"
  grep -v '^#' "${root}/${closure_golden}" >"${tmpdir}/closure.want" || true
  if ! diff -u "${tmpdir}/closure.want" "${tmpdir}/closure.actual" >"${tmpdir}/closure.diff"; then
    echo "FAIL: transitive eshu closure differs from ${closure_golden} (growth or shrinkage)" >&2
    cat "${tmpdir}/closure.diff" >&2
    exit 1
  fi
  echo "OK: transitive eshu closure matches the pinned golden"
}

# Self-test mode (eshu-hq/eshu-api#465): run only the no-core-import
# proof, against CHECK_PARITY_MODULE_DIR (default REPO_ROOT), and exit.
# scripts/check-parity-selftest.sh drives the block this way against
# scratch modules; the gate's own Makefile/CI invocation never sets the
# variable, so the default run is unchanged.
if [ "${CHECK_PARITY_APILIB_ONLY:-}" = 1 ]; then
  echo "parity: apilib-only mode, full byte-exact checks skipped" >&2
  check_no_core_import "${CHECK_PARITY_MODULE_DIR:-${REPO_ROOT}}"
  exit 0
fi

# Per-wave parity fragments (eshu-hq/eshu-api#481). Each auth wave adds
# its parity checks as its own scripts/parity.d/auth-g<N>.sh instead of
# editing this file, so parallel waves never collide here. The function
# runs every fragment in lexical C order, each as the bare statement
# `( . "$f" )` in a subshell: the gate's errexit and pipefail stay live
# inside the fragment, and a failing fragment exits the gate non-zero
# through the EXIT trap. Never call this under `||` or `if`: that
# would switch errexit off inside the fragment. A missing or empty
# directory passes with no output (git cannot track an empty one). A
# fragment name outside ^[a-z0-9-]+\.sh$, or a fragment that could
# weaken the gate (exit 0, return 0, set +e, set +u, set +o
# pipefail|errexit|nounset), fails
# closed before any fragment runs. Fragments are linted by the shell lane
# too: start each with `# shellcheck shell=bash` (or a shebang) so
# the linter accepts a file that has no interpreter line.
run_parity_includes() {
  local LC_ALL=C
  local dir="$1" f base content
  local had_nullglob=0 had_dotglob=0
  local -a frags
  if [ -e "${dir}" ] && [ ! -d "${dir}" ]; then
    echo "FAIL: parity include path ${dir} exists but is not a directory" >&2
    exit 1
  fi
  shopt -q nullglob && had_nullglob=1
  shopt -q dotglob && had_dotglob=1
  shopt -s nullglob dotglob
  frags=("${dir}"/*)
  [ "${had_nullglob}" = 1 ] || shopt -u nullglob
  [ "${had_dotglob}" = 1 ] || shopt -u dotglob
  # An empty array trips `set -u` on bash < 4.4: return before expanding.
  [ "${#frags[@]}" -gt 0 ] || return 0
  for f in "${frags[@]}"; do
    base="${f##*/}"
    if [[ ! "${base}" =~ ^[a-z0-9-]+\.sh$ ]]; then
      echo "FAIL: parity fragment ${base} does not match ^[a-z0-9-]+\\.sh\$" >&2
      exit 1
    fi
    content="$(<"${f}")"
    if [[ "${content}" =~ exit[[:space:]]+0 ]] ||
      [[ "${content}" =~ set[[:space:]]+\+[a-zA-Z]*[eu] ]] ||
      [[ "${content}" =~ set[[:space:]]+\+o[[:space:]]+(pipefail|errexit|nounset) ]] ||
      [[ "${content}" =~ return[[:space:]]+0 ]]; then
      echo "FAIL: parity fragment ${base} contains a forbidden token (exit 0, return 0, set +e, set +u, set +o pipefail|errexit|nounset)" >&2
      exit 1
    fi
  done
  for f in "${frags[@]}"; do
    base="${f##*/}"
    echo "parity: running fragment ${base}"
    # shellcheck source=/dev/null
    ( . "${f}" )
    echo "OK: parity fragment ${base}"
  done
}

# Include-only mode (#481): run just the fragment hook against
# CHECK_PARITY_INCLUDE_DIR (default scripts/parity.d) and exit, so
# scripts/check-parity-selftest.sh can drive it against scratch
# directories without the network fetch loop. Default runs never set it.
if [ "${CHECK_PARITY_INCLUDES_ONLY:-}" = 1 ]; then
  echo "parity: includes-only mode, full byte-exact checks skipped" >&2
  run_parity_includes "${CHECK_PARITY_INCLUDE_DIR:-${REPO_ROOT}/scripts/parity.d}"
  exit 0
fi

fetch() {
  local path="$1"
  curl -fsSL --retry 3 "${RAW}/${path}" -o "${tmpdir}/fetched" || {
    echo "FAIL: fetch ${path} at ${SRC_SHA}" >&2
    exit 1
  }
  printf '%s' "${tmpdir}/fetched"
}

fetch_at() {
  local sha="$1" path="$2"
  curl -fsSL --retry 3 "https://raw.githubusercontent.com/${SRC_REPO}/${sha}/${path}" -o "${tmpdir}/fetched" || {
    echo "FAIL: fetch ${path} at ${sha}" >&2
    exit 1
  }
  printf '%s' "${tmpdir}/fetched"
}

check_file() {
  local src_path="$1" dest_rel="$2" want_hash="$3"
  local fetched
  fetched="$(fetch "$src_path")"
  local got_hash
  got_hash="$(sha256sum "$fetched" | cut -d' ' -f1)"
  if [[ "$got_hash" != "$want_hash" ]]; then
    echo "FAIL: ${src_path} hash ${got_hash} != recorded ${want_hash}" >&2
    exit 1
  fi
  if ! cmp -s "$fetched" "${REPO_ROOT}/${dest_rel}"; then
    echo "FAIL: ${dest_rel} differs from ${src_path} at ${SRC_SHA}" >&2
    exit 1
  fi
  echo "OK: ${dest_rel} byte-identical to ${src_path}"
}

check_file "go/internal/query/querycontract/api_boundary.go" \
  "contracts/upstream/api_boundary.go" \
  "c5f3ab34bc6e8d43c119b9aa7028ba298fb7f15cc68ffd8386e63ad9c140d9a1"

check_file "go/internal/query/querycontract/api_boundary_test.go" \
  "contracts/upstream/api_boundary_test.go" \
  "346fd5fe3a40257812108e7d4fb72c3e683a28f0412e121781e8bcb9349a92b8"

check_file "go/internal/query/supply/chain/suppression_admission_contract_test.go" \
  "contracts/upstream/suppression_admission_contract_test.go" \
  "7f9348271464c27ac27afa7201874dc5e06fd0f2ff0cb096dff9b02fedd76ee3"

check_file "go/internal/storage/postgres/db/read_store_contract_test.go" \
  "contracts/upstream/read_store_contract_test.go" \
  "b4d021da1c406870555ab4d414f1e7962ddf187d3c996e8012f10ddd70cd3166"

check_file "go/internal/query/admin/acknowledgement/admission_contract_test.go" \
  "contracts/upstream/terminal-failure_admission_contract_test.go" \
  "a76c88800bb0dc2f4e853632dfefde61fcc25648588ecb93036c296bb851ed47"

check_file "go/internal/query/admin/acknowledgement/replay_ledger_admission_contract_test.go" \
  "contracts/upstream/replay_ledger_admission_contract_test.go" \
  "0a7139031b54ca4005f71498dfb43784e1c75264aa758c8f313462c9a9ff1ba7"

check_file "go/internal/query/sign_in_policy_admission_contract_test.go" \
  "contracts/upstream/sign_in_policy_admission_contract_test.go" \
  "3ce68b7ea519acf581acb70bb42929d03deed0de5c99e6312329078c71c72842"

# Native spec (Decision 5(c)): the sign-in-policy OpenAPI fragment is a
# byte-identical port of the pinned core file, gated here like the
# upstream evidence above.
check_file "go/internal/query/openapi/paths/auth/sign_in_policy.go" \
  "openapi/paths/auth/sign_in_policy.go" \
  "8e158762038a0d5e1719b1b75e865b80962be88a92e69872453fc300e0174cf3"

check_file_at() {
  local sha="$1" src_path="$2" dest_rel="$3" want_hash="$4"
  local fetched
  fetched="$(fetch_at "$sha" "$src_path")"
  local got_hash
  got_hash="$(sha256sum "$fetched" | cut -d' ' -f1)"
  if [[ "$got_hash" != "$want_hash" ]]; then
    echo "FAIL: ${src_path} at ${sha} hash ${got_hash} != recorded ${want_hash}" >&2
    exit 1
  fi
  if ! cmp -s "$fetched" "${REPO_ROOT}/${dest_rel}"; then
    echo "FAIL: ${dest_rel} differs from ${src_path} at ${sha}" >&2
    exit 1
  fi
  echo "OK: ${dest_rel} byte-identical to ${src_path} at ${sha}"
}

# Native spec (Decision 5(c)): the terminal-failure OpenAPI fragment is a
# byte-identical port of the pinned core file, gated here like the
# upstream evidence above (re-pinned at coreserve v0.9.22, so it is
# checked at SRC_SHA_V0922 once check_file_at is defined).
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/collector_terminal_failure_acknowledgement.go" \
  "openapi/paths/status/collector_terminal_failure_acknowledgement.go" \
  "2147b3839b342427d2ef603f294c79d676c4b49c27a9da9131f68b572000146a"

check_fragment_subset_at() {
  local sha="$1" src_path="$2" dest_rel="$3" want_hash="$4"
  local fetched
  fetched="$(fetch_at "$sha" "$src_path")"
  local got_hash
  got_hash="$(sha256sum "$fetched" | cut -d' ' -f1)"
  if [[ "$got_hash" != "$want_hash" ]]; then
    echo "FAIL: ${src_path} at ${sha} hash ${got_hash} != recorded ${want_hash}" >&2
    exit 1
  fi
  # The payload is the const string body: every line after the
  # `const NAME = `` opener up to the closing backtick. Each payload
  # line must appear verbatim in the pinned core file.
  local in_payload=0
  while IFS= read -r line; do
    if [[ "$line" == 'const AdminProviderConfigMutations = `' ]]; then
      in_payload=1
      continue
    fi
    if [[ "$in_payload" != "1" ]]; then
      continue
    fi
    if [[ "$line" == '`' ]]; then
      break
    fi
    [[ -z "$line" ]] && continue
    if ! grep -qFx -- "$line" "$fetched"; then
      echo "FAIL: fragment line missing from ${src_path} at ${sha}: ${line}" >&2
      exit 1
    fi
  done < "${REPO_ROOT}/${dest_rel}"
  if [[ "$in_payload" != "1" ]]; then
    echo "FAIL: ${dest_rel} carries no AdminProviderConfigMutations payload" >&2
    exit 1
  fi
  echo "OK: ${dest_rel} lines all verbatim in ${src_path} at ${sha}"
}

check_fragment_subset_named_at() {
  local sha="$1" src_path="$2" dest_rel="$3" want_hash="$4" const_name="$5"
  local fetched
  fetched="$(fetch_at "$sha" "$src_path")"
  local got_hash
  got_hash="$(sha256sum "$fetched" | cut -d' ' -f1)"
  if [[ "$got_hash" != "$want_hash" ]]; then
    echo "FAIL: ${src_path} at ${sha} hash ${got_hash} != recorded ${want_hash}" >&2
    exit 1
  fi
  # The payload is the const string body: every line after the
  # `const NAME = `` opener up to the closing backtick. Each payload
  # line must appear verbatim in the pinned core file. The const name
  # is a parameter (unlike check_fragment_subset_at above) so later
  # lanes reuse this gate without copying it.
  local in_payload=0
  while IFS= read -r line; do
    if [[ "$line" == "const ${const_name} = \`" ]]; then
      in_payload=1
      continue
    fi
    if [[ "$in_payload" != "1" ]]; then
      continue
    fi
    if [[ "$line" == '`' ]]; then
      break
    fi
    [[ -z "$line" ]] && continue
    if ! grep -qFx -- "$line" "$fetched"; then
      echo "FAIL: fragment line missing from ${src_path} at ${sha}: ${line}" >&2
      exit 1
    fi
  done < "${REPO_ROOT}/${dest_rel}"
  if [[ "$in_payload" != "1" ]]; then
    echo "FAIL: ${dest_rel} carries no ${const_name} payload" >&2
    exit 1
  fi
  echo "OK: ${dest_rel} lines all verbatim in ${src_path} at ${sha}"
}

check_recovery_schemas_at() {
  local sha="$1"
  local admin_comp="${tmpdir}/admin_components.go"
  local recovery_comp="${tmpdir}/recovery_components.go"
  curl -fsSL --retry 3 "https://raw.githubusercontent.com/${SRC_REPO}/${sha}/go/internal/query/openapi/components.go" -o "$admin_comp" || {
    echo "FAIL: fetch go/internal/query/openapi/components.go at ${sha}" >&2
    exit 1
  }
  curl -fsSL --retry 3 "https://raw.githubusercontent.com/${SRC_REPO}/${sha}/go/internal/query/openapi/components_recovery.go" -o "$recovery_comp" || {
    echo "FAIL: fetch go/internal/query/openapi/components_recovery.go at ${sha}" >&2
    exit 1
  }
  # The three lane schemas form one contiguous block in
  # openapi/components.json: from the SkippedScopesReport opener through
  # the third six-space closer (SkippedScopesReport, then
  # DeltaActiveScopesReport, then ReindexRequestsWrittenReport). The
  # last closer carries no trailing comma — the lane block is the last
  # entry of the schemas object — so the match tolerates it.
  local block
  block="$(awk '/^      "SkippedScopesReport": \{$/{flag=1} flag{print} flag && /^      \},?$/ && ++closes==3{exit}' "${REPO_ROOT}/openapi/components.json")"
  if [[ -z "$block" ]]; then
    echo "FAIL: no recovery schema block in openapi/components.json" >&2
    exit 1
  fi
  while IFS= read -r line; do
    [[ -z "$line" ]] && continue
    if grep -qFx -- "$line" "$admin_comp" || grep -qFx -- "$line" "$recovery_comp"; then
      continue
    fi
    # The DeltaActiveScopesReport opener rides the Go const line in
    # core, so no whole line matches; the substring must be present and
    # the served-spec LocalRefsResolve test independently requires it.
    if [[ "$line" == '      "DeltaActiveScopesReport": {' ]] && grep -qF -- '"DeltaActiveScopesReport": {' "$recovery_comp"; then
      continue
    fi
    # The lane block is the last entry of the schemas object, so its
    # final closer drops the comma core carries (more entries follow
    # there); the comma form must be present.
    if [[ "$line" == '      }' ]] && grep -qFx -- '      },' "$recovery_comp"; then
      continue
    fi
    echo "FAIL: recovery schema line missing from pinned component sources at ${sha}: ${line}" >&2
    exit 1
  done <<< "$block"
  echo "OK: recovery schema block lines all verbatim in pinned component sources at ${sha}"
}

check_file_at "$SRC_SHA_MAIN" "go/internal/query/admin/retirement/admission_contract_test.go" \
  "contracts/upstream/retirement_admission_contract_test.go" \
  "8ade12f13bd24786ee348c27807b223e24a685abe7d114b46abfeff1ebe926dd"

# Native spec (Decision 5(c)): the retirement OpenAPI fragment is a
# byte-identical port of the pinned core file, gated here like the
# upstream evidence above.
check_file_at "$SRC_SHA_MAIN" "go/internal/query/openapi/paths/status/repository_retirement.go" \
  "openapi/paths/status/repository_retirement.go" \
  "d576e641f9bf9e95ea3f5e81d73b6b185ee88bb54fe9c64301524b7f801c3fef"

# Native spec (Decision 5(c)): the admin-identity mutation OpenAPI
# fragment is a byte-identical port of the pinned core file, gated here
# like the upstream evidence above.
check_file_at "$SRC_SHA_MAIN" "go/internal/query/openapi/paths/auth/admin_mutations.go" \
  "openapi/paths/auth/admin_mutations.go" \
  "c36f06548db46242940cd7f2661f22f8148706e6e554df61133031e84878f886"

# Native spec (Decision 5(c)): the admin-identity reads OpenAPI
# fragment is a byte-identical port of the pinned core file, gated here
# like the upstream evidence above. Reads stay relay (no native routes
# added — fragment only); the grant and create POSTs share path keys
# with the family GETs, so they live in this reads fragment rather than
# the mutations fragment.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/admin_reads.go" \
  "openapi/paths/auth/admin_reads.go" \
  "7c9669bff712423d0bcf1713fdd18826d44f23e522f0a88a7786695e0c5df864"

check_file_at "$SRC_SHA_MAIN" "go/internal/query/admin/identity/admission_contract_test.go" \
  "contracts/upstream/admin_identity_admission_contract_test.go" \
  "1dcf3c4cb97170cbd0c3a33d65539e3a1472ff66381e2a9762e9a60c96826559"

check_file_at "$SRC_SHA_V0922" "go/internal/query/setup_admission_contract_test.go" \
  "contracts/upstream/setup_admission_contract_test.go" \
  "fe1134ee8cd9c75e100af2413f16121dbd0c14a9f04552d3c7d9a228d6222179"

check_file_at "$SRC_SHA_PROVIDERCONFIG" "go/internal/query/admin/provider/config/mutation_admission_contract_test.go" \
  "contracts/upstream/mutation_admission_contract_test.go" \
  "15bd3551a50b503919a065da7fa8e077a0ac7179b3f3a9e8160673592f4d0e3b"

check_file_at "$SRC_SHA_PROVIDERCONFIG" "go/internal/query/admin/provider/config/read_admission_contract_test.go" \
  "contracts/upstream/read_admission_contract_test.go" \
  "51d80f84961ea7b8e25e51c69b5c406b38f00ed77edfafd31c419450bfc4886d"

# Native spec (Decision 5(c)): the provider-config mutation OpenAPI
# fragment is a line-verbatim subset of the pinned core file. Core ships
# reads and mutations in one file, so no whole-file identity port can
# serve mutations only; the gate pins the core file's sha256 and proves
# every payload line of the dest fragment (the const string body, which
# is the only JSON the assembly consumes) appears verbatim in the pinned
# core file. The create/update POSTs share path keys with the family
# GETs, so per the core OpenAPI convention they stay in the unported
# reads fragment; the reads-split follow-up ports them.
check_fragment_subset_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/admin_provider_configs.go" \
  "openapi/paths/auth/admin_provider_config_mutations.go" \
  "b5944a34415f19b453a9ffe1b622f97f42b4c0c3dfe0b22790f3d5b54f17b550"

check_file_at "$SRC_SHA_AUTHLOGIN" "go/internal/query/oidc_login_admission_contract_test.go" \
  "contracts/upstream/oidc_login_admission_contract_test.go" \
  "03342f7ad0d28aef72583ce21a7747fe360fe755367fef40660e58361f19d2c0"

check_file_at "$SRC_SHA_AUTHLOGIN" "go/internal/query/github_login_admission_contract_test.go" \
  "contracts/upstream/github_login_admission_contract_test.go" \
  "f6a7fc9920176c76c8cf6e5ec223e881323564405b5931770d43db9f7256889c"

check_file_at "$SRC_SHA_SAMLLOGIN" "go/internal/query/saml_login_admission_contract_test.go" \
  "contracts/upstream/saml_login_admission_contract_test.go" \
  "bc04787bd208bf07428f4a9bc4660946342c7e4f3b60121202cb7f0a070556d0"

check_file_at "$SRC_SHA_RECOVERY" "go/internal/query/admin/recovery_admission_contract_test.go" \
  "contracts/upstream/recovery_admission_contract_test.go" \
  "50dd78f3dc9bde8fdc67d7f818e0b2fdfdeb22fa7ce62d8650c361345826af24"

# Retire-unclaimed writer pin (eshu-hq/eshu#10583, unwired seam): the
# frozen method-set test, byte-identical to the merge commit.
check_file_at "$SRC_SHA_RETIREUNCLAIMED" "go/internal/query/admin/retire_unclaimed_admission_contract_test.go" \
  "contracts/upstream/retire_unclaimed_admission_contract_test.go" \
  "22b861314bdecf674047c8e642e59e58f64d6517a653f6e9288ae088066a86d2"

# D1 read-admission pins (eshu-hq/eshu#10259, unwired seams): the four
# frozen method-set tests, byte-identical to the pinned core commit.
check_file_at "$SRC_SHA_D1" "go/internal/query/admin/read_admission_contract_test.go" \
  "contracts/upstream/admin_read_admission_contract_test.go" \
  "51148149f97cd6613f6d7349d4f6dbb02ca55de9bf00e23cfcf410491cfe6784"

check_file_at "$SRC_SHA_D1" "go/internal/query/admin/identity/read_admission_contract_test.go" \
  "contracts/upstream/admin_identity_read_admission_contract_test.go" \
  "50e02d231061f28f261670bddeacec828e0e01f43269ab4cf9ed6045c217011f"

check_file_at "$SRC_SHA_D1" "go/internal/query/admin/identity/governance_audit_read_admission_contract_test.go" \
  "contracts/upstream/governance_audit_read_admission_contract_test.go" \
  "b6b033cfdbdaf9cb788b1e7354e199caeda5b1604c7230e0b58caf97b3b2aef5"

check_file_at "$SRC_SHA_D1" "go/internal/query/admin/acknowledgement/terminal_failure_read_admission_contract_test.go" \
  "contracts/upstream/terminal_failure_read_admission_contract_test.go" \
  "c0e86ef4e90ff24e6756f27bd870675782baeeeb9b1c37f9e0551e0cb035f51a"

# D6 read-admission pins (eshu-hq/eshu#10303, unwired seams): the two
# frozen method-set tests, byte-identical to the pinned core commit.
check_file_at "$SRC_SHA_D6" "go/internal/status/read_admission_contract_test.go" \
  "contracts/upstream/status_read_admission_contract_test.go" \
  "83f8a4a15c24aa93c3d82dc14da1880470be58301aeac10f4944f28f57a90233"

check_file_at "$SRC_SHA_D6" "go/internal/query/supply/chain/supply_read_admission_contract_test.go" \
  "contracts/upstream/supply_read_admission_contract_test.go" \
  "8132db71af6058478332913bfd260190dfd98e8a09b9230a742b4d2ecc2a7367"

# D6 phase-2 extra-port Status pin (eshu-hq/eshu#10405, unwired seam):
# the frozen method-set test, byte-identical to the merge commit.
check_file_at "$SRC_SHA_STATUS_EXTRA" "go/internal/query/status_extra_read_admission_contract_test.go" \
  "contracts/upstream/status_extra_read_admission_contract_test.go" \
  "12615d35aebc9ef4e436a0ee616915ed584ab848602ddf62adf554acd15368d7"

# Wave-1 Freshness read-admission pin (eshu-hq/eshu#10494, unwired
# seam): the frozen method-set test, byte-identical to the merge
# commit. The pin re-declares (never embeds) exactly the three
# StatusStore signatures the freshness drilldown routes admit through.
check_file_at "$SRC_SHA_WAVE1" "go/internal/query/freshness/read_admission_contract_test.go" \
  "contracts/upstream/freshness_read_admission_contract_test.go" \
  "af566dadb76cd0a4f2caff92434ad3f62956b8b2f62520e5573e7baf48b92b80"

# Wave-1 Freshness spec (Decision 5(c)): the three drilldown OpenAPI
# fragments are whole-file byte-identical ports of the pinned core
# files at the Wave-1 merge. All three are standalone entries — not
# paths-closing entries shaped like the Compare fragment — so no
# disclosed absence was needed.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/freshness/changed_since.go" \
  "openapi/paths/freshness/changed_since.go" \
  "9a5421e8b418f1be663b52c08701b6a48fff825627e8b6147bc6ce8b0134791f"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/freshness/generations.go" \
  "openapi/paths/freshness/generations.go" \
  "d7f73ef7ec67af5e8dca6e6f5e1e555ebd4f5f98228a7e88d3bf674378db01c7"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/freshness/service_changed_since.go" \
  "openapi/paths/freshness/service_changed_since.go" \
  "a4a1ecfdd1078199aa6a305a6e6032995d9845a689597aa5c450f4236492acdd"

# Wave-2 Content point-read pin (eshu-hq/eshu#10504, unwired seam):
# the frozen method-set test, byte-identical to the merge commit. The
# pin re-declares (never embeds) exactly the three ContentStore
# signatures the content point routes admit through.
check_file_at "$SRC_SHA_W8A" "go/internal/query/secrets/read_admission_contract_test.go" \
  "contracts/upstream/secretsiam_read_admission_contract_test.go" \
  "c761d01fa4ce4812689376357f54bb1532b4dcfb5511a3145f20724a7ec612ed"

check_file_at "$SRC_SHA_W8A" "go/internal/query/status_governance_read_admission_contract_test.go" \
  "contracts/upstream/status_governance_read_admission_contract_test.go" \
  "a6d85284bebd40dd68d9ee890903725fcaf768a51e599714446b2057a661f8b1"

check_file_at "$SRC_SHA_W8A" "go/internal/query/status_hosted_readiness_read_admission_contract_test.go" \
  "contracts/upstream/status_hosted_readiness_read_admission_contract_test.go" \
  "939379f0b4059cd6d95db39e5948273ec1d00c0e9ad726fb617874526eaf8f79"

check_file_at "$SRC_SHA_WAVE2_CONTENT" "go/internal/query/content_read_admission_contract_test.go" \
  "contracts/upstream/content_point_read_admission_contract_test.go" \
  "c46ef2c13d23b1e654b473b61e29a24a82cc35782cc0e948bd6c62cba94434a6"

# Wave-2 Content spec (Decision 5(c)): the three point-read entries
# are a line-verbatim subset of the pinned core content fragment at
# the Wave-2 merge. Core ships the lane entries mid-list with the
# search entries in one file, so no whole-file identity port can serve
# this lane only; the gate pins the core file's sha256 and proves
# every payload line of the dest fragment (the const string body,
# which is the only JSON the assembly consumes) appears verbatim in
# the pinned core file. The search entries now terminate natively in
# the W4 search wave with their own fragment, so no served key names
# a relay-only route.
check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/search/content.go" \
  "openapi/paths/search/content_point_reads.go" \
  "c4ee023e4915595078d1f39715b90e7293814d4ceeb1d182890d1e945cc7ebbc" \
  "ContentPointReads"

# W4 Content search spec (satellite eshu-hq/eshu-api#111, updated to
# v0.9.9 / #12314 at b0ace498de8c): the four search entries are a
# line-verbatim subset of the pinned core content fragment. The dest
# fragment is a NEW wave file, never an extension of the point-reads
# file.
check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/search/content.go" \
  "openapi/paths/search/content_search.go" \
  "c4ee023e4915595078d1f39715b90e7293814d4ceeb1d182890d1e945cc7ebbc" \
  "ContentSearch"

# W6a Code-flow pin (eshu-hq/eshu#10552, unwired seam): the frozen
# method-set test, byte-identical to the merge commit at e504e328a7.
# The pin re-declares (never embeds) exactly the one CodeFlowStore
# signature the four Code-flow routes admit through.
check_file_at "$SRC_SHA_W6A" "go/internal/query/codequery/code_flow_read_admission_contract_test.go" \
  "contracts/upstream/code_flow_read_admission_contract_test.go" \
  "2c7b1e5e9e5527ba91cb6ce578eeb2ed098b9408876e612bfc7b58f71efeaa79"

# D7 admin-four pins (eshu-hq/eshu#10312, unwired seams; amended by
# eshu-hq/eshu#11783, which bumps Skip to v1 with ResolveReopenTarget):
# the four frozen method-set tests, byte-identical to the pinned core
# commit.
check_file_at "$SRC_SHA_D7" "go/internal/query/admin/backfill_admission_contract_test.go" \
  "contracts/upstream/backfill_admission_contract_test.go" \
  "50fb9462a3aa2d4869bf43cab7e8af69a92dc5a7a9625339fd6b86be34b5efbe"

check_file_at "$SRC_SHA_D7" "go/internal/query/admin/dead_letter_admission_contract_test.go" \
  "contracts/upstream/dead_letter_admission_contract_test.go" \
  "9c583e7ce8c06384b8c6642f1fea0c1d4581b40d84ca7dae3f94f2f192a56ddb"

check_file_at "$SRC_SHA_D7" "go/internal/query/admin/reindex_admission_contract_test.go" \
  "contracts/upstream/reindex_admission_contract_test.go" \
  "061092ea83a6447af59298e3df5d49ff7878eff0df72bc43e3b7c8fafef44767"

check_file_at "$SRC_SHA_D7" "go/internal/query/admin/skip_admission_contract_test.go" \
  "contracts/upstream/skip_admission_contract_test.go" \
  "e37e12fae27a7dd620d2b1e5233e2b218dc8c57db504ffdb662beb35ffaaab0d"

# Native spec (Decision 5(c)): the admin-recovery OpenAPI fragment is a
# line-verbatim subset of the pinned core file. Core ships the lane
# entries and the relay-only routes in one file, so no whole-file
# identity port can serve this lane only; the gate pins the core file's
# sha256 and proves every payload line of the dest fragment (the const
# string body, which is the only JSON the assembly consumes) appears
# verbatim in the pinned core file. The relay-only four keep their own
# path keys there and stay out of this fragment, so no served key
# duplicates a relayed route.
check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/admin.go" \
  "openapi/paths/status/admin_recovery.go" \
  "2b9935d0631766c479b05f4a4de936dec508631bcb0e0625a328e40eaf3f23cb" \
  "AdminRecovery"
check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/admin_queries.go" \
  "openapi/paths/status/admin_recovery_queries.go" \
  "85df5465a998b7053b42c778273a1f650f8d866746591a2e493817670bb7d0f7" \
  "AdminRecoveryQueries"

# Native spec (Decision 5(c)): the admin-four OpenAPI fragment derives
# from three core path files, first pinned at the D7 merge and re-pinned
# at the coreserve v0.9.22 sync. admin_schemas.go also ships verbatim as
# openapi/paths/status/admin_schemas.go, the schema constants AdminD7
# and the D3 query fragment splice. Core splits the four lane
# entries across admin.go (reindex) and admin_queries.go (dead-letter,
# skip, backfill) and splices schema constants from admin_schemas.go
# into them with string concatenation, so no line-presence subset can
# prove the served bytes. The gate pins each file byte-for-byte here;
# TestSpec_D7FragmentMatchesPinnedCore (openapi/spec_d7_upstream_test.go)
# evaluates the pinned constants and proves AdminD7 equals the four
# entries byte for byte. The four lane path keys are unique to this
# lane, so no served key duplicates another lane's route.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/admin.go" \
  "contracts/upstream/openapi_status_admin.go" \
  "2b9935d0631766c479b05f4a4de936dec508631bcb0e0625a328e40eaf3f23cb"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/admin_queries.go" \
  "contracts/upstream/openapi_status_admin_queries.go" \
  "85df5465a998b7053b42c778273a1f650f8d866746591a2e493817670bb7d0f7"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/admin_schemas.go" \
  "contracts/upstream/openapi_status_admin_schemas.go" \
  "0352880ef6f949d7a2769d5e2b996114d150392da6fe6b3dc336ddcc550d622b"
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/admin_schemas.go" \
  "openapi/paths/status/admin_schemas.go" \
  "0352880ef6f949d7a2769d5e2b996114d150392da6fe6b3dc336ddcc550d622b"

# Native spec (Decision 5(c)): the retire-unclaimed OpenAPI fragment is
# a byte-identical port of the pinned core file. The fragment predates
# the RetireUnclaimedAdmission v0 pin (minted via eshu-hq/eshu#10553)
# and is byte-identical at the pin merge, so the gate pins it there.
check_file_at "$SRC_SHA_RETIREUNCLAIMED" "go/internal/query/openapi/paths/status/workflow_retire_unclaimed.go" \
  "openapi/paths/status/workflow_retire_unclaimed.go" \
  "b58ed9e3ee80e774b022af5d42cd649fb9427697ed202bb1ea2a8288bb940f30"

# D8 session-resolver pins (satellite D8 wave, arbiter
# APPROVED-WITH-CONDITIONS): the four v0 admission pins
# (SessionResolver, BrowserSession, LocalIdentity, APIToken), unwired
# seams, recorded byte-identical satellite-side first (D7 #57
# precedent), re-anchored at the fresh origin/main SHA (byte-identical
# to the stale 91f2df28db pin, same sha256 — re-anchor, no content
# change; every other file gated at SRC_SHA_D8 verifies identical at
# both SHAs).
check_file_at "$SRC_SHA_D8" "go/internal/query/session_admission.go" \
  "contracts/upstream/session_admission.go" \
  "11d1dd3415a7a925a181016eb8aefbb4dedccbd542a2798c729972c06062676d"

check_file_at "$SRC_SHA_D8" "go/internal/query/session_admission_contract_test.go" \
  "contracts/upstream/session_admission_contract_test.go" \
  "209a3c2dac30e2060dc8012341f3fa79d2e47ed61f2cc4048645d04a2496b341"

# D8 session-resolver wave (Decision 5(c)): the browser-session
# lifecycle, session-list, profile, and local-identity entries are
# line-verbatim subsets of the pinned core routes.go (routes.go is
# byte-identical at the D2 wave pin and the D8 pin, hash 709fe6b3…,
# so the D8 gates below and the D2/D3 gates above pin the same bytes
# from their own lane pins). The invitations POST merges into the D3
# fragment key; every lane's path keys stay unique.
check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/routes.go" \
  "openapi/paths/auth/browser_sessions.go" \
  "cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059" \
  "BrowserSessions"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/routes.go" \
  "openapi/paths/auth/session_list.go" \
  "cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059" \
  "SessionList"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/routes.go" \
  "openapi/paths/auth/auth_profile.go" \
  "cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059" \
  "AuthProfile"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/routes.go" \
  "openapi/paths/auth/local_identity.go" \
  "cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059" \
  "LocalIdentity"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/routes.go" \
  "openapi/paths/auth/admin_invitations.go" \
  "cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059" \
  "AdminInvitations"

# D8 session-resolver wave (Decision 5(c)): the API-token and TOTP
# entries are whole-file byte-identical ports of the pinned core
# files (each file carries only its lane's path keys).
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/tokens.go" \
  "openapi/paths/auth/api_tokens.go" \
  "ac69adba248f209b8080018affdca31f654c009a52669e3fb476304b22355c65"

check_file_at "$SRC_SHA_D8" "go/internal/query/openapi/paths/auth/totp.go" \
  "openapi/paths/auth/totp.go" \
  "702ab2b220717202910c39a792fb7b9da465d75e38101dc915c472d9322a7238"

# D9 OIDC-login wave (satellite D9 OIDC lane, arbiter
# APPROVED-WITH-CONDITIONS): the v0 admission pin re-anchored at the
# fresh wave SHA (byte-identical to the stale SRC_SHA_AUTHLOGIN pin,
# same sha256 — re-anchor, no content change), the wire-shapes excerpt
# re-anchored at the same SHA, and the OIDC login + callback entries
# as a line-verbatim subset of the pinned core routes.go (byte-identical
# to the D8 pin file, same sha256). The GitHub/SAML pins stay at their
# stale anchors until their own sequential lanes.
check_file_at "$SRC_SHA_D9" "go/internal/query/oidc_login_admission_contract_test.go" \
  "contracts/upstream/oidc_login_admission_contract_test.go" \
  "03342f7ad0d28aef72583ce21a7747fe360fe755367fef40660e58361f19d2c0"

# NOTE: the D9 wire-shapes excerpt gate lives with the other
# check_excerpt_at calls below (that function is defined after this
# block; calling it here fails with command-not-found).

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/routes.go" \
  "openapi/paths/auth/oidc_login.go" \
  "cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059" \
  "OIDCLogin"

# D9 GitHub-login wave (satellite D9 GitHub lane, arbiter
# APPROVED-WITH-CONDITIONS): the v0 admission pin re-anchored at the
# fresh wave SHA (byte-identical to the stale SRC_SHA_AUTHLOGIN pin,
# same sha256 — re-anchor, no content change), the wire-shapes excerpt
# re-anchored at the same SHA, and the GitHub login + callback entries
# as a line-verbatim subset of the pinned core routes.go (byte-identical
# to the OIDC wave file, same sha256). The SAML pin stays at its stale
# anchor until its own sequential lane.
check_file_at "$SRC_SHA_D9_GITHUB" "go/internal/query/github_login_admission_contract_test.go" \
  "contracts/upstream/github_login_admission_contract_test.go" \
  "f6a7fc9920176c76c8cf6e5ec223e881323564405b5931770d43db9f7256889c"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/routes.go" \
  "openapi/paths/auth/github_login.go" \
  "cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059" \
  "GitHubLogin"

# D9 SAML-login wave (satellite D9 SAML lane, arbiter
# APPROVED-WITH-CONDITIONS): the v0 admission pin re-anchored at the
# fresh wave SHA (byte-identical to the stale SRC_SHA_SAMLLOGIN pin,
# same sha256 — re-anchor, no content change; the wave SHA is unchanged
# from the GitHub lane because `git diff aac271ad..8c23246933` over the
# 5 SAML files is empty), the wire-shapes excerpt re-anchored at the
# same SHA, and the SAML metadata + login + ACS entries as a
# line-verbatim subset of the pinned core routes.go (byte-identical to
# the OIDC/GitHub wave file, same sha256). The D9 wave is complete with
# this lane.
check_file_at "$SRC_SHA_D9_SAML" "go/internal/query/saml_login_admission_contract_test.go" \
  "contracts/upstream/saml_login_admission_contract_test.go" \
  "bc04787bd208bf07428f4a9bc4660946342c7e4f3b60121202cb7f0a070556d0"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/routes.go" \
  "openapi/paths/auth/saml_login.go" \
  "cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059" \
  "SAMLLogin"

# D8 session-resolver wave (Decision 5(c)): the 11 schemas the lane
# entries reference, ported line-verbatim into the shared components
# block — nine LocalIdentity schemas from components_local_identity.go
# plus BrowserSessionAuth and BrowserSessionResponse from
# components_workload_session.go.
# Native spec (Decision 5(c)): the suppression OpenAPI fragment is a
# line-verbatim subset port of the pinned core file. Core ships the
# payload under the unexported const suppressionMutation, so the
# dest-owned exported wrapper differs by the const line only; the gate
# pins the core file's sha256 and proves every payload line of the dest
# fragment (the const string body, which is the only JSON the assembly
# consumes) appears verbatim in the pinned core file. The file carries
# the lane's single path key, so no served key duplicates a relayed
# route; the fragment only closes the Decision 5(c) gap the C-b ruling
# left open for the pilot family.
check_fragment_subset_named_at "$SRC_SHA_D0" "go/internal/query/openapi/paths/supply/chain/suppression_mutation.go" \
  "openapi/paths/supply/chain/suppression_mutation.go" \
  "5eb2b02ad1bdf49118d758853dbb51afe26ec87604f59d1ca2399ee571e95172" \
  "SuppressionMutation"

# Recovery schemas (Decision 5(c)): the three lane schemas form one
# contiguous block in openapi/components.json, from the SkippedScopesReport
# opener through the ReindexRequestsWrittenReport closer. Every line of
# that block must appear verbatim in one of the two pinned component
# sources — except the DeltaActiveScopesReport opener, which rides the
# Go const line in core (verified as a substring instead), and which
# the served-spec LocalRefsResolve test independently requires.
check_recovery_schemas_at "$SRC_SHA_RECOVERY"

# D2 Leaf B Native-now wave (Decision 5(c)): the wave fragments are
# byte-identical ports (whole-file) or line-verbatim subsets of the
# pinned core files at SRC_SHA_WAVE — except the provider-config reads
# subset, which reuses the provider-config lane pin (the file is
# byte-identical at both pins, hash afa45de8...). The doc-UI shells are
# line-verbatim subsets of the pinned core openapi/spec.go.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/catalog/capabilities.go" \
  "openapi/paths/catalog/capabilities.go" \
  "435794ad91cb28df03a9ae0a535f060f45e8eb335961da013909b7c7dbef3400"

check_file_at "$SRC_SHA_WAVE" "go/internal/query/openapi/paths/cli/score.go" \
  "openapi/paths/cli/score.go" \
  "2cf44ef41567879b6ffc7f3cdc8468b51beaaf2e3ffcf528161c8fd65f954570"

check_file_at "$SRC_SHA_WAVE" "go/internal/query/openapi/paths/cli/render.go" \
  "openapi/paths/cli/render.go" \
  "6cdc25b8204c86417dd8659f2416561e2032a5792424659aa50516563e7bbba2"

check_file_at "$SRC_SHA_WAVE" "go/internal/query/openapi/paths/cli/capture.go" \
  "openapi/paths/cli/capture.go" \
  "9760b71696292fb8d83b79580d4e65bf9cc1dde0537e63e9f51c173f199b5aab"

check_file_at "$SRC_SHA_WAVE" "go/internal/query/openapi/paths/cli/validate.go" \
  "openapi/paths/cli/validate.go" \
  "159f8c031d1dbf8579a951a452648d3f7a52ec753ca538e8121b7ff4ec339b7f"

check_file_at "$SRC_SHA_WAVE" "go/internal/query/openapi/paths/cli/compose.go" \
  "openapi/paths/cli/compose.go" \
  "ef7a8b98c253956ee5bb8575e73d9af05373d3cf899e59221eed5feb370421c6"

check_file_at "$SRC_SHA_WAVE" "go/internal/query/openapi/paths/search/ask.go" \
  "openapi/paths/search/ask.go" \
  "6d1640ad03ddfa351a4df611d6faee451b3403dc39d02dee893d7115a8eb5740"

check_file_at "$SRC_SHA_V0911" "go/internal/query/openapi/paths/service/intelligence_report.go" \
  "openapi/paths/service/intelligence_report.go" \
  "dab88e52d3a8e94b0d98a949e376ce56babfe4650c63a5fe82a27a5fbcae7362"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/routes.go" \
  "openapi/paths/auth/auth_providers.go" \
  "cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059" \
  "AuthProviders"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/admin_provider_configs.go" \
  "openapi/paths/auth/admin_provider_config_reads.go" \
  "b5944a34415f19b453a9ffe1b622f97f42b4c0c3dfe0b22790f3d5b54f17b550" \
  "AdminProviderConfigReads"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/routes.go" \
  "openapi/paths/status/api_router_openapi.go" \
  "9a9849cf815f4f6c98bd7b04bc4daf21ee12ff845fa9def177af05d11a94a071" \
  "OpenAPISpec"

# D3 admin/identity/recovery reads (Decision 5(c)): the six admin
# query POSTs are a line-verbatim subset of the pinned core admin.go
# (same file and pin as the recovery lane — admin.go is byte-identical
# at both pins, hash 26c76697...), and the invitations list GET is a
# line-verbatim subset of the pinned core routes.go (same file and pin
# as the D2 auth-providers subset). The 3 unpinned Admin GETs, the
# relay-only mutations, and the invitations create POST keep their own
# path keys there and stay out of these fragments, so no served key
# duplicates a relayed route — except the invitations key, which the
# served document carries get-only until D8 ports the POST.
check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/admin_queries.go" \
  "openapi/paths/status/admin_reads.go" \
  "85df5465a998b7053b42c778273a1f650f8d866746591a2e493817670bb7d0f7" \
  "AdminReads"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/routes.go" \
  "openapi/paths/auth/admin_invitations.go" \
  "cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059" \
  "AdminInvitations"

# D3 Gap 02 trio (satellite eshu-hq/eshu-api#70, core eshu-hq/eshu#10412
# merge 4a587431fd): the three versioned admission pins (unwired-seam
# style — version constant plus frozen method-set/shape contract test
# per pin), the two whole-file OpenAPI ports, and the tuning-report
# line-verbatim subset. admin.go is byte-identical at the recovery pin
# and the Gap 02 merge (same sha256), so the tuning gate pins that
# same whole-file hash.
check_file_at "$SRC_SHA_GAP02" "go/internal/query/admin/delta_union_completeness_read_admission.go" \
  "contracts/upstream/delta_union_completeness_read_admission.go" \
  "36ac5c63dd64c48a3985fd9645a70e3369908b2204d324eaae5ed0481e710c3e"

check_file_at "$SRC_SHA_GAP02" "go/internal/query/admin/delta_union_completeness_read_admission_contract_test.go" \
  "contracts/upstream/delta_union_completeness_read_admission_contract_test.go" \
  "dc6fdadc18352cec200e91f8c562e56345e336396c0b9aace560cfcd67996b61"

check_file_at "$SRC_SHA_GAP02" "go/internal/query/admin/reindex_progress_read_admission.go" \
  "contracts/upstream/reindex_progress_read_admission.go" \
  "dfdb95b3629722a488e60bf09f76c0dc02c7673905e1a5686ee1de908f520fba"

check_file_at "$SRC_SHA_GAP02" "go/internal/query/admin/reindex_progress_read_admission_contract_test.go" \
  "contracts/upstream/reindex_progress_read_admission_contract_test.go" \
  "990d173231923ae7f8789dccab296db9278c77b8cf1ca7cc4baf458d35c631a8"

check_file_at "$SRC_SHA_GAP02" "go/internal/query/admin/shared_projection_tuning_report_read_admission.go" \
  "contracts/upstream/shared_projection_tuning_report_read_admission.go" \
  "c1cc1ed0a10e2bdddc05fa9ca7b11304ed883a9ee5953aa6a227e0b983744d39"

check_file_at "$SRC_SHA_GAP02" "go/internal/query/admin/shared_projection_tuning_report_read_admission_contract_test.go" \
  "contracts/upstream/shared_projection_tuning_report_read_admission_contract_test.go" \
  "ef5b390bf4885124d246fefdeaa651f8a653ce6989a7785fa5952df635c541c4"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/delta_union_completeness.go" \
  "openapi/paths/status/delta_union_completeness.go" \
  "6597583f84080a7ad01fe1bb0f6e00fc2ffe89fc79e1a6e4ca4d302201f9c787"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/reindex_progress.go" \
  "openapi/paths/status/reindex_progress.go" \
  "2fb57834455c875d4b12310209a94d45b682306d8c1e28a34730c01005a9e155"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/admin.go" \
  "openapi/paths/status/admin_tuning_report.go" \
  "2b9935d0631766c479b05f4a4de936dec508631bcb0e0625a328e40eaf3f23cb" \
  "AdminTuningReport"

# Delta-union completeness local compute (satellite eshu-hq/eshu-api#169
# R2b, core go/apilib/v0.5.2 parent 2d6bff99): the core ACTIVE-side PG
# reader (internal/adminread/deltaunion.go reproduces its four
# statements byte for byte, TestDeltaUnionSQLMatchesUpstream) and the
# core route (api/delta_union_verdict.go reproduces its non-verdict
# shapes, TestDeltaUnionShapesMatchUpstream). Parity evidence only;
# neither copy is a build input.
check_file_at "$SRC_SHA_DELTAUNION" "go/internal/storage/postgres/delta_union_completeness.go" \
  "contracts/upstream/delta_union_completeness_postgres.go" \
  "23c314fe72476e0f834263a7e90cde01aa0457e750d9e1804267a47a1ff69fa7"

check_file_at "$SRC_SHA_V0922" "go/internal/query/admin/delta_union_completeness.go" \
  "contracts/upstream/delta_union_completeness_handler.go" \
  "82436c596b9d766e80c3daf63b6a124e4ba17dc72488147760716c2197c72008"

# Gap 04 Compare pin (satellite eshu-hq/eshu-api#72, core
# eshu-hq/eshu#10425 merge 3870181f): the versioned admission pin
# (unwired-seam style — version constant + frozen method-set
# contract test), recorded byte-identical satellite-side first. No
# termination rides this record: the Compare POST stays relay until
# the termination lane lands.
check_file_at "$SRC_SHA_COMPARE" "go/internal/query/compare/read_admission_contract_test.go" \
  "contracts/upstream/compare_read_admission_contract_test.go" \
  "0a394ea8c3230c1bc978bc6c4f86d15b058805a607e3d63d60ec9ea6f0521b1a"

# O2/O6 six pins (satellite eshu-hq/eshu-api#72, core origin/main
# 14a5bf8a52): the versioned admission pins (unwired-seam style —
# version constant + frozen method-set contract test per pin),
# recorded byte-identical satellite-side first. No termination rides
# this record: every leg stays on its current relay or tier-C lane
# until its termination lane lands.
check_file_at "$SRC_SHA_O2O6" "go/internal/query/auth/audit_append_admission_contract_test.go" \
  "contracts/upstream/audit_append_admission_contract_test.go" \
  "268a736ea8309f59244353f2f321192c3abbbd5a9b312d41c0e8558dc7c63581"

check_file_at "$SRC_SHA_O2O6" "go/internal/query/auth/read_admission_contract_test.go" \
  "contracts/upstream/sign_in_policy_read_admission_contract_test.go" \
  "f9ec1530119e00121ea313abfa29e679897867e806cf0161faa2a7f86e763eea"

check_file_at "$SRC_SHA_O2O6" "go/internal/query/metrics/read_admission_contract_test.go" \
  "contracts/upstream/metrics_read_admission_contract_test.go" \
  "c794f47ff10e15bfe8a5476516c6cb3c77b635b39d4a829bd3551f6c7e7301bd"

check_file_at "$SRC_SHA_O2O6" "go/internal/query/semanticsearch/read_admission_contract_test.go" \
  "contracts/upstream/semantic_search_read_admission_contract_test.go" \
  "63dcc3bbb35945cd65968acce51a30c164971a73680ce941cf351cb803767766"

check_file_at "$SRC_SHA_O2O6" "go/internal/query/terraform/drift/read_admission_contract_test.go" \
  "contracts/upstream/terraform_drift_read_admission_contract_test.go" \
  "964f85f275ce0fd7eda690200e679f2a0dd7115f7beb11a11b1da40124584c6c"

check_file_at "$SRC_SHA_O2O6" "go/internal/query/iac/read_admission_contract_test.go" \
  "contracts/upstream/iac_read_admission_contract_test.go" \
  "2454d431ed9f6f04cdd47d1e720d99b2a7dd9c4245ee6e2b05f6da236043b242"

# W3 supplemental IaCInventorySearchAdmission v0 pin
# (eshu-hq/eshu#10578): the resources candidate-page pin files are
# byte-identical to the supplemental merge, and every line of the
# wire-shapes excerpt appears verbatim in the pinned core file.
check_file_at "$SRC_SHA_W3SUPP" "go/internal/query/iac/search_admission.go" \
  "contracts/upstream/iac_search_admission.go" \
  "6eb951dee5a69224182904782ed7df9b951137b886ab355995a0e74d21214210"

check_file_at "$SRC_SHA_W3SUPP" "go/internal/query/iac/search_admission_contract_test.go" \
  "contracts/upstream/iac_search_admission_contract_test.go" \
  "f91dbfec5c0f87733962200309deb1c07252dfdae2e4930071118c7fd7859366"

check_file_at "$SRC_SHA_W3SUPP" "go/internal/query/iac/search_admission_external_test.go" \
  "contracts/upstream/iac_search_admission_external_test.go" \
  "8b2967a1e1ebc978ea4a2b4fb73b73e1c23bcb0e1d1bb806c4ad7c029aab12cb"

# D4 Native-next wave (Decision 5(c)): the CICD, Documentation, Infra,
# PackageRegistry, Repositories, Evidence, InvestigationWorkflows, and
# Playbooks fragments are byte-identical ports (whole-file) or
# line-verbatim subsets of the pinned core files at SRC_SHA_WAVE (every
# file below is byte-identical at the D2 wave pin and at origin/main,
# so no new source pin is minted — see docs/internal/provenance.md).
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/cicd/routes.go" \
  "openapi/paths/cicd/routes.go" \
  "0381d9453019679a89dbe2eeef95b6b0faf1a45ba0cc1a6256e4e9be548873cd"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/cicd/run_correlation_aggregate.go" \
  "openapi/paths/cicd/run_correlation_aggregate.go" \
  "773195b7a28e5f3ebb5555fccc628400df4db7deb2b791ba26d9fb52392677c5"

check_file_at "$SRC_SHA_V0922_POSTURE" "go/internal/query/openapi/paths/evidence/documentation.go" \
  "openapi/paths/evidence/documentation.go" \
  "822523ca73c1f0ae21c9b1933d72ac246a83044b40bbc35be0ff10a28901e49a"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/evidence/documentation_finding_aggregate.go" \
  "openapi/paths/evidence/documentation_finding_aggregate.go" \
  "71810b8fbc43f9f9ee8bd9d623a111126306289f2cf4fcbae4af8fc7a55d809c"

check_file_at "$SRC_SHA_WAVE" "go/internal/query/openapi/paths/evidence/bundle.go" \
  "openapi/paths/evidence/bundle.go" \
  "f62e158efa2734993c1fb4c3ecd8d0a5f24e36343937bba3048fa29b9b4b48a2"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/evidence/investigation_workflows.go" \
  "openapi/paths/evidence/investigation_workflows.go" \
  "5c8444eacc8ebbe50bb34344efe5113381f78a8f0d0bdec6eb1da5ad4c25fc26"

check_file_at "$SRC_SHA_V0924" "go/internal/query/openapi/paths/cloud/routes.go" \
  "openapi/paths/cloud/routes.go" \
  "3d9f43d4a4f393fb5fa2625712a38be5dc6983b2ce34a353853d93c4f0347128"

check_file_at "$SRC_SHA_V0924" "go/internal/query/openapi/paths/security/sg_rules.go" \
  "openapi/paths/security/sg_rules.go" \
  "62300951af5aa0cf14aaea53302578f7cb74c9cfd715e2985deca7376af2a4fd"

check_file_at "$SRC_SHA_V0924" "go/internal/query/openapi/paths/status/scope_retirement.go" \
  "openapi/paths/status/scope_retirement.go" \
  "191489544b30c3ae4f2789450000c651c4be56131baa9f53713e1e687ce478d8"

check_file_at "$SRC_SHA_V0926" "go/internal/query/openapi/paths/status/nvd_baseline_trip.go" \
  "openapi/paths/status/nvd_baseline_trip_close.go" \
  "cfa246859d9cd8557f881d4944c00e3e84eb50cee44238f558e0645d9e63f58c"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/cloud/dns_records.go" \
  "openapi/paths/cloud/dns_records.go" \
  "e1f58a68dcf038a531c0a2fe318092c6436a0857cec7129bd0a0341254af4a8a"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/iac/terraform_catalog.go" \
  "openapi/paths/iac/terraform_catalog.go" \
  "b9583918603aa8864d5be15cdbdf622a5eec53aca84d59d02bb1e95b610426a0"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/repository/deployed_infrastructure.go" \
  "openapi/paths/repository/deployed_infrastructure.go" \
  "2d7c8c9fbb825871bab7fb7d23112c7989e8b7233c933eb59f882279860abf51"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/deploy/config/routes.go" \
  "openapi/paths/deploy/config/routes.go" \
  "9820d2049e85dddb7c350e74322a5492ef9f79f321aa7e01d203ab72fd0ba37e"

check_file_at "$SRC_SHA_V0914" "go/internal/query/openapi/paths/security/toxic_combinations.go" \
  "openapi/paths/security/toxic_combinations.go" \
  "9ebfe22c55da671e54f1621ce5fe91ca837424fad660138e1573d71f00ff86cd"

check_file_at "$SRC_SHA_V0922_SECURITY_TRIAGE" "go/internal/query/openapi/paths/security/findings.go" \
  "openapi/paths/security/findings.go" \
  "44e77e1d3f6c0024e17fe96428d7660a99a6806751a60d8d0c729408610a0238"

check_file_at "$SRC_SHA_V0922_SECURITY_TRIAGE" "go/internal/query/openapi/paths/security/findings_summary.go" \
  "openapi/paths/security/findings_summary.go" \
  "32f3dd04d8873729431ba4bb604fddb5488ec4245bb1f9368471c91a919a1196"

check_file_at "$SRC_SHA_V0922_SECURITY_TRIAGE" "go/internal/query/openapi/paths/security/findings_coverage.go" \
  "openapi/paths/security/findings_coverage.go" \
  "aebbc5877acaa9b48f21168174a521cb5220daf447a087d402de37bb9ae8e803"

check_file_at "$SRC_SHA_V0922_SECURITY_TRIAGE" "go/internal/query/openapi/paths/security/cloudtrail_activity.go" \
  "openapi/paths/security/cloudtrail_activity.go" \
  "bcc01f7e557a4457651e8c00df217d773a63fbb208707755f15e631553904d12"

check_file_at "$SRC_SHA_V0914" "go/internal/query/openapi/paths/security/cve_correlation.go" \
  "openapi/paths/security/cve_correlation.go" \
  "19167bb70561d82e7d1121ec77c4cd79057145314f6a29afb0f4e83159214064"

check_file_at "$SRC_SHA_V0914" "go/internal/query/openapi/paths/security/posture.go" \
  "openapi/paths/security/posture.go" \
  "c1b8b877ece2d6e17ab78f431e2fa8549e2a96023992a9bbaaeba6b3c8a0369b"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/security/remediation.go" \
  "openapi/paths/security/remediation.go" \
  "2807d33a8c726af8876f4fd13389a9efd5eb4f5804354bc82fa63f802c936e4e"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/security/compute_posture.go" \
  "openapi/paths/security/compute_posture.go" \
  "125b6a0e366862e373ec859ca6b19e94ad2c9d0654d41663b74b17c32f3711c9"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/security/remediation_progress.go" \
  "openapi/paths/security/remediation_progress.go" \
  "a2b4b2ce1ff59b62871dadfe798bcaf2876c5278817c35ad4de567cefe7384eb"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/security/trusted_advisor.go" \
  "openapi/paths/security/trusted_advisor.go" \
  "055753be911602982fe500cec0c3c9e3ac0d935dc9168a681348a5bb3f8ef365"

check_file_at "$SRC_SHA_V0922_POSTURE" "go/internal/query/openapi/paths/security/network_groups.go" \
  "openapi/paths/security/network_groups.go" \
  "2debbac22060fbce036743ce01a97ef704bca0f5d436f44001591b2fe888ac62"

check_file_at "$SRC_SHA_V0922_POSTURE" "go/internal/query/openapi/paths/security/remediation_resources.go" \
  "openapi/paths/security/remediation_resources.go" \
  "bc3051f50cef0fba5a21d0c22702276c59d17957d092f54cf28c13861b876d57"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/infrastructure/kubernetes_live.go" \
  "openapi/paths/infrastructure/kubernetes_live.go" \
  "5cd665428bb32c690d1807afd1556870d05a7e1bf4604456d0d8385c431a8c06"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/impact/host_blast_radius.go" \
  "openapi/paths/impact/host_blast_radius.go" \
  "e2eab3a1c998815d5fa3872b43f1a8d01d1f091b742c8d1f093b9dd0840de3fe"

# The relationships catalog and edges path items moved upstream from
# infrastructure/routes.go into infrastructure/relationships.go at
# 527a1f832f68 (endpoint context fields on edges, verb paging on the
# catalog). The satellite mirrors that split:
#
#   - routes.go keeps the pinned core routes.go payload at
#     SRC_SHA_V0920_WAVE_C byte for byte, minus its relationships path
#     items (core payload lines 321-447, which the gate proves are exactly
#     the catalog and edges items) that relationships.go now carries.
#   - relationships.go carries two documented description-line updates for
#     #824 (the relationships catalog and edges routes answer the local
#     retryable 503 once the 30s wave request budget has expired,
#     including for a graph-deadline 504 produced at or after the budget
#     instant; a graph deadline under a live budget still answers 504). The
#     gate pins the core file's sha256 at SRC_SHA_V0922_POSTURE, proves the
#     pinned core carries the replaced sentence on both description lines
#     (Relationships payload lines 5 and 74), proves each dest line is
#     exactly that core line with the documented sentence substituted, and
#     proves every other payload line matches byte-for-byte.
infra_fragment_payload() {
  local const_name="$1" file="$2"
  awk -v open="const ${const_name} = \`" '$0 == open {flag=1;next} flag && /^`$/{exit} flag' "$file"
}

check_infra_routes_description_at() {
  local routes_sha="$SRC_SHA_V0920_WAVE_C"
  local fetched got_hash
  fetched="$(fetch_at "$routes_sha" "go/internal/query/openapi/paths/infrastructure/routes.go")"
  got_hash="$(sha256sum "$fetched" | cut -d' ' -f1)"
  if [[ "$got_hash" != "ec311f46e38dd7e6c4dc869906f4b159f8a5a40ac3dac7dbd1286ea025d2b1be" ]]; then
    echo "FAIL: go/internal/query/openapi/paths/infrastructure/routes.go at ${routes_sha} hash ${got_hash} != recorded ec311f46e38dd7e6c4dc869906f4b159f8a5a40ac3dac7dbd1286ea025d2b1be" >&2
    exit 1
  fi
  local dest_routes core_routes
  dest_routes="$(infra_fragment_payload Routes "${REPO_ROOT}/openapi/paths/infrastructure/routes.go")"
  core_routes="$(infra_fragment_payload Routes "$fetched")"
  if [[ -z "$dest_routes" || -z "$core_routes" ]]; then
    echo "FAIL: empty Routes payload in dest or pinned core source at ${routes_sha}" >&2
    exit 1
  fi
  if [[ "$(sed -n '321p' <<<"$core_routes")" != '    "/api/v0/relationships/catalog": {' ||
    "$(sed -n '375p' <<<"$core_routes")" != '    "/api/v0/relationships/edges": {' ||
    "$(wc -l <<<"$core_routes" | tr -d ' ')" != "447" ]]; then
    echo "FAIL: pinned core Routes payload at ${routes_sha} no longer ends with the catalog (321) and edges (375-447) items" >&2
    exit 1
  fi
  if ! diff <(printf '%s\n' "$dest_routes") <(sed -n '1,320p' <<<"$core_routes") > /dev/null; then
    echo "FAIL: dest Routes payload differs from pinned core payload lines 1-320 at ${routes_sha}" >&2
    diff <(printf '%s\n' "$dest_routes") <(sed -n '1,320p' <<<"$core_routes") >&2 || true
    exit 1
  fi
  echo "OK: openapi/paths/infrastructure/routes.go matches pinned core payload minus the relationships items"

  local rel_sha="$SRC_SHA_V0922_POSTURE"
  fetched="$(fetch_at "$rel_sha" "go/internal/query/openapi/paths/infrastructure/relationships.go")"
  got_hash="$(sha256sum "$fetched" | cut -d' ' -f1)"
  if [[ "$got_hash" != "1c7705699ab2167ca88017aebebf5068c242df6dc77e64b66540872b9953ab64" ]]; then
    echo "FAIL: go/internal/query/openapi/paths/infrastructure/relationships.go at ${rel_sha} hash ${got_hash} != recorded 1c7705699ab2167ca88017aebebf5068c242df6dc77e64b66540872b9953ab64" >&2
    exit 1
  fi
  local core_sentence='A graph read that exceeds its deadline answers 504.'
  local dest_sentence='A graph read that exceeds its deadline while the request budget is still live answers 504. When the 30s request budget itself has expired, the route instead answers the local retryable 503 backend_unavailable with reason timeout and Retry-After: 1, including for a graph-deadline 504 produced at or after the budget instant.'
  local dest_payload core_payload
  dest_payload="$(infra_fragment_payload Relationships "${REPO_ROOT}/openapi/paths/infrastructure/relationships.go")"
  core_payload="$(infra_fragment_payload Relationships "$fetched")"
  if [[ -z "$dest_payload" || -z "$core_payload" ]]; then
    echo "FAIL: empty Relationships payload in dest or pinned core source at ${rel_sha}" >&2
    exit 1
  fi
  local n core_line dest_line want_line
  for n in 5 74; do
    core_line="$(sed -n "${n}p" <<<"$core_payload")"
    dest_line="$(sed -n "${n}p" <<<"$dest_payload")"
    if [[ "$core_line" != *"$core_sentence"* ]]; then
      echo "FAIL: pinned core Relationships payload line ${n} at ${rel_sha} no longer carries the recorded 504 sentence" >&2
      exit 1
    fi
    want_line="${core_line/"$core_sentence"/"$dest_sentence"}"
    if [[ "$dest_line" != "$want_line" ]]; then
      echo "FAIL: dest Relationships payload line ${n} differs from the documented #824 description override" >&2
      exit 1
    fi
  done
  if ! diff <(awk 'NR!=5 && NR!=74' <<<"$dest_payload") <(awk 'NR!=5 && NR!=74' <<<"$core_payload") > /dev/null; then
    echo "FAIL: dest Relationships payload differs from pinned core source outside the documented description lines" >&2
    diff <(awk 'NR!=5 && NR!=74' <<<"$dest_payload") <(awk 'NR!=5 && NR!=74' <<<"$core_payload") >&2 || true
    exit 1
  fi
  echo "OK: openapi/paths/infrastructure/relationships.go matches pinned core source modulo the documented #824 descriptions"
}

check_infra_routes_description_at

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/infrastructure/resource_aggregate.go" \
  "openapi/paths/infrastructure/resource_aggregate.go" \
  "91d2a577c0dd19707a7572a5eb10cf62f176b275ae45aee39b88c383d757a2fd"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/repository/package_registry.go" \
  "openapi/paths/repository/package_registry.go" \
  "fc18559497be33f666c31a2c5689f5d399add215bcc46747216e755bbd9f73d7"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/repository/package_registry_aggregate.go" \
  "openapi/paths/repository/package_registry_aggregate.go" \
  "6fff130e013b5e3e131dbf7d7cd753af3673074a1aa696672ee9c919b05b19c1"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/repository/branches.go" \
  "openapi/paths/repository/branches.go" \
  "18bc2e2c346adfbbe1b565fb0b94a1c25ff907246bea90323e6d2c61b0be1f94"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/repository/stats_and_coverage.go" \
  "openapi/paths/repository/stats_and_coverage.go" \
  "07f280f533dcdec35fb6750f2d3c6fdd1c83a352e5891eda8436ef6a4aed7d66"

check_file_at "$SRC_SHA_WAVE" "go/internal/query/openapi/paths/repository/freshness.go" \
  "openapi/paths/repository/freshness.go" \
  "9b60537e00fea4e8c6b535b9359498c9c0ee9d912fedca52562c6f0bdae78c4a"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/catalog/playbooks.go" \
  "openapi/paths/catalog/playbooks.go" \
  "e62005ad20523acded3bcbc39e9a688e24f93db6631c22269c1a5c2b73883593"

# D4 subsets: the evidence routes entry ports whole since the coreserve
# v0.9.22 sync (core's admission-decisions 501 now refs the defined
# NotImplemented response, so the earlier dangling-ref omission is
# gone); the deployable-unit entry ports
# alone from the shared investigations file; the repository subset drops
# the mux-health entry (dest serves its own probe shape) and the
# schema-interpolated story entry (no line-verbatim port without a core
# import). Every remaining payload line is verbatim in the pinned file.
check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/evidence/routes.go" \
  "openapi/paths/evidence/evidence_routes.go" \
  "9ef619a911cafaf747b8abdcbf33af8bc06a049eb00158cd6a4bb20330adc072" \
  "EvidenceRoutes"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/evidence/investigations.go" \
  "openapi/paths/evidence/deployable_unit.go" \
  "1d0ada737aed67f3b09fd00cc47141dde7684ec65beda1ab883f370f590a3ac7" \
  "DeployableUnitPacket"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/repository/routes.go" \
  "openapi/paths/repository/repository_routes.go" \
  "c632c43c6ea93f1058f2594a2ee2571871630fd608525631fdcd826f27770348" \
  "RepositoryRoutes"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/repository/context.go" \
  "openapi/paths/repository/context.go" \
  "e596a38eda9e41bd4430ec65b8aa83912bd4f2f62b082d38ce0b779c1a92a2aa"

# The doc-UI shells ride their const openers (`const swaggerUIHTML =
# `<!doctype html>` in core): no standalone doctype line exists to
# line-match, so this gate compares the whole shell block instead. The
# dest const name is dest-owned; the block bytes after the opener must
# equal the pinned core block bytes exactly.
check_docui_shell_at() {
  local sha="$1" core_const="$2" dest_rel="$3" dest_const="$4"
  local fetched
  fetched="$(fetch_at "$sha" "go/internal/query/openapi/spec.go")"
  local got_hash
  got_hash="$(sha256sum "$fetched" | cut -d' ' -f1)"
  if [[ "$got_hash" != "6d721a03c27feb55720381ae3db8b40f8f4cc53f267a3830ff7cbcaff201ad80" ]]; then
    echo "FAIL: go/internal/query/openapi/spec.go at ${sha} hash ${got_hash} != recorded 6d721a03c27feb55720381ae3db8b40f8f4cc53f267a3830ff7cbcaff201ad80" >&2
    exit 1
  fi
  block_of() { # file, const opener: payload lines after the opener to the closing backtick
    awk -v c="$1" 'index($0, c)==1{flag=1; sub(/^[^\x60]*\x60/, ""); print; next} flag{print} flag && /^\x60$/ {exit}' "$2"
  }
  if ! cmp -s <(block_of "const ${core_const} = " "$fetched") <(block_of "const ${dest_const} = " "${REPO_ROOT}/${dest_rel}"); then
    echo "FAIL: ${dest_rel} ${dest_const} block differs from ${core_const} at ${sha}" >&2
    diff <(block_of "const ${core_const} = " "$fetched") <(block_of "const ${dest_const} = " "${REPO_ROOT}/${dest_rel}") >&2 || true
    exit 1
  fi
  echo "OK: ${dest_rel} ${dest_const} block identical to ${core_const} at ${sha}"
}

check_docui_shell_at "$SRC_SHA_WAVE" "swaggerUIHTML" \
  "api/routes_public.go" "leafbSwaggerUIShell"

check_docui_shell_at "$SRC_SHA_WAVE" "redocHTML" \
  "api/routes_public.go" "leafbReDocShell"

# Wave components (Decision 5(c)): every ported line of the D2 block in
# openapi/components.json — the parameters/ServiceName entry, the
# AdminProviderConfig and AdminProviderConfigWriteRequest schemas, and
# the Unauthorized and NotImplemented responses — must appear verbatim
# in its pinned component source. The served-spec LocalRefsResolve
# test independently requires the entries.
check_leafb_components_at() {
  local fail=0
  check_block() { # dest entry marker, src sha, src path
    local marker="$1" sha="$2" path="$3"
    local fetched
    fetched="$(fetch_at "$sha" "$path")"
    local block
    block="$(awk -v m="$marker" '$0 ~ m{flag=1} flag{print} flag && /^      \},?$/ && ++closes==1{exit}' "${REPO_ROOT}/openapi/components.json")"
    if [[ -z "$block" ]]; then
      echo "FAIL: no $marker block in openapi/components.json" >&2
      return 1
    fi
    # The block's first line rides the Go const opener in core (no
    # standalone line exists there), so it matches as a substring;
    # every following line must match whole-line. The served-spec
    # validity and LocalRefsResolve tests independently pin the entry
    # name and shape.
    local first=1
    while IFS= read -r line; do
      [[ -z "$line" ]] && continue
      if [[ "$first" == "1" ]]; then
        first=0
        if ! grep -qF -- "$line" "$fetched"; then
          echo "FAIL: components opener missing from ${path} at ${sha}: ${line}" >&2
          return 1
        fi
        continue
      fi
      if ! grep -qFx -- "$line" "$fetched"; then
        echo "FAIL: components line missing from ${path} at ${sha}: ${line}" >&2
        return 1
      fi
    done <<< "$block"
  }
  check_block '"ServiceName"' "$SRC_SHA_WAVE" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"AdminProviderConfig"' "$SRC_SHA_PROVIDERCONFIG" "go/internal/query/openapi/components_provider_configs.go" \
    || fail=1
  check_block '"AdminProviderConfigWriteRequest"' "$SRC_SHA_PROVIDERCONFIG" "go/internal/query/openapi/components_provider_configs.go" \
    || fail=1
  check_block '"Unauthorized"' "$SRC_SHA_WAVE" "go/internal/query/openapi/components_responses.go" \
    || fail=1
  check_block '"NotImplemented"' "$SRC_SHA_WAVE" "go/internal/query/openapi/components_responses.go" \
    || fail=1
  if [[ "$fail" != "0" ]]; then
    exit 1
  fi
  echo "OK: wave components lines all verbatim in pinned component sources"
}

check_leafb_components_at

# D4 wave components (Decision 5(c)): every ported line of the D4 block
# in openapi/components.json — the RepoId parameter, the
# CollectorReadinessEnvelope, Repository, RepositoryRef, CatalogWorkload,
# InvestigationEvidencePacket, Relationship, and ActiveWorkSource
# schemas, and the GatewayTimeout response — must appear verbatim in
# its pinned component source (same block rule as the D2 gate: the
# first line matches as a substring, every following line whole-line).
check_d4_components_at() {
  local fail=0
  check_block() { # dest entry marker, src sha, src path
    local marker="$1" sha="$2" path="$3"
    local fetched
    fetched="$(fetch_at "$sha" "$path")"
    local block
    block="$(awk -v m="$marker" '$0 ~ m{flag=1} flag{print} flag && /^      \},?$/ && ++closes==1{exit}' "${REPO_ROOT}/openapi/components.json")"
    if [[ -z "$block" ]]; then
      echo "FAIL: no $marker block in openapi/components.json" >&2
      return 1
    fi
    local first=1
    while IFS= read -r line; do
      [[ -z "$line" ]] && continue
      if [[ "$first" == "1" ]]; then
        first=0
        if ! grep -qF -- "$line" "$fetched"; then
          echo "FAIL: components opener missing from ${path} at ${sha}: ${line}" >&2
          return 1
        fi
        continue
      fi
      if ! grep -qFx -- "$line" "$fetched"; then
        echo "FAIL: components line missing from ${path} at ${sha}: ${line}" >&2
        return 1
      fi
    done <<< "$block"
  }
  check_block '"RepoId": {' "$SRC_SHA_WAVE" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"CollectorReadinessEnvelope": {' "$SRC_SHA_WAVE" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"Repository": {' "$SRC_SHA_V0920_WAVE_C" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"RepositoryRefConflictError": {' "$SRC_SHA_V0920_WAVE_C" "go/internal/query/openapi/components_repository_ref_conflict.go" \
    || fail=1
  check_block '"RepositoryRefConflict": {' "$SRC_SHA_V0920_WAVE_C" "go/internal/query/openapi/components_responses.go" \
    || fail=1
  check_block '"RepositoryRef": {' "$SRC_SHA_WAVE" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"CatalogWorkload": {' "$SRC_SHA_WAVE" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"InvestigationEvidencePacket": {' "$SRC_SHA_WAVE" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"Relationship": {' "$SRC_SHA_WAVE" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"ActiveWorkSource": {' "$SRC_SHA_WAVE" "go/internal/query/openapi/components_active_work_source.go" \
    || fail=1
  check_block '"GatewayTimeout": {' "$SRC_SHA_WAVE" "go/internal/query/openapi/components_responses.go" \
    || fail=1
  if [[ "$fail" != "0" ]]; then
    exit 1
  fi
  echo "OK: D4 components lines all verbatim in pinned component sources"
}

check_d4_components_at

# D6 Status + SupplyChain reads wave (Decision 5(c)): the wave
# fragments are byte-identical ports (whole-file) or line-verbatim
# subsets of the pinned core files at SRC_SHA_D6. The two finding
# fragments ride the dest-owned exported wrappers (ImpactFindings,
# ImpactExplain) over the core unexported consts, sharing the
# byte-identical runtime_context.go sibling; the status reads fragment
# ports only the seven lane entries, never a relayed key.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/collector_readiness.go" \
  "openapi/paths/status/collector_readiness.go" \
  "f56b9fdb88e2a23605b9df4b50c6e289c08e205aeb17a68be8b841f424c561bc"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/shared_shapes.go" \
  "openapi/paths/status/shared_shapes.go" \
  "9040181a6a5e1b3308a3fc53093c806f1b407f879340679913a7597ccd1ab457"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/operator_control_plane.go" \
  "openapi/paths/status/operator_control_plane.go" \
  "da199ca4d3b38bf8386959905b23e712b30f4161c1e9ef4f133ebce55a88c242"

check_file_at "$SRC_SHA_D6" "go/internal/query/openapi/paths/status/semantic.go" \
  "openapi/paths/status/semantic.go" \
  "c50a5391e3d765cdf3d40f9999eae33ffa1e1a299df455f81903af63272578da"

check_file_at "$SRC_SHA_D6" "go/internal/query/openapi/paths/freshness/causality.go" \
  "openapi/paths/freshness/causality.go" \
  "6409c05ee4b9c5078a7acabb12c3b783a297e2505a316f9b71d3bb2db5b0d3c2"

check_file_at "$SRC_SHA_D6" "go/internal/query/openapi/paths/supply/chain/runtime_context.go" \
  "openapi/paths/supply/chain/runtime_context.go" \
  "ec83120edab5d9b4d75622cc748d24c8f88f06036f8bc23e377a8b9830e6b83b"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/advisory_catalog.go" \
  "openapi/paths/supply/chain/advisory_catalog.go" \
  "50ba77a33fe3fe0be6b6497f8cee76981a8edef3819b00affe3fb54697ef8aea"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/advisory_evidence.go" \
  "openapi/paths/supply/chain/advisory_evidence.go" \
  "121596c478aed02fa97900a8bfb71a42baf14f98d67a0daf4b22e5d26fa0e868"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/container_images.go" \
  "openapi/paths/supply/chain/container_images.go" \
  "d7490402a80ba4d63dc6a7b3ae4833bb9f937d596c9e015418ebaa129b518ac8"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/container_image_identity_aggregate.go" \
  "openapi/paths/supply/chain/container_image_identity_aggregate.go" \
  "7eba63ac382526c56f58989eeb49f29be56d4d07f44219ae538c0bdd22aeee6a"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/impact_aggregate.go" \
  "openapi/paths/supply/chain/impact_aggregate.go" \
  "6e7a58e32f23745bcc39af435b416caef60c32bdef305d6e3d73e692bade880d"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/sbom_attestations.go" \
  "openapi/paths/supply/chain/sbom_attestations.go" \
  "72d9aecbbc125a4efceb0c65b01fd66f08b5a0daf28c7f4b668f94bc3d7ef023"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/sbom_attestation_attachment_aggregate.go" \
  "openapi/paths/supply/chain/sbom_attestation_attachment_aggregate.go" \
  "3b6a06bcf9a7212dee8aeea699bb0a1b4c1443bc0e5177c9a2e8442ce87d215f"

check_file_at "$SRC_SHA_V0920_READMODELS" "go/internal/query/openapi/paths/supply/chain/security_alerts.go" \
  "openapi/paths/supply/chain/security_alerts.go" \
  "98b3f2716e6b0d4868616aaf5e3bfdfe2f8641923abad3c43d8980d6175a4475"

# Migration 497 read-model fragments (eshu#12257/#12258/#12259).
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/readmodel_routes.go" \
  "openapi/paths/supply/chain/readmodel_routes.go" \
  "fd89b95b83769dcede01118d29e1a71d9c2aa76492eed1cae3e88da310145305"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/cicd/runs_deployments.go" \
  "openapi/paths/cicd/runs_deployments.go" \
  "f59741434a350238102f8845109f9575c3f9c398c0354014e2bc9fbb52a191dd"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/security_alert_aggregate.go" \
  "openapi/paths/supply/chain/security_alert_aggregate.go" \
  "f74c9937a22c0fc92b683bcc457cbb2767a3a5d9065acf58b16f8f5713c7e27a"

check_file_at "$SRC_SHA_D6" "go/internal/query/openapi/paths/supply/chain/vulnerability_scanner_contract.go" \
  "openapi/paths/supply/chain/vulnerability_scanner_contract.go" \
  "3dbfbc45e39e80ba183ee7f0a45acd40cf1cd0de596fdd99dff63420326a6ca8"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/routes.go" \
  "openapi/paths/status/status_reads.go" \
  "9a9849cf815f4f6c98bd7b04bc4daf21ee12ff845fa9def177af05d11a94a071" \
  "StatusReads"

# D6 phase-2 extra-port Status legs (eshu-hq/eshu#10405): the operations
# board is a whole-file byte-identical port at the merge commit; the
# index-status spellings ride a line-verbatim subset of the pinned core
# routes file (routes.go is byte-identical between the D6 pin and the
# phase-2 merge, so the file hash recurs — the gate still anchors each
# fragment at the phase-2 merge for provenance).
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/operations.go" \
  "openapi/paths/status/operations.go" \
  "7b54d44718d238f04beb38b6eb8d233a1feb29d1d5cd60db6d476a08a3397449"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/routes.go" \
  "openapi/paths/status/status_extra_reads.go" \
  "9a9849cf815f4f6c98bd7b04bc4daf21ee12ff845fa9def177af05d11a94a071" \
  "StatusExtraReads"
check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/index_legacy.go" \
  "openapi/paths/status/status_index_legacy.go" \
  "1d33e94bf6a5da39948cc5301ad0f2076153e9b7bbda94fc14905ba615a87b82" \
  "StatusIndexLegacy"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/impact_explain.go" \
  "openapi/paths/supply/chain/impact_explain.go" \
  "401fd62983d26b85e13b288f58359a9dc686c90aa860028aa85f49fb7cdccc30" \
  "ImpactExplain"

check_fragment_subset_named_at "$SRC_SHA_V0914" "go/internal/query/openapi/paths/supply/chain/impact_findings.go" \
  "openapi/paths/supply/chain/impact_findings.go" \
  "cea4f755c72c07000e47145abfee9af0919580fe149db1e45637a7032178da0a" \
  "ImpactFindings"

check_file_at "$SRC_SHA_V0910" "go/internal/query/openapi/paths/supply/chain/readiness_envelope.go" \
  "openapi/paths/supply/chain/readiness_envelope.go" \
  "e61408b3e20b13aff72d95b7b3273a22817ee34ade6e02a299bd077f9c4d320a"

check_d6_components_at() {
  local fail=0
  check_block() { # dest entry marker, src sha, src path
    local marker="$1" sha="$2" path="$3"
    local fetched
    fetched="$(fetch_at "$sha" "$path")"
    local block
    block="$(awk -v m="$marker" '$0 ~ m{flag=1} flag{print} flag && /^      \},?$/ && ++closes==1{exit}' "${REPO_ROOT}/openapi/components.json")"
    if [[ -z "$block" ]]; then
      echo "FAIL: no $marker block in openapi/components.json" >&2
      return 1
    fi
    local first=1
    while IFS= read -r line; do
      [[ -z "$line" ]] && continue
      if [[ "$first" == "1" ]]; then
        first=0
        if ! grep -qF -- "$line" "$fetched"; then
          echo "FAIL: components opener missing from ${path} at ${sha}: ${line}" >&2
          return 1
        fi
        continue
      fi
      if ! grep -qFx -- "$line" "$fetched"; then
        echo "FAIL: components line missing from ${path} at ${sha}: ${line}" >&2
        return 1
      fi
    done <<< "$block"
  }
  check_block '"CoordinatorSource": {' "$SRC_SHA_D6" "go/internal/query/openapi/components_active_work_source.go" \
    || fail=1
  check_block '"TerraformStateSource": {' "$SRC_SHA_D6" "go/internal/query/openapi/components_active_work_source.go" \
    || fail=1
  if [[ "$fail" != "0" ]]; then
    exit 1
  fi
  echo "OK: D6 components lines all verbatim in pinned component sources"
}

check_d6_components_at

check_d8_components_at() {
  local fail=0
  check_block() { # dest entry marker, src sha, src path
    local marker="$1" sha="$2" path="$3"
    local fetched
    fetched="$(fetch_at "$sha" "$path")"
    local block
    block="$(awk -v m="$marker" '$0 ~ m{flag=1} flag{print} flag && /^      \},?$/ && ++closes==1{exit}' "${REPO_ROOT}/openapi/components.json")"
    if [[ -z "$block" ]]; then
      echo "FAIL: no $marker block in openapi/components.json" >&2
      return 1
    fi
    local first=1
    while IFS= read -r line; do
      [[ -z "$line" ]] && continue
      if [[ "$first" == "1" ]]; then
        first=0
        if ! grep -qF -- "$line" "$fetched"; then
          echo "FAIL: components opener missing from ${path} at ${sha}: ${line}" >&2
          return 1
        fi
        continue
      fi
      if ! grep -qFx -- "$line" "$fetched"; then
        echo "FAIL: components line missing from ${path} at ${sha}: ${line}" >&2
        return 1
      fi
    done <<< "$block"
  }
  check_block '"LocalIdentityBootstrapRequest": {' "$SRC_SHA_D8" "go/internal/query/openapi/components_local_identity.go" \
    || fail=1
  check_block '"LocalIdentityLoginRequest": {' "$SRC_SHA_D8" "go/internal/query/openapi/components_local_identity.go" \
    || fail=1
  check_block '"LocalIdentityInvitationRequest": {' "$SRC_SHA_D8" "go/internal/query/openapi/components_local_identity.go" \
    || fail=1
  check_block '"LocalIdentityInvitationAcceptanceRequest": {' "$SRC_SHA_D8" "go/internal/query/openapi/components_local_identity.go" \
    || fail=1
  check_block '"LocalIdentityPasswordRotationRequest": {' "$SRC_SHA_D8" "go/internal/query/openapi/components_local_identity.go" \
    || fail=1
  check_block '"LocalIdentityBreakGlassRequest": {' "$SRC_SHA_D8" "go/internal/query/openapi/components_local_identity.go" \
    || fail=1
  check_block '"LocalIdentityAPITokenCreateRequest": {' "$SRC_SHA_D8" "go/internal/query/openapi/components_local_identity.go" \
    || fail=1
  check_block '"LocalIdentityAPITokenResponse": {' "$SRC_SHA_D8" "go/internal/query/openapi/components_local_identity.go" \
    || fail=1
  check_block '"LocalIdentitySessionResponse": {' "$SRC_SHA_D8" "go/internal/query/openapi/components_local_identity.go" \
    || fail=1
  check_block '"BrowserSessionAuth": {' "$SRC_SHA_D8" "go/internal/query/openapi/components_workload_session.go" \
    || fail=1
  check_block '"BrowserSessionResponse": {' "$SRC_SHA_D8" "go/internal/query/openapi/components_workload_session.go" \
    || fail=1
  if [[ "$fail" != "0" ]]; then
    exit 1
  fi
  echo "OK: D8 components lines all verbatim in pinned component sources"
}

check_d8_components_at

# Wave-2 Content wave (Decision 5(c)): the two schemas the lane
# entries reference, ported line-verbatim into the shared components
# block — FileContent and EntityContent from components.go.
check_content_components_at() {
  local fail=0
  check_block() { # dest entry marker, src sha, src path
    local marker="$1" sha="$2" path="$3"
    local fetched
    fetched="$(fetch_at "$sha" "$path")"
    local block
    block="$(awk -v m="$marker" '$0 ~ m{flag=1} flag{print} flag && /^      \},?$/ && ++closes==1{exit}' "${REPO_ROOT}/openapi/components.json")"
    if [[ -z "$block" ]]; then
      echo "FAIL: no $marker block in openapi/components.json" >&2
      return 1
    fi
    local first=1
    while IFS= read -r line; do
      [[ -z "$line" ]] && continue
      if [[ "$first" == "1" ]]; then
        first=0
        if ! grep -qF -- "$line" "$fetched"; then
          echo "FAIL: components opener missing from ${path} at ${sha}: ${line}" >&2
          return 1
        fi
        continue
      fi
      if ! grep -qFx -- "$line" "$fetched"; then
        echo "FAIL: components line missing from ${path} at ${sha}: ${line}" >&2
        return 1
      fi
    done <<< "$block"
  }
  check_block '"FileContent": {' "$SRC_SHA_WAVE2_CONTENT" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"EntityContent": {' "$SRC_SHA_WAVE2_CONTENT" "go/internal/query/openapi/components.go" \
    || fail=1
  # W4 search schemas the ported entries reference (satellite
  # eshu-hq/eshu-api#111): the entity-search response with its rank
  # walk, and the rank-cursor conflict response. Each dest block must
  # appear verbatim in its pinned core source at the W4 base.
  check_block '"EntityContentSearchResponse": {' "$SRC_SHA_W4" "go/internal/query/openapi/components_entity_search.go" \
    || fail=1
  check_block '"RankWalk": {' "$SRC_SHA_W4" "go/internal/query/openapi/components_rank_walk.go" \
    || fail=1
  check_block '"RankCursorConflict": {' "$SRC_SHA_W4" "go/internal/query/openapi/components_responses.go" \
    || fail=1
  if [[ "$fail" != "0" ]]; then
    exit 1
  fi
  echo "OK: Content components lines all verbatim in pinned component sources"
}

check_content_components_at

# Wire-shape excerpt: every vendored line must appear verbatim in at
# least one of the pinned source files (whole-line match,
# order-insensitive).
check_excerpt() {
  local dest_rel="$1"
  shift
  local excerpt_ok=1
  while IFS= read -r line; do
    [[ -z "$line" ]] && continue
    local found=0
    for src_path in "$@"; do
      local excerpt_src
      excerpt_src="$(fetch "$src_path")"
      if grep -qFx -- "$line" "$excerpt_src"; then
        found=1
        break
      fi
    done
    if [[ "$found" != "1" ]]; then
      echo "FAIL: excerpt line missing from pinned sources: ${line}" >&2
      excerpt_ok=0
    fi
  done < "${REPO_ROOT}/${dest_rel}"
  if [[ "$excerpt_ok" != "1" ]]; then
    exit 1
  fi
  echo "OK: ${dest_rel} lines all present in pinned sources"
}

check_excerpt "contracts/upstream/suppression-wire-shapes.txt" \
  "go/internal/query/supply/chain/suppression_mutation.go"

check_excerpt "contracts/upstream/terminal-failure-wire-shapes.txt" \
  "go/internal/query/admin/acknowledgement/admission.go" \
  "go/internal/query/admin/acknowledgement/handler.go"

check_excerpt "contracts/upstream/replay-ledger-wire-shapes.txt" \
  "go/internal/query/admin/acknowledgement/admission.go" \
  "go/internal/query/admin/acknowledgement/handler.go"

check_excerpt "contracts/upstream/sign-in-wire-shapes.txt" \
  "go/internal/query/sign_in_policy_types.go" \
  "go/internal/query/sign_in_policy_mutations.go"

check_excerpt_at() {
  local sha="$1" dest_rel="$2"
  shift 2
  local excerpt_ok=1
  while IFS= read -r line; do
    [[ -z "$line" ]] && continue
    local found=0
    for src_path in "$@"; do
      local excerpt_src
      excerpt_src="$(fetch_at "$sha" "$src_path")"
      if grep -qFx -- "$line" "$excerpt_src"; then
        found=1
        break
      fi
    done
    if [[ "$found" != "1" ]]; then
      echo "FAIL: excerpt line missing from pinned sources at ${sha}: ${line}" >&2
      excerpt_ok=0
    fi
  done < "${REPO_ROOT}/${dest_rel}"
  if [[ "$excerpt_ok" != "1" ]]; then
    exit 1
  fi
  echo "OK: ${dest_rel} lines all present in pinned sources at ${sha}"
}

check_excerpt_at "$SRC_SHA_MAIN" "contracts/upstream/retirement-wire-shapes.txt" \
  "go/internal/query/admin/retirement/admission.go" \
  "go/internal/query/admin/retirement/handler.go"

check_excerpt_at "$SRC_SHA_MAIN" "contracts/upstream/admin-identity-wire-shapes.txt" \
  "go/internal/query/admin/identity/admission.go" \
  "go/internal/query/admin/identity/types.go" \
  "go/internal/query/admin/identity/mutations.go"

check_excerpt_at "$SRC_SHA_SETUP" "contracts/upstream/setup-wire-shapes.txt" \
  "go/internal/query/setup_types.go"

check_excerpt_at "$SRC_SHA_PROVIDERCONFIG" "contracts/upstream/provider-config-wire-shapes.txt" \
  "go/internal/query/admin/provider/config/admission.go" \
  "go/internal/query/admin/provider/config/types.go" \
  "go/internal/query/admin/provider/config/mutations.go" \
  "go/internal/query/admin/provider/config/audit.go"

check_excerpt_at "$SRC_SHA_AUTHLOGIN" "contracts/upstream/oidc-login-wire-shapes.txt" \
  "go/internal/query/oidc_login_handler.go" \
  "go/cmd/api/oidc_login.go"

# D9 OIDC-login wave: the same excerpt re-anchored at the fresh wave
# SHA (byte-identical sources — re-anchor, no content change). The
# GitHub/SAML excerpts stay at their stale anchors until their own
# sequential lanes.
check_excerpt_at "$SRC_SHA_D9" "contracts/upstream/oidc-login-wire-shapes.txt" \
  "go/internal/query/oidc_login_handler.go" \
  "go/cmd/api/oidc_login.go"

# D9 GitHub-login wave: the same excerpt re-anchored at the fresh wave
# SHA (byte-identical sources — re-anchor, no content change). The SAML
# excerpt stays at its stale anchor until its own sequential lane.
check_excerpt_at "$SRC_SHA_D9_GITHUB" "contracts/upstream/github-login-wire-shapes.txt" \
  "go/internal/query/github_login_handler.go" \
  "go/cmd/api/github_login.go"

check_excerpt_at "$SRC_SHA_AUTHLOGIN" "contracts/upstream/github-login-wire-shapes.txt" \
  "go/internal/query/github_login_handler.go" \
  "go/cmd/api/github_login.go"

check_excerpt_at "$SRC_SHA_SAMLLOGIN" "contracts/upstream/saml-login-wire-shapes.txt" \
  "go/internal/query/saml_admission.go" \
  "go/internal/query/saml_handler.go"

# D9 SAML-login wave: the same excerpt re-anchored at the fresh wave
# SHA (byte-identical sources — re-anchor, no content change).
check_excerpt_at "$SRC_SHA_D9_SAML" "contracts/upstream/saml-login-wire-shapes.txt" \
  "go/internal/query/saml_admission.go" \
  "go/internal/query/saml_handler.go"

check_excerpt_at "$SRC_SHA_RECOVERY" "contracts/upstream/recovery-wire-shapes.txt" \
  "go/internal/query/admin/recovery_admission.go" \
  "go/internal/query/admin/handler.go"

# Retire-unclaimed writer pin (eshu-hq/eshu#10583): the admission shape
# excerpt, line-verbatim from the pin, handler, and mount sources at
# the merge commit.
check_excerpt_at "$SRC_SHA_RETIREUNCLAIMED" "contracts/upstream/retire-unclaimed-wire-shapes.txt" \
  "go/internal/query/admin/retire_unclaimed_admission.go" \
  "go/internal/query/admin/retire_unclaimed.go" \
  "go/internal/query/admin/handler.go"

check_excerpt_at "$SRC_SHA_D1" "contracts/upstream/admin-read-wire-shapes.txt" \
  "go/internal/query/admin/read_admission.go" \
  "go/internal/query/admin/handler.go"

check_excerpt_at "$SRC_SHA_D1" "contracts/upstream/admin-identity-read-wire-shapes.txt" \
  "go/internal/query/admin/identity/read_admission.go" \
  "go/internal/query/admin/identity/governance_audit_read_admission.go" \
  "go/internal/query/admin/identity/types.go"

check_excerpt_at "$SRC_SHA_D1" "contracts/upstream/terminal-failure-read-wire-shapes.txt" \
  "go/internal/query/admin/acknowledgement/terminal_failure_read_admission.go"

check_excerpt_at "$SRC_SHA_GAP02" "contracts/upstream/admin-trio-read-wire-shapes.txt" \
  "go/internal/query/admin/delta_union_completeness_read_admission.go" \
  "go/internal/query/admin/reindex_progress_read_admission.go" \
  "go/internal/query/admin/shared_projection_tuning_report_read_admission.go" \
  "go/internal/query/admin/handler.go"

# Gap 04 Compare pin (eshu-hq/eshu#10425): the admission shape
# excerpt, line-verbatim from the pin file at the merge commit.
check_excerpt_at "$SRC_SHA_COMPARE" "contracts/upstream/compare-read-wire-shapes.txt" \
  "go/internal/query/compare/read_admission.go"

# O2/O6 six pins (core origin/main 14a5bf8a52): the admission shape
# excerpts, line-verbatim from the pin files at the record commit.
check_excerpt_at "$SRC_SHA_O2O6" "contracts/upstream/audit-append-wire-shapes.txt" \
  "go/internal/query/auth/audit_append_admission.go"

check_excerpt_at "$SRC_SHA_O2O6" "contracts/upstream/sign-in-policy-read-wire-shapes.txt" \
  "go/internal/query/auth/read_admission.go"

check_excerpt_at "$SRC_SHA_O2O6" "contracts/upstream/metrics-read-wire-shapes.txt" \
  "go/internal/query/metrics/read_admission.go"

check_excerpt_at "$SRC_SHA_O2O6" "contracts/upstream/semantic-search-read-wire-shapes.txt" \
  "go/internal/query/semanticsearch/read_admission.go"

check_excerpt_at "$SRC_SHA_O2O6" "contracts/upstream/terraform-drift-read-wire-shapes.txt" \
  "go/internal/query/terraform/drift/read_admission.go"

check_excerpt_at "$SRC_SHA_O2O6" "contracts/upstream/iac-read-wire-shapes.txt" \
  "go/internal/query/iac/read_admission.go"

check_excerpt_at "$SRC_SHA_D6" "contracts/upstream/status-read-wire-shapes.txt" \
  "go/internal/status/read_admission.go" \
  "go/internal/status/report.go"

check_excerpt_at "$SRC_SHA_D6" "contracts/upstream/supply-chain-read-wire-shapes.txt" \
  "go/internal/query/supply/chain/supply_read_admission.go"

# D6 phase-2 extra-port Status pin (eshu-hq/eshu#10405): the admission
# shape excerpt, line-verbatim from the pin file at the merge commit.
check_excerpt_at "$SRC_SHA_STATUS_EXTRA" "contracts/upstream/status-extra-read-wire-shapes.txt" \
  "go/internal/query/status_extra_read_admission.go"

# Wave-1 Freshness pin (eshu-hq/eshu#10494): the admission shape
# excerpt, line-verbatim from the pin file at the merge commit — the
# version const stanza plus the three re-declared method signatures.
check_excerpt_at "$SRC_SHA_WAVE1" "contracts/upstream/freshness-read-wire-shapes.txt" \
  "go/internal/query/freshness/read_admission.go"

# Wave-2 Content point-read pin (eshu-hq/eshu#10504): the admission
# shape excerpt, line-verbatim from the pin file at the merge commit —
# the version const stanza plus the three re-declared method
# signatures.
check_excerpt_at "$SRC_SHA_WAVE2_CONTENT" "contracts/upstream/content-point-read-wire-shapes.txt" \
  "go/internal/query/content_read_admission.go"

# W6a Code-flow pin (eshu-hq/eshu#10552): the admission shape excerpt,
# line-verbatim from the pin file at the merge commit — the version
# const stanza plus the one re-declared method signature.
check_excerpt_at "$SRC_SHA_W6A" "contracts/upstream/code-flow-read-wire-shapes.txt" \
  "go/internal/query/codequery/code_flow_read_admission.go"
# W4 search pins (eshu-hq/eshu#10540, recorded at the verified HEAD):
# the two minted v0 pins, byte-identical to the record base. The pins
# were minted at 330828359a; the content pin carries a post-merge
# instruments delta at the record base (constructor gains
# *telemetry.Instruments, recorded in contracts/
# content-search-read-admission.md), disclosed not silently assumed.
check_file_at "$SRC_SHA_W4" "contracts/content-search-read-admission.md" \
  "contracts/content-search-read-admission.md" \
  "2c955bdc2c95e079928e4b18189411e06fc11db9ce3dddd1b069c396ff922d3f"

check_file_at "$SRC_SHA_W4" "contracts/code-search-read-admission.md" \
  "contracts/code-search-read-admission.md" \
  "6a41f16e5f7705c51153956cbda903b196426a349e10fd40ceea0aec363b7ef0"

check_file_at "$SRC_SHA_V099" "go/internal/query/content_search_read_admission_contract_test.go" \
  "contracts/upstream/content_search_read_admission_contract_test.go" \
  "9704ec2a87a1e45bd11603d072247f280ab71f472e6d50763d09c6b26a08a986"

check_file_at "$SRC_SHA_W4" "go/internal/query/code_search_read_admission_contract_test.go" \
  "contracts/upstream/code_search_read_admission_contract_test.go" \
  "b25093f073a59b16a423d716fc1235b461dd995c51b8ed0ce217ee7060e71b79"

# W4 search-pin admission shape excerpts, line-verbatim from the pin
# files (content bumped to v1 at b0ace498de8c, 12 content methods; code
# stays v0 at SRC_SHA_W4, 9 code methods).
check_excerpt_at "$SRC_SHA_V099" "contracts/upstream/content-search-read-wire-shapes.txt" \
  "go/internal/query/content_search_read_admission.go"

check_excerpt_at "$SRC_SHA_W4" "contracts/upstream/code-search-read-wire-shapes.txt" \
  "go/internal/query/code_search_read_admission.go"

# W8a new pins (satellite eshu-hq/eshu-api#100): the admission shape
# excerpts, line-verbatim from the pin files at the W8a core HEAD.
check_excerpt_at "$SRC_SHA_W8A" "contracts/upstream/secretsiam-read-wire-shapes.txt" \
  "go/internal/query/secrets/read_admission.go"

check_excerpt_at "$SRC_SHA_W8A" "contracts/upstream/status-governance-read-wire-shapes.txt" \
  "go/internal/query/status_governance_read_admission.go"

check_excerpt_at "$SRC_SHA_W8A" "contracts/upstream/status-hosted-readiness-read-wire-shapes.txt" \
  "go/internal/query/status_hosted_readiness_read_admission.go"

# W8a re-verification at the W8a core HEAD (satellite
# eshu-hq/eshu-api#100, D13 tracker eshu-hq/eshu#10491): the five
# already-recorded pins plus StatusReadAdmission v0 and Compare prove
# byte-identity again at e504e328a7 in-lane — zero commits touch any
# pin file between its merge and the W8a HEAD, and these lines gate
# that standing in CI instead of asserting it.
check_excerpt_at "$SRC_SHA_W8A" "contracts/upstream/iac-read-wire-shapes.txt" \
  "go/internal/query/iac/read_admission.go"

# W3 supplemental IaCInventorySearchAdmission v0 pin
# (eshu-hq/eshu#10578): every line of the supplemental wire-shapes
# excerpt appears verbatim in the pinned core file.
check_excerpt_at "$SRC_SHA_W3SUPP" "contracts/upstream/iac-search-wire-shapes.txt" \
  "go/internal/query/iac/search_admission.go"

check_excerpt_at "$SRC_SHA_W8A" "contracts/upstream/metrics-read-wire-shapes.txt" \
  "go/internal/query/metrics/read_admission.go"

check_excerpt_at "$SRC_SHA_W8A" "contracts/upstream/semantic-search-read-wire-shapes.txt" \
  "go/internal/query/semanticsearch/read_admission.go"

check_excerpt_at "$SRC_SHA_W8A" "contracts/upstream/terraform-drift-read-wire-shapes.txt" \
  "go/internal/query/terraform/drift/read_admission.go"

check_excerpt_at "$SRC_SHA_W8A" "contracts/upstream/compare-read-wire-shapes.txt" \
  "go/internal/query/compare/read_admission.go"

check_excerpt_at "$SRC_SHA_W8A" "contracts/upstream/status-read-wire-shapes.txt" \
  "go/internal/status/read_admission.go" \
  "go/internal/status/report.go"

# Satellite Wave-4 Drift termination (eshu-hq/eshu-api#117): the
# CloudRuntimeDriftReadAdmission v0 pin, minted core-side W8b tier-1
# (unwired, arbiter-approved). The vendored contract test is
# byte-identical at the mint commit; the wire-shapes excerpt carries
# the version const stanza plus the two re-declared method signatures,
# line-verbatim from the pin file.
check_file_at "$SRC_SHA_DRIFT" "go/internal/query/cloud_runtime_drift_read_admission_contract_test.go" \
  "contracts/upstream/cloud_runtime_drift_read_admission_contract_test.go" \
  "89f313bdbe8ed6073d2ee68cfd29dc16b4931efb58a8ae06c965b5774f24ce77"

check_excerpt_at "$SRC_SHA_DRIFT" "contracts/upstream/cloud-runtime-drift-read-wire-shapes.txt" \
  "go/internal/query/cloud_runtime_drift_read_admission.go"

# Satellite Wave-5 dead-route termination (eshu-hq/eshu-api#119): the
# IaCDeadContentAdmission v0 dual pin, minted core-side W8b tier-1
# (unwired, arbiter-approved). The vendored contract test and external
# servability test are byte-identical at the merge commit; the
# wire-shapes excerpt carries the version const stanza, the
# four-method interface, the ContentStore mirror assertion, and the
# surrounding contract comment, line-verbatim from the pin file.
check_file_at "$SRC_SHA_DEAD" "go/internal/query/iac/dead_content_admission.go" \
  "contracts/upstream/iac_dead_content_admission.go" \
  "a3da56bbe6f60803a5c372b2918f537d80dc1cb53e7fc6177e034a4a2f3ab0cd"

check_file_at "$SRC_SHA_DEAD" "go/internal/query/iac/dead_content_admission_contract_test.go" \
  "contracts/upstream/iac_dead_content_admission_contract_test.go" \
  "adba362c286cb18bd4e6a37fd330d4b7c4e3baed553fb0249949b887c5136118"

check_file_at "$SRC_SHA_DEAD" "go/internal/query/iac/dead_content_admission_external_test.go" \
  "contracts/upstream/iac_dead_content_admission_external_test.go" \
  "0ef8b3a882c2476ab7da11a679dd6b055c23f8d2810664cc36e8db161154ac11"

check_excerpt_at "$SRC_SHA_DEAD" "contracts/upstream/iac-dead-content-wire-shapes.txt" \
  "go/internal/query/iac/dead_content_admission.go"

# Satellite Wave-7 G-a termination (eshu-hq/eshu-api#121): the
# CodeGraphReadAdmission v0 pin, minted core-side (unwired,
# arbiter-approved SPLIT). The vendored pin and contract test are
# byte-identical at the merge commit; the wire-shapes excerpt carries
# the version const stanza, the in-scope route list, the 3-method
# interface, the GraphQuery/ContentStore mirror assertion, and the
# surrounding contract comment, line-verbatim from the pin file.
check_file_at "$SRC_SHA_GRAPH" "go/internal/query/codequery/code_graph_read_admission.go" \
  "contracts/upstream/code_graph_read_admission.go" \
  "1ef71affe095a4fa9ca4732f6cff28601e159b6e26c21c1acb0ae864511fbeac"

check_file_at "$SRC_SHA_GRAPH" "go/internal/query/codequery/code_graph_read_admission_contract_test.go" \
  "contracts/upstream/code_graph_read_admission_contract_test.go" \
  "d0a621c8d1d4ca4d809a5ce6acd9512cca651ee6efe9497b884f754e6de403ae"

check_excerpt_at "$SRC_SHA_GRAPH" "contracts/upstream/code-graph-read-wire-shapes.txt" \
  "go/internal/query/codequery/code_graph_read_admission.go"

# Satellite dead-code termination (eshu-hq/eshu-api#124): the
# CodeDeadCodeReadAdmission v0 pin, minted core-side (unwired,
# arbiter-approved SUPPLEMENTAL-PIN-OWED). The vendored pin and contract
# test are byte-identical at the merge commit; the wire-shapes excerpt
# carries the version const stanza, the in-scope route list, the
# 14-method interface, the GraphQuery/ContentReader witness assertion,
# and the surrounding contract comment, line-verbatim from the pin file.
check_file_at "$SRC_SHA_DEADCODE" "go/internal/query/code_dead_code_read_admission.go" \
  "contracts/upstream/code_dead_code_read_admission.go" \
  "7d6eeabbfa32f1b2d15adc30fd6baaf0fc1444dceb593dd1d6cf759fd96c827f"

check_file_at "$SRC_SHA_DEADCODE" "go/internal/query/code_dead_code_read_admission_contract_test.go" \
  "contracts/upstream/code_dead_code_read_admission_contract_test.go" \
  "60c46df6c641a9d92734fce91ce28ca58ca5d77af088f851d685285976f07f46"

check_excerpt_at "$SRC_SHA_DEADCODE" "contracts/upstream/code-dead-code-read-wire-shapes.txt" \
  "go/internal/query/code_dead_code_read_admission.go"
# Satellite divergence termination (eshu-hq/eshu-api#125): the
# CodeDivergenceReadAdmission v0 pin, minted core-side (unwired,
# arbiter-approved supplemental). The vendored pin and contract test
# are byte-identical at the merge commit; the wire-shapes excerpt
# carries the version const stanza, the in-scope route list, the
# 6-method interface, the divergenceStore/GraphQuery mirror
# assertion, and the surrounding contract comment, line-verbatim from
# the pin file.
check_file_at "$SRC_SHA_DIVERGENCE" "go/internal/query/codequery/code_divergence_read_admission.go" \
  "contracts/upstream/code_divergence_read_admission.go" \
  "e908040b95cce2b5ecebb493c92f5b9e80fd9d0a808d1ef05a7776db09af47fe"

check_file_at "$SRC_SHA_DIVERGENCE" "go/internal/query/codequery/code_divergence_read_admission_contract_test.go" \
  "contracts/upstream/code_divergence_read_admission_contract_test.go" \
  "8dd39b6d041e797dbc68f8e45732eae1c6d3fed3f90d2b7d614a139ffaad675a"

check_excerpt_at "$SRC_SHA_DIVERGENCE" "contracts/upstream/code-divergence-read-wire-shapes.txt" \
  "go/internal/query/codequery/code_divergence_read_admission.go"

# Satellite G-b relationships termination (eshu-hq/eshu-api#122): the
# CodeRelationshipReadAdmission v0 pin, minted core-side (unwired,
# arbiter SUFFICIENT ruling, grant reads IN). The vendored pin and
# contract test are byte-identical at the merge commit; the
# wire-shapes excerpt carries the version const stanza, the in-scope
# route list, the 17-method interface, the GraphQuery/ContentStore
# plus grant-ports mirror assertion, and the surrounding contract
# comment, line-verbatim from the pin file.
check_file_at "$SRC_SHA_RELATIONSHIPS" "go/internal/query/codequery/code_relationships_read_admission.go" \
  "contracts/upstream/code_relationships_read_admission.go" \
  "8ff8d761f402ff97848f1524ae705c3f59f9ba6085bd772ffcf315044726d166"

check_file_at "$SRC_SHA_RELATIONSHIPS" "go/internal/query/codequery/code_relationships_read_admission_contract_test.go" \
  "contracts/upstream/code_relationships_read_admission_contract_test.go" \
  "421ec9bdbee33bb303573d64d4784d0d9c9a04b67001b800a578cb0b940d9245"

check_excerpt_at "$SRC_SHA_RELATIONSHIPS" "contracts/upstream/code-relationships-read-wire-shapes.txt" \
  "go/internal/query/codequery/code_relationships_read_admission.go"

# Satellite W8b-narrow termination (eshu-hq/eshu-api#101): the fourteen
# narrow pins, minted core-side (unwired, arbiter
# SUPPLEMENTAL-PIN-OWED rulings). Each vendored port plus its frozen
# method-set contract test is byte-identical at the core HEAD; each
# wire-shapes excerpt carries the version-const stanza, the in-scope
# route list, the interface, and the surrounding contract comment,
# line-verbatim from the pin file. SemanticEvidence covers BOTH
# semantic GETs.
check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/kubernetes/correlation_read_admission.go" \
  "contracts/upstream/kubernetes_correlation_read_admission.go" \
  "177f03166de0f17a0d31047c859d4b7f93df170b17a32ac58671721f927beea1"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/kubernetes/correlation_read_admission_contract_test.go" \
  "contracts/upstream/kubernetes_correlation_read_admission_contract_test.go" \
  "f333cae438a363a9f1a30629a117c3ed4930f4bb070ba3912dbd58523e078dc2"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/kubernetes-correlation-read-wire-shapes.txt" \
  "go/internal/query/kubernetes/correlation_read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/observability/coverage/correlation_read_admission.go" \
  "contracts/upstream/observability_coverage_correlation_read_admission.go" \
  "77d9f61a355ae021fed5f825dab0380edee7604782b7e936ce184825418fc8df"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/observability/coverage/correlation_read_admission_contract_test.go" \
  "contracts/upstream/observability_coverage_correlation_read_admission_contract_test.go" \
  "84e662c3577fb78f4a2193af12ab3904ac4be766f1236656469ad0407fafb794"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/observability-coverage-correlation-read-wire-shapes.txt" \
  "go/internal/query/observability/coverage/correlation_read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/workitem/evidence_read_admission.go" \
  "contracts/upstream/workitem_evidence_read_admission.go" \
  "cc3c56d162b9038b509231e719e56af83e79ba2b30ac5179778766e7be09a6dc"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/workitem/evidence_read_admission_contract_test.go" \
  "contracts/upstream/workitem_evidence_read_admission_contract_test.go" \
  "316d3fd6ee4f005ff632c70db240c122893808e6515059b5078d4608f260182a"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/work-item-evidence-read-wire-shapes.txt" \
  "go/internal/query/workitem/evidence_read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/semantic_evidence_read_admission.go" \
  "contracts/upstream/semantic_evidence_read_admission.go" \
  "ffdc66dc3e7e589396c6590e7032ce77d8029230c1a96a485adabfb554e1e86c"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/semantic_evidence_read_admission_contract_test.go" \
  "contracts/upstream/semantic_evidence_read_admission_contract_test.go" \
  "9690e92a1feff9a5941a03572c7db236e9f122e5d8463349f57802a1576d008c"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/semantic-evidence-read-wire-shapes.txt" \
  "go/internal/query/semantic_evidence_read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/dependency/read_admission.go" \
  "contracts/upstream/dependency_read_admission.go" \
  "52785618cabdf2fc6061947550ac3797902a16a4b5805359b8b6029825571a78"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/dependency/read_admission_contract_test.go" \
  "contracts/upstream/dependency_read_admission_contract_test.go" \
  "78794e2d4102ecbb53044469960a2e9625458b61276348a964eec494e5f09033"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/dependency-read-wire-shapes.txt" \
  "go/internal/query/dependency/read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/image_read_admission.go" \
  "contracts/upstream/image_read_admission.go" \
  "b14633bc1f46e9a4002b4ebc1637cd415d0d78818f46f2d030f31480fb357765"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/image_read_admission_contract_test.go" \
  "contracts/upstream/image_read_admission_contract_test.go" \
  "77ceb88a0e5619bdd9b09711a203cc59220aca6e196ba706d6de7c2d443392f0"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/image-read-wire-shapes.txt" \
  "go/internal/query/image_read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/entities_read_admission.go" \
  "contracts/upstream/graph_entity_inventory_read_admission.go" \
  "9114eb6aa77b5f7b23350063b3a4034d7e1f5a2d249813d104a22bd0b48ee08c"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/entities_read_admission_contract_test.go" \
  "contracts/upstream/graph_entity_inventory_read_admission_contract_test.go" \
  "99cb6ad92dbb8c17e8195cc73b566ac33eb84f170cc4903a41bdabccedd8bc3e"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/graph-entity-inventory-read-wire-shapes.txt" \
  "go/internal/query/entities_read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/tag_history_read_admission.go" \
  "contracts/upstream/tag_history_read_admission.go" \
  "5dc8e78ba6f1208a45addf7659df79cde66e80463d57e75505b9a82ff35b568d"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/tag_history_read_admission_contract_test.go" \
  "contracts/upstream/tag_history_read_admission_contract_test.go" \
  "a4b3852562c05fc4fa2484af942cf81ceba2c69babae7d5782ab0a0ea28b5bf8"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/tag-history-read-wire-shapes.txt" \
  "go/internal/query/tag_history_read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/runtime/declaration/read_admission.go" \
  "contracts/upstream/runtime_declaration_read_admission.go" \
  "4c4507c4959f3920ab45924288ca4a855d8a5976227ef11c4fe7bc60ef2d67fe"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/runtime/declaration/read_admission_contract_test.go" \
  "contracts/upstream/runtime_declaration_read_admission_contract_test.go" \
  "05d9393302ce4b3b71ae5dfd884c058c79e19e26ba2e1dc8ff54fac3cfd3f9a2"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/runtime-declaration-read-wire-shapes.txt" \
  "go/internal/query/runtime/declaration/read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/cloud_inventory_read_admission.go" \
  "contracts/upstream/cloud_inventory_read_admission.go" \
  "a2f232ef8d63631896364a031f50f970ffcf966623e8a68693dc833d8051b067"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/cloud_inventory_read_admission_contract_test.go" \
  "contracts/upstream/cloud_inventory_read_admission_contract_test.go" \
  "c5fd8665c17aec3ca6aa96b17c3043a417445a83907482d430f20bcab3815175"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/cloud-inventory-read-wire-shapes.txt" \
  "go/internal/query/cloud_inventory_read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/incident/context_read_admission.go" \
  "contracts/upstream/incident_context_read_admission.go" \
  "41992d662a150adffd0afd8837d24fe64a3765ea3d45258f8c346b502f89e8c8"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/incident/context_read_admission_contract_test.go" \
  "contracts/upstream/incident_context_read_admission_contract_test.go" \
  "c6ddac1566147c9d23bed5b9b18f1cb609d0d6dcf85199940acf7943e6ae11e9"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/incident-context-read-wire-shapes.txt" \
  "go/internal/query/incident/context_read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/ssm_host_inventory_read_admission.go" \
  "contracts/upstream/ssm_host_inventory_read_admission.go" \
  "2163b493dac66754a0680f85a332b43538d5217801a7825bf76ff53175ee4a0a"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/ssm_host_inventory_read_admission_contract_test.go" \
  "contracts/upstream/ssm_host_inventory_read_admission_contract_test.go" \
  "e7b2a9718bef94cbb656bf020d60063da3583bf93cf662ab9eb62b6dd7c907c7"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/ssm-host-inventory-read-wire-shapes.txt" \
  "go/internal/query/ssm_host_inventory_read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/service/catalog_correlation_read_admission.go" \
  "contracts/upstream/service_catalog_correlation_read_admission.go" \
  "fa9739304a6c858c0eb3de974c5eb2260c43d077d5cd2a2995f7bd2a5572bd32"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/service/catalog_correlation_read_admission_contract_test.go" \
  "contracts/upstream/service_catalog_correlation_read_admission_contract_test.go" \
  "01415c3849eac2f62b3d333438b91ef86d0881720a73246bf368e3b098a8c321"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/service-catalog-correlation-read-wire-shapes.txt" \
  "go/internal/query/service/catalog_correlation_read_admission.go"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/codeowners/ownership_read_admission.go" \
  "contracts/upstream/codeowners_ownership_read_admission.go" \
  "1ff07ee55e3c873747efecb7feae925c786ff6fb543ff395153bac96478c361f"

check_file_at "$SRC_SHA_W8BNARROW" "go/internal/query/codeowners/ownership_read_admission_contract_test.go" \
  "contracts/upstream/codeowners_ownership_read_admission_contract_test.go" \
  "75e862d6736eaf377e2f40ed7dfbfa51f029a1b2ee93ad39aac09d119a3a8bd8"

check_excerpt_at "$SRC_SHA_W8BNARROW" "contracts/upstream/codeowners-ownership-read-wire-shapes.txt" \
  "go/internal/query/codeowners/ownership_read_admission.go"
# Wave-1b component-extensions pin (eshu-hq/eshu-api#101, Wave-1b
# ruling PROCEED): the ComponentExtensionReadAdmission v0 pin,
# minted core-side (unwired, single re-declared Readback). The
# vendored pin and contract test are whole-file byte-identical at
# the Wave-1b record base; the wire-shapes excerpt carries the
# version-const stanza, the interface, and the in-scope route list,
# line-verbatim from the pin file at the same base.
check_file_at "$SRC_SHA_COMP_EXT" "go/internal/query/component_extension_read_admission.go" \
  "contracts/upstream/component_extension_read_admission.go" \
  "6ee1e46874fc0a5a7471925ced6da2b09e7f3ab152774781af2e31fdaad0c371"

check_file_at "$SRC_SHA_COMP_EXT" "go/internal/query/component_extension_read_admission_contract_test.go" \
  "contracts/upstream/component_extension_read_admission_contract_test.go" \
  "601c577ee7f906928e7779ed58b31d9104898b76180d951ea3e2b140666a8f19"

check_excerpt_at "$SRC_SHA_COMP_EXT" "contracts/upstream/component-extension-read-wire-shapes.txt" \
  "go/internal/query/component_extension_read_admission.go"
# Satellite W5 entity/impact/story/packet termination (eshu-hq/eshu-api#97):
# the EntityReadAdmission v0 (extended Mint A, 27 methods), ImpactReadAdmission
# v0 (14 methods), RepositoryStoryReadAdmission v0 (15 methods), and
# SupplyChainImpactPacketReadAdmission v0 (5 methods) pins, minted core-side
# (unwired, supplemental arbiter ruling on eshu-hq/eshu-api#97). The vendored
# pins and contract tests are byte-identical at the W5 mint merge; each
# wire-shapes excerpt carries the version const stanza, the in-scope route
# list, the re-declared method interface, and the surrounding contract
# comment, line-verbatim from its pin file.
# Wave-2: the entity pin re-vendored at the 27->30 extension (core
# #10747, recorded at core 9bf29e53 with zero drift since that merge).
check_file_at "$SRC_SHA_W5ENTITY30" "go/internal/query/entity/read_admission.go" \
  "contracts/upstream/entity_read_admission.go" \
  "0f7338a5ee62bb257dddaed08e993e00db456973e94e6a9e51dd62b0d3ce6a05"

check_file_at "$SRC_SHA_W5ENTITY30" "go/internal/query/entity/read_admission_contract_test.go" \
  "contracts/upstream/entity_read_admission_contract_test.go" \
  "7266947516c740ec0bea278505c2bde92a7d67a7abec4a96dfaa15ec3c8d8bb9"

check_file_at "$SRC_SHA_W5ENTITYIMPACT" "go/internal/query/impact/read_admission.go" \
  "contracts/upstream/impact_read_admission.go" \
  "93cccd9e76dba1d56990c097beacc8ee811c3848ac3baf48be69fc331a30350c"

check_file_at "$SRC_SHA_W5ENTITYIMPACT" "go/internal/query/impact/read_admission_contract_test.go" \
  "contracts/upstream/impact_read_admission_contract_test.go" \
  "7d868c8d758e2dadcea308c4d28ffa850b983b9b9d4be544fc25f571b7faade9"

check_file_at "$SRC_SHA_W5ENTITYIMPACT" "go/internal/query/repository/read_admission.go" \
  "contracts/upstream/repository_story_read_admission.go" \
  "0793d287497f556dfe637be41625c26afa99d9aabd0a888078b62f380391af47"

check_file_at "$SRC_SHA_W5ENTITYIMPACT" "go/internal/query/repository/read_admission_contract_test.go" \
  "contracts/upstream/repository_story_read_admission_contract_test.go" \
  "aa8cc714edfa7f1fea939abc0038fa028cd9d60393b2b819e5e16ed412b3d364"

check_file_at "$SRC_SHA_REPOSITORIESREADS" "go/internal/query/repository/reads_read_admission.go" \
  "contracts/upstream/repositories_read_admission.go" \
  "2501bf42b796010f010e6e6072f9e6f48177dbbd0223401480081d8b4973ad28"

check_file_at "$SRC_SHA_REPOSITORIESREADS" "go/internal/query/repository/reads_read_admission_contract_test.go" \
  "contracts/upstream/repositories_read_admission_contract_test.go" \
  "413a668893d354e88cbafd5a77d6e1cebb187ff578673201bf173cd4434d0bf1"

check_file_at "$SRC_SHA_W5ENTITYIMPACT" "go/internal/query/supply/chain/packet_impact_read_admission.go" \
  "contracts/upstream/supply_chain_impact_packet_read_admission.go" \
  "7034f5586c7123143ac2f12b71bcf40ce8774bb020063247d95b27e493d7166e"

check_file_at "$SRC_SHA_W5ENTITYIMPACT" "go/internal/query/supply/chain/packet_impact_read_admission_contract_test.go" \
  "contracts/upstream/supply_chain_impact_packet_read_admission_contract_test.go" \
  "d127963d6680a81249571efb8ff4f49f28aeb099c9723c7642118f2d39a527b3"

check_excerpt_at "$SRC_SHA_W5ENTITY30" "contracts/upstream/entity-read-wire-shapes.txt" \
  "go/internal/query/entity/read_admission.go"

check_excerpt_at "$SRC_SHA_W5ENTITYIMPACT" "contracts/upstream/impact-read-wire-shapes.txt" \
  "go/internal/query/impact/read_admission.go"

check_excerpt_at "$SRC_SHA_W5ENTITYIMPACT" "contracts/upstream/repository-story-read-wire-shapes.txt" \
  "go/internal/query/repository/read_admission.go"

check_excerpt_at "$SRC_SHA_W5ENTITYIMPACT" "contracts/upstream/supply-chain-impact-packet-read-wire-shapes.txt" \
  "go/internal/query/supply/chain/packet_impact_read_admission.go"
# Satellite W6 remainder termination (eshu-hq/eshu-api#98, W6b scan):
# the CodeGraphScanReadAdmission v0 pin, minted core-side (unwired,
# arbiter supplemental ruling §2A). The vendored pin and contract test
# are byte-identical at the merge commit; the wire-shapes excerpt
# carries the version const stanza, the in-scope route list, the
# 2-method interface, the GraphQuery/ContentStore mirror assertion,
# and the surrounding contract comment, line-verbatim from the pin
# file.
check_file_at "$SRC_SHA_W6" "go/internal/query/codequery/code_graph_scan_read_admission.go" \
  "contracts/upstream/code_graph_scan_read_admission.go" \
  "9acd171e7e129e547c6b32580c7bdc60924469f2de09787e65f292fd8026b87b"

check_file_at "$SRC_SHA_W6" "go/internal/query/codequery/code_graph_scan_read_admission_contract_test.go" \
  "contracts/upstream/code_graph_scan_read_admission_contract_test.go" \
  "636e3a5bac4c4ba057c5edc10840db39f73d385150b4e1aab336b879b926e7ae"

check_excerpt_at "$SRC_SHA_W6" "contracts/upstream/code-graph-scan-read-wire-shapes.txt" \
  "go/internal/query/codequery/code_graph_scan_read_admission.go"

# Satellite W6 remainder termination (eshu-hq/eshu-api#98, W6c
# investigation): the CodeContentInvestigationReadAdmission v0 pin,
# minted core-side (unwired, arbiter supplemental ruling §2B). The
# vendored pin and contract test are byte-identical at the merge
# commit; the wire-shapes excerpt carries the version const stanza,
# the in-scope route list, the 3-method interface, the mirror
# assertion, and the surrounding contract comment, line-verbatim from
# the pin file.
check_file_at "$SRC_SHA_W6" "go/internal/query/codequery/code_content_investigation_read_admission.go" \
  "contracts/upstream/code_content_investigation_read_admission.go" \
  "fdb764ac0d8d9971e715f81d9fe2bec01e92b7767946bc73557f2b7b1bfcbefe"

check_file_at "$SRC_SHA_W6" "go/internal/query/codequery/code_content_investigation_read_admission_contract_test.go" \
  "contracts/upstream/code_content_investigation_read_admission_contract_test.go" \
  "f1c2ac20c92979615df9e6352d5bc27da807066a0633cd9e06059e11e0c38494"

check_excerpt_at "$SRC_SHA_W6" "contracts/upstream/code-content-investigation-read-wire-shapes.txt" \
  "go/internal/query/codequery/code_content_investigation_read_admission.go"

# Satellite W6 remainder termination (eshu-hq/eshu-api#98, W6c
# secret): the CodeHardcodedSecretReadAdmission v0 pin, minted
# core-side (unwired, arbiter supplemental ruling §2C, isolated
# least-privilege). The vendored pin and contract test are
# byte-identical at the merge commit; the wire-shapes excerpt carries
# the version const stanza, the in-scope route list, the 2-method
# interface, the mirror assertion, and the surrounding contract
# comment, line-verbatim from the pin file.
check_file_at "$SRC_SHA_W6" "go/internal/query/codequery/code_hardcoded_secret_read_admission.go" \
  "contracts/upstream/code_hardcoded_secret_read_admission.go" \
  "8bc2c647ee174f65894b9d44f4b1825c8b3778bc0a88e0fb1fa28c865649d617"

check_file_at "$SRC_SHA_W6" "go/internal/query/codequery/code_hardcoded_secret_read_admission_contract_test.go" \
  "contracts/upstream/code_hardcoded_secret_read_admission_contract_test.go" \
  "b298b01aa7f89154cd7ede108f597b4e1b33cecad7cb648dcb83664e45426eeb"

check_excerpt_at "$SRC_SHA_W6" "contracts/upstream/code-hardcoded-secret-read-wire-shapes.txt" \
  "go/internal/query/codequery/code_hardcoded_secret_read_admission.go"

# Satellite W6 remainder termination (eshu-hq/eshu-api#98, W6d
# cypher): the CodeCypherReadAdmission v0 pin, minted core-side
# (unwired, arbiter supplemental ruling §2D). The vendored pin and
# contract test are byte-identical at the merge commit; the
# wire-shapes excerpt carries the version const stanza, the in-scope
# route list, the 1-method interface, the GraphQuery mirror
# assertion, and the surrounding contract comment, line-verbatim from
# the pin file.
check_file_at "$SRC_SHA_W6" "go/internal/query/codequery/code_cypher_read_admission.go" \
  "contracts/upstream/code_cypher_read_admission.go" \
  "682fe64ac9690d0f5fb5afaefff159dc361439a5bc9a61acf626ddc8455821e6"

check_file_at "$SRC_SHA_W6" "go/internal/query/codequery/code_cypher_read_admission_contract_test.go" \
  "contracts/upstream/code_cypher_read_admission_contract_test.go" \
  "df96757e855ec0beda449818f1eefec9f6079d1be2fe83c89c51e0026886827e"

check_excerpt_at "$SRC_SHA_W6" "contracts/upstream/code-cypher-read-wire-shapes.txt" \
  "go/internal/query/codequery/code_cypher_read_admission.go"

# Satellite W6 remainder termination (eshu-hq/eshu-api#98, W6c
# language-query): the CodeLanguageQueryReadAdmission v0 pin, minted
# core-side in package language (unwired, arbiter supplemental ruling
# §2E). The vendored pin and contract test are byte-identical at the
# merge commit; the wire-shapes excerpt carries the version const
# stanza, the in-scope route list, the 4-method interface, the
# GraphQuery/ContentStore/grant mirror assertion, and the surrounding
# contract comment, line-verbatim from the pin file.
check_file_at "$SRC_SHA_W6" "go/internal/query/language/code_query_read_admission.go" \
  "contracts/upstream/code_query_read_admission.go" \
  "f8472d1165f2dd4366c2e2a9a8d2f86b32e3fb527e9f45c929a51d8794284257"

check_file_at "$SRC_SHA_W6" "go/internal/query/language/code_query_read_admission_contract_test.go" \
  "contracts/upstream/code_query_read_admission_contract_test.go" \
  "06a4667bf0de291fc3e6fa3b7121469dc1c697c62cd829e86f3c6c57ce0c08b3"

check_excerpt_at "$SRC_SHA_W6" "contracts/upstream/code-query-read-wire-shapes.txt" \
  "go/internal/query/language/code_query_read_admission.go"

# Row-7 full-surface lane (satellite eshu-hq/eshu-api#153, D13 row
# 7): the remaining CUTOVER route surface. The 53 fragments below
# are whole-file byte-identical ports of the pinned core files at
# SRC_SHA_ROW7 (origin/main at the row-7 verification); the shaped
# entries that follow are the documented line-verbatim subsets and
# the two tail/501-shaped entries with their own gates. The four
# package doc.go files the lane adds carry dest-owned package docs
# and ride no pin, like every earlier doc.go.
# Row-7: the first-run setup wizard entry.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/auth/setup.go" \
  "openapi/paths/auth/setup.go" \
  "0d7f2c629b590128071c962ed4001c91810b3d63af2072a572bd2df3274fa4df"

# Row-7: the component-extension and surface-inventory entries.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/catalog/component_extensions.go" \
  "openapi/paths/catalog/component_extensions.go" \
  "207fb68cb17996a607fe963f6975a3edc74911c524ac841e87dd8a67dedb36cb"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/catalog/surface_inventory.go" \
  "openapi/paths/catalog/surface_inventory.go" \
  "3e7e101e35c170507d63d6b1b96fd5de655bf791d80a33b687633766b8ca3f5c"

# Row-7: the cloud drift and inventory entries.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/cloud/aws_runtime_drift.go" \
  "openapi/paths/cloud/aws_runtime_drift.go" \
  "5073b6046696888111b60f1669e8a3b6388590c409de28131244635119b99267"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/cloud/runtime_drift.go" \
  "openapi/paths/cloud/runtime_drift.go" \
  "7d35d0b19e3490c03215f635d82336c312f395d2fdd040740ac9713d0cbf3c57"

check_file_at "$SRC_SHA_V0922_GOAL5" "go/internal/query/openapi/paths/cloud/inventory.go" \
  "openapi/paths/cloud/inventory.go" \
  "d27f1cf2413b76c7901d5c3bc98b92a666cd78cc6b0cdec6e4c8725b0dc7dce0"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/cloud/ssm_host_inventory.go" \
  "openapi/paths/cloud/ssm_host_inventory.go" \
  "09c937e8eecfcbeff9b97ad225d6ecce2d0c5a871a75db7c6f67154f9d1dd4a0"

# Row-7: the dead-code entries.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/dead/cross_repo.go" \
  "openapi/paths/code/dead/cross_repo.go" \
  "ec1360fde118008350b7c73ed345ea7f99bf8d7e3509ace878ea563b2b647877"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/dead/investigation.go" \
  "openapi/paths/code/dead/investigation.go" \
  "e23fd2fc27fdb095a86da3143b2c910a666c196fade59d7f07fdaf6ccfbbbf45"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/dead/scan.go" \
  "openapi/paths/code/dead/scan.go" \
  "fdccc0573e4d1e0e0c98226cd09c5b4d4be10e62ca2cabb1430844d34e63f554"

# Row-7: the remaining code entries.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/divergence.go" \
  "openapi/paths/code/divergence.go" \
  "6d2a22c8827a7078000b60065f15cee8538a129cd88ce992e974a8ce459e948f"

check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/paths/code/flow.go" \
  "openapi/paths/code/flow.go" \
  "3d65fa00b254c9862afc5f59eea99638afb48ef6ce2bdbfa2cf7e0be7dedea8a"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/graph.go" \
  "openapi/paths/code/graph.go" \
  "f718ec65162309dc50bf8f10c4dc16a87fbe1bcacb7136357d6d080038d31819"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/owners.go" \
  "openapi/paths/code/owners.go" \
  "0020dd25b976d2b841a22c1f74d986623c07a77a04af476b92b97f1125698f9d"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/ownership_resolve.go" \
  "openapi/paths/code/ownership_resolve.go" \
  "fbd16acbe40dd484fcdb75f2809771e28d41ed9cfef7249199095b754fcb269c"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/quality.go" \
  "openapi/paths/code/quality.go" \
  "f8114e9c93b08dab31edccbe8eb6cf070b7197b0d43feeefd263048aebd211ef"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/routes.go" \
  "openapi/paths/code/routes.go" \
  "0ada5bac66726ad729db8dcd9836143b33fa9e3ef89a6ea2432e307744bab132"
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/compare.go" \
  "openapi/paths/code/compare.go" \
  "845bf1d216514b775ae8b2b1112f0742024c73acb62f581b27227f482a9d908d"
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/complexity.go" \
  "openapi/paths/code/complexity.go" \
  "21231af47276712a18e659d42bf5fd2e4d93bd5b1b6a307453d503ee87d6804e"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/security.go" \
  "openapi/paths/code/security.go" \
  "9803e3c460bba6ae77c667183999418df8ec65df2c571453c21fd2c19b37d6fe"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/code/symbols.go" \
  "openapi/paths/code/symbols.go" \
  "180bbcc5637b5d57608e1d2d62d37d9c782694d9909f320795d7020de028ba05"

# Row-7: the evidence entries.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/evidence/incident_context.go" \
  "openapi/paths/evidence/incident_context.go" \
  "b220684044aaa6b20549599a0597488faa818f134ddd9f282b5c0b0272e816d7"

check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/paths/evidence/visualization_packets.go" \
  "openapi/paths/evidence/visualization_packets.go" \
  "f35f9787acb963779002780aa155d9da1c04c46d7f563440214d04ffefb974ff"

check_file_at "$SRC_SHA_V0922_GOAL5" "go/internal/query/openapi/paths/evidence/work_item.go" \
  "openapi/paths/evidence/work_item.go" \
  "53e1dbf2c6dc022bb840e72db4b872e03673aafce455dd166b54fe30cac99285"

# Row-7: the IaC entries.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/iac/replatforming.go" \
  "openapi/paths/iac/replatforming.go" \
  "ed788297265d1813af06196db971b2b3d24ea2fc1d843619e558429bf8f5f675"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/iac/replatforming_ownership.go" \
  "openapi/paths/iac/replatforming_ownership.go" \
  "5a1233428140d6764942151c3263470a4dd6c8a82f13da49a6779ea67195061a"

check_file_at "$SRC_SHA_V0922_POSTURE" "go/internal/query/openapi/paths/iac/replatforming_posture.go" \
  "openapi/paths/iac/replatforming_posture.go" \
  "41768e2e50dd3fecd76d5e1fbb164bf471b9ae77a847adc60b75eaf06ef3fb00"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/iac/replatforming_rollups.go" \
  "openapi/paths/iac/replatforming_rollups.go" \
  "ab0b89bf91d21b0c8a5232ede6bba5afaa17de801f17baa6b2c002900d12aa06"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/iac/replatforming_selectors.go" \
  "openapi/paths/iac/replatforming_selectors.go" \
  "5509b67d53e7a1795fad3bd2f2361ac32951e800232ec6e77ccefcf0cad6931b"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/iac/resources.go" \
  "openapi/paths/iac/resources.go" \
  "75cf9d393bd52f8434ff65d9596f4edcac6a1843815896833ba1864bf1575a44"

check_file_at "$SRC_SHA_V0914" "go/internal/query/openapi/paths/iac/management.go" \
  "openapi/paths/iac/management.go" \
  "60452e5325ebff262cb5d28d6249354336a2dd3b3bc244936374e4da3bee7f3d"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/iac/routes.go" \
  "openapi/paths/iac/routes.go" \
  "65f62fff6bea5ef4af82bfe7ffb8ce7c0bdb5f39c04f000ff452b794e3719da0"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/iac/terraform_config_state_drift.go" \
  "openapi/paths/iac/terraform_config_state_drift.go" \
  "caeffb6b05c87f2ddee79f1d79938c10e825f2b9c43bb78d526a6158fbea5f63"

# Row-7: the impact entries.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/impact/contract.go" \
  "openapi/paths/impact/contract.go" \
  "fb92d468ce918137ec4b42f767b400c72f04bfec56b91539879bedb3a1210955"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/impact/deployment_config_influence.go" \
  "openapi/paths/impact/deployment_config_influence.go" \
  "495bd61fb4b801dd86f22a673430a5b96bd3a56ef98a45df02710523253cfa54"

check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/paths/impact/exposure.go" \
  "openapi/paths/impact/exposure.go" \
  "9b9cf1422ddf6031dc551f37fadb0e9147031c60d205d1ebc12bd2765f16f0bf"

check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/paths/impact/image_registry_truth_limits.go" \
  "openapi/paths/impact/image_registry_truth_limits.go" \
  "3d60a16098d9a4c3c43cc0fe359ace84640d9665d44d53462c5831dedf5ce133"

check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/paths/impact/k8s_resource_limits.go" \
  "openapi/paths/impact/k8s_resource_limits.go" \
  "9d1bc3baa3638655104d9ccc17c8f229fbd5d1f5a65907c0cbc0ed5369403f74"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/impact/rest.go" \
  "openapi/paths/impact/rest.go" \
  "375583e1567a3e707090055b3226709f81708b4ffd13adf9d1a299ff40201f99"

check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/paths/impact/selection.go" \
  "openapi/paths/impact/selection.go" \
  "dceb7f7315fa3eec3f5b3c065f2100c2bcc085af7e8fd4683a889b19c89c7983"

# Row-7: the infrastructure entries.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/infrastructure/kubernetes.go" \
  "openapi/paths/infrastructure/kubernetes.go" \
  "5db6dfbd8187122f39f4204e0483626b7a63cd54f19b1c3eaf5d5818f8ca45ea"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/infrastructure/observability_coverage.go" \
  "openapi/paths/infrastructure/observability_coverage.go" \
  "0265db356b87eaaee26f5ac897bdf009c5da267119df5161adbd8410ce6533d4"

check_file_at "$SRC_SHA_V0922_GOAL5" "go/internal/query/openapi/paths/infrastructure/secrets_iam.go" \
  "openapi/paths/infrastructure/secrets_iam.go" \
  "d30f026a90a5c8a9a38d8dfb3448502bc2e2e23e9c404bc09b4f991e6b954192"

# Row-7: the repository entries.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/repository/dependencies.go" \
  "openapi/paths/repository/dependencies.go" \
  "38af8aad8879e30f3b53d3fdb3a16ca309d77b3097e7cf774ac84068b5a19faf"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/repository/manifest_dependencies.go" \
  "openapi/paths/repository/manifest_dependencies.go" \
  "8d9df0aa60d6e37bd22a69639c8f5c2178cd0de35e1d3041f2f92ee4b9abe6f4"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/repository/runtime_declarations.go" \
  "openapi/paths/repository/runtime_declarations.go" \
  "5ca50f9fbb8656d657c4f7c1aa56b549889ffc398d5277eb14fe2a3d6e7ca80f"

check_file_at "$SRC_SHA_V0920_WORKING_CONTEXT" "go/internal/query/openapi/paths/repository/working_context.go" \
  "openapi/paths/repository/working_context.go" \
  "38b27cf6d1641893d09effb0eaf1b6f3b22f5c9428eec604818bc4c57d9776f3"

# Row-7: the search entries.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/search/graph_entities.go" \
  "openapi/paths/search/graph_entities.go" \
  "26a59244f16dbeedc9d8644e19b7f1f96d671cd8da240975934048695f48469c"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/search/semantic.go" \
  "openapi/paths/search/semantic.go" \
  "604f9f033c814eca1daca5ab70d20c5784373072902821856934faa683cbd981"

check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/paths/search/semantic_evidence.go" \
  "openapi/paths/search/semantic_evidence.go" \
  "9fbd24f091b96f5339fd07fdf4d6f5ed1bbc63d2eec95b6c36c3990c609bf2f8"

# Row-7: the service-catalog entry.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/service/catalog.go" \
  "openapi/paths/service/catalog.go" \
  "2dcf39dacf536e695813d3be6888cdb271500d6fd2b6171f5772107796fbc7af"

# Row-7: the status entries.
# answer_narration.go carries a single documented description-line update
# (#282, updated in #888) for the standalone local status lane and its
# no-Retry-After configuration 503; the gate pins the core file's sha256,
# proves the pinned core carries the replaced line, proves the dest
# description line byte-exact, and proves every other payload line matches
# byte-for-byte.
check_row7_answer_narration_description_at() {
  local sha="$SRC_SHA_ROW7"
  local fetched
  fetched="$(fetch_at "$sha" "go/internal/query/openapi/paths/status/answer_narration.go")"
  local got_hash
  got_hash="$(sha256sum "$fetched" | cut -d' ' -f1)"
  if [[ "$got_hash" != "1538a364af5393dfa0cb725ad7da0595e38cb7bbfaf1aa9e9ba9d72cf65a1518" ]]; then
    echo "FAIL: go/internal/query/openapi/paths/status/answer_narration.go at ${sha} hash ${got_hash} != recorded 1538a364af5393dfa0cb725ad7da0595e38cb7bbfaf1aa9e9ba9d72cf65a1518" >&2
    exit 1
  fi
  local core_desc='        "description": "Returns optional governed answer narration posture. The default is unavailable with deterministic answer packets still available as the canonical fallback; the response never includes prompts, provider responses, credentials, private paths, or source identifiers. A 503 with Retry-After means a transient condition that is safe to retry: the status snapshot read hit a stale or timed-out PostgreSQL reader; this route has no configuration 503, so every 503 it answers carries Retry-After. No 5xx body carries backend error text. A reader-verdict 503 names capability answer_narration.status in its error envelope.",'
  local dest_desc='        "description": "Returns optional governed answer narration posture. The default is unavailable with deterministic answer packets still available as the canonical fallback; the response never includes prompts, provider responses, credentials, private paths, or source identifiers. Callers are served in-process from the locally built NarrationPosture without touching PostgreSQL or Neo4j. A 503 with Retry-After means a transient condition that is safe to retry (the request outran its bounded budget); a 503 without Retry-After means a configuration state: the local status lane is not configured on this API instance. No 5xx body carries backend error text. A reader-verdict 503 names capability answer_narration.status in its error envelope.",'
  local dest_payload core_payload
  dest_payload="$(awk '/^const AnswerNarration = `$/{flag=1;next} flag && /^`$/{exit} flag' "${REPO_ROOT}/openapi/paths/status/answer_narration.go")"
  core_payload="$(awk '/^const AnswerNarration = `$/{flag=1;next} flag && /^`$/{exit} flag' "$fetched")"
  if [[ -z "$dest_payload" || -z "$core_payload" ]]; then
    echo "FAIL: empty AnswerNarration payload in dest or pinned core source at ${sha}" >&2
    exit 1
  fi
  if [[ "$(sed -n '5p' <<<"$core_payload")" != "$core_desc" ]]; then
    echo "FAIL: pinned core AnswerNarration description line at ${sha} no longer matches recorded basis" >&2
    exit 1
  fi
  if [[ "$(sed -n '5p' <<<"$dest_payload")" != "$dest_desc" ]]; then
    echo "FAIL: dest AnswerNarration description line differs from documented #282 override" >&2
    exit 1
  fi
  if ! diff <(awk 'NR!=5' <<<"$dest_payload") <(awk 'NR!=5' <<<"$core_payload") > /dev/null; then
    echo "FAIL: dest AnswerNarration payload differs from pinned core source outside the documented description line" >&2
    diff <(awk 'NR!=5' <<<"$dest_payload") <(awk 'NR!=5' <<<"$core_payload") >&2 || true
    exit 1
  fi
  echo "OK: openapi/paths/status/answer_narration.go matches pinned core source modulo the documented #282 description"
}

check_row7_answer_narration_description_at

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/collector_extraction_readiness.go" \
  "openapi/paths/status/collector_extraction_readiness.go" \
  "b3e5ea19042e9683e7cb0a29087a15c0ed8814aa7842dde70aa1e192d4ec1660"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/fact_schema_version.go" \
  "openapi/paths/status/fact_schema_version.go" \
  "4a92522cee871f69055ffa78774ab4974577b5448146f0987c17b5e8c4ed132f"

check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/paths/status/governance.go" \
  "openapi/paths/status/governance.go" \
  "31e23438757a48fc812964c15541762d4ddf30eb7c3e09187b00ae521422e8a7"

check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/paths/status/hosted_readiness.go" \
  "openapi/paths/status/hosted_readiness.go" \
  "ef5ea0568c414264c4784b6e84bfa9e93e933955eccfa247012e56fe3c285254"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/status/metrics.go" \
  "openapi/paths/status/metrics.go" \
  "8b573b9a0438ff5efc243c07d5a217b71cbf3c026e4ff30e32a3e222138b0aea"

# Row-7: the supply-chain entries.
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/images.go" \
  "openapi/paths/supply/chain/images.go" \
  "1e3d5f63984a26552b2ab06bff297f570979c2d24b659c5d072ed7761a9202a2"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/supply/chain/tag_history.go" \
  "openapi/paths/supply/chain/tag_history.go" \
  "baa22dc448a01eacdb15de91573d0dd5bdf4d81188e0e5888d3b8afbc7cd2944"

# Row-7 subsets (Decision 5(c)): the investigation-packets entry, the
# repository-story entry (which interpolates the shared schema
# helpers), the impact Routes assembly entry, and the entities entry
# are line-verbatim subsets of the pinned core files at SRC_SHA_ROW7:
# every payload line of each dest fragment (the const string body,
# which is the only JSON the assembly consumes) appears verbatim in
# its pinned core file.
check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/evidence/investigations.go" \
  "openapi/paths/evidence/investigation_packets.go" \
  "1d0ada737aed67f3b09fd00cc47141dde7684ec65beda1ab883f370f590a3ac7" \
  "InvestigationPackets"

check_fragment_subset_named_at "$SRC_SHA_V0911" "go/internal/query/openapi/paths/repository/story.go" \
  "openapi/paths/repository/repository_story.go" \
  "ec0d09ccf848867ddc5e1691abfb9fd423cdf9e05da5f2c20be638cdb76c9b7e" \
  "RepositoryStory"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/impact/routes.go" \
  "openapi/paths/impact/routes.go" \
  "d6cf59be5be36df674113a81c091ba4e4f6762bf7535c65fdc999a82e0706afb" \
  "Routes"
check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/impact/blast_radius.go" \
  "openapi/paths/impact/blast_radius.go" \
  "8bc79f9b8a0675b846ef8ca469d53ff52ff0f2ea6da78229df347263817cb873"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/search/entities.go" \
  "openapi/paths/search/entities.go" \
  "778a10ec3ba39fdb08e856b7c05d1fe5b7064d8e4c2750d72dc833abd0ba08d4" \
  "Entities"

check_fragment_subset_named_at "$SRC_SHA_V0922" "go/internal/query/openapi/paths/search/story.go" \
  "openapi/paths/search/story.go" \
  "610ce283479f6399d2f5b8a01fc16a7c6c801de28a5d3e5156150572ec9a8922" \
  "ServiceStory"

# Row-7 compare entry: the dest fragment folds the paths-closing tail
# (`    }` + `  },` in core, where the entry closes the assembled
# document) into the mid-list `    },` the satellite concatenation
# needs — the fragment's own doc comment records the reshape, and the
# served-spec self entry keeps the trim. The gate pins the core file's
# sha256, proves every payload line above the tail byte-identical, and
# asserts both tails exactly.
check_row7_compare_tail_at() {
  local sha="$SRC_SHA_ROW7"
  local fetched
  fetched="$(fetch_at "$sha" "go/internal/query/openapi/paths/status/compare.go")"
  local got_hash
  got_hash="$(sha256sum "$fetched" | cut -d' ' -f1)"
  if [[ "$got_hash" != "b9626a6213959384fdc552d6a68853337bc5ef38f63c4baa785d0d4634d10b81" ]]; then
    echo "FAIL: go/internal/query/openapi/paths/status/compare.go at ${sha} hash ${got_hash} != recorded b9626a6213959384fdc552d6a68853337bc5ef38f63c4baa785d0d4634d10b81" >&2
    exit 1
  fi
  local dest_payload core_payload
  dest_payload="$(awk '/^const Compare = `$/{flag=1;next} flag && /^`$/{exit} flag' "${REPO_ROOT}/openapi/paths/status/compare.go")"
  core_payload="$(awk '/^const Compare = `$/{flag=1;next} flag && /^`$/{exit} flag' "$fetched")"
  if [[ -z "$dest_payload" || -z "$core_payload" ]]; then
    echo "FAIL: empty Compare payload in dest or pinned core source at ${sha}" >&2
    exit 1
  fi
  if [[ "$(tail -n 1 <<<"$dest_payload")" != '    },' ]]; then
    echo "FAIL: dest Compare payload tail is not the documented mid-list '    },'" >&2
    exit 1
  fi
  if [[ "$(tail -n 2 <<<"$core_payload" | head -n 1)" != '    }' || "$(tail -n 1 <<<"$core_payload")" != '  },' ]]; then
    echo "FAIL: core Compare payload tail at ${sha} is not the paths-closing '    }' + '  },'" >&2
    exit 1
  fi
  if ! diff <(head -n -1 <<<"$dest_payload") <(head -n -2 <<<"$core_payload") > /dev/null; then
    echo "FAIL: dest Compare payload differs from pinned core source above the documented tail" >&2
    diff <(head -n -1 <<<"$dest_payload") <(head -n -2 <<<"$core_payload") >&2 || true
    exit 1
  fi
  echo "OK: openapi/paths/status/compare.go matches pinned core source modulo the documented tail"
}

check_row7_compare_tail_at

# Row-7 route-to-caller entry: the dest fragment serves without its
# core 501 UnsupportedCapability $ref (that response has no definition
# in the pinned core tree, so porting the line would dangle the served
# document — see TestSpec_LocalRefsResolve) and inlines the refusal
# shape instead, as its own doc comment records. The gate pins the
# core file's sha256, proves the pinned core carries the dangled line,
# proves the dest inline block byte-exact, and proves every other
# payload line verbatim in the pinned core file.
check_row7_route_to_caller_501_at() {
  local sha="$SRC_SHA_ROW7"
  local fetched
  fetched="$(fetch_at "$sha" "go/internal/query/openapi/paths/code/route_to_caller.go")"
  local got_hash
  got_hash="$(sha256sum "$fetched" | cut -d' ' -f1)"
  if [[ "$got_hash" != "998162ac57db246449aad684e141d34caab728354e4a492eb87e3178d363d628" ]]; then
    echo "FAIL: go/internal/query/openapi/paths/code/route_to_caller.go at ${sha} hash ${got_hash} != recorded 998162ac57db246449aad684e141d34caab728354e4a492eb87e3178d363d628" >&2
    exit 1
  fi
  local dangling="          \"501\": {\"\$ref\": \"#/components/responses/UnsupportedCapability\"},"
  if ! grep -qFx -- "$dangling" "$fetched"; then
    echo "FAIL: pinned core source at ${sha} carries no dangling 501 line: the inline replacement has no basis" >&2
    exit 1
  fi
  local dest_payload
  dest_payload="$(awk '/^const RouteToCaller = `$/{flag=1;next} flag && /^`$/{exit} flag' "${REPO_ROOT}/openapi/paths/code/route_to_caller.go")"
  if [[ -z "$dest_payload" ]]; then
    echo "FAIL: empty RouteToCaller payload in dest" >&2
    exit 1
  fi
  local start end
  start="$(awk '/^          "501": \{$/{print NR; exit}' <<<"$dest_payload")"
  end="$(awk '/^          "501": \{$/{flag=1} flag && /^          \},$/ && ++closes==1{print NR; exit}' <<<"$dest_payload")"
  if [[ -z "$start" || -z "$end" ]]; then
    echo "FAIL: no inline 501 block in dest RouteToCaller payload" >&2
    exit 1
  fi
  local want_inline
  want_inline="$(cat <<'EOF'
          "501": {
            "description": "Route resolution is not supported for this route shape",
            "content": {
              "application/json": {
                "schema": {"$ref": "#/components/schemas/ErrorResponse"}
              }
            }
          },
EOF
)"
  if [[ "$(sed -n "${start},${end}p" <<<"$dest_payload")" != "$want_inline" ]]; then
    echo "FAIL: dest RouteToCaller inline 501 block differs from the documented replacement" >&2
    exit 1
  fi
  local rest_ok=1
  while IFS= read -r line; do
    [[ -z "$line" ]] && continue
    if ! grep -qFx -- "$line" "$fetched"; then
      echo "FAIL: route-to-caller line missing from pinned core source at ${sha}: ${line}" >&2
      rest_ok=0
    fi
  done < <(awk -v s="$start" -v e="$end" 'NR<s || NR>e' <<<"$dest_payload")
  if [[ "$rest_ok" != "1" ]]; then
    exit 1
  fi
  echo "OK: openapi/paths/code/route_to_caller.go matches pinned core source modulo the documented inline 501"
}

check_row7_route_to_caller_501_at

# Row-7 shared schema helpers: the satellite vendors core's openapi
# schema package verbatim (same package name, so the fragment splice
# lines referencing the helpers stay byte-identical); the doc.go rides
# with them.
check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/schema/doc.go" \
  "openapi/schema/doc.go" \
  "0ca0c241db95e762e9d2bb1251d35f1135833dcff2db1e979b5d2f888675bf9e"

check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/schema/evidence_boundaries.go" \
  "openapi/schema/evidence_boundaries.go" \
  "6d35be71c3b20f5596f8656a04bf6941cd3ab945cdad72b4a00037153351da59"

check_file_at "$SRC_SHA_ROW7" "go/internal/query/openapi/schema/runtime_topology_limits.go" \
  "openapi/schema/runtime_topology_limits.go" \
  "69b36c54591f597ed46157406dc87ce783ad2f0613c6056be153c0669e5ebde5"

check_file_at "$SRC_SHA_V0922" "go/internal/query/openapi/schema/pagination.go" \
  "openapi/schema/pagination.go" \
  "031d882aaf74b7426843cdf9c490dbbce3e4b585be612845290a9e723c89ae7e"

# Login-provider branding rules (core #12774): internal/authbrand is a
# byte-identical copy of the core package, so the auth reader lane's
# pre-auth label and icon derivation cannot drift from core's
# coreLoginProviderItem.
check_file_at "$SRC_SHA_V0922" "go/internal/authbrand/brand.go" \
  "internal/authbrand/brand.go" \
  "5c030fc383910c4a4618238831b736cb643735fd1cd1c0ce3715eba7d59f21e8"
check_file_at "$SRC_SHA_V0922" "go/internal/authbrand/brand_test.go" \
  "internal/authbrand/brand_test.go" \
  "587edc231327793c46f3959fa98c29b97ca18119f708ea0e598fe9f216062a83"
check_file_at "$SRC_SHA_V0922" "go/internal/authbrand/doc.go" \
  "internal/authbrand/doc.go" \
  "2edff8ec1acea1fead758b59571caccad8e2af774f52191c2347acc5af403554"

# Row-7 components (Decision 5(c)): every ported line of the row-7
# block in openapi/components.json — the EntityId/WorkloadId
# parameters and the sixteen lane schemas — must appear verbatim in
# its pinned core component source (same block rule as the D2 gate:
# the first line matches as a substring, every following line
# whole-line). The served-spec LocalRefsResolve test independently
# requires the entries. The WorkloadContext entry rides the shared
# helper expansion and is gated separately below.
check_row7_components_at() {
  local fail=0
  check_block() { # dest entry marker, src sha, src path
    local marker="$1" sha="$2" path="$3"
    local fetched
    fetched="$(fetch_at "$sha" "$path")"
    local block
    block="$(awk -v m="$marker" '$0 ~ m{flag=1} flag{print} flag && /^      \},?$/ && ++closes==1{exit}' "${REPO_ROOT}/openapi/components.json")"
    if [[ -z "$block" ]]; then
      echo "FAIL: no $marker block in openapi/components.json" >&2
      return 1
    fi
    local first=1
    while IFS= read -r line; do
      [[ -z "$line" ]] && continue
      if [[ "$first" == "1" ]]; then
        first=0
        if ! grep -qF -- "$line" "$fetched"; then
          echo "FAIL: components opener missing from ${path} at ${sha}: ${line}" >&2
          return 1
        fi
        continue
      fi
      if ! grep -qFx -- "$line" "$fetched"; then
        echo "FAIL: components line missing from ${path} at ${sha}: ${line}" >&2
        return 1
      fi
    done <<< "$block"
  }
  check_block '"EntityId": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"WorkloadId": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"CodeFlowRequest": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"CodeFlowResponse": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"CodeSearchResponse": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"CodeSearchResult": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"EntityRef": {' "$SRC_SHA_V099" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"LanguageQueryResponse": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"SemanticCodeHintList": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"SemanticEvidenceRow": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"SemanticObservationList": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"SymbolSearchResponse": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"SymbolSearchResult": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components.go" \
    || fail=1
  check_block '"ReplatformingOwnerCandidate": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components_replatforming.go" \
    || fail=1
  check_block '"ReplatformingOwnershipPacket": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components_replatforming.go" \
    || fail=1
  check_block '"ReplatformingReadinessCounts": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components_replatforming.go" \
    || fail=1
  check_block '"ReplatformingRollupBucket": {' "$SRC_SHA_ROW7" "go/internal/query/openapi/components_replatforming.go" \
    || fail=1
  if [[ "$fail" != "0" ]]; then
    exit 1
  fi
  echo "OK: row-7 components lines all verbatim in pinned component sources"
}

check_row7_components_at

# Row-7 WorkloadContext entry: the dest block is the core
# WorkloadContext region with the shared-helper splice line
# (`"runtime_topology_limits": ` + schema.ImpactRuntimeTopologyLimits)
# expanded in place — JSON keeps the helper's raw indentation, so the
# expansion is a pure line substitution the gate replays from the
# pinned sources. The gate pins both core files' sha256, replays the
# expansion (each bounded-collection splice becomes `{` plus the
# bounded body minus its braces plus its closer — `},` mid-list, `}`
# on the last property), and proves the dest block byte-identical to
# the replay, tolerating only the lane-block last-entry no-comma rule
# the recovery gate already tolerates.
check_row7_workload_context_at() {
  local sha="$SRC_SHA_ROW7"
  local comp="${tmpdir}/row7_workload_session.go"
  local helper="${tmpdir}/row7_runtime_topology_limits.go"
  curl -fsSL --retry 3 "https://raw.githubusercontent.com/${SRC_REPO}/${sha}/go/internal/query/openapi/components_workload_session.go" -o "$comp" || {
    echo "FAIL: fetch go/internal/query/openapi/components_workload_session.go at ${sha}" >&2
    exit 1
  }
  curl -fsSL --retry 3 "https://raw.githubusercontent.com/${SRC_REPO}/${sha}/go/internal/query/openapi/schema/runtime_topology_limits.go" -o "$helper" || {
    echo "FAIL: fetch go/internal/query/openapi/schema/runtime_topology_limits.go at ${sha}" >&2
    exit 1
  }
  local got_hash
  got_hash="$(sha256sum "$comp" | cut -d' ' -f1)"
  if [[ "$got_hash" != "450b2047f974b5b8ffc02ee866e864f3b120f5519d055d96c7c37b01bb740980" ]]; then
    echo "FAIL: go/internal/query/openapi/components_workload_session.go at ${sha} hash ${got_hash} != recorded 450b2047f974b5b8ffc02ee866e864f3b120f5519d055d96c7c37b01bb740980" >&2
    exit 1
  fi
  got_hash="$(sha256sum "$helper" | cut -d' ' -f1)"
  if [[ "$got_hash" != "69b36c54591f597ed46157406dc87ce783ad2f0613c6056be153c0669e5ebde5" ]]; then
    echo "FAIL: go/internal/query/openapi/schema/runtime_topology_limits.go at ${sha} hash ${got_hash} != recorded 69b36c54591f597ed46157406dc87ce783ad2f0613c6056be153c0669e5ebde5" >&2
    exit 1
  fi
  local block
  block="$(awk '/^      "WorkloadContext": \{$/{flag=1} flag{print} flag && /^      \},?$/ && ++closes==1{exit}' "${REPO_ROOT}/openapi/components.json")"
  if [[ -z "$block" ]]; then
    echo "FAIL: no WorkloadContext block in openapi/components.json" >&2
    exit 1
  fi
  local prop="${tmpdir}/row7_wc_property.txt"
  {
    printf '          "runtime_topology_limits": {\n'
    awk '
      /^const boundedCollectionLimits = `\{/{in_b=1; sub(/^[^`]*`/, ""); b[n++]=$0; next}
      in_b && /^}`$/{in_b=0; b[n++]="}"; next}
      in_b{b[n++]= $0; next}
      /^const ImpactRuntimeTopologyLimits = `\{/{in_h=1; sub(/^[^`]*`/, ""); next}
      in_h && /^}`$/{print "}"; in_h=0; next}
      in_h{
        if (index($0, "` + boundedCollectionLimits + `") > 0) {
          name=$0; sub(/^    "/, "", name); sub(/".*$/, "", name)
          printf "    \"%s\": {\n", name
          for (i=1;i<n-1;i++) print b[i]
          if ($0 ~ /`,$/) print "},"; else print "}"
        } else print
      }
    ' "$helper"
  } > "$prop"
  local expected
  expected="$(awk -v prop="$prop" '
    !started && /"WorkloadContext": \{/{started=1; print "      \"WorkloadContext\": {"; next}
    started && !spliced {
      if (index($0, "schema.ImpactRuntimeTopologyLimits") > 0) {
        while ((getline line < prop) > 0) print line
        spliced=1
        next
      }
      print
      next
    }
    spliced {
      if ($0 == "      },") { print "      }"; done=1; exit }
      print
    }
  ' "$comp")"
  if [[ -z "$expected" ]]; then
    echo "FAIL: no WorkloadContext region in pinned component source at ${sha}" >&2
    exit 1
  fi
  if ! diff <(printf '%s\n' "$block") <(printf '%s\n' "$expected") > /dev/null; then
    echo "FAIL: WorkloadContext block differs from the pinned-source replay at ${sha}" >&2
    diff <(printf '%s\n' "$block") <(printf '%s\n' "$expected") >&2 || true
    exit 1
  fi
  echo "OK: WorkloadContext block matches pinned component sources modulo the documented helper expansion"
}

check_row7_workload_context_at

# Version pins referenced by the contract records.
grep -qF 'const CoreReadContractsVersion = "v0"' "${REPO_ROOT}/contracts/upstream/api_boundary.go"
grep -qF 'SuppressionAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/suppression-wire-shapes.txt"
grep -qF 'TerminalFailureAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/terminal-failure-wire-shapes.txt"
grep -qF 'ReplayLedgerAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/replay-ledger-wire-shapes.txt"
grep -qF 'SignInPolicyAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/sign-in-wire-shapes.txt"
grep -qF 'RetirementAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/retirement-wire-shapes.txt"
grep -qF 'AdminIdentityAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/admin-identity-wire-shapes.txt"
grep -qF 'SetupAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/setup-wire-shapes.txt"
grep -qF 'ProviderConfigMutationAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/provider-config-wire-shapes.txt"
grep -qF 'ProviderConfigReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/provider-config-wire-shapes.txt"
grep -qF 'OIDCLoginAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/oidc-login-wire-shapes.txt"
grep -qF 'GitHubLoginAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/github-login-wire-shapes.txt"
grep -qF 'SAMLLoginAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/saml-login-wire-shapes.txt"
grep -qF 'RecoveryAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/recovery-wire-shapes.txt"
grep -qF 'RetireUnclaimedAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/retire-unclaimed-wire-shapes.txt"
grep -qF 'AdminReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/admin-read-wire-shapes.txt"
grep -qF 'AdminIdentityReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/admin-identity-read-wire-shapes.txt"
grep -qF 'GovernanceAuditReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/admin-identity-read-wire-shapes.txt"
grep -qF 'TerminalFailureReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/terminal-failure-read-wire-shapes.txt"
grep -qF 'DeltaUnionCompletenessReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/admin-trio-read-wire-shapes.txt"
grep -qF 'ReindexProgressReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/admin-trio-read-wire-shapes.txt"
grep -qF 'SharedProjectionTuningReportContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/admin-trio-read-wire-shapes.txt"
grep -qF 'CompareReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/compare-read-wire-shapes.txt"
grep -qF 'AuditAppendAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/audit-append-wire-shapes.txt"
grep -qF 'SignInPolicyReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/sign-in-policy-read-wire-shapes.txt"
grep -qF 'MetricsReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/metrics-read-wire-shapes.txt"
grep -qF 'SemanticSearchReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/semantic-search-read-wire-shapes.txt"
grep -qF 'TerraformDriftReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/terraform-drift-read-wire-shapes.txt"
grep -qF 'IaCReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/iac-read-wire-shapes.txt"
grep -qF 'FreshnessReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/freshness-read-wire-shapes.txt"
grep -qF 'ContentPointReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/content-point-read-wire-shapes.txt"
grep -qF 'CodeFlowReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/code-flow-read-wire-shapes.txt"
grep -qF 'ContentSearchReadAdmissionContractVersion = "v1"' "${REPO_ROOT}/contracts/upstream/content-search-read-wire-shapes.txt"
grep -qF 'CodeSearchReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/code-search-read-wire-shapes.txt"
grep -qF 'CloudRuntimeDriftReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/cloud-runtime-drift-read-wire-shapes.txt"
grep -qF 'IaCDeadContentAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/iac-dead-content-wire-shapes.txt"
grep -qF 'CodeGraphReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/code-graph-read-wire-shapes.txt"
grep -qF 'CodeDeadCodeReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/code-dead-code-read-wire-shapes.txt"
grep -qF 'CodeDivergenceReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/code-divergence-read-wire-shapes.txt"
grep -qF 'CodeRelationshipReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/code-relationships-read-wire-shapes.txt"
grep -qF 'KubernetesCorrelationReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/kubernetes-correlation-read-wire-shapes.txt"
grep -qF 'ObservabilityCoverageCorrelationReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/observability-coverage-correlation-read-wire-shapes.txt"
grep -qF 'WorkItemEvidenceReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/work-item-evidence-read-wire-shapes.txt"
grep -qF 'SemanticEvidenceReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/semantic-evidence-read-wire-shapes.txt"
grep -qF 'DependencyReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/dependency-read-wire-shapes.txt"
grep -qF 'ImageReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/image-read-wire-shapes.txt"
grep -qF 'GraphEntityInventoryReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/graph-entity-inventory-read-wire-shapes.txt"
grep -qF 'TagHistoryReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/tag-history-read-wire-shapes.txt"
grep -qF 'RuntimeDeclarationReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/runtime-declaration-read-wire-shapes.txt"
grep -qF 'CloudInventoryReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/cloud-inventory-read-wire-shapes.txt"
grep -qF 'IncidentContextReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/incident-context-read-wire-shapes.txt"
grep -qF 'SSMHostInventoryReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/ssm-host-inventory-read-wire-shapes.txt"
grep -qF 'ServiceCatalogCorrelationReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/service-catalog-correlation-read-wire-shapes.txt"
grep -qF 'CodeownersOwnershipReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/codeowners-ownership-read-wire-shapes.txt"
grep -qF 'EntityReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/entity-read-wire-shapes.txt"
grep -qF 'ImpactReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/impact-read-wire-shapes.txt"
grep -qF 'RepositoryStoryReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/repository-story-read-wire-shapes.txt"
grep -qF 'SupplyChainImpactPacketReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/supply-chain-impact-packet-read-wire-shapes.txt"
grep -qF 'CodeGraphScanReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/code-graph-scan-read-wire-shapes.txt"
grep -qF 'CodeContentInvestigationReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/code-content-investigation-read-wire-shapes.txt"
grep -qF 'CodeHardcodedSecretReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/code-hardcoded-secret-read-wire-shapes.txt"
grep -qF 'CodeCypherReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/code-cypher-read-wire-shapes.txt"
grep -qF 'CodeLanguageQueryReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/code-query-read-wire-shapes.txt"
grep -qF 'StatusReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/status-read-wire-shapes.txt"
grep -qF 'SupplyChainReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/supply-chain-read-wire-shapes.txt"
grep -qF 'StatusExtraReadAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/status-extra-read-wire-shapes.txt"
grep -qF 'SessionResolverAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/session_admission.go"
grep -qF 'BrowserSessionAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/session_admission.go"
grep -qF 'LocalIdentityAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/session_admission.go"
grep -qF 'APITokenAdmissionContractVersion = "v0"' "${REPO_ROOT}/contracts/upstream/session_admission.go"
echo "OK: version pins v0 present"

# D9 SAML-login wave: no dest-side client on the lane (arbiter ruling
# decision 3, binding). api/d9saml.go must name no dest-side client
# type, interface, or import — no store, no provider config, no
# verifier, no keyring, no client library — and must contain no form or
# body read: the ACS form crosses opaquely inside the shared streaming
# forward. Fails closed on any match (the in-suite source tests
# TestD9SAMLNative_NoDestSideFormReads and
# TestD9SAMLNative_NoDestSideClientSymbols prove the same list).
for symbol in SAMLStore SAMLProviderConfig ServiceProviderConfig samlauth secretcrypto keyring; do
  if grep -qF "$symbol" "${REPO_ROOT}/api/d9saml.go"; then
    echo "FAIL: api/d9saml.go names ${symbol}: no dest-side SAML client on this lane" >&2
    exit 1
  fi
done
for call in ParseForm FormValue PostForm MultipartForm 'ReadAll(' MaxBytesReader; do
  if grep -qF "$call" "${REPO_ROOT}/api/d9saml.go"; then
    echo "FAIL: api/d9saml.go contains ${call}: no dest-side form/body read on this lane" >&2
    exit 1
  fi
done
echo "OK: api/d9saml.go carries no dest-side client or form/body read"

# SAML-triple termination: no dest-side client on the lane (arbiter
# ruling decision 3, binding). api/saml_terminate.go must name no
# dest-side client type, interface, or import — no store, no provider
# config, no verifier, no keyring, no client library — and above all
# never GetSAMLProvider: that store method returns the SP key material
# (service-provider private key, IdP metadata) that must never leave
# core, so the dest-side metadata call is deliberately named
# FetchSAMLMetadata instead. The lane must also contain no form parse
# and no provider extraction: the ACS form crosses as bounded bytes
# (the ReadAll-over-LimitReader size bound is the one deliberate
# exception — size-bounding is not parsing) and the provider path
# value crosses whole, never segmented. Fails closed on any match
# (the in-suite source test TestSAMLTerm_LaneFileHygiene proves the
# same list plus the log/store/lock bans).
for symbol in GetSAMLProvider SAMLStore SAMLProviderConfig ServiceProviderConfig samlauth secretcrypto keyring; do
  if grep -qF "$symbol" "${REPO_ROOT}/api/saml_terminate.go"; then
    echo "FAIL: api/saml_terminate.go names ${symbol}: no dest-side SAML client on this lane" >&2
    exit 1
  fi
done
for call in ParseForm FormValue PostForm MultipartForm MultipartReader MaxBytesReader 'PathValue(' '.RequestURI'; do
  if grep -qF "$call" "${REPO_ROOT}/api/saml_terminate.go"; then
    echo "FAIL: api/saml_terminate.go contains ${call}: no dest-side form parse or path extraction on this lane" >&2
    exit 1
  fi
done
echo "OK: api/saml_terminate.go carries no dest-side client or form parse"

# Wave-1 Freshness lane: no dest-side store on the lane (arbiter
# Wave-1 ruling, sealed 3-method admission). api/freshness_terminate.go
# and api/freshness_wave.go must name no dest-side store, reader port,
# or ledger/summary/snapshot symbol — the pin's store, readers, ledger
# flag, summary reader, and snapshot legs all stay core-side, and the
# lane forwards the filter queries opaquely (no query, form, or path
# parse). Fails closed on any match (the in-suite source test
# TestFreshnessTerm_LaneFileHygiene proves the same list).
for lane in freshness_terminate routes_status; do
  for symbol in postgres StatusStore ReadStore LedgerReadEnabled WithSummaryReader SummaryReader Snapshot 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: Wave-1 Freshness lane files carry no dest-side store or parse"

# Wave-2 Content lane: no dest-side store on the lane (arbiter Wave-2
# ruling, sealed 3-method admission). api/content_terminate.go and
# api/content_wave.go must name no dest-side store, reader port, search
# or list leg, or scoped-entity symbol — the pin's store, readers, and
# out-of-pin legs all stay core-side, and the lane forwards the request
# bodies opaquely (no query, form, path, or body parse). Fails closed
# on any match (the in-suite source test
# TestContentPointReadsTerm_LaneFileHygiene proves the same list).
for lane in content_terminate routes_content; do
  for symbol in postgres ContentStore ContentReader ReadStore SearchFileContent SearchEntityContent ListRepoFiles ListRepoEntities GetEntityContentInRepositories 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"repo_id"' '"relative_path"' '"entity_id"' '"start_line"' '"end_line"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: Wave-2 Content lane files carry no dest-side store or parse"

# W4 Content search lane (satellite eshu-hq/eshu-api#111): no dest-side
# store on the lane (arbiter W4 ruling, sealed 10-method admission).
# api/content_search_terminate.go and api/content_search_wave.go must
# name no dest-side store, reader port, or search/list leg symbol — the
# pin's store and readers all stay core-side, and the lane forwards the
# request bodies opaquely (no query, form, path, or body parse). Fails
# closed on any match (the in-suite source test
# TestContentSearchTerm_LaneFileHygiene proves the same list).
for lane in content_search_terminate routes_content; do
  for symbol in postgres ContentStore ContentReader ReadStore SearchFileContent SearchEntityContent ListRepoFiles ListRepoEntities GetEntityContentInRepositories 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"repo_id"' '"relative_path"' '"entity_id"' '"start_line"' '"end_line"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: W4 Content search lane files carry no dest-side store or parse"

# W4 Code search lane (satellite eshu-hq/eshu-api#113): no dest-side
# store on the lane (arbiter W4 ruling, sealed 9-method admission, no
# transport constructor by design). api/code_search_terminate.go and
# api/code_search_wave.go must name no dest-side store, reader port,
# graph/content leg, or out-of-pin leg symbol — the pin's graph reader,
# content reader, and out-of-pin legs (exact-name twins, file legs,
# ledger/summary/snapshot, point reads) all stay core-side, and the
# lane forwards the request bodies opaquely (no query, form, path, or
# body parse). Fails closed on any match (the in-suite source test
# TestCodeSearchTerm_LaneFileHygiene proves the same list).
for lane in code_search_terminate routes_code_analysis; do
  for symbol in postgres GraphQuery ContentReader ReadStore RunSingle SearchEntityNames SearchSymbols SearchCodeCandidates SearchEntitiesByName SearchEntityContent ListRepoEntitiesByIDs 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"query"' '"repo_id"' '"language"' '"limit"' '"offset"' '"exact"' '"rank_cursor"' '"symbol"' '"match_mode"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: W4 Code search lane files carry no dest-side store or parse"

# Satellite Wave-4 Drift termination (eshu-hq/eshu-api#117): no
# dest-side store on the lane (arbiter W8b ruling, sealed 2-method
# admission, no transport constructor by design).
# api/drift_terminate.go and api/drift_wave.go must name no dest-side
# store, reader port, or drift leg symbol — the pin's multi-cloud
# drift store and the out-of-pin graph/content/snapshot/ledger legs
# all stay core-side, and the lane forwards the request bodies and
# packet queries opaquely (no query, form, path, or body parse). Fails
# closed on any match (the in-suite source test
# TestDriftTerm_LaneFileHygiene proves the same list).
for lane in drift_terminate routes_cloud; do
  for symbol in postgres MultiCloudRuntimeDrift CloudRuntimeDriftReadAdmission ListActiveMultiCloudRuntimeDriftFindings CountActiveMultiCloudRuntimeDriftFindings ReadStore GraphQuery ContentReader RunSingle 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"scope_id"' '"provider"' '"limit"' '"offset"' '"cloud_resource_uid"' '"finding_kinds"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: Wave-4 Drift lane files carry no dest-side store or parse"

# Satellite Wave-5 dead-route termination (eshu-hq/eshu-api#119): no
# dest-side store, port, or parse of Content on the lane (arbiter W8b
# ruling, sealed 4-method supplemental admission). api/iac.go must name
# no dest-side Content symbol — the pin's four ContentStore reads and
# the out-of-pin graph/inventory/management/selector/reachability legs
# all stay core-side, and the lane forwards the request bodies
# opaquely (no query, form, path, or body-key parse). Pin names in
# comments stay allowed (the lane record names its pins); only
# executable coupling fails. Fails closed on any match (the in-suite
# source test TestIaCLaneFileHygiene proves the same list).
for symbol in ContentStore ContentReader ListRepositories MatchRepositories ListRepoFiles GetFileContent RepositoryCatalogEntry FileContent querycontract postgres 'database/sql' sql.DB sql.Open; do
  if grep -qF "$symbol" "${REPO_ROOT}/api/iac.go"; then
    echo "FAIL: api/iac.go names ${symbol}: no dest-side Content on this lane" >&2
    exit 1
  fi
done
for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"repo_id"' '"repo_ids"' '"families"' '"limit"' '"offset"' 'slog.' 'tracing.' 'span.' 'json.Marshal' 'sync.' 'Mutex'; do
  if grep -qF "$call" "${REPO_ROOT}/api/iac.go"; then
    echo "FAIL: api/iac.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
    exit 1
  fi
done
echo "OK: Wave-5 dead-route lane file carries no dest-side Content or parse"

# Satellite Wave-7 G-a termination (eshu-hq/eshu-api#121): no
# dest-side store, port, or parse of the graph/content reads on the
# lane (arbiter Wave-7 ruling, sealed 3-method admission, no transport
# constructor by design). api/code_graph_terminate.go and
# api/code_graph_wave.go must name no dest-side store, reader port,
# graph/content leg, or out-of-pin leg symbol — the pin's graph
# reader, content reader, and out-of-pin relationship/summary/ledger
# legs all stay core-side, and the lane forwards the request bodies
# opaquely (no query, form, path, or body-key parse). Fails closed on
# any match (the in-suite source test
# TestCodeGraphTerm_LaneFileHygiene proves the same list).
for lane in code_graph_terminate routes_code; do
  for symbol in postgres CodeGraphReadAdmission GraphQuery ContentStore ContentReader ReadStore RunSingle SearchEntitiesByName 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"repo_id"' '"cross_repo"' '"start_repo_id"' '"end_repo_id"' '"max_depth"' '"max_paths"' '"metric_type"' '"limit"' '"offset"' '"method"' '"service_id"' '"service_name"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: Wave-7 G-a lane files carry no dest-side store or parse"

# Satellite dead-code termination (eshu-hq/eshu-api#124): no dest-side
# store, port, or parse of the graph/content reads on the lane (arbiter
# SUPPLEMENTAL-PIN-OWED ruling, sealed 14-method admission, no transport
# constructor by design). api/dead_code_terminate.go and
# api/dead_code_wave.go must name no dest-side store, reader port,
# graph/content leg, or out-of-pin leg symbol — the pin's graph reader,
# content reader, and out-of-pin search/list/file/summary/ledger legs
# all stay core-side, and the lane forwards the request bodies
# opaquely (no query, form, path, or body-key parse). Fails closed on
# any match (the in-suite source test
# TestDeadCodeTerm_LaneFileHygiene proves the same list).
for lane in dead_code_terminate routes_code; do
  for symbol in postgres CodeDeadCodeReadAdmission GraphQuery ContentStore ContentReader ReadStore DeadCodeCandidateRows CrossRepoDeadCodeConsumerEvidence RepositoryCoverage 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"repo_id"' '"language"' '"candidate_kind"' '"limit"' '"consumer_repo_ids"' '"evidence_detail"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: dead-code lane files carry no dest-side store or parse"
# Satellite divergence termination (eshu-hq/eshu-api#125): no
# dest-side store, port, or parse of the divergence reads on the
# lane (arbiter supplemental ruling, sealed 6-method admission, no
# transport constructor by design). api/code_divergence_terminate.go
# and api/code_divergence_wave.go must name no dest-side store,
# reader port, content/graph leg, or out-of-pin leg symbol — the
# pin's content and graph readers and the out-of-pin
# file-content/ledger/summary/snapshot legs all stay core-side, and
# the lane forwards the request bodies opaquely (no query, form,
# path, or body-key parse). Fails closed on any match (the in-suite
# source test TestCodeDivergenceTerm_LaneFileHygiene proves the same
# list).
for lane in code_divergence_terminate routes_code; do
  for symbol in postgres CodeDivergenceReadAdmission GraphQuery ContentStore ContentReader ReadStore DivergenceMembers DriftedFinding 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"repo_id"' '"kind"' '"fingerprint"' '"top_per_kind"' '"limit"' '"offset"' '"include_tests"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: divergence lane files carry no dest-side store or parse"
# Satellite G-b relationships termination (eshu-hq/eshu-api#122): no
# dest-side store, port, or parse of the G-b reads on the lane
# (arbiter SUFFICIENT ruling, sealed 17-method admission, no transport
# constructor by design). api/relationship_terminate.go and
# api/relationship_wave.go must name no dest-side store, reader port,
# graph/content leg, or out-of-pin leg symbol — the pin's graph and
# content readers and the out-of-pin file-content/ledger/summary legs
# all stay core-side, and the lane forwards the request bodies
# opaquely (no query, form, path, or body-key parse). Fails closed on
# any match (the in-suite source test
# TestRelationshipTerm_LaneFileHygiene proves the same list).
for lane in relationship_terminate routes_code; do
  for symbol in postgres CodeRelationshipReadAdmission GraphQuery ContentStore ContentReader ReadStore GetEntityContent SearchEntitiesByName ListRepoFiles 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"entity_id"' '"transitive"' '"query_type"' '"relationship_type"' '"direction"' '"max_depth"' '"limit"' '"offset"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: relationships lane files carry no dest-side store or parse"
# Satellite W6b scan termination (eshu-hq/eshu-api#98): no dest-side
# store, port, or parse of the W6b reads on the lane (arbiter
# supplemental ruling §2A, sealed 2-method admission, no transport
# constructor by design). api/code_scan_terminate.go and
# api/code_scan_wave.go must name no dest-side store, reader port,
# graph/content leg, or out-of-pin leg symbol — the pin's graph and
# content readers and the out-of-pin file-content/ledger/summary legs
# all stay core-side, and the lane forwards the request bodies
# opaquely (no query, form, path, or body-key parse). Fails closed on
# any match (the in-suite source test
# TestCodeScanTerm_LaneFileHygiene proves the same list).
for lane in code_scan_terminate routes_code_analysis; do
  for symbol in postgres CodeGraphScanReadAdmission GraphQuery ContentStore ContentReader ReadStore ListRepoEntitiesByIDs 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"query"' '"ecosystem"' '"unique_only"' '"limit"' '"offset"' '"repo_id"' '"entity_id"' '"function_name"' '"check"' '"language"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: scan lane files carry no dest-side store or parse"
# Satellite W6c investigation termination (eshu-hq/eshu-api#98): no
# dest-side store, port, or parse of the W6c investigation reads on
# the lane (arbiter supplemental ruling §2B, sealed 3-method
# admission, no constructor surface by design).
# api/code_investigation_terminate.go and
# api/code_investigation_wave.go must name no dest-side store, reader
# port, graph/content leg, or out-of-pin leg symbol — the pin's
# content readers and the out-of-pin graph, file-content,
# ledger/summary/snapshot legs all stay core-side, and the lane
# forwards the request bodies opaquely (no query, form, path, or
# body-key parse). Fails closed on any match (the in-suite source
# test TestCodeInvestigationTerm_LaneFileHygiene proves the same
# list).
for lane in code_investigation_terminate routes_code_analysis; do
  for symbol in postgres CodeContentInvestigationReadAdmission GraphQuery ContentStore ContentReader ReadStore InspectStructuralInventory InvestigateCodeTopic CountStructuralInventoryByFile 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"topic"' '"intent"' '"repo_id"' '"limit"' '"offset"' '"inventory_kind"' '"entity_kind"' '"file_path"' '"symbol"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: investigation lane files carry no dest-side store or parse"
# Satellite W6c secrets termination (eshu-hq/eshu-api#98): no
# dest-side store, port, or parse of the W6c secret read on the lane
# (arbiter supplemental ruling §2C, isolated least-privilege, sealed
# 2-method admission, no constructor surface by design).
# api/code_secrets_terminate.go and api/code_secrets_wave.go must name
# no dest-side store, reader port, graph/content leg, or out-of-pin
# leg symbol — the pin's content readers and the out-of-pin graph,
# file-content, ledger/summary/snapshot legs all stay core-side, and
# the lane forwards the request body opaquely (no query, form, path,
# or body-key parse). Fails closed on any match (the in-suite source
# test TestCodeSecretsTerm_LaneFileHygiene proves the same list).
for lane in code_secrets_terminate routes_code_analysis; do
  for symbol in postgres CodeHardcodedSecretReadAdmission GraphQuery ContentStore ContentReader ReadStore InvestigateHardcodedSecrets 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"repo_id"' '"finding_kinds"' '"limit"' '"offset"' '"include_suppressed"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: secrets lane files carry no dest-side store or parse"
# Satellite W6d cypher termination (eshu-hq/eshu-api#98): no dest-side
# store, port, or parse of the W6d reads on the lane (arbiter
# supplemental ruling §2D, sealed 1-method admission, no constructor
# surface by design, shared-key-only grant-class gate ported by the
# wave gate). api/code_cypher_terminate.go and api/code_cypher_wave.go
# must name no dest-side store, reader port, graph leg, or out-of-pin
# leg symbol — the pin's graph reader and the out-of-pin
# file-content/ledger/summary/snapshot legs all stay core-side, and
# the lane forwards the request bodies opaquely (no query, form,
# path, or body-key parse). Fails closed on any match (the in-suite
# source test TestCodeCypherTerm_LaneFileHygiene proves the same
# list).
for lane in code_cypher_terminate routes_code_analysis; do
  for symbol in postgres CodeCypherReadAdmission GraphQuery ContentStore ContentReader ReadStore ValidateReadOnlyCypher 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"cypher_query"' '"limit"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: cypher lane files carry no dest-side store or parse"
# Satellite W6c language-query termination (eshu-hq/eshu-api#98): no
# dest-side store, port, or parse of the W6c language read on the lane
# (arbiter supplemental ruling §2E, sealed 4-method admission, no
# constructor surface by design). api/code_language_terminate.go and
# api/code_language_wave.go must name no dest-side store, reader port,
# graph/content leg, or out-of-pin leg symbol — the pin's graph and
# content readers and the out-of-pin file-content, ledger, summary,
# and snapshot legs all stay core-side, and the lane forwards the
# request bodies opaquely (no query, form, path, or body-key parse).
# Fails closed on any match (the in-suite source test
# TestCodeLanguageTerm_LaneFileHygiene proves the same list).
for lane in code_language_terminate routes_code_analysis; do
  for symbol in postgres CodeLanguageQueryReadAdmission CodeQueryReadAdmission GraphQuery ContentStore ContentReader ReadStore SearchEntitiesByLanguageAndType ListEntityMetadataByIDsForAccess 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"language"' '"entity_type"' '"query"' '"repo_id"' '"limit"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: language lane files carry no dest-side store or parse"

# W8b-narrow lane: no dest-side store, port, or parse on the lane
# (arbiter SUPPLEMENTAL-PIN-OWED rulings, sealed narrow admissions,
# no transport constructor by design). api/w8bnarrow_terminate.go and
# api/w8bnarrow_wave.go must name no dest-side store, reader port,
# graph/content leg, or out-of-pin leg symbol — the pins' readers and
# the out-of-pin grant/summary legs all stay core-side, and the lane
# forwards the request bodies opaquely (no query, form, path, or
# body-key parse). Fails closed on any match (the in-suite source test
# TestW8bNarrowTerm_LaneFileHygiene proves the same list).
for lane in w8bnarrow_terminate routes_services; do
  for symbol in postgres KubernetesCorrelationReadAdmission ObservabilityCoverageCorrelationReadAdmission WorkItemEvidenceReadAdmission SemanticEvidenceReadAdmission DependencyReadAdmission ImageReadAdmission GraphEntityInventoryReadAdmission TagHistoryReadAdmission RuntimeDeclarationReadAdmission CloudInventoryReadAdmission IncidentContextReadAdmission SSMHostInventoryReadAdmission ServiceCatalogCorrelationReadAdmission CodeownersOwnershipReadAdmission GraphQuery ContentStore ContentReader ReadStore 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"repo_id"' '"limit"' '"offset"' '"incident_id"' '"image"' '"kind"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: w8bnarrow lane files carry no dest-side store or parse"

# Wave-1b lane: no dest-side store, port, parse, or component home
# on the lane (Wave-1b ruling, sealed single-method admission, no
# transport constructor by design, FS conditions). The lane files
# must name no dest-local ESHU_COMPONENT_HOME — core reads its own
# registry on the forwarded call — and no reader port, query/form
# parse, or out-of-pin leg symbol (the pin's registry read plus the
# install/enable/disable/list legs all stay core-side, and the lane
# forwards the request bodies opaquely). Fails closed on any match
# (the in-suite source test TestCompextTerm_LaneFileHygiene proves
# the same list).
for lane in compext_terminate routes_services; do
  for symbol in ESHU_COMPONENT_HOME ComponentExtensionReadAdmission GraphQuery ContentStore ContentReader ReadStore 'database/sql' sql.DB sql.Open slog. tracing. span. json.Marshal sync. Mutex; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"component_id"' '"limit"' '"offset"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: compext lane files carry no dest-side store or parse"

# G2 reads termination (eshu-hq/eshu#9669, satellite eshu-hq/eshu-api#101
# RE:G2V2): no dest-side store, port, or parse on the lane (the 5 v0
# pins' readers all stay core-side; the pin names are cited in comments
# and contracts/g2-wave.md only, never imported). The lane files must
# name no pin admission type, store handle, reader port, query/form
# parser, request-URI sighting, path-param key sighting, logger/tracer
# reference, or serialization primitive or lock. Fails closed on any
# match (the in-suite source test TestG2Term_LaneFileHygiene proves the
# same list).
for lane in g2_terminate routes_catalog; do
  for symbol in ExtractionReadinessReadAdmission FactSchemaReadAdmission SurfaceInventoryReadAdmission VisualizationReadAdmission ManifestDependenciesReadAdmission postgres ReadStore 'database/sql' sql.DB sql.Open slog. tracing. span. json.Marshal sync. Mutex; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store or pin import on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"Location"' '"Set-Cookie"' '"family"' '"fact_kind"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: g2 lane files carry no dest-side store or parse"

# Satellite W5 entity/impact/story/packet termination (eshu-hq/eshu-api#97):
# no dest-side store, port, or parse of the W5 reads on the lane
# (supplemental arbiter ruling, sealed 30/14/15/5-method admissions, no
# transport constructor by design). The 8 W5 lane files
# (api/entity_terminate.go, api/entity_wave.go, api/impact_terminate.go,
# api/impact_wave.go, api/story_terminate.go, api/story_wave.go,
# api/packet_terminate.go, api/packet_wave.go) must name no dest-side
# store, reader port, graph/content/topic/live/ECS/explanation/readiness
# leg, or out-of-pin leg symbol — the pins' stores all stay core-side,
# and the lane forwards the request bodies opaquely (no query, form,
# path, or body-key parse). Fails closed on any match (the in-suite
# source test TestW5LaneFileHygiene proves the same list).
for lane in entity_terminate routes_services impact_terminate routes_impact story_terminate routes_repositories packet_terminate; do
  for symbol in postgres EntityReadAdmission ImpactReadAdmission RepositoryStoryReadAdmission SupplyChainImpactPacketReadAdmission GraphQuery ContentStore ContentReader ReadStore GetEntityContent SearchEntitiesByName ListRepoFiles MatchRepositories RunSingle InvestigateCodeTopic ListRunningTasks ListLiveIdentityMatches HasLiveIdentityMatch ExplainSupplyChainImpact ReadSupplyChainImpactReadiness 'database/sql' sql.DB sql.Open; do
    if grep -qF "$symbol" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go names ${symbol}: no dest-side store on this lane" >&2
      exit 1
    fi
  done
  for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"Location"' '"Set-Cookie"' '"entity_id"' '"service_name"' '"repo_id"' '"scope_id"' '"topic"' '"max_depth"' '"limit"' '"offset"'; do
    if grep -qF "$call" "${REPO_ROOT}/api/${lane}.go"; then
      echo "FAIL: api/${lane}.go contains ${call}: no dest-side query/form/path/body-key parse on this lane" >&2
      exit 1
    fi
  done
done
echo "OK: W5 lane files carry no dest-side store or parse"

# W7-read admin sign-in-policy lane: no dest-side store on the lane
# (arbiter W7 ruling, sealed 1-method admission). api/
# signinpolicy_admin_terminate.go must name no dest-side store,
# reader port, or table symbol — the pin's store stays core-side,
# and the lane forwards the keyed call opaquely (no query, form,
# path, or credential parse; the tenant and the credential cross
# whole). Fails closed on any match (the in-suite source test
# TestAdminSignInPolicyTerm_LaneFileHygiene proves the same list).
for symbol in postgres SignInPolicyStore ReadStore IdentitySubjectStore 'database/sql' sql.DB sql.Open; do
  if grep -qF "$symbol" "${REPO_ROOT}/api/signinpolicy_admin_terminate.go"; then
    echo "FAIL: api/signinpolicy_admin_terminate.go names ${symbol}: no dest-side store on this lane" >&2
    exit 1
  fi
done
for call in '.Query(' ParseForm FormValue PathValue '.RequestURI' '"tenant_id"' '"Authorization"'; do
  if grep -qF "$call" "${REPO_ROOT}/api/signinpolicy_admin_terminate.go"; then
    echo "FAIL: api/signinpolicy_admin_terminate.go contains ${call}: no dest-side query/form/path/credential parse on this lane" >&2
    exit 1
  fi
done
echo "OK: W7-read admin sign-in-policy lane file carries no dest-side store or parse"

# No-core-import proof against this repo (see check_no_core_import
# above; scripts/check-parity-selftest.sh pins its red legs).
check_no_core_import "${REPO_ROOT}"

# Per-wave parity fragments (see run_parity_includes above); bare call.
run_parity_includes "${REPO_ROOT}/scripts/parity.d"

echo "parity: all checks passed"

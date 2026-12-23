#!/bin/bash
#
# Argument tests for the Maven and .NET build-image wrappers, run on the host
# with stub mvn, dotnet and yq:
#
#   - images/build-maven/build.sh
#   - images/build-dotnet/build.sh
#
# Both must hand every argument to the tool as the exact bytes the caller wrote,
# one argv element each, and fail when a step fails. The images themselves are
# covered by images/build-<lang>/tests/smoke.sh.
#
# Usage: images/_shared/tests/maven-dotnet-args.test.sh
set -uo pipefail

# The harness (stubs, run_script, argv assertions, pass/fail counters).
# shellcheck source-path=SCRIPTDIR source=entrypoint-args.test.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/entrypoint-args.test.sh"

readonly MAVEN_SCRIPT="${REPO_ROOT}/images/build-maven/build.sh"
readonly DOTNET_SCRIPT="${REPO_ROOT}/images/build-dotnet/build.sh"
readonly CALL_PREFIX="CALL:"
readonly POM_TEXT="<project><version>0</version></project>"
readonly SPACED_ARG="-Dname=two words"
readonly TEST_CATEGORIES_QUERY=".testCategories[]"
readonly PUBLISH_EXTRA_QUERY='.publish[0].extraArgs // ""'

MAVEN_WORK=""
DOTNET_WORK=""
APP_SHIM=""
YQ_ANSWERS=""

setup_wrappers() {
  setup
  MAVEN_WORK="${TMP_ROOT}/maven-work"
  DOTNET_WORK="${TMP_ROOT}/dotnet-work"
  YQ_ANSWERS="${TMP_ROOT}/yq-answers"
  APP_SHIM="${TMP_ROOT}/app-shim.sh"

  # mvn and dotnet log one CALL line and then one line per argument.
  # STUB_FAIL_ON=<argument> fails that invocation; versions:set edits pom.xml.
  local tool
  for tool in mvn dotnet; do
    cat > "${STUB_DIR}/${tool}" <<STUB
#!/usr/bin/env bash
printf '${CALL_PREFIX}${tool}\n' >> "\${ARGV_LOG:?}"
printf '${ARGV_PREFIX}%s\n' "\$@" >> "\${ARGV_LOG}"
status=0
for arg in "\$@"; do
  [ "\${arg}" = "versions:set" ] && printf 'changed\n' >> pom.xml
  [ "\${arg}" = "\${STUB_FAIL_ON:-}" ] && status=42
done
exit "\${status}"
STUB
    chmod +x "${STUB_DIR}/${tool}"
  done

  # yq answers a query with the content of the file named after it.
  cat > "${STUB_DIR}/yq" <<'STUB'
#!/usr/bin/env bash
answer="${YQ_ANSWERS:?}/$(printf '%s' "$2" | tr -c 'A-Za-z0-9' '_')"
[ ! -f "${answer}" ] || cat "${answer}"
STUB
  chmod +x "${STUB_DIR}/yq"

  # The .NET wrapper does 'cd /app'; point that one path at the fixture.
  cat > "${APP_SHIM}" <<SHIM
cd() {
  if [ "\${1:-}" = "${GO_APP_DIR}" ]; then builtin cd "${DOTNET_WORK}"; else builtin cd "\$@"; fi
}
SHIM
}

# ── assertions ───────────────────────────────────────────────────────────────

# call_argv <n> prints the logged argv of the n-th tool invocation.
call_argv() {
  awk -v want="$1" -v call="^${CALL_PREFIX}" '$0 ~ call { seen++; next } seen == want' "${ARGV_LOG}"
}

call_count() { grep -c "^${CALL_PREFIX}" "${ARGV_LOG}"; }

call_has() { grep -Fxq -- "${ARGV_PREFIX}$2" <<< "$(call_argv "$1")"; }

# call_is <n> <arg...> matches the whole argv of one invocation, in order.
call_is() {
  local call="$1"
  shift
  [ "$(call_argv "${call}")" = "$(printf "${ARGV_PREFIX}%s\n" "$@")" ]
}

# check <case> <condition command...> records the outcome of one case.
check() {
  local case_name="$1"
  shift
  not_hung "${case_name}" || return
  if "$@"; then
    record_pass "${case_name}"
  else
    record_fail "${case_name}" "assertion failed: $*"
  fi
}

status_is() { [ "${LAST_STATUS}" -eq "$1" ]; }
stderr_has() { grep -Fq -- "$1" "${LAST_STDERR}"; }
nothing_ran() { [ ! -s "${ARGV_LOG}" ]; }
not_executed() { [ ! -e "${EXEC_MARKER}" ]; }

rejected_with() { status_is 1 && stderr_has "$1" && nothing_ran; }

# ── build-maven ──────────────────────────────────────────────────────────────

reset_maven_project() {
  rm -rf -- "${MAVEN_WORK}"
  mkdir -p -- "${MAVEN_WORK}/target"
  printf '%s\n' "${POM_TEXT}" > "${MAVEN_WORK}/pom.xml"
}

# run_maven <case> [env assignments...] -- <goals> [args...]
run_maven() {
  local case_name="$1" envs=()
  shift
  while [ "$1" != "--" ]; do envs+=("$1"); shift; done
  shift
  local goals="$1"
  shift
  reset_maven_project
  run_script "${case_name}" "${MAVEN_SCRIPT}" ${envs[@]+"${envs[@]}"} -- \
    "${goals}" --workdir "${MAVEN_WORK}" "$@"
}

pom_restored() {
  [ "$(cat "${MAVEN_WORK}/pom.xml")" = "${POM_TEXT}" ] && [ ! -e "${MAVEN_WORK}/pom.xml.bak" ]
}

maven_argv_ok() {
  local marker="\$(touch ${EXEC_MARKER})"
  status_is 0 && [ "$(call_count)" -eq 2 ] \
    && call_is 1 versions:set "-DnewVersion=1.0 ${marker}" clean -q \
    && call_is 2 clean install "${SPACED_ARG}" "-Dtest=Test*" "-Da=${marker}|x;y" \
    && not_executed && pom_restored
}

maven_argument_case() {
  local case_name="maven forwards goals, version and arguments verbatim"
  local marker="\$(touch ${EXEC_MARKER})"
  run_maven "${case_name}" -- clean,install --version "1.0 ${marker}" \
    "${SPACED_ARG}" "-Dtest=Test*" "-Da=${marker}|x;y"
  check "${case_name}" maven_argv_ok
}

maven_goals_only_ok() { status_is 0 && call_is 1 -DskipTests package && pom_restored; }

maven_named_pom_ok() { status_is 0 && [ -f "${MAVEN_WORK}/target/svc-2.0.pom" ] && pom_restored; }

maven_exec_ok() { status_is 0 && call_is 1 -B package; }

maven_failure_ok() { status_is 1 && pom_restored; }

maven_version_failure_ok() { status_is 42 && [ "$(call_count)" -eq 1 ] && pom_restored; }

maven_usage_ok() { status_is 1 && nothing_ran && grep -Fq "Usage:" "${LAST_STDOUT}"; }

maven_behaviour_cases() {
  local case_name="maven splits comma-separated goals and skips versions:set"
  run_maven "${case_name}" -- -DskipTests,package --version ""
  check "${case_name}" maven_goals_only_ok

  case_name="maven --name keeps the versioned pom"
  run_maven "${case_name}" -- package --version 2.0 --name svc
  check "${case_name}" maven_named_pom_ok

  case_name="maven --exec splits into executable and options"
  run_maven "${case_name}" -- package --exec "mvn -B"
  check "${case_name}" maven_exec_ok

  case_name="maven fails and restores the pom when the build fails"
  run_maven "${case_name}" STUB_FAIL_ON=package -- package --version 2.0
  check "${case_name}" maven_failure_ok

  case_name="maven stops when versions:set fails"
  run_maven "${case_name}" STUB_FAIL_ON=versions:set -- package --version 2.0
  check "${case_name}" maven_version_failure_ok

  case_name="maven rejects an empty --exec"
  run_maven "${case_name}" -- package --exec ""
  check "${case_name}" rejected_with "Error: --exec requires a value"

  case_name="maven prints usage without goals"
  run_script "${case_name}" "${MAVEN_SCRIPT}" --
  check "${case_name}" maven_usage_ok
}

run_maven_group() {
  local flag case_name
  for flag in --version --name --exec --workdir; do
    case_name="maven rejects ${flag} without a value"
    run_maven "${case_name}" -- compile "${flag}"
    check "${case_name}" rejected_with "Error: ${flag} requires a value"
  done
  maven_argument_case
  maven_behaviour_cases
}

# ── build-dotnet ─────────────────────────────────────────────────────────────

# yq_answer <query> <answer>
yq_answer() {
  printf '%s\n' "$2" > "${YQ_ANSWERS}/$(printf '%s' "$1" | tr -c 'A-Za-z0-9' '_')"
}

reset_dotnet_project() {
  rm -rf -- "${DOTNET_WORK}" "${YQ_ANSWERS}"
  mkdir -p -- "${DOTNET_WORK}" "${YQ_ANSWERS}"
  : > "${DOTNET_WORK}/app.sln"
  : > "${DOTNET_WORK}/build-config.yaml"
  # A file the glob arguments match, so an unquoted expansion really expands.
  : > "${DOTNET_WORK}/${GLOB_BAIT_FILE}"
  yq_answer '.publish | length' 0
  yq_answer '.pack | length' 0
  yq_answer '.extraCommands | length' 0
}

# run_dotnet <case> [env assignments...] -- [args...]; the caller resets the
# project first so it can adjust the config.
run_dotnet() {
  local case_name="$1" envs=()
  shift
  while [ "$1" != "--" ]; do envs+=("$1"); shift; done
  shift
  run_script "${case_name}" "${DOTNET_SCRIPT}" BASH_ENV="${APP_SHIM}" \
    YQ_ANSWERS="${YQ_ANSWERS}" ${envs[@]+"${envs[@]}"} -- "$@"
}

dotnet_argv_ok() {
  local marker="\$(touch ${EXEC_MARKER})"
  local version="/p:VersionPrefix=1.0; ${marker}"
  status_is 0 && [ "$(call_count)" -eq 2 ] \
    && call_is 1 build ./app.sln -v m -c Release "${version}" "${SPACED_ARG}" "${GLOB_PATTERN_ARG}" "${marker}" \
    && call_has 2 "TestCategory=UnitTest|TestCategory=Smoke Test" \
    && call_has 2 "${SPACED_ARG}" && call_has 2 "${marker}" && call_has 2 "${GLOB_PATTERN_ARG}" \
    && [ "$(call_argv 2 | tail -n 3 | head -n 1)" = "${ARGV_PREFIX}${marker}" ] \
    && [ "$(call_argv 2 | tail -n 2 | head -n 1)" = "${ARGV_PREFIX}--" ] \
    && not_executed
}

dotnet_argument_case() {
  local case_name="dotnet forwards version and arguments verbatim, before '--' on test"
  local marker="\$(touch ${EXEC_MARKER})"
  reset_dotnet_project
  yq_answer "${TEST_CATEGORIES_QUERY}" $'UnitTest\nSmoke Test'
  run_dotnet "${case_name}" -- --commands build,test --version "1.0; ${marker}" \
    "${SPACED_ARG}" "${GLOB_PATTERN_ARG}" "${marker}"
  check "${case_name}" dotnet_argv_ok
}

configure_publish() {
  reset_dotnet_project
  yq_answer '.publish | length' 1
  yq_answer '.publish[0].project' "src/My.App/My.App.csproj"
  yq_answer "${PUBLISH_EXTRA_QUERY}" "$1"
}

# shellcheck disable=SC2016 # the literal $HOME is the point
dotnet_publish_ok() {
  status_is 0 && not_executed \
    && call_is 1 publish src/My.App/My.App.csproj -v m -c Release -o ./artifacts/my_app \
      /p:VersionPrefix=1.0 -r linux-x64 "/p:A=b c" "\$(touch" "${EXEC_MARKER})" '$HOME' "${GLOB_PATTERN_ARG}" --no-restore
}

dotnet_pack_ok() {
  status_is 0 && call_is 1 pack Lib/My.Lib.csproj -v m -c Release -o ./artifacts/nupkg/My_Lib /p:VersionPrefix=1.0
}

dotnet_publish_cases() {
  local case_name="dotnet splits extraArgs like a shell without evaluating them"
  configure_publish "-r linux-x64 \"/p:A=b c\" \$(touch ${EXEC_MARKER}) \$HOME ${GLOB_PATTERN_ARG}"
  run_dotnet "${case_name}" -- --commands publish --version 1.0 --no-restore
  check "${case_name}" dotnet_publish_ok

  case_name="dotnet rejects an unmatched quote in extraArgs"
  configure_publish '"unterminated'
  run_dotnet "${case_name}" -- --commands publish --version 1.0
  check "${case_name}" rejected_with "cannot split extraArgs"

  case_name="dotnet packs each configured project"
  reset_dotnet_project
  yq_answer '.pack | length' 1
  yq_answer '.pack[0].project' "Lib/My.Lib.csproj"
  run_dotnet "${case_name}" -- --commands pack --version 1.0
  check "${case_name}" dotnet_pack_ok
}

dotnet_failure_ok() { status_is 42 && [ "$(call_count)" -eq 1 ]; }

dotnet_default_category_ok() { status_is 0 && call_has 1 "TestCategory=UnitTest"; }

dotnet_parsed_version_ok() { status_is 0 && call_has 1 "/p:VersionPrefix=rc-1.2.3-api"; }

dotnet_extra_command_ok() { status_is 0 && grep -Fxq "built 3.4.5" "${LAST_STDOUT}"; }

dotnet_extra_failure_ok() { status_is 3 && ! grep -Fq "unreachable" "${LAST_STDOUT}"; }

dotnet_version_cases() {
  local case_name="dotnet defaults to the UnitTest category without a config file"
  reset_dotnet_project
  rm -- "${DOTNET_WORK}/build-config.yaml"
  run_dotnet "${case_name}" -- --commands test --version 1.0
  check "${case_name}" dotnet_default_category_ok

  case_name="dotnet parses version.yaml when --version is empty"
  reset_dotnet_project
  printf '%s\n' 'prefix: rc' 'major: 1' 'minor: 2' 'patch: 3' 'name: api' > "${DOTNET_WORK}/version.yaml"
  run_dotnet "${case_name}" -- --commands build --version ""
  check "${case_name}" dotnet_parsed_version_ok

  case_name="dotnet fails without a version or version.yaml"
  reset_dotnet_project
  run_dotnet "${case_name}" -- --commands build
  check "${case_name}" rejected_with "version.yaml not found"
}

dotnet_extra_command_cases() {
  local case_name="dotnet runs extraCommands with VERSION set"
  reset_dotnet_project
  yq_answer '.extraCommands | length' 1
  # shellcheck disable=SC2016 # the command's own shell expands it
  yq_answer '.extraCommands[0]' 'echo "built ${VERSION}"'
  run_dotnet "${case_name}" -- --commands build --version 3.4.5
  check "${case_name}" dotnet_extra_command_ok

  case_name="dotnet fails on a failing extraCommand"
  reset_dotnet_project
  yq_answer '.extraCommands | length' 2
  yq_answer '.extraCommands[0]' 'exit 3'
  yq_answer '.extraCommands[1]' 'echo unreachable'
  run_dotnet "${case_name}" -- --commands build --version 1.0
  check "${case_name}" dotnet_extra_failure_ok
}

dotnet_error_cases() {
  local case_name="dotnet stops at the first failing command"
  configure_publish ""
  run_dotnet "${case_name}" STUB_FAIL_ON=test -- --commands test,publish --version 1.0
  check "${case_name}" dotnet_failure_ok

  case_name="dotnet rejects an unknown command"
  reset_dotnet_project
  run_dotnet "${case_name}" -- --commands deploy --version 1.0
  check "${case_name}" rejected_with "Invalid command deploy"

  case_name="dotnet publish needs a config file"
  reset_dotnet_project
  rm -- "${DOTNET_WORK}/build-config.yaml"
  run_dotnet "${case_name}" -- --commands publish --version 1.0
  check "${case_name}" rejected_with "'publish' needs it"

  case_name="dotnet asks to rename the old config file"
  reset_dotnet_project
  mv -- "${DOTNET_WORK}/build-config.yaml" "${DOTNET_WORK}/project-build-config.yaml"
  run_dotnet "${case_name}" -- --commands build,test --version 1.0
  check "${case_name}" rejected_with "was renamed to ./build-config.yaml"

  case_name="dotnet rejects a second solution"
  reset_dotnet_project
  : > "${DOTNET_WORK}/other.sln"
  run_dotnet "${case_name}" -- --commands build --version 1.0
  check "${case_name}" rejected_with "more than one .sln"
}

run_dotnet_group() {
  local flag case_name
  for flag in --commands --version; do
    case_name="dotnet rejects ${flag} without a value"
    reset_dotnet_project
    run_dotnet "${case_name}" -- --commands build "${flag}"
    check "${case_name}" rejected_with "Error: ${flag} requires a value"
  done
  dotnet_argument_case
  dotnet_publish_cases
  dotnet_version_cases
  dotnet_extra_command_cases
  dotnet_error_cases
}

wrappers_main() {
  setup_wrappers
  run_maven_group
  run_dotnet_group
  printf 'Summary: %d passed, %d failed\n' "${pass_count}" "${fail_count}"
  [ "${fail_count}" -eq 0 ]
}

wrappers_main "$@"

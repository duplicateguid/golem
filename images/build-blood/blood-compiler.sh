# shellcheck shell=bash
#
# Which Blood compiler build.sh runs. Sourced by build.sh, which provides log,
# warn, die and DEFAULT_REPO.
# shellcheck disable=SC2034 # BLOOD is read by build.sh

# The paths golem mounts or reads. Overridable so the argument tests can run on
# a host.
readonly INSTALLER="${BUILD_BLOOD_INSTALLER:-/usr/share/blood/install.sh}"
# The release the image holds.
readonly BAKED_DIR="${BUILD_BLOOD_BAKED_DIR:-/opt/blood}"
readonly HOST_DIR="${BUILD_BLOOD_HOST_DIR:-/opt/blood-host}"
readonly CHECK_DIR="${BUILD_BLOOD_CHECK_DIR:-/tmp/blood-check}"
readonly LAST_CHECK="${CHECK_DIR}/last-check"
# Blood's own dispatcher reads $HOME/.blood, so the install lives there.
readonly INSTALL_ROOT="${HOME:-/tmp}/.blood"
readonly TOOLCHAINS_DIR="${INSTALL_ROOT}/toolchains"

readonly CHECK_INTERVAL_SECONDS=86400
readonly MAX_QUIET_VERSIONS=5
readonly SYSROOT="std-store/sysroot.k2"

# ── the compiler ─────────────────────────────────────────────────────────────

# is_complete <dir> holds when the folder has both blood and its std store.
is_complete() { [ -x "$1/blood" ] && [ -s "$1/${SYSROOT}" ]; }

# run_installer <args...> installs under INSTALL_ROOT. Its bin folder is put on
# PATH so the installer does not suggest adding it.
run_installer() {
  PATH="${INSTALL_ROOT}/bin:${PATH}" sh "${INSTALLER}" --root "${INSTALL_ROOT}" "$@"
}

# The modification time of the last successful check, empty when none.
last_check_time() {
  [ -f "${LAST_CHECK}" ] || return 0
  stat -c '%Y' "${LAST_CHECK}"
}

check_is_due() {
  local checked age
  checked="$(last_check_time)"
  [ -n "${checked}" ] || return 0
  age=$(($(date +%s) - checked))
  # A time in the future is as useless as an old one.
  [ "${age}" -ge "${CHECK_INTERVAL_SECONDS}" ] || [ "${age}" -lt 0 ]
}

record_check() {
  { mkdir -p "${CHECK_DIR}" && touch "${LAST_CHECK}"; } 2>/dev/null ||
    warn "could not record the update check in ${CHECK_DIR}; the next build checks again."
}

report_last_check() {
  local checked
  checked="$(last_check_time)"
  if [ -z "${checked}" ]; then
    log "No successful check for a newer Blood release is recorded."
    return 0
  fi
  log "Last checked for a newer Blood release: $(date -u -d "@${checked}" '+%Y-%m-%d %H:%M UTC')"
}

version_of() { "$1" --version | awk 'NR == 1 { print $2 }'; }

require_baked() {
  is_complete "${BAKED_DIR}" || die "${BAKED_DIR} holds no complete Blood install (blood with ${SYSROOT})."
}

# The version of the image's Blood, whatever the project pins.
baked_version() {
  require_baked
  BLOOD_TOOLCHAIN=local version_of "${BAKED_DIR}/blood"
}

use_baked() {
  require_baked
  BLOOD="${BAKED_DIR}/blood"
}

# use_installed_version <version> installs it, only if missing, without changing
# the default.
use_installed_version() {
  local version="$1" dir="${TOOLCHAINS_DIR}/v$1"
  if ! is_complete "${dir}"; then
    run_installer --version "${version}" --no-default || die "could not install Blood ${version}."
  fi
  BLOOD="${dir}/blood"
}

# The repository releases come from, resolved as Blood's installer does.
release_repo() { printf '%s\n' "${BLOOD_TOOLCHAIN_REPO:-${BLOOD_RELEASE_REPO:-${DEFAULT_REPO}}}"; }

# The image's Blood is a release of the default repository, so it stands for no
# other one's.
is_default_repo() { [ "$(release_repo)" = "${DEFAULT_REPO}" ]; }

# use_version <version> makes this build use it whatever the project pins: the
# image's Blood if it is that version, else an installed one.
use_version() {
  local version="$1" baked
  baked="$(baked_version)"
  if is_default_repo && [ "${version}" = "${baked}" ]; then
    use_baked
  else
    use_installed_version "${version}"
  fi
  export BLOOD_TOOLCHAIN="${version}"
}

# latest_release prints the newest release's version, without the 'v'.
latest_release() {
  local repo url
  repo="$(release_repo)"
  url="$(curl -fsSLI --proto '=https' --connect-timeout 30 --max-time 60 -o /dev/null \
    -w '%{url_effective}' -- "https://github.com/${repo}/releases/latest")" || return 1
  case "${url}" in
    */releases/tag/v*) printf '%s\n' "${url##*/releases/tag/v}" ;;
    *) return 1 ;;
  esac
}

is_newer() {
  [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -n 1)" = "$1" ]
}

# A host install golem did not make through Blood's installer is only compared
# with the latest release, never changed.
check_host_release() {
  local installed latest
  if ! installed="$(BLOOD_TOOLCHAIN=local version_of "${HOST_DIR}/blood")" ||
    ! latest="$(latest_release)"; then
    warn "could not check for a newer Blood release."
    report_last_check
    return 0
  fi
  record_check
  if is_newer "${latest}" "${installed}"; then
    log "Blood ${latest} is available; the mounted install is ${installed}. Update it the way it was installed."
  fi
}

use_host_install() {
  [ "${BLOOD_UPDATE:-}" != 1 ] ||
    die "the Blood install at ${HOST_DIR} is managed outside golem (not by Blood's installer); update it there."
  is_complete "${HOST_DIR}" || die "${HOST_DIR} holds no complete Blood install (blood with ${SYSROOT})."
  BLOOD="${HOST_DIR}/blood"
  if check_is_due; then
    check_host_release
  else
    report_last_check
  fi
}

# install_latest runs the installer for the latest release; a failure is the
# caller's to judge.
install_latest() {
  run_installer --version latest && record_check
}

require_latest_install() {
  install_latest || die "could not install the latest Blood release. The build needs network access to GitHub."
}

# use_default_install resolves the default once: another build or 'blood update'
# may move it while this one runs.
use_default_install() {
  BLOOD="$(readlink -f -- "${INSTALL_ROOT}/default")/blood"
}

# An install under HOME is kept up to date: once a day, or on BLOOD_UPDATE=1.
use_own_install() {
  if [ "${BLOOD_UPDATE:-}" = 1 ]; then
    require_latest_install
  elif ! check_is_due; then
    report_last_check
  elif ! install_latest; then
    warn "could not update Blood; using the installed version."
    report_last_check
  fi
  use_default_install
}

# use_newest_release serves BLOOD_UPDATE=1 with no install under HOME, which
# released gol versions send from every CI build. The image's Blood serves it
# when no newer release exists. Otherwise, and when the lookup fails, the
# installer decides: it has other ways to find the latest release.
use_newest_release() {
  local latest baked
  if is_default_repo && latest="$(latest_release)"; then
    baked="$(baked_version)"
    if ! is_newer "${latest}" "${baked}"; then
      record_check
      log "No Blood release is newer than the image's ${baked}."
      use_baked
      return 0
    fi
  fi
  require_latest_install
  use_default_install
}

# BLOOD_VERSION wins, then the mounted host install, then a complete one under
# HOME, then the newest release if BLOOD_UPDATE=1, else the image's Blood.
select_compiler() {
  if [ -n "${BLOOD_VERSION:-}" ]; then
    use_version "${BLOOD_VERSION}"
  elif [ -d "${HOST_DIR}" ]; then
    use_host_install
  elif is_complete "${INSTALL_ROOT}/default"; then
    use_own_install
  elif [ "${BLOOD_UPDATE:-}" = 1 ]; then
    use_newest_release
  else
    log "Using the image's Blood; BLOOD_UPDATE=1 (gol build blood --update-blood) looks for a newer release."
    use_baked
  fi
}

report_many_versions() {
  [ -d "${TOOLCHAINS_DIR}" ] || return 0
  local count
  count="$(find "${TOOLCHAINS_DIR}" -mindepth 1 -maxdepth 1 -type d -name 'v*' | wc -l)"
  [ "$((count))" -gt "${MAX_QUIET_VERSIONS}" ] || return 0
  log "$((count)) Blood versions are installed in ${TOOLCHAINS_DIR}. None is deleted automatically."
}

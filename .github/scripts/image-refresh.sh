#!/usr/bin/env bash
#
# image-refresh.sh — the steps of image-refresh.yml, which opens the weekly pull
# request that rebuilds every image. Run it from the repository root.
#
# Usage: image-refresh.sh find-blood|require-app|apply|publish
#
#   find-blood   Look up the highest Blood release that has a Linux x86_64
#                archive. If it is newer than the Dockerfile's, download and verify
#                the archive and write its version and hash to GITHUB_OUTPUT as
#                blood_release and blood_sha256; otherwise write the Dockerfile's
#                current pair. Also write blood_newest, the highest release with or
#                without the archive. None of the three is ever empty. The archive
#                is hashed, never unpacked or run.
#   require-app  Fail unless APP_ID_SET and APP_PRIVATE_KEY_SET are both "true".
#   apply        Write BLOOD_RELEASE and BLOOD_SHA256 (both required) to the
#                Dockerfile if they are newer, and raise `patch` in version.yaml.
#   publish      Commit the two files onto HEAD as the branch chore/image-refresh,
#                open or update its pull request and turn on rebase auto-merge. The
#                body names BLOOD_NEWEST if it is above the Dockerfile's Blood.
#                Having done all that, fail if the previous refresh pull request
#                was still open, or HEAD's version has no release tag.
#
# Environment: GH_TOKEN for gh (find-blood, publish), REPO as owner/name (publish),
# GITHUB_OUTPUT (find-blood), BLOOD_NEWEST (publish).
#
# Release data is untrusted. Only versions and a hash that match the patterns
# below leave find-blood, and apply and publish check them again.
set -euo pipefail
# Without this, set -e is off inside $(...).
shopt -s inherit_errexit
export LC_ALL=C

readonly BLOOD_REPO=anomalyco/blood
readonly ARCHIVE_PREFIX=blood-
readonly ARCHIVE_SUFFIX=-linux-x86_64.tar.gz

readonly DOCKERFILE=images/build-blood/Dockerfile
readonly VERSION_FILE=version.yaml
readonly RELEASE_LINE='ARG BLOOD_RELEASE='
readonly SHA256_LINE='ARG BLOOD_SHA256='
readonly PATCH_LINE='patch: '

readonly BASE_BRANCH=main
readonly BRANCH=chore/image-refresh
readonly BRANCH_REF="heads/${BRANCH}"

readonly NUMBER='(0|[1-9][0-9]{0,8})'
readonly NUMBER_RE="^${NUMBER}\$"
readonly RELEASE_RE="^${NUMBER}\\.${NUMBER}\\.${NUMBER}\$"
readonly SHA256_RE='^[0-9a-f]{64}$'
readonly COMMIT_RE='^[0-9a-f]{40,64}$'

# One line for every Blood release: <version> TAB <whether it has the archive>.
# The repository releases other tools too, under tags such as bgrep-v0.1.10.
# shellcheck disable=SC2016 # jq variables
readonly RELEASES_JQ='.[]
  | select(.draft == false and .prerelease == false)
  | select(.tag_name | test("\\Av" + $number + "\\." + $number + "\\." + $number + "\\z"))
  | .tag_name[1:] as $version
  | [$version, any(.assets[]; .state == "uploaded" and .name == $prefix + $version + $suffix)]
  | @tsv'

WORK="$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/image-refresh.XXXXXX")"
readonly WORK
trap 'rm -rf -- "$WORK"' EXIT

fail() {
  echo "::error::Image refresh failed: $*" >&2
  exit 1
}

# read_line <file> <prefix> <value pattern> prints what follows prefix on the one
# line that starts with it.
read_line() {
  local count value
  count="$(grep -c "^$2" "$1" || true)"
  [ "$count" = 1 ] || fail "want exactly one line '$2...' in $1, found ${count:-none}."
  value="$(sed -n "s/^$2//p" "$1")"
  [[ "$value" =~ $3 ]] || fail "the value of the line '$2...' in $1 is malformed."
  printf '%s\n' "$value"
}

# replace_line <file> <prefix> <value>: the value must be checked already.
replace_line() {
  sed -i "s/^$2.*\$/$2$3/" "$1"
}

# version_of <version.yaml> prints major.minor.patch.
version_of() {
  local major minor patch
  major="$(read_line "$1" 'major: ' "$NUMBER_RE")"
  minor="$(read_line "$1" 'minor: ' "$NUMBER_RE")"
  patch="$(read_line "$1" "$PATCH_LINE" "$NUMBER_RE")"
  echo "${major}.${minor}.${patch}"
}

# highest prints the highest of the versions on stdin, compared as numbers.
highest() {
  sort -t. -k1,1n -k2,2n -k3,3n | tail -n1
}

# is_newer <a> <b> succeeds when version a is above version b.
is_newer() {
  [ "$1" != "$2" ] && [ "$(printf '%s\n' "$1" "$2" | highest)" = "$1" ]
}

# newest_blood prints two versions: the highest Blood release that has the
# archive, and the highest release with or without it.
newest_blood() {
  local releases versions newest usable
  releases="$(gh api --paginate "repos/${BLOOD_REPO}/releases?per_page=100")" ||
    fail "could not list the releases of ${BLOOD_REPO}."
  versions="$(jq -r --arg number "$NUMBER" --arg prefix "$ARCHIVE_PREFIX" \
    --arg suffix "$ARCHIVE_SUFFIX" "$RELEASES_JQ" <<<"$releases")" ||
    fail "could not read the releases of ${BLOOD_REPO}."
  newest="$(cut -f1 <<<"$versions" | highest)"
  usable="$(sed -n 's/\ttrue$//p' <<<"$versions" | highest)"
  [[ "$usable" =~ $RELEASE_RE ]] ||
    fail "no release vX.Y.Z of ${BLOOD_REPO} has an archive ${ARCHIVE_PREFIX}X.Y.Z${ARCHIVE_SUFFIX}."
  [ "$newest" = "$usable" ] ||
    echo "::warning::Blood ${newest} has no ${ARCHIVE_SUFFIX#-} archive; the newest release with one is ${usable}." >&2
  echo "$usable $newest"
}

# verified_sha256 <version> downloads the archive, checks GitHub's release
# attestation for it and prints its hash.
verified_sha256() {
  local archive="${ARCHIVE_PREFIX}$1${ARCHIVE_SUFFIX}" sum
  gh release download "v$1" --repo "$BLOOD_REPO" --pattern "$archive" --dir "$WORK" >&2 ||
    fail "could not download ${archive}."
  gh release verify-asset "v$1" "${WORK}/${archive}" --repo "$BLOOD_REPO" >&2 ||
    fail "${archive} is not the file that Blood $1 was released with."
  sum="$(sha256sum "${WORK}/${archive}")"
  sum="${sum%% *}"
  [[ "$sum" =~ $SHA256_RE ]] || fail "could not hash ${archive}."
  echo "$sum"
}

find_blood() {
  local current current_sum found release newest sum
  current="$(read_line "$DOCKERFILE" "$RELEASE_LINE" "$RELEASE_RE")"
  current_sum="$(read_line "$DOCKERFILE" "$SHA256_LINE" "$SHA256_RE")"
  found="$(newest_blood)"
  read -r release newest <<<"$found"
  if is_newer "$release" "$current"; then
    sum="$(verified_sha256 "$release")"
    echo "::notice::Blood ${release} is newer than ${current}."
  else
    echo "::notice::There is no Blood release to move to from ${current}."
    release="$current"
    sum="$current_sum"
  fi
  printf 'blood_release=%s\nblood_sha256=%s\nblood_newest=%s\n' "$release" "$sum" "$newest" >>"${GITHUB_OUTPUT:?}"
}

require_app() {
  local missing=()
  [ "${APP_ID_SET:-}" = true ] || missing+=(IMAGE_REFRESH_APP_ID)
  [ "${APP_PRIVATE_KEY_SET:-}" = true ] || missing+=(IMAGE_REFRESH_APP_PRIVATE_KEY)
  [ "${#missing[@]}" -eq 0 ] ||
    fail "missing repository secret(s): ${missing[*]}. The header of .github/workflows/image-refresh.yml says how to set up the GitHub App."
}

# apply_blood <version> <sha256> changes the two lines, unless main has caught up.
apply_blood() {
  local current
  [[ "$1" =~ $RELEASE_RE ]] || fail "BLOOD_RELEASE is not a version X.Y.Z."
  [[ "$2" =~ $SHA256_RE ]] || fail "BLOOD_SHA256 is not a sha256."
  current="$(read_line "$DOCKERFILE" "$RELEASE_LINE" "$RELEASE_RE")"
  read_line "$DOCKERFILE" "$SHA256_LINE" "$SHA256_RE" >/dev/null
  if ! is_newer "$1" "$current"; then
    echo "::notice::The Dockerfile already has Blood ${current}; $1 is not newer."
    return
  fi
  replace_line "$DOCKERFILE" "$RELEASE_LINE" "$1"
  replace_line "$DOCKERFILE" "$SHA256_LINE" "$2"
}

apply() {
  local patch before="${WORK}/version.yaml"
  # Empty values mean the hand-over from find-blood broke, so they are refused.
  apply_blood "${BLOOD_RELEASE:-}" "${BLOOD_SHA256:-}"
  patch="$(read_line "$VERSION_FILE" "$PATCH_LINE" "$NUMBER_RE")"
  cp "$VERSION_FILE" "$before"
  replace_line "$VERSION_FILE" "$PATCH_LINE" "$((patch + 1))"
  # The check the pull request has to pass.
  bash "$(dirname "${BASH_SOURCE[0]}")/version-yaml-enforce.sh" "$VERSION_FILE" "$before"
}

# send <method> <path> <jq filter> sends the JSON on stdin to the repository's API.
send() {
  gh api --method "$1" "repos/${REPO}/$2" --input - --jq "$3"
}

# create_commit <message> commits the two files onto HEAD and prints the commit.
# Made through the API, it is signed by GitHub and has the App as its author.
create_commit() {
  local head head_tree tree commit
  head="$(git rev-parse HEAD)"
  head_tree="$(git rev-parse 'HEAD^{tree}')"
  tree="$(jq -n --arg base "$head_tree" \
    --arg dockerfile "$DOCKERFILE" --rawfile dockerfile_text "$DOCKERFILE" \
    --arg version "$VERSION_FILE" --rawfile version_text "$VERSION_FILE" \
    '{base_tree: $base, tree: [
       {path: $dockerfile, content: $dockerfile_text},
       {path: $version, content: $version_text}
     ] | map(. + {mode: "100644", type: "blob"})}' |
    send POST git/trees .sha)"
  [[ "$tree" =~ $COMMIT_RE ]] || fail "GitHub returned no tree."
  commit="$(jq -n --arg message "$1" --arg tree "$tree" --arg parent "$head" \
    '{message: $message, tree: $tree, parents: [$parent]}' | send POST git/commits .sha)"
  [[ "$commit" =~ $COMMIT_RE ]] || fail "GitHub returned no commit."
  echo "$commit"
}

# point_branch <commit> creates the branch, or moves it there from an older
# refresh. It is not deleted first: that would close its pull request.
point_branch() {
  local existing
  existing="$(gh api "repos/${REPO}/git/matching-refs/${BRANCH_REF}" --jq '.[].ref')"
  if grep -qxF "refs/${BRANCH_REF}" <<<"$existing"; then
    jq -n --arg sha "$1" '{sha: $sha, force: true}' | send PATCH "git/refs/${BRANCH_REF}" .ref
  else
    jq -n --arg ref "refs/${BRANCH_REF}" --arg sha "$1" '{ref: $ref, sha: $sha}' | send POST git/refs .ref
  fi
}

# open_refresh_pull prints the number of the open pull request from the branch,
# if there is one. A fork's branch of the same name does not count.
open_refresh_pull() {
  local number
  number="$(gh api --method GET "repos/${REPO}/pulls" -f state=open -f base="$BASE_BRANCH" \
    -f head="${REPO%%/*}:${BRANCH}" --jq '.[] | select(.head.repo.full_name == .base.repo.full_name) | .number')"
  [ -z "$number" ] || [[ "$number" =~ $NUMBER_RE ]] || fail "want one open pull request from ${BRANCH}."
  echo "$number"
}

# save_pull_request <open number or empty> <title> <body> opens or updates the
# pull request and prints its number.
save_pull_request() {
  local payload
  payload="$(jq -n --arg title "$2" --arg body "$3" '{title: $title, body: $body}')"
  if [ -n "$1" ]; then
    send PATCH "pulls/$1" .number <<<"$payload"
  else
    jq --arg head "$BRANCH" --arg base "$BASE_BRANCH" '. + {head: $head, base: $base}' <<<"$payload" |
      send POST pulls .number
  fi
}

# blood_summary <old Blood> <new Blood> <newest Blood release>
blood_summary() {
  local skipped=""
  if is_newer "$3" "$2"; then
    skipped="Blood [$3](https://github.com/${BLOOD_REPO}/releases/tag/v$3) is newer than $2, but has no linux-x86_64 archive, so it was left out."
  fi
  if [ "$1" != "$2" ]; then
    echo "Blood moves from $1 to [$2](https://github.com/${BLOOD_REPO}/releases/tag/v$2). Its archive passed \`gh release verify-asset\`.${skipped:+ ${skipped}}"
  elif [ -n "$skipped" ]; then
    echo "Blood stays at $1. ${skipped}"
  else
    echo "Blood stays at $1: there is no newer release."
  fi
}

# pull_request_body <old version> <new version> <Blood summary>
pull_request_body() {
  cat <<BODY
Weekly rebuild of every image on the newest Chainguard bases, released as $2 (from $1).

$3

\`image-refresh.yml\` made this pull request. It merges itself once the required checks pass, and the next run replaces it if it is still open.
BODY
}

# report_earlier_failures <replaced pull request or empty> <version of HEAD>
# fails if an earlier refresh did not get as far as a release. A lookup that
# fails says neither that the tag exists nor that it is missing.
report_earlier_failures() {
  local problems=() tags
  [ -z "$1" ] || problems+=("Last week's refresh never merged: pull request #$1 was still open, and has now been replaced.")
  tags="$(gh api "repos/${REPO}/git/matching-refs/tags/$2" --jq '.[].ref')" ||
    fail "could not look up the release tag $2. ${problems[*]}"
  grep -qxF "refs/tags/$2" <<<"$tags" ||
    problems+=("${BASE_BRANCH} is at $2, which has no release tag: its release failed or has not finished.")
  [ "${#problems[@]}" -eq 0 ] || fail "${problems[*]}"
}

publish() {
  [[ "${REPO:-}" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || fail "REPO is not owner/name."
  [[ "${BLOOD_NEWEST:-}" =~ $RELEASE_RE ]] || fail "BLOOD_NEWEST is not a version X.Y.Z."
  local before="${WORK}/before" old_version new_version old_blood new_blood
  git show "HEAD:${VERSION_FILE}" >"$before"
  old_version="$(version_of "$before")"
  new_version="$(version_of "$VERSION_FILE")"
  [ "$old_version" != "$new_version" ] || fail "${VERSION_FILE} is unchanged; run apply first."
  git show "HEAD:${DOCKERFILE}" >"$before"
  old_blood="$(read_line "$before" "$RELEASE_LINE" "$RELEASE_RE")"
  new_blood="$(read_line "$DOCKERFILE" "$RELEASE_LINE" "$RELEASE_RE")"

  # Also the commit message; both must be Conventional Commits.
  local title="chore: refresh the build images" summary body commit previous number
  [ "$old_blood" = "$new_blood" ] || title="${title} and move Blood to ${new_blood}"
  summary="$(blood_summary "$old_blood" "$new_blood" "$BLOOD_NEWEST")"
  body="$(pull_request_body "$old_version" "$new_version" "$summary")"

  previous="$(open_refresh_pull)"
  commit="$(create_commit "$title")"
  point_branch "$commit"
  number="$(save_pull_request "$previous" "$title" "$body")"
  [[ "$number" =~ $NUMBER_RE ]] || fail "GitHub returned no pull request number."
  gh pr merge "$number" --repo "$REPO" --auto --rebase --match-head-commit "$commit"
  echo "::notice::Pull request #${number} releases ${new_version} once its checks pass."
  report_earlier_failures "$previous" "$old_version"
}

case "${1:-}" in
  find-blood) find_blood ;;
  require-app) require_app ;;
  apply) apply ;;
  publish) publish ;;
  *) fail "usage: image-refresh.sh find-blood|require-app|apply|publish" ;;
esac

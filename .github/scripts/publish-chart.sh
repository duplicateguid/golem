#!/usr/bin/env bash
# Publishes a Helm chart to an OCI registry, once per version.
#
#   publish-chart.sh <chart-dir> <oci://host/path>
#
# The version is the chart's own Chart.yaml `version:`; nothing stamps it. A
# version already in the registry is left alone (the job succeeds without
# pushing), so re-running CI on main never overwrites a published chart.
#
# FAIL CLOSED. Only a clear "not found" (HTTP 404 on the manifest) leads to a
# push. Any other answer — an auth failure, a network error, a 5xx — fails the
# script, because treating "could not tell" as "absent" would overwrite a
# published version, and treating it as "present" would silently skip a
# release.
#
# The credentials come from REGISTRY_USER and REGISTRY_TOKEN. The token never
# reaches argv: curl reads it from a config on stdin and helm from
# --password-stdin. helm's login is written to a temporary registry config that
# is removed on exit, so it outlives neither the script nor its runner.
#
# GOLEM_HELM_BIN names the helm binary (provision-helm.sh exports it); it
# defaults to `helm` on PATH.
set -euo pipefail
# Command substitutions inherit -e, so a die inside $(...) stops the script.
shopt -s inherit_errexit

HELM="${GOLEM_HELM_BIN:-helm}"
OCI_SCHEME="oci://"
# Every manifest kind a tag can name, so an existing tag is never reported absent
# only because it is an index or a Docker manifest.
MANIFEST_ACCEPT="application/vnd.oci.image.manifest.v1+json"
MANIFEST_ACCEPT+=", application/vnd.oci.image.index.v1+json"
MANIFEST_ACCEPT+=", application/vnd.docker.distribution.manifest.v2+json"

die() {
	echo "::error::$*" >&2
	exit 1
}

# chart_field <Chart.yaml> <key> prints the single top-level scalar <key>.
chart_field() {
	local values
	values="$(sed -n -E "s/^$2:[[:space:]]*['\"]?([^'\"#[:space:]]+)['\"]?[[:space:]]*(#.*)?$/\1/p" "$1")"
	[ -n "${values}" ] && [ "$(printf '%s\n' "${values}" | wc -l)" -eq 1 ] ||
		die "$1 must declare exactly one top-level '$2:'"
	printf '%s\n' "${values}"
}

# curl_auth <config line> <curl args...> runs curl with one secret-bearing
# config line on stdin, so the secret is not in curl's argv.
curl_auth() {
	local line="$1"
	shift
	printf '%s\n' "${line}" | curl --config - --silent --show-error --max-time 60 "$@"
}

# registry_token <host> <repository> exchanges the credentials for a token. It
# asks for push as well as pull: for a package that does not exist yet, ghcr
# answers 403 DENIED to a pull-only request, so the first publish could never
# reach the manifest query and its 404.
registry_token() {
	local body token
	body="$(curl_auth "user = \"${REGISTRY_USER}:${REGISTRY_TOKEN}\"" --fail \
		"https://$1/token?scope=repository:$2:pull,push")" ||
		die "could not get a registry token for $1/$2; refusing to guess whether the chart exists"
	token="$(printf '%s' "${body}" | sed -n -E 's/.*"(token|access_token)"[[:space:]]*:[[:space:]]*"([^"]+)".*/\2/p' | head -n1)"
	[ -n "${token}" ] || die "the registry token response for $1/$2 carried no token"
	printf '%s\n' "${token}"
}

# manifest_status <host> <repository> <tag> prints the HTTP status of the manifest.
manifest_status() {
	local token code
	token="$(registry_token "$1" "$2")"
	code="$(curl_auth "header = \"Authorization: Bearer ${token}\"" \
		--head --output /dev/null --write-out '%{http_code}' \
		--header "Accept: ${MANIFEST_ACCEPT}" \
		"https://$1/v2/$2/manifests/$3")" ||
		die "could not query $1/$2:$3; refusing to guess whether the chart exists"
	printf '%s\n' "${code}"
}

push_chart() {
	local chart_dir="$1" repo="$2" host="$3" work
	work="$(mktemp -d)"
	# shellcheck disable=SC2064 # expand now: work is local to this function.
	trap "rm -rf '${work}'" EXIT
	export HELM_REGISTRY_CONFIG="${work}/registry.json"
	"${HELM}" package "${chart_dir}" --destination "${work}"
	printf '%s' "${REGISTRY_TOKEN}" |
		"${HELM}" registry login "${host}" --username "${REGISTRY_USER}" --password-stdin
	local packages=("${work}"/*.tgz)
	[ "${#packages[@]}" -eq 1 ] && [ -f "${packages[0]}" ] || die "helm package produced no single chart archive"
	"${HELM}" push "${packages[0]}" "${repo}"
}

main() {
	[ "$#" -eq 2 ] || die "usage: publish-chart.sh <chart-dir> <oci://host/path>"
	local chart_dir="$1" repo="$2"
	[ -f "${chart_dir}/Chart.yaml" ] || die "no Chart.yaml in ${chart_dir}"
	case "${repo}" in "${OCI_SCHEME}"?*/?*) ;; *) die "repository must be ${OCI_SCHEME}<host>/<path>, got '${repo}'" ;; esac
	[ -n "${REGISTRY_USER:-}" ] && [ -n "${REGISTRY_TOKEN:-}" ] || die "REGISTRY_USER and REGISTRY_TOKEN must be set"
	case "${REGISTRY_USER}${REGISTRY_TOKEN}" in *[\"\\[:space:]]*) die "registry credentials contain a quote, backslash or space" ;; esac

	local name version address host path
	name="$(chart_field "${chart_dir}/Chart.yaml" name)"
	version="$(chart_field "${chart_dir}/Chart.yaml" version)"
	[[ "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] ||
		die "chart version '${version}' is not a semantic version an OCI tag can carry"
	address="${repo#"${OCI_SCHEME}"}"
	host="${address%%/*}"
	path="${address#*/}/${name}"

	local status
	status="$(manifest_status "${host}" "${path}" "${version}")"
	case "${status}" in
	200)
		echo "${name} ${version} is already published to ${repo}; nothing to push."
		return 0
		;;
	404) echo "${name} ${version} is not in ${repo}; publishing it." ;;
	*) die "${host} answered HTTP ${status} for ${path}:${version}; only 200 or 404 is conclusive. Refusing to publish." ;;
	esac
	push_chart "${chart_dir}" "${repo}" "${host}"
	echo "Published ${name} ${version} to ${repo}."
}

main "$@"

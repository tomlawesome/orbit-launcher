#!/usr/bin/env bash
# check-orbit-build-current.sh <project> <build commit> <wanted ref>
#
# Stops `live-prepare` from testing an Orbit build older than the pin (#392).
# Asks ai/orbit what <wanted ref> holds that <build commit>, the commit the
# verified release manifest names, does not. No changed file: silent, exit 0.
# That covers the same commit, a merge back that changed nothing, and a build
# newer than the pin. <project> is the URL-encoded project path; <wanted ref>
# is a commit or refs/heads/<branch>, encoded here.
#
# Needs CI_API_V4_URL and ORBIT_READ_TOKEN. Tested by
# scripts/test/check-orbit-build-current.bats.
set -euo pipefail

if [ "$#" -ne 3 ] || [ -z "$1" ] || [ -z "$2" ] || [ -z "$3" ]; then
  echo "usage: check-orbit-build-current.sh <project> <build commit> <wanted ref>" >&2
  exit 2
fi
project="$1"
build="$2"
wanted="$3"
if ! [[ "$build" =~ ^[0-9a-f]{40}$ ]]; then
  echo "check-orbit-build-current.sh: the build commit must be 40 lowercase hex characters" >&2
  exit 2
fi
if [ -z "${ORBIT_READ_TOKEN:-}" ] || [ -z "${CI_API_V4_URL:-}" ]; then
  echo "check-orbit-build-current.sh: ORBIT_READ_TOKEN and CI_API_V4_URL must be set" >&2
  exit 2
fi

tmp="$(mktemp)"
trap 'rm -f -- "$tmp"' EXIT

ref="$(printf '%s' "$wanted" | jq -sRr @uri)"
# -s and the length: jq before 1.7 would call an empty answer a pass.
if ! curl --fail --silent --location --max-redirs 0 \
  --header "PRIVATE-TOKEN: ${ORBIT_READ_TOKEN}" \
  --output "$tmp" \
  "${CI_API_V4_URL}/projects/${project}/repository/compare?from=${build}&to=${ref}" \
  || ! jq -es 'length == 1 and (.[0].diffs | type == "array") and .[0].compare_timeout != true' "$tmp" > /dev/null 2>&1; then
  echo "check-orbit-build-current.sh: the comparison of ${build} with ${wanted} could not be read (a 401 or 403 means ORBIT_READ_TOKEN)" >&2
  exit 1
fi

if ! jq -e '.diffs == []' "$tmp" > /dev/null; then
  echo "check-orbit-build-current.sh: the newest Orbit build, of ${build}, is older than the pin ${wanted}: wait for Orbit's build, or name a release with ORBIT_TO_RECORD_IMAGE_JOB and ORBIT_TO_SIGN_EVIDENCE_JOB" >&2
  exit 1
fi

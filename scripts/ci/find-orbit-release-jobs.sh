#!/usr/bin/env bash
# find-orbit-release-jobs.sh <project> <branch>
#
# Resolves Orbit's release job IDs once, so `live-prepare` reads every file
# by job ID (#392). Prints "<record_image id> <sign_evidence id>" on one line:
# the successful record_image job and the successful sign_evidence job of the
# newest pipeline on <branch> that holds both (status checked here too). Jobs of two pipelines are
# never paired. A pipeline counts whatever its own status is, so a merge-back
# pipeline that did not rebuild is passed over. <project> is the URL-encoded
# project path; <branch> is the plain branch name, encoded here.
#
# Needs CI_API_V4_URL and ORBIT_READ_TOKEN. Tested by
# scripts/test/find-orbit-release-jobs.bats.
set -euo pipefail

if [ "$#" -ne 2 ] || [ -z "$1" ] || [ -z "$2" ]; then
  echo "usage: find-orbit-release-jobs.sh <project> <branch>" >&2
  exit 2
fi
project="$1"
branch="$2"
if [ -z "${ORBIT_READ_TOKEN:-}" ] || [ -z "${CI_API_V4_URL:-}" ]; then
  echo "find-orbit-release-jobs.sh: ORBIT_READ_TOKEN and CI_API_V4_URL must be set" >&2
  exit 2
fi

tmp="$(mktemp)"
trap 'rm -f -- "$tmp"' EXIT

# api <url>: the response body in $tmp. --fail turns an HTTP error into a
# failed call; the body must also be one JSON array. -s and the length: jq
# before 1.7 would call an empty body a pass.
api() {
  curl --fail --silent --show-error --location --max-redirs 0 \
    --header "PRIVATE-TOKEN: ${ORBIT_READ_TOKEN}" \
    --output "$tmp" "$1" 2> /dev/null \
    && jq -es 'length == 1 and (.[0] | type == "array")' "$tmp" > /dev/null 2>&1
}

ref="$(printf '%s' "$branch" | sed 's#/#%2F#g')"
if ! api "${CI_API_V4_URL}/projects/${project}/pipelines?ref=${ref}&order_by=id&sort=desc&per_page=20"; then
  echo "find-orbit-release-jobs.sh: could not read the pipeline list of ${branch}" >&2
  exit 1
fi
pipelines="$(jq -r '.[].id' "$tmp")" || { echo "find-orbit-release-jobs.sh: could not read the pipeline list of ${branch}" >&2; exit 1; }

for pipeline in $pipelines; do
  case "$pipeline" in
    ''|*[!0-9]*) echo "find-orbit-release-jobs.sh: the pipeline list of ${branch} holds an ID that is not a number" >&2; exit 1 ;;
  esac
  if ! api "${CI_API_V4_URL}/projects/${project}/pipelines/${pipeline}/jobs?scope=success&per_page=100"; then
    echo "find-orbit-release-jobs.sh: could not read the jobs of pipeline ${pipeline}" >&2
    exit 1
  fi
  record="$(jq -r '[.[] | select(.name == "record_image" and .status == "success")][0].id // empty' "$tmp")"
  sign="$(jq -r '[.[] | select(.name == "sign_evidence" and .status == "success")][0].id // empty' "$tmp")"
  if [ -z "$record" ] || [ -z "$sign" ]; then
    continue
  fi
  case "${record}${sign}" in
    *[!0-9]*) echo "find-orbit-release-jobs.sh: pipeline ${pipeline} lists a job ID that is not a number" >&2; exit 1 ;;
  esac
  echo "${record} ${sign}"
  exit 0
done

echo "find-orbit-release-jobs.sh: no pipeline of ${branch} among the newest 20 has both a successful record_image and a successful sign_evidence job" >&2
exit 1

#!/usr/bin/env bats

bats_require_minimum_version 1.5.0

# Tests scripts/ci/find-orbit-release-jobs.sh <project> <branch> (#392): the
# step in `live-prepare` that resolves Orbit's release job IDs once, so every
# file is then downloaded by job ID. It lists the branch's pipelines newest
# first, whatever their status, and the first pipeline holding both a
# successful record_image and a successful sign_evidence wins. stdout is
# exactly "<record_image id> <sign_evidence id>"; jobs of two pipelines are
# never paired.
#
# No test touches the network: a curl stub on PATH answers the pipeline list
# from $work/pipelines.json and each pipeline's job list from
# $work/jobs-<pipeline id>.json, fails (exit 22, as --fail does) for a list
# whose fixture is absent or named in STUB_FAIL, and records every argument
# in $work/curl-args, one a line.

setup() {
  script="$(cd "$(dirname "$BATS_TEST_FILENAME")/../ci" && pwd)/find-orbit-release-jobs.sh"
  # Without this, every test below would pass against a missing script.
  [ -f "$script" ]
  work="$(mktemp -d)"
  mkdir -p "$work/bin"
  token="fake-read-token"
  project="ai%2Forbit"
  stub_curl
}

teardown() {
  rm -rf "$work"
}

stub_curl() {
  cat > "$work/bin/curl" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$@" >> "$STUB_WORK/curl-args"
printf 'call\n' >> "$STUB_WORK/curl-calls"
url=""
out=""
while [ $# -gt 0 ]; do
  case "$1" in
    --output|-o) out="$2"; shift 2 ;;
    http*) url="$1"; shift ;;
    *) shift ;;
  esac
done
printf '%s\n' "$url" >> "$STUB_WORK/urls"
case "$url" in
  */pipelines/*/jobs*)
    id="${url#*/pipelines/}"; id="${id%%/*}"
    file="$STUB_WORK/jobs-$id.json"
    fail_key="jobs-$id" ;;
  */pipelines\?*)
    file="$STUB_WORK/pipelines.json"
    fail_key="pipelines" ;;
  *) exit 22 ;;
esac
case " ${STUB_FAIL:-} " in *" $fail_key "*) exit 22 ;; esac
[ -f "$file" ] || exit 22
if [ -n "$out" ]; then cp "$file" "$out"; else cat "$file"; fi
STUB
  chmod +x "$work/bin/curl"
}

# find_jobs <branch>: runs the script with the stub first on PATH.
find_jobs() {
  run --separate-stderr env PATH="$work/bin:$PATH" STUB_WORK="$work" STUB_FAIL="${STUB_FAIL:-}" \
    CI_API_V4_URL="https://gitlab.example.invalid/api/v4" ORBIT_READ_TOKEN="$token" \
    bash "$script" "$project" "$1"
}

# pipelines <id:status>...: the branch's pipeline list, in the order given.
pipelines() {
  local sep="" json="["
  for p in "$@"; do
    json="${json}${sep}{\"id\":${p%%:*},\"status\":\"${p##*:}\"}"
    sep=","
  done
  printf '%s]' "$json" > "$work/pipelines.json"
}

# jobs <pipeline id> <job id:name:status>...: that pipeline's job list.
jobs() {
  local pid="$1" sep="" json="["
  shift
  for j in "$@"; do
    IFS=: read -r id name status <<< "$j"
    json="${json}${sep}{\"id\":${id},\"name\":\"${name}\",\"status\":\"${status}\"}"
    sep=","
  done
  printf '%s]' "$json" > "$work/jobs-$pid.json"
}

assert_one_stderr_line() {
  [ -z "$output" ]
  [ "${#stderr_lines[@]}" -eq 1 ]
}

@test "the newest pipeline holding both jobs gives its pair" {
  pipelines 20:success 10:success
  jobs 20 "201:record_image:success" "202:sign_evidence:success" "203:build:success"
  jobs 10 "101:record_image:success" "102:sign_evidence:success"
  find_jobs preview
  [ "$status" -eq 0 ]
  [ "$output" = "201 202" ]
}

@test "a newest pipeline with neither job (a merge-back that did not rebuild) is passed over" {
  pipelines 30:success 20:success
  jobs 30 "301:lint:success"
  jobs 20 "201:record_image:success" "202:sign_evidence:success"
  find_jobs preview
  [ "$status" -eq 0 ]
  [ "$output" = "201 202" ]
}

@test "a pipeline counts whatever its own status is" {
  pipelines 30:failed 20:canceled
  jobs 30 "301:record_image:success" "302:sign_evidence:success"
  jobs 20 "201:record_image:success" "202:sign_evidence:success"
  find_jobs preview
  [ "$status" -eq 0 ]
  [ "$output" = "301 302" ]
}

@test "jobs of two pipelines are never paired" {
  pipelines 30:success 20:success 10:success
  jobs 30 "301:record_image:success"
  jobs 20 "202:sign_evidence:success"
  jobs 10 "101:record_image:success" "102:sign_evidence:success"
  find_jobs preview
  [ "$status" -eq 0 ]
  [ "$output" = "101 102" ]
}

@test "with no pipeline holding both, it fails even though both jobs exist across pipelines" {
  pipelines 30:success 20:success
  jobs 30 "301:record_image:success"
  jobs 20 "202:sign_evidence:success"
  find_jobs preview
  [ "$status" -ne 0 ]
  assert_one_stderr_line
}

@test "a job that did not succeed does not count" {
  pipelines 20:success
  jobs 20 "201:record_image:failed" "202:sign_evidence:success"
  find_jobs preview
  [ "$status" -ne 0 ]
  assert_one_stderr_line
}

@test "only the exact job names count" {
  pipelines 20:success
  jobs 20 "201:record_image_extra:success" "202:sign_evidence_old:success"
  find_jobs preview
  [ "$status" -ne 0 ]
  assert_one_stderr_line
}

@test "no pair found: non-zero, nothing on stdout, one stderr line naming the branch" {
  pipelines 20:success
  jobs 20 "201:lint:success"
  find_jobs preview
  [ "$status" -ne 0 ]
  assert_one_stderr_line
  [[ "${stderr_lines[0]}" == *preview* ]]
}

@test "an empty pipeline list is a no-pair failure naming the branch" {
  printf '[]' > "$work/pipelines.json"
  find_jobs hotfix/v1.2
  [ "$status" -ne 0 ]
  assert_one_stderr_line
  [[ "${stderr_lines[0]}" == *hotfix/v1.2* ]]
}

@test "an unreadable pipeline list fails and says so, without claiming no job exists" {
  pipelines 20:success
  jobs 20 "201:record_image:success" "202:sign_evidence:success"
  STUB_FAIL="pipelines" find_jobs preview
  [ "$status" -ne 0 ]
  assert_one_stderr_line
  [[ "${stderr_lines[0]}" =~ (could\ not|cannot|can\'t|unable|failed|read) ]]
  [[ ! "${stderr_lines[0]}" =~ ([Nn]o\ .*job|[Nn]o\ pair|not\ find|nothing) ]]
}

@test "an unreadable job list fails instead of falling through to an older pipeline" {
  pipelines 30:success 20:success
  jobs 30 "301:record_image:success" "302:sign_evidence:success"
  jobs 20 "201:record_image:success" "202:sign_evidence:success"
  STUB_FAIL="jobs-30" find_jobs preview
  [ "$status" -ne 0 ]
  assert_one_stderr_line
  [[ ! "${stderr_lines[0]}" =~ ([Nn]o\ .*job|[Nn]o\ pair|not\ find|nothing) ]]
}

@test "an HTTP error body that curl let through is an unreadable list, not an empty one" {
  printf '{"message":"401 Unauthorized"}' > "$work/pipelines.json"
  find_jobs preview
  [ "$status" -ne 0 ]
  assert_one_stderr_line
  [[ ! "${stderr_lines[0]}" =~ ([Nn]o\ .*job|[Nn]o\ pair|not\ find|nothing) ]]
}

@test "a page that is not JSON is an unreadable list" {
  printf '<html>502 Bad Gateway</html>' > "$work/pipelines.json"
  find_jobs preview
  [ "$status" -ne 0 ]
  assert_one_stderr_line
}

@test "an empty job list body is unreadable, not a reason to fall to an older pipeline" {
  pipelines 20:success 10:success
  : > "$work/jobs-20.json"
  jobs 10 "101:record_image:success" "102:sign_evidence:success"
  find_jobs preview
  [ "$status" -ne 0 ]
  [ -z "$output" ]
  assert_one_stderr_line
}

@test "job IDs that are not digits are refused" {
  pipelines 20:success
  printf '[{"id":"12x; touch pwned","name":"record_image","status":"success"},{"id":202,"name":"sign_evidence","status":"success"}]' > "$work/jobs-20.json"
  find_jobs preview
  [ "$status" -ne 0 ]
  [ -z "$output" ]
  [ ! -e pwned ]
}

@test "the lists are read newest first, 20 pipelines, then each pipeline's successful jobs, 100 a page" {
  pipelines 20:success
  jobs 20 "201:record_image:success" "202:sign_evidence:success"
  find_jobs preview
  [ "$status" -eq 0 ]
  grep -q 'pipelines?' "$work/urls"
  grep -q 'ref=preview' "$work/urls"
  grep -q 'order_by=id' "$work/urls"
  grep -q 'sort=desc' "$work/urls"
  grep -q 'per_page=20' "$work/urls"
  grep -q '/pipelines/20/jobs?' "$work/urls"
  grep -q 'scope=success' "$work/urls"
  grep -q 'per_page=100' "$work/urls"
  grep -q '/projects/ai%2Forbit/' "$work/urls"
}

@test "a branch with a slash is URL-encoded in the ref" {
  pipelines 20:success
  jobs 20 "201:record_image:success" "202:sign_evidence:success"
  find_jobs hotfix/v1.2
  [ "$status" -eq 0 ]
  [ "$output" = "201 202" ]
  grep -q 'ref=hotfix%2Fv1.2' "$work/urls"
  run ! grep -q 'ref=hotfix/' "$work/urls"
}

@test "the token is sent only as a PRIVATE-TOKEN header and never appears in output or elsewhere in curl's arguments" {
  pipelines 20:success
  jobs 20 "201:record_image:success" "202:sign_evidence:success"
  find_jobs preview
  [ "$status" -eq 0 ]
  [[ "$output" != *"$token"* ]]
  [[ "$stderr" != *"$token"* ]]
  grep -qx -- "PRIVATE-TOKEN: $token" "$work/curl-args"
  [ "$(grep -c -- "$token" "$work/curl-args")" -eq "$(grep -cx -- "PRIVATE-TOKEN: $token" "$work/curl-args")" ]
  run ! grep -qx -e '-H' -e '--user' -e '-u' "$work/curl-args"
  run ! grep -- "$token" "$work/urls"
}

@test "the token does not appear in a failure message either" {
  pipelines 20:success
  STUB_FAIL="pipelines" find_jobs preview
  [ "$status" -ne 0 ]
  [[ "$stderr" != *"$token"* ]]
  printf '[]' > "$work/pipelines.json"
  find_jobs preview
  [[ "$stderr" != *"$token"* ]]
}

@test "curl never follows redirects" {
  pipelines 20:success
  jobs 20 "201:record_image:success" "202:sign_evidence:success"
  find_jobs preview
  [ "$status" -eq 0 ]
  run ! grep -qx -e '-L' -e '--location-trusted' "$work/curl-args"
  if grep -qx -e '--location' "$work/curl-args"; then
    grep -qx -e '--max-redirs' "$work/curl-args"
    [ "$(grep -A1 -x -e '--max-redirs' "$work/curl-args" | tail -1)" = "0" ]
  fi
}

@test "without ORBIT_READ_TOKEN it fails and calls nothing" {
  pipelines 20:success
  jobs 20 "201:record_image:success" "202:sign_evidence:success"
  run --separate-stderr env -u ORBIT_READ_TOKEN PATH="$work/bin:$PATH" STUB_WORK="$work" \
    CI_API_V4_URL="https://gitlab.example.invalid/api/v4" bash "$script" "$project" preview
  [ "$status" -ne 0 ]
  [ -z "$output" ]
  [ ! -e "$work/curl-calls" ]
}

@test "without both arguments it fails and calls nothing" {
  run --separate-stderr env PATH="$work/bin:$PATH" STUB_WORK="$work" \
    CI_API_V4_URL="https://gitlab.example.invalid/api/v4" ORBIT_READ_TOKEN="$token" bash "$script" "$project"
  [ "$status" -ne 0 ]
  [ -z "$output" ]
  [ ! -e "$work/curl-calls" ]
}

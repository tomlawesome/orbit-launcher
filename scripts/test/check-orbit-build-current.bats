#!/usr/bin/env bats

bats_require_minimum_version 1.5.0

# Tests scripts/ci/check-orbit-build-current.sh <project> <build commit>
# <wanted ref> (#392): the step in `live-prepare` that stops the run when the
# build named by the verified release manifest is older than what is wanted,
# the pinned commit (or refs/heads/<branch> for a run started by hand). It
# asks GitLab to compare the two commits: an empty `diffs` means the build
# holds every file the wanted ref does (same commit, a merge back with no file
# changes, or a build newer than the pin) and the script is silent with exit
# 0. Any difference exits 1 with one stderr line. A comparison that cannot be
# read exits 1 with one stderr line too. Wrong arguments or a missing variable
# exit 2 and make no request.
#
# No test touches the network: a curl stub on PATH answers with the body in
# $work/compare.json (or STUB_BODY's text), fails (exit 22, as --fail does)
# when STUB_FAIL is set, and records every argument in $work/curl-args, one a
# line, and every URL in $work/urls.

setup() {
  script="$(cd "$(dirname "$BATS_TEST_FILENAME")/../ci" && pwd)/check-orbit-build-current.sh"
  # Without this, every test below would pass against a missing script.
  [ -f "$script" ]
  work="$(mktemp -d)"
  mkdir -p "$work/bin"
  token="fake-read-token"
  project="ai%2Forbit"
  build="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  pin="bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  api="https://gitlab.example.invalid/api/v4"
  export CI_API_V4_URL="$api" ORBIT_READ_TOKEN="$token"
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
[ -z "${STUB_FAIL:-}" ] || exit 22
if [ -n "${STUB_BODY+x}" ]; then
  body="$STUB_BODY"
else
  body="$(cat "$STUB_WORK/compare.json")"
fi
if [ -n "$out" ]; then printf '%s' "$body" > "$out"; else printf '%s' "$body"; fi
STUB
  chmod +x "$work/bin/curl"
}

# check <args>...: runs the script with the stub first on PATH.
check() {
  run --separate-stderr env PATH="$work/bin:$PATH" STUB_WORK="$work" \
    STUB_FAIL="${STUB_FAIL:-}" ${STUB_BODY+STUB_BODY="$STUB_BODY"} \
    bash "$script" "$@"
}

# check_env <VAR=value or -u VAR>... -- <args>...: as check, with the
# variables changed.
check_env() {
  local envargs=()
  while [ "$1" != "--" ]; do envargs+=("$1"); shift; done
  shift
  run --separate-stderr env "${envargs[@]}" PATH="$work/bin:$PATH" STUB_WORK="$work" bash "$script" "$@"
}

# answer <json>: what the compare endpoint returns.
answer() {
  printf '%s' "$1" > "$work/compare.json"
}

assert_one_stderr_line() {
  [ -z "$output" ]
  [ "${#stderr_lines[@]}" -eq 1 ]
}

assert_no_request() {
  [ ! -e "$work/curl-calls" ]
}

assert_token_hidden() {
  [[ "$output" != *"$token"* ]]
  [[ "$stderr" != *"$token"* ]]
}

@test "an empty diffs (the same commit, a merge back, a newer build) passes silently" {
  answer '{"commit":{"id":"x"},"diffs":[],"compare_timeout":false,"compare_same_ref":false}'
  check "$project" "$build" "$pin"
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  [ -z "$stderr" ]
  assert_token_hidden
}

@test "it compares from the build commit to the pinned commit, with the token as a header" {
  answer '{"diffs":[]}'
  check "$project" "$build" "$pin"
  [ "$status" -eq 0 ]
  [ "$(cat "$work/urls")" = "$api/projects/$project/repository/compare?from=$build&to=$pin" ]
  [ "$(cat "$work/curl-calls" | wc -l)" -eq 1 ]
  grep -qxF "PRIVATE-TOKEN: $token" "$work/curl-args"
}

@test "a full ref is encoded for the URL" {
  answer '{"diffs":[]}'
  check "$project" "$build" "refs/heads/hotfix/a-b"
  [ "$status" -eq 0 ]
  [ "$(cat "$work/urls")" = "$api/projects/$project/repository/compare?from=$build&to=refs%2Fheads%2Fhotfix%2Fa-b" ]
}

@test "a build missing files of the pin fails with one line naming both commits" {
  answer '{"diffs":[{"old_path":"a","new_path":"a"}],"compare_timeout":false}'
  check "$project" "$build" "$pin"
  [ "$status" -eq 1 ]
  assert_one_stderr_line
  [[ "$stderr" == *"$build"* ]]
  [[ "$stderr" == *"$pin"* ]]
  [[ "$stderr" == *"older than"* ]]
  [[ "$stderr" == *"wait for Orbit's build"* ]]
  [[ "$stderr" == *ORBIT_TO_RECORD_IMAGE_JOB* ]]
  [[ "$stderr" == *ORBIT_TO_SIGN_EVIDENCE_JOB* ]]
  assert_token_hidden
}

@test "a hand-started run names the branch ref in the line" {
  answer '{"diffs":[{"old_path":"a","new_path":"a"}]}'
  check "$project" "$build" "refs/heads/preview"
  [ "$status" -eq 1 ]
  assert_one_stderr_line
  [[ "$stderr" == *"$build"* ]]
  [[ "$stderr" == *"refs/heads/preview"* ]]
}

@test "a failed request fails with one line saying the comparison could not be read" {
  STUB_FAIL=1
  check "$project" "$build" "$pin"
  [ "$status" -eq 1 ]
  assert_one_stderr_line
  [[ "$stderr" == *"could not be read"* ]]
  assert_token_hidden
}

@test "a body that is not JSON fails as unreadable" {
  STUB_BODY="<html>sign in</html>"
  check "$project" "$build" "$pin"
  [ "$status" -eq 1 ]
  assert_one_stderr_line
  [[ "$stderr" == *"could not be read"* ]]
}

@test "an empty body fails as unreadable" {
  STUB_BODY=""
  check "$project" "$build" "$pin"
  [ "$status" -eq 1 ]
  assert_one_stderr_line
  [[ "$stderr" == *"could not be read"* ]]
}

@test "an answer without diffs fails as unreadable, not as current" {
  answer '{"message":"404 Not Found"}'
  check "$project" "$build" "$pin"
  [ "$status" -eq 1 ]
  assert_one_stderr_line
  [[ "$stderr" == *"could not be read"* ]]
}

@test "diffs that is not an array fails as unreadable" {
  answer '{"diffs":null}'
  check "$project" "$build" "$pin"
  [ "$status" -eq 1 ]
  assert_one_stderr_line
  [[ "$stderr" == *"could not be read"* ]]
  answer '{"diffs":"none"}'
  check "$project" "$build" "$pin"
  [ "$status" -eq 1 ]
  assert_one_stderr_line
  [[ "$stderr" == *"could not be read"* ]]
}

@test "a timed-out comparison fails as unreadable even with an empty diffs" {
  answer '{"diffs":[],"compare_timeout":true}'
  check "$project" "$build" "$pin"
  [ "$status" -eq 1 ]
  assert_one_stderr_line
  [[ "$stderr" == *"could not be read"* ]]
}

@test "the wrong number of arguments exits 2 and makes no request" {
  check
  [ "$status" -eq 2 ]
  check "$project" "$build"
  [ "$status" -eq 2 ]
  check "$project" "$build" "$pin" extra
  [ "$status" -eq 2 ]
  assert_no_request
}

@test "an empty argument exits 2 and makes no request" {
  check "" "$build" "$pin"
  [ "$status" -eq 2 ]
  check "$project" "" "$pin"
  [ "$status" -eq 2 ]
  check "$project" "$build" ""
  [ "$status" -eq 2 ]
  assert_no_request
}

@test "a build commit that is not 40 lowercase hex exits 2 and makes no request" {
  for bad in "abc123" "${build}a" "${build%a}" "${build/a/A}" "${build/a/g}" "${build/a/ }" "refs/heads/preview"; do
    check "$project" "$bad" "$pin"
    [ "$status" -eq 2 ]
  done
  assert_no_request
}

@test "a missing CI_API_V4_URL or ORBIT_READ_TOKEN exits 2 and makes no request" {
  check_env -u CI_API_V4_URL -- "$project" "$build" "$pin"
  [ "$status" -eq 2 ]
  check_env -u ORBIT_READ_TOKEN -- "$project" "$build" "$pin"
  [ "$status" -eq 2 ]
  check_env ORBIT_READ_TOKEN= -- "$project" "$build" "$pin"
  [ "$status" -eq 2 ]
  check_env CI_API_V4_URL= -- "$project" "$build" "$pin"
  [ "$status" -eq 2 ]
  assert_no_request
}

@test "the token never appears in output, whatever the outcome" {
  answer '{"diffs":[{"old_path":"a"}]}'
  check "$project" "$build" "$pin"
  assert_token_hidden
  STUB_FAIL=1
  check "$project" "$build" "$pin"
  assert_token_hidden
  check "$project" "bad" "$pin"
  assert_token_hidden
}

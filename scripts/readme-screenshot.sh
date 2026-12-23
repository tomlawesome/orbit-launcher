#!/usr/bin/env bash
# Retakes docs/images/launcher-menu.png and docs/images/launcher-update.png,
# the pictures in the README (#373, #388).
#
# Usage: scripts/readme-screenshot.sh vX.Y.Z [menu|update]
#
# With no second argument both pictures are retaken; "menu" or "update" takes
# only that one. The update picture runs the launcher in a throwaway folder
# (ORBIT_README_UPDATE_DIR, default /tmp/orbit) that must not exist yet, with a
# stub install.sh (test/visual/fixtures/install-plan.sh) giving example plan
# values; the run removes the folder again.
#
# Builds the launcher with the release flags (scripts/release-ldflags.sh), runs
# it under ttyd in headless Chromium via the Playwright spec
# test/visual/tests/readme-screenshot.spec.ts, and writes a 1940x1120 PNG. Run
# it in the last batch before the release audit, with the version about to be
# released, never in the release record (docs/releasing.md). The Revision it
# embeds is this checkout's, not the shipped build's; the menu shows only the
# version. It needs
# ttyd 1.7.7 (the version .gitlab-ci.yml pins), Go, and Node with Chromium
# installed for Playwright.
set -euo pipefail

fail() {
  echo "readme-screenshot.sh: $*" >&2
  exit 1
}

version="${1:-}"
[[ -n "$version" ]] || fail "a version argument is required, e.g. v0.4.9"
[[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "version '$version' is not shaped vX.Y.Z"

mode="${2:-both}"
[[ "$mode" =~ ^(both|menu|update)$ ]] || fail "mode '$mode' is not menu, update or both"
update_dir="${ORBIT_README_UPDATE_DIR:-/tmp/orbit}"

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# CI runs this in a copy without .git and names the commit itself (#388).
revision="${ORBIT_README_REVISION:-}"
if [[ -n "$revision" ]]; then
  [[ "$revision" =~ ^[0-9a-f]{7,40}$ ]] || fail "ORBIT_README_REVISION '$revision' is not a commit"
else
  [[ -z "$(git -C "$root" status --porcelain)" ]] || fail "the working tree is dirty; commit or stash first so the revision is true"
  revision="$(git -C "$root" rev-parse --short HEAD)"
fi

ttyd_line="$(ttyd --version 2>&1 | head -n 1 || true)"
[[ "$ttyd_line" =~ ^ttyd\ version\ 1\.7\.7(-.*)?$ ]] || fail "ttyd 1.7.7 is required (got '${ttyd_line:-nothing}')"

if [[ "$mode" != menu && -e "$update_dir" ]]; then
  fail "$update_dir already exists; the update picture needs it absent (set ORBIT_README_UPDATE_DIR to another folder)"
fi

build_flags="$("$root/scripts/release-ldflags.sh" "$version" "$revision")" || fail "could not work out the release flags"
mapfile -t build_args <<< "$build_flags"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

(cd "$root" && CGO_ENABLED=0 go build "${build_args[@]}" -o "$work/orbit-launcher" ./cmd/orbit-launcher) ||
  fail "go build failed"

out="$root/docs/images/launcher-menu.png"
update_out="$root/docs/images/launcher-update.png"
cd "$root/test/visual"
npm ci --silent
ORBIT_README_SCREENSHOT=1 \
  ORBIT_README_ONLY="${mode/both/}" \
  ORBIT_README_UPDATE_DIR="$update_dir" \
  ORBIT_README_UPDATE_OUT="$update_out" \
  ORBIT_README_BINARY="$work/orbit-launcher" \
  ORBIT_README_OUT="$out" \
  npx playwright test tests/readme-screenshot.spec.ts
echo "wrote the $mode picture(s) in $root/docs/images for $version ($revision)"

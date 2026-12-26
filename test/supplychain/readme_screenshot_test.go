// Static checks for the README picture script (#373). The refusals are run in
// scripts/test/readme-screenshot.bats; nothing here runs a capture, a browser or
// the network.
//
// Expects:
//   - scripts/readme-screenshot.sh, the one command that writes
//     docs/images/launcher-menu.png.
//   - scripts/release-ldflags.sh, the single place the release link flags
//     live (-trimpath -s -w -buildid=, internal/release.Version and .Revision).
//     No release flags existed in the repo when #373 was written, so this file
//     is the new shared home; readme-screenshot.sh must call it and must not
//     carry its own copy.
//   - test/visual/tests/readme-screenshot.spec.ts, the Playwright capture,
//     skipped unless the environment variable ORBIT_README_SCREENSHOT is set;
//     the script sets it (to 1) and names the spec.
//     (readRepoFile is the helper in pins_test.go.)
//   - docs/releasing.md names scripts/readme-screenshot.sh.
package supplychain

import (
	"strings"
	"testing"
)

func TestReadmeScreenshotLdflagsLiveInOnePlace(t *testing.T) {
	shared := readRepoFile(t, "scripts/release-ldflags.sh")
	for _, want := range []string{
		"-trimpath", "-s -w", "-buildid=",
		"internal/release.Version", "internal/release.Revision",
	} {
		if !strings.Contains(shared, want) {
			t.Errorf("scripts/release-ldflags.sh lacks %q", want)
		}
	}
	shot := readRepoFile(t, "scripts/readme-screenshot.sh")
	if !strings.Contains(shot, "release-ldflags.sh") {
		t.Errorf("scripts/readme-screenshot.sh must take its flags from scripts/release-ldflags.sh")
	}
	for _, dup := range []string{"-buildid=", "internal/release.Version", "-trimpath"} {
		if strings.Contains(shot, dup) {
			t.Errorf("scripts/readme-screenshot.sh carries its own copy of %q; use release-ldflags.sh", dup)
		}
	}
}

func TestReadmeScreenshotSpecSkippedUnlessScriptSetsEnv(t *testing.T) {
	spec := readRepoFile(t, "test/visual/tests/readme-screenshot.spec.ts")
	if !strings.Contains(spec, "ORBIT_README_SCREENSHOT") || !strings.Contains(spec, "skip") {
		t.Errorf("the spec must skip itself unless ORBIT_README_SCREENSHOT is set")
	}
	shot := readRepoFile(t, "scripts/readme-screenshot.sh")
	if !strings.Contains(shot, "ORBIT_README_SCREENSHOT=1") {
		t.Errorf("the script must set ORBIT_README_SCREENSHOT=1 for the capture")
	}
	if !strings.Contains(shot, "readme-screenshot.spec.ts") {
		t.Errorf("the script must run readme-screenshot.spec.ts")
	}
	ci := readRepoFile(t, ".gitlab-ci.yml")
	pkg := readRepoFile(t, "test/visual/package.json")
	if strings.Contains(ci, "ORBIT_README_SCREENSHOT") || strings.Contains(pkg, "ORBIT_README_SCREENSHOT") {
		t.Errorf("CI and package.json must not set ORBIT_README_SCREENSHOT")
	}
}

func TestReadmeScreenshotPinsTtyd(t *testing.T) {
	shot := readRepoFile(t, "scripts/readme-screenshot.sh")
	if !strings.Contains(shot, "1.7.7") {
		t.Errorf("the script must check for ttyd 1.7.7")
	}
	ci := readRepoFile(t, ".gitlab-ci.yml")
	if !strings.Contains(ci, `TTYD_VERSION: "1.7.7"`) {
		t.Errorf(`.gitlab-ci.yml no longer pins TTYD_VERSION: "1.7.7"; move the script's check with it`)
	}
}

func TestReleasingDocNamesReadmeScreenshotScript(t *testing.T) {
	if !strings.Contains(readRepoFile(t, "docs/releasing.md"), "scripts/readme-screenshot.sh") {
		t.Errorf("docs/releasing.md must name scripts/readme-screenshot.sh in the release steps")
	}
}

// ttyd serves a writable terminal: every place the visual tests spawn it must
// bind loopback only (`-i`, `lo`), never every interface.
func TestVisualTtydBindsLoopbackOnly(t *testing.T) {
	for _, f := range []string{"test/visual/lib/terminal.ts", "test/visual/tests/stopped.spec.ts"} {
		src := readRepoFile(t, f)
		i := strings.Index(src, `spawn("ttyd"`)
		if i < 0 {
			t.Errorf("%s no longer spawns ttyd; update this check", f)
			continue
		}
		call := src[i:]
		if j := strings.Index(call, "{\n"); j > 0 {
			call = call[:j]
		}
		if !strings.Contains(call, `"-i", "lo"`) {
			t.Errorf(`%s spawns ttyd without "-i", "lo" (loopback only)`, f)
		}
	}
}

// #388: the script retakes the update picture too, from the stub installer
// and the second capture in the spec, and refuses a folder that exists.
func TestReadmeScreenshotTakesTheUpdatePicture(t *testing.T) {
	shot := readRepoFile(t, "scripts/readme-screenshot.sh")
	for _, want := range []string{"launcher-update.png", "ORBIT_README_UPDATE_OUT", "already exists"} {
		if !strings.Contains(shot, want) {
			t.Errorf("scripts/readme-screenshot.sh lacks %q", want)
		}
	}
	spec := readRepoFile(t, "test/visual/tests/readme-screenshot.spec.ts")
	for _, want := range []string{"ORBIT_README_UPDATE_OUT", "install-plan.sh", "ORBIT_LAUNCHER_INSTALL_SCRIPT_PATH"} {
		if !strings.Contains(spec, want) {
			t.Errorf("the readme-screenshot spec lacks %q", want)
		}
	}
	stub := readRepoFile(t, "test/visual/fixtures/install-plan.sh")
	if !strings.Contains(stub, "update plan folder=") {
		t.Errorf("the stub installer must print an `update plan` line")
	}
}

// #388: the `readme-picture` job takes the pictures in CI, so ttyd is not
// installed on the shared host. A hand-started job; it pushes nothing.
func TestReadmePictureJobRunsOnlyWhenAskedFor(t *testing.T) {
	doc := loadCI(t, readRepoFile(t, ".gitlab-ci.yml"))
	eff, err := doc.effectiveJob("readme-picture")
	if err != nil {
		t.Fatalf("the `readme-picture` job must exist: %v", err)
	}
	if st, _ := scalarOf(&yamlNode{kind: 'm', vals: eff.Keys}, "stage"); st != "acceptance" {
		t.Errorf("`readme-picture` must be in stage acceptance, got %q", st)
	}
	for _, src := range []string{"web", "api"} {
		vars := pushVars("dev")
		vars["CI_PIPELINE_SOURCE"] = src
		assertAbsent(t, pipelineFor(t, doc, vars, false), "readme-picture")
		vars["README_PICTURE_VERSION"] = "v0.4.9"
		assertPresent(t, pipelineFor(t, doc, vars, false), "readme-picture")
	}
	for _, changes := range []bool{false, true} {
		for name, vars := range map[string]ciVars{
			"merge_request_event": mrVars("feature", "dev"),
			"push":                pushVars("dev"),
			"schedule":            {"CI_PIPELINE_SOURCE": "schedule", "CI_PROJECT_PATH": "ai/orbit-launcher", "CI_DEFAULT_BRANCH": "dev"},
		} {
			vars["README_PICTURE_VERSION"] = "v0.4.9"
			assertAbsent(t, pipelineFor(t, doc, vars, changes), "readme-picture")
			_ = name
		}
	}
}

func TestReadmePictureJobRunsTheScriptTheSafeWay(t *testing.T) {
	doc := loadCI(t, readRepoFile(t, ".gitlab-ci.yml"))
	eff, err := doc.effectiveJob("readme-picture")
	if err != nil {
		t.Fatalf("the `readme-picture` job must exist: %v", err)
	}
	vis, err := doc.effectiveJob("visual")
	if err != nil {
		t.Fatal(err)
	}
	if eff.Keys["image"] == nil || eff.Keys["image"].dump() != vis.Keys["image"].dump() {
		t.Errorf("`readme-picture` must use the same image as `visual`")
	}
	for _, want := range []string{
		"unset CI_JOB_TOKEN", "fetch-verified.sh", "${TTYD_SHA256}",
		"scripts/ci/run-unprivileged.sh", "scripts/readme-screenshot.sh", `"$README_PICTURE_VERSION"`,
	} {
		if !strings.Contains(eff.Script, want) {
			t.Errorf("the `readme-picture` job script must contain %q", want)
		}
	}
	for _, l := range strings.Split(eff.Script, "\n") {
		if strings.Contains(l, "git push") || strings.Contains(l, "git commit") {
			t.Errorf("`readme-picture` must push and commit nothing; line: %s", l)
		}
	}
	art := eff.Keys["artifacts"]
	if art == nil {
		t.Fatal("`readme-picture` must keep the pictures as artifacts")
	}
	paths, _ := art.find("paths")
	kept := map[string]bool{}
	if paths != nil {
		for _, it := range paths.items {
			kept[it.str] = true
		}
	}
	for _, f := range []string{"docs/images/launcher-menu.png", "docs/images/launcher-update.png"} {
		if !kept[f] && !kept["docs/images/"] {
			t.Errorf("artifacts must keep %s (or the whole folder); paths: %v", f, kept)
		}
	}
	if exp, _ := scalarOf(art, "expire_in"); exp != "14 days" {
		t.Errorf("artifacts must expire in 14 days, got %q", exp)
	}
}

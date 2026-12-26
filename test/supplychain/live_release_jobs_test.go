// Orbit's release files are read by job ID (#392). `live-prepare` used to ask
// GitLab for "the newest successful pipeline's record_image" through
// /jobs/artifacts/<branch>/raw/...?job=..., which finds nothing once the
// newest successful pipeline on Orbit's preview is a merge-back that did not
// rebuild. The standard pattern is to resolve the job IDs once, then download
// by ID: scripts/ci/find-orbit-release-jobs.sh lists the branch's pipelines
// newest first and gives the record_image and sign_evidence IDs of the first
// pipeline holding both (its own behaviour is tested in
// scripts/test/find-orbit-release-jobs.bats); every file is then read from
// /jobs/<id>/artifacts/. Job IDs given by hand (ORBIT_TO_*, ORBIT_FIRST_*)
// still win, and every signature and hash check stays as it was.
//
// Read as text, for the reason ci_rules_test.go gives.
package supplychain

import (
	"strings"
	"testing"
)

const findJobsScript = "scripts/ci/find-orbit-release-jobs.sh"

func findJobsCall(job []string) int {
	for i, l := range job {
		if strings.Contains(l, findJobsScript) {
			return i
		}
	}
	return -1
}

func TestFindOrbitReleaseJobsScriptExists(t *testing.T) {
	script := readRepoFile(t, "scripts", "ci", "find-orbit-release-jobs.sh")
	if !strings.HasPrefix(script, "#!") {
		t.Errorf("%s must start with a shebang line (#392)", findJobsScript)
	}
}

func TestLivePrepareFindsTheReleaseJobsWithTheScript(t *testing.T) {
	job := liveJob(t, readRepoFile(t, ".gitlab-ci.yml"), "live-prepare")
	call := findJobsCall(job)
	if call < 0 {
		t.Fatalf("the `live-prepare` job must call %s to resolve the record_image and sign_evidence job IDs when ORBIT_TO_* are not given (#392)", findJobsScript)
	}
	l := job[call]
	if !strings.Contains(l, "${project}") && !strings.Contains(l, "$project") {
		t.Errorf("the call must pass the url-encoded project, $project, as the first argument (#392)\nline: %s", l)
	}
	if !strings.Contains(l, "orbit_branch") || strings.Contains(l, "orbit_branch_path") {
		t.Errorf("the call must pass the plain $orbit_branch as the second argument: the script encodes the ref itself (#392)\nline: %s", l)
	}
	if strings.Contains(l, "env -u ORBIT_READ_TOKEN") || strings.Contains(l, "-u ORBIT_READ_TOKEN") {
		t.Errorf("the script needs ORBIT_READ_TOKEN: the call must not strip it (#392)\nline: %s", l)
	}
	stops := strings.Contains(l, "exit 1")
	if call+1 < len(job) && strings.Contains(job[call+1], "exit 1") {
		stops = true
	}
	if !stops {
		t.Errorf("a failed lookup must stop `live-prepare` with exit 1, saying why (#392)\nline: %s", l)
	}
}

// Job IDs given by hand win: the script is only the default, so its call sits
// in the else of the ORBIT_TO_* test, and the ORBIT_FIRST_* by-ID route stays.
func TestLivePrepareHandGivenJobIDsStillWin(t *testing.T) {
	job := liveJob(t, readRepoFile(t, ".gitlab-ci.yml"), "live-prepare")
	text := strings.Join(job, "\n")
	for _, want := range []string{
		`"${ORBIT_TO_RECORD_IMAGE_JOB:-}"`, `"${ORBIT_TO_SIGN_EVIDENCE_JOB:-}"`,
		`"${ORBIT_FIRST_RECORD_IMAGE_JOB:-}"`, `"${ORBIT_FIRST_SIGN_EVIDENCE_JOB:-}"`,
		"/jobs/${first_record}/artifacts/.orbit-supply-chain/orbit-release-manifest.json\"",
		"/jobs/${first_sign}/artifacts/.orbit-supply-chain/orbit-release-manifest.json.sig\"",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the `live-prepare` job must still contain %q: hand-given job IDs win (#392, #324, #198)", want)
		}
	}
	call := findJobsCall(job)
	if call < 0 {
		t.Fatalf("the `live-prepare` job must call %s (#392)", findJobsScript)
	}
	guard := -1
	for i, l := range job[:call] {
		if strings.HasPrefix(l, `if [ -n "$to_record" ] || [ -n "$to_sign" ]; then`) {
			guard = i
		}
	}
	if guard < 0 {
		t.Fatalf("the call to %s must come after the `if [ -n \"$to_record\" ] || [ -n \"$to_sign\" ]; then` test of the hand-given ORBIT_TO_* IDs (#392)", findJobsScript)
	}
	elseSeen := false
	for _, l := range job[guard+1 : call] {
		switch l {
		case "else":
			elseSeen = true
		case "fi":
			t.Fatalf("the call to %s must sit in the else of the ORBIT_TO_* test, so hand-given IDs are never looked up again (#392)", findJobsScript)
		}
	}
	if !elseSeen {
		t.Errorf("the call to %s must sit in the else of the ORBIT_TO_* test (#392)", findJobsScript)
	}
}

// No lookup by branch is left (comment lines aside): not the
// /jobs/artifacts/<ref>/raw/... endpoint, not the ?job=<name> query.
func TestLivePrepareReadsNothingByBranch(t *testing.T) {
	for i, l := range liveJob(t, readRepoFile(t, ".gitlab-ci.yml"), "live-prepare") {
		for _, banned := range []string{"/jobs/artifacts/", "?job="} {
			if strings.Contains(l, banned) {
				t.Errorf("`live-prepare` line %d reads by branch (%q); read /jobs/<id>/artifacts/ instead (#392)\nline: %s", i, banned, l)
			}
		}
	}
}

// The five downloads: the current manifest and signature, the earlier
// release's manifest, signature and launcher archive, each by job ID.
func TestLivePrepareDownloadsTheFiveFilesByJobID(t *testing.T) {
	job := liveJob(t, readRepoFile(t, ".gitlab-ci.yml"), "live-prepare")
	for _, file := range []string{
		"orbit-release-manifest.json",
		"orbit-release-manifest.json.sig",
		"previous/orbit-release-manifest.json",
		"previous/orbit-release-manifest.json.sig",
		"previous/orbit-launcher_linux_amd64.tar.gz",
	} {
		found := false
		for _, l := range job {
			if strings.Contains(l, "/jobs/${") && strings.Contains(l, "}/artifacts/.orbit-supply-chain/"+file+"\"") {
				found = true
			}
		}
		if !found {
			t.Errorf("the `live-prepare` job must download .orbit-supply-chain/%s from /jobs/${id}/artifacts/ (#392)", file)
		}
	}
}

// The job IDs only say where to look: both verifier runs and both install.sh
// hash checks stay.
func TestLivePrepareKeepsItsSignatureAndHashChecks(t *testing.T) {
	job := liveJob(t, readRepoFile(t, ".gitlab-ci.yml"), "live-prepare")
	verifies, installHashes := 0, 0
	for i, l := range job {
		if strings.HasPrefix(l, "bash .live/orbit/scripts/ci/verify-release-manifest.sh") {
			verifies++
			if i == 0 || !strings.HasPrefix(job[i-1], "env -u CI_JOB_TOKEN ") {
				t.Errorf("verify-release-manifest.sh must still run under `env -u CI_JOB_TOKEN ...` (#392)\nline: %s", l)
			}
		}
		if strings.Contains(l, `jq -r '.files["install.sh"]'`) {
			installHashes++
		}
	}
	if verifies != 2 {
		t.Errorf("found %d verify-release-manifest.sh runs in `live-prepare`, want 2: the current and the earlier release are both still verified (#392)", verifies)
	}
	if installHashes < 2 {
		t.Errorf("found %d install.sh sha256 checks against a manifest in `live-prepare`, want at least 2 (#392)", installHashes)
	}
}

const buildCurrentScript = "scripts/ci/check-orbit-build-current.sh"

func TestCheckOrbitBuildCurrentScriptExists(t *testing.T) {
	script := readRepoFile(t, "scripts", "ci", "check-orbit-build-current.sh")
	if !strings.HasPrefix(script, "#!") {
		t.Errorf("%s must start with a shebang line (#392)", buildCurrentScript)
	}
}

// The newest signed build of the pin's branch can lack files the pinned
// commit has (a hotfix built elsewhere, a build still running). The check
// compares the manifest's commit with the pin, so `live-prepare` stops
// instead of installing the older build. It runs on the default route only,
// once the manifest is verified and before anything is installed or handed on.
func TestLivePrepareChecksTheBuildIsCurrent(t *testing.T) {
	job := liveJob(t, readRepoFile(t, ".gitlab-ci.yml"), "live-prepare")
	call := -1
	for i, l := range job {
		if strings.Contains(l, buildCurrentScript) {
			call = i
			break
		}
	}
	if call < 0 {
		t.Fatalf("the `live-prepare` job must call %s with the project, the manifest's commit and the wanted ref (#392)", buildCurrentScript)
	}
	l := job[call]
	if !strings.Contains(l, "${project}") && !strings.Contains(l, "$project") {
		t.Errorf("the call must pass the url-encoded project, $project, first (#392)\nline: %s", l)
	}
	if strings.Contains(l, "-u ORBIT_READ_TOKEN") {
		t.Errorf("the script needs ORBIT_READ_TOKEN: the call must not strip it (#392)\nline: %s", l)
	}
	if !strings.Contains(l, "gitlab_orbit_ref") && !strings.Contains(l, "orbit_commit") {
		t.Errorf("the call must pass the wanted ref (the pinned commit, or refs/heads/<branch> under ORBIT_BRANCH), unencoded (#392)\nline: %s", l)
	}
	if strings.Contains(l, "gitlab_orbit_ref") {
		t.Errorf("$gitlab_orbit_ref is URL-encoded and the script encodes the ref itself: pass the plain ref (#392)\nline: %s", l)
	}
	stops := strings.Contains(l, "exit 1")
	if call+1 < len(job) && strings.Contains(job[call+1], "exit 1") {
		stops = true
	}
	if !stops {
		t.Errorf("a failed check must stop `live-prepare` with exit 1 (#392)\nline: %s", l)
	}

	// The manifest's commit must be read from the verified manifest file.
	window := strings.Join(job[call:min(call+3, len(job))], "\n")
	if !strings.Contains(window, ".commit") && !strings.Contains(window, "to_commit") && !strings.Contains(window, "build_commit") {
		t.Errorf("the call must pass the manifest's `commit` (read with jq -r .commit from the verified manifest) (#392)\nline: %s", l)
	}

	verify := -1
	for i, line := range job {
		if strings.HasPrefix(line, "bash .live/orbit/scripts/ci/verify-release-manifest.sh") {
			verify = i
			break
		}
	}
	if verify < 0 {
		t.Fatal("the `live-prepare` job has no verify-release-manifest.sh run (#392)")
	}
	if call < verify {
		t.Errorf("the build check (line %d) must come after the manifest is verified (line %d): the commit is read from a verified manifest only (#392)", call, verify)
	}
	for i, line := range job {
		if strings.HasPrefix(line, "current_manifest=") && i < call {
			continue
		}
		if strings.HasPrefix(line, "current_manifest=") && i > call {
			return
		}
	}
	t.Errorf("the build check must come before `current_manifest=` is set, so nothing is handed on before it passes (#392)")
}

// Hand-given job IDs name a release on purpose, so the check never runs
// for them: it sits in the else of the ORBIT_TO_* test, or under a test that
// both are empty.
func TestLivePrepareBuildCheckIsOnTheDefaultRouteOnly(t *testing.T) {
	job := liveJob(t, readRepoFile(t, ".gitlab-ci.yml"), "live-prepare")
	call := -1
	for i, l := range job {
		if strings.Contains(l, buildCurrentScript) {
			call = i
			break
		}
	}
	if call < 0 {
		t.Fatalf("the `live-prepare` job must call %s (#392)", buildCurrentScript)
	}
	// Own condition: a test in the lines just before (or on) the call that
	// both ORBIT_TO_* variables are empty.
	for _, l := range job[max(call-2, 0) : call+1] {
		if strings.Contains(l, "to_record") && strings.Contains(l, "to_sign") && (strings.Contains(l, "-z ") || strings.Contains(l, "-n ")) {
			if strings.Contains(l, "-z ") && strings.Contains(l, "&&") && !strings.Contains(l, "||") && !strings.Contains(l, "-n ") {
				return
			}
			if strings.Contains(l, "-n ") && strings.Contains(l, "||") && strings.Contains(l, `|| bash`) {
				return
			}
		}
	}
	// Otherwise: in the else of the ORBIT_TO_* test.
	guard := -1
	for i, l := range job[:call] {
		if strings.HasPrefix(l, `if [ -n "$to_record" ] || [ -n "$to_sign" ]; then`) {
			guard = i
		}
	}
	if guard < 0 {
		t.Fatalf("the call to %s must sit in the else of the `if [ -n \"$to_record\" ] || [ -n \"$to_sign\" ]; then` test, or under its own test that both are empty (#392)", buildCurrentScript)
	}
	depth, elseSeen := 0, false
	for _, l := range job[guard+1 : call] {
		switch {
		case strings.HasPrefix(l, "if ") || strings.HasPrefix(l, "for ") || strings.HasPrefix(l, "case "):
			depth++
		case l == "fi" || l == "done" || l == "esac":
			if depth == 0 {
				t.Fatalf("the call to %s must not come after the ORBIT_TO_* test has closed without its own test that both are empty (#392)", buildCurrentScript)
			}
			depth--
		case l == "else" && depth == 0:
			elseSeen = true
		}
	}
	if !elseSeen {
		t.Errorf("the call to %s must sit in the else of the ORBIT_TO_* test, never on the hand-given route (#392)", buildCurrentScript)
	}
}

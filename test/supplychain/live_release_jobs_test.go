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

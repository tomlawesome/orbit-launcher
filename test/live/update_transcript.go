package live

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// What the update legs read of the installer (#377): its own lines, kept by a
// wrapper around the real install.sh, and the state it leaves in the folder
// and in Docker. Free of the live build tag, like update_evidence.go, so
// `go test ./...` checks every pure step on each run; the legs that need
// Docker and a real Orbit are update_test.go and update_rollback_live_test.go.
//
// Why a wrapper: the launcher keeps the installer's stdout to itself and draws
// its own words, so the lines the contract names (`update plan`, `update
// backup path=`, `update rollback result=`; Orbit's docs/engine-events.md,
// "Update") are not on any screen a test can match, and screen wording is
// being changed. The wrapper is a script handed to the launcher in
// ORBIT_LAUNCHER_INSTALL_SCRIPT_PATH: it runs the released install.sh, byte
// for byte as the job fetched and verified it, and copies what it prints to a
// file as it prints it. Nothing about the installer, its image or the
// launcher changes.

// transcriptWrapperScript is the wrapper: it runs realInstaller with the
// arguments it was given, passes stdin through, and sends stdout and stderr on
// to where they were going while copying them to outPath and outPath+".stderr".
// The installer's exit status is written to outPath+".status" and is the
// wrapper's own. The copies are made by two `tee`s on named pipes, which
// ignore INT, TERM and HUP so a stop that reaches the process group never
// cuts the installer's last lines short (its backup and rollback are held
// through a stop); the installer itself is left to handle its signals.
func transcriptWrapperScript(realInstaller, outPath string) string {
	return strings.NewReplacer("@REAL@", shellQuote(realInstaller), "@OUT@", shellQuote(outPath)).Replace(`#!/usr/bin/env bash
# Runs the released install.sh unchanged and keeps a copy of what it prints.
real=@REAL@
out=@OUT@
pipes="$(mktemp -d)" || exit 1
mkfifo "$pipes/out" "$pipes/err" || exit 1
( trap '' INT TERM HUP; exec tee -a "$out" <"$pipes/out" ) &
tee_out=$!
( trap '' INT TERM HUP; exec tee -a "$out.stderr" <"$pipes/err" >&2 ) &
tee_err=$!
bash "$real" "$@" <&0 >"$pipes/out" 2>"$pipes/err" &
pid=$!
# A stop sent to the wrapper goes on to the installer, which holds its backup
# and rollback through it; the wrapper then waits for it to finish.
for sig in INT TERM HUP; do trap "kill -$sig $pid 2>/dev/null" "$sig"; done
wait "$pid"
status=$?
while kill -0 "$pid" 2>/dev/null; do wait "$pid"; status=$?; done
trap - INT TERM HUP
wait "$tee_out" "$tee_err"
printf '%s\n' "$status" >"$out.status"
rm -rf "$pipes"
exit "$status"
`)
}

// shellQuote quotes s as one POSIX shell word.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// realInstallerSource says where the leg gets the released install.sh it
// wraps: the job hands it to the launcher either as a path or as a URL, and
// the path wins, as it does for the launcher. Neither set is an error: the
// launcher would then fetch Orbit's stable script, which is not the release
// under test.
func realInstallerSource(get func(string) string) (path, url string, err error) {
	path = get("ORBIT_LAUNCHER_INSTALL_SCRIPT_PATH")
	url = strings.TrimSpace(get("ORBIT_LAUNCHER_INSTALL_SCRIPT_URL"))
	if path == "" && url == "" {
		return "", "", fmt.Errorf("neither ORBIT_LAUNCHER_INSTALL_SCRIPT_PATH nor ORBIT_LAUNCHER_INSTALL_SCRIPT_URL is set: " +
			"without one the launcher fetches Orbit's stable install.sh, and the installer's own lines cannot be kept from the release under test")
	}
	if path != "" {
		url = ""
	}
	return path, url, nil
}

// readTranscriptWithin is readTranscript, trying again until wait has passed:
// the launcher can draw its last screen a moment before the wrapper writes the
// status. Only a missing status or copy is waited for; the first read that
// succeeds is returned.
func readTranscriptWithin(outPath string, wait time.Duration) (installerTranscript, error) {
	until := time.Now().Add(wait)
	for {
		tr, err := readTranscript(outPath)
		if err == nil || !time.Now().Before(until) {
			return tr, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// installerTranscript is what the wrapper kept of one launcher session's
// installer runs: every run's stdout in order (a plan run, then the apply
// run), and the exit status of the last.
type installerTranscript struct {
	Stdout, Stderr, Status string
}

// readTranscript reads what a wrapper wrote for outPath. The stdout copy and
// the status are required: a missing one means the wrapper never ran or never
// finished, which must not read as "the installer printed nothing".
func readTranscript(outPath string) (installerTranscript, error) {
	var tr installerTranscript
	out, err := os.ReadFile(outPath) //nolint:gosec // G304: the transcript the test's own wrapper wrote
	if err != nil {
		return tr, fmt.Errorf("the installer transcript is missing: %w (the launcher did not run the wrapper, or it was killed first)", err)
	}
	status, err := os.ReadFile(outPath + ".status") //nolint:gosec // G304: written beside it by the same wrapper
	if err != nil {
		return tr, fmt.Errorf("the installer's exit status was not recorded: %w (the installer had not finished)", err)
	}
	tr.Stdout, tr.Status = string(out), strings.TrimSpace(string(status))
	if tr.Status == "" { // created but not yet written (#391)
		return tr, errors.New("the installer's exit status was not recorded: its file is empty (the installer had not finished)")
	}
	if stderr, err := os.ReadFile(outPath + ".stderr"); err == nil { //nolint:gosec // G304: written beside it by the same wrapper
		tr.Stderr = string(stderr)
	}
	return tr, nil
}

// transcriptLines returns the lines of stdout that start with prefix and a
// space, as key=value maps, in order. A value is percent-decoded as the
// contract encodes it (UTF-8, `%XX` for every byte outside A-Z a-z 0-9 and
// `/ . _ ~ -`); a field with no `=` is left out, and so is a prefix that only
// begins a longer word.
func transcriptLines(stdout, prefix string) []map[string]string {
	var out []map[string]string
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimRight(line, "\r")
		rest, ok := strings.CutPrefix(line, prefix+" ")
		if !ok {
			continue
		}
		fields := map[string]string{}
		for _, f := range strings.Fields(rest) {
			k, v, ok := strings.Cut(f, "=")
			if !ok || k == "" {
				continue
			}
			if dec, err := url.PathUnescape(v); err == nil {
				v = dec
			}
			fields[k] = v
		}
		out = append(out, fields)
	}
	return out
}

// updateEvidence is the update's contract lines, read from a transcript.
// Plan, Backup and Rollback are the last such line, nil when there is none;
// the counts say how many came.
type updateEvidence struct {
	Plan, Backup, Rollback    map[string]string
	Plans, Backups, Rollbacks int
	Status                    string
	// The fields the checks and the legs read, taken from those lines.
	BackupPath, RollbackBackup   string
	PlanFromDigest, PlanToDigest string
}

func readUpdateEvidence(tr installerTranscript) updateEvidence {
	ev := updateEvidence{Status: tr.Status}
	last := func(prefix string) (map[string]string, int) {
		lines := transcriptLines(tr.Stdout, prefix)
		if len(lines) == 0 {
			return nil, 0
		}
		return lines[len(lines)-1], len(lines)
	}
	ev.Plan, ev.Plans = last("update plan")
	ev.Backup, ev.Backups = last("update backup")
	ev.Rollback, ev.Rollbacks = last("update rollback")
	ev.BackupPath = ev.Backup["path"]
	ev.PlanFromDigest, ev.PlanToDigest = ev.Plan["from-digest"], ev.Plan["to-digest"]
	ev.RollbackBackup = ev.Rollback["backup"]
	return ev
}

// planProblems checks the plan line the apply run acted on: it must exist and
// name the earlier image as installed and the one under test as the target.
func planProblems(ev updateEvidence, oldDigest, newDigest string) []string {
	if ev.Plan == nil {
		return []string{"the installer printed no `update plan` line, so no plan was made before the update"}
	}
	var out []string
	if ev.PlanFromDigest != oldDigest {
		out = append(out, fmt.Sprintf("the plan's from-digest is %q, want the earlier release's %s", ev.PlanFromDigest, oldDigest))
	}
	if ev.PlanToDigest != newDigest {
		out = append(out, fmt.Sprintf("the plan's to-digest is %q, want the release under test, %s", ev.PlanToDigest, newDigest))
	}
	return out
}

// backupProblems checks the `update backup path=` line the apply run printed:
// one such line, naming an absolute path.
func backupProblems(ev updateEvidence) []string {
	switch {
	case ev.Backup == nil:
		return []string{"the installer printed no `update backup path=` line, so no backup was taken before the change"}
	case ev.Backups != 1:
		return []string{fmt.Sprintf("the installer printed %d `update backup path=` lines, want one", ev.Backups)}
	case !filepath.IsAbs(ev.BackupPath):
		return []string{fmt.Sprintf("the `update backup` line names %q, want an absolute path", ev.BackupPath)}
	}
	return nil
}

// successProblems is what the transcript of a healthy update must show: the
// plan, one backup and no rollback line (Orbit's "Updated" outcome: no
// `phase=rollback` events and no `update rollback` line).
func successProblems(ev updateEvidence, oldDigest, newDigest string) []string {
	out := append(planProblems(ev, oldDigest, newDigest), backupProblems(ev)...)
	if ev.Rollback != nil {
		out = append(out, fmt.Sprintf("the installer printed an `update rollback` line (result=%s) on an update that was to succeed", ev.Rollback["result"]))
	}
	return out
}

// rollbackProblems is what the transcript of a forced-unhealthy update must
// show (Orbit's "Rolled back" outcome): the plan, one backup, then `update
// rollback result=complete files=restored containers=previous data=restored`
// naming that same backup, and exit status 1.
func rollbackProblems(ev updateEvidence, oldDigest, newDigest string) []string {
	out := append(planProblems(ev, oldDigest, newDigest), backupProblems(ev)...)
	if ev.Rollback == nil {
		return append(out, "the installer printed no `update rollback` line: the update was not rolled back")
	}
	if ev.Rollbacks != 1 {
		out = append(out, fmt.Sprintf("the installer printed %d `update rollback` lines, want one", ev.Rollbacks))
	}
	for _, want := range [][2]string{
		{"result", "complete"}, {"files", "restored"}, {"containers", "previous"}, {"data", "restored"},
	} {
		if got := ev.Rollback[want[0]]; got != want[1] {
			out = append(out, fmt.Sprintf("`update rollback` says %s=%q, want %s", want[0], got, want[1]))
		}
	}
	if ev.Backup != nil && ev.RollbackBackup != ev.BackupPath {
		out = append(out, fmt.Sprintf("`update rollback` names backup %q, but the update took %q", ev.RollbackBackup, ev.BackupPath))
	}
	// A failed update that was rolled back exits 1 (or a signal's status).
	if ev.Status != "1" {
		out = append(out, fmt.Sprintf("the installer exited %q, want 1 (a rolled-back update fails)", ev.Status))
	}
	return out
}

// backupFileProblem says why path is not a kept backup: it must be a regular,
// non-empty file. "" when it is one.
func backupFileProblem(path string) string {
	info, err := os.Lstat(path)
	switch {
	case err != nil:
		return fmt.Sprintf("the backup %s the installer named is not there: %v", path, err)
	case !info.Mode().IsRegular():
		return fmt.Sprintf("the backup %s is not a regular file (%s)", path, info.Mode())
	case info.Size() == 0:
		return fmt.Sprintf("the backup %s is empty", path)
	}
	return ""
}

// leftoverUpdateState lists what a finished update must not leave in dir: the
// write-ahead record (`orbit-install-backups/<stamp>/update-record`, removed
// by a healthy update and by a complete rollback; left only when a rollback
// could not finish) and the rollback's "do not start" guard.
//
// A folder that does not exist holds nothing; one that cannot be read is an
// error, never "no leftovers".
func leftoverUpdateState(dir string) ([]string, error) {
	var left []string
	root := filepath.Join(dir, "orbit-install-backups")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.IsDir() && d.Name() == "update-record" {
			left = append(left, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("look for a leftover update record under %s: %w", root, err)
	}
	guard := filepath.Join(dir, ".orbit-install-staging.rollback")
	if _, err := os.Lstat(guard); err == nil {
		left = append(left, guard)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("look for the rollback guard %s: %w", guard, err)
	}
	sort.Strings(left)
	return left, nil
}

// snapshotFiles hashes the files under each of rels (a file, or a folder
// walked) in root. Keys are slash-separated paths relative to root; a symlink
// is recorded by its target. What does not exist is left out.
func snapshotFiles(root string, rels ...string) (map[string]string, error) {
	snap := map[string]string{}
	add := func(path string, d fs.DirEntry) error {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			snap[filepath.ToSlash(rel)] = "link:" + target
		case d.Type().IsRegular():
			data, err := os.ReadFile(path) //nolint:gosec // G304: a regular file inside the test's own deployment folder
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			snap[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		}
		return nil
	}
	for _, rel := range rels {
		start := filepath.Join(root, rel)
		if _, err := os.Lstat(start); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		err := filepath.WalkDir(start, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			return add(path, d)
		})
		if err != nil {
			return nil, err
		}
	}
	return snap, nil
}

// lostOrChanged names every file in before that is gone from after or has
// other contents. A file only in after is not reported: a rollback puts the
// previous files back and need not remove what the update's own backup step
// added first (an older deployment gets scripts/backup.sh from the image).
func lostOrChanged(before, after map[string]string) []string {
	var out []string
	for name, sum := range before {
		got, ok := after[name]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("%s is gone after the rollback", name))
		case got != sum:
			out = append(out, fmt.Sprintf("%s differs from what it was before the update", name))
		}
	}
	sort.Strings(out)
	return out
}

// appContainer is one orbit-app container as `docker ps` lists it, with the
// repo digests of the image it was created from (`docker image inspect`), which
// name the release even when `docker ps` shows a tag or an image ID.
type appContainer struct {
	ID, Image   string
	RepoDigests []string
}

// parseAppContainers reads `docker ps --no-trunc --format '{{.ID}}\t{{.Image}}'`.
func parseAppContainers(out string) []appContainer {
	var cs []appContainer
	for _, line := range strings.Split(out, "\n") {
		id, image, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || id == "" {
			continue
		}
		cs = append(cs, appContainer{ID: id, Image: strings.TrimSpace(image)})
	}
	return cs
}

// onImage is the containers created from the image with manifest digest
// digest (sha256:<hex>): the reference a container was created from names it,
// or one of its image's repo digests does.
// An empty digest matches nothing, so a caller that lost it kills nothing.
func onImage(cs []appContainer, digest string) []appContainer {
	if digest == "" {
		return nil
	}
	var out []appContainer
	for _, c := range cs {
		match := strings.Contains(c.Image, digest)
		for _, rd := range c.RepoDigests {
			if strings.HasSuffix(rd, "@"+digest) {
				match = true
			}
		}
		if match {
			out = append(out, c)
		}
	}
	return out
}

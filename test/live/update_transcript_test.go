package live

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	oldDig = "sha256:" + "1111111111111111111111111111111111111111111111111111111111111111"
	newDig = "sha256:" + "2222222222222222222222222222222222222222222222222222222222222222"
)

func planLine(from, to string) string {
	return "update plan folder=/srv/orbit from=v0.3.10 from-digest=" + from + " to=v0.3.11 to-digest=" + to +
		" backup-dir=/srv/orbit/backups needs=100 free=900 rollback-room=yes resume=no rollback-needs=200 missing-config="
}

const (
	backupLine         = "update backup path=/srv/orbit/backups/orbit-20261221-1.tar"
	rollbackCompleteLn = "update rollback result=complete files=restored containers=previous data=restored backup=/srv/orbit/backups/orbit-20261221-1.tar"
)

func evidenceFrom(status string, lines ...string) updateEvidence {
	return readUpdateEvidence(installerTranscript{Stdout: strings.Join(lines, "\n") + "\n", Status: status})
}

func TestTranscriptLines_DecodesValuesAndSkipsOtherLines(t *testing.T) {
	stdout := "phase=backup component=backup state=running reason=backup-point action=start\r\n" +
		"update backup path=/srv/my%20orbit/backups/orbit-1.tar\r\n" +
		"update backups path=/not/this\n" +
		"update backup\n" +
		"update backup path=/second\n"
	got := transcriptLines(stdout, "update backup")
	want := []map[string]string{{"path": "/srv/my orbit/backups/orbit-1.tar"}, {"path": "/second"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("transcriptLines = %v, want %v", got, want)
	}
}

func TestReadUpdateEvidence_TakesTheLastPlanLine(t *testing.T) {
	// The plan run prints one plan line and the apply run another; the apply run's is what the update acted on.
	ev := evidenceFrom("0", planLine(oldDig, "sha256:ffff"), planLine(oldDig, newDig), backupLine)
	if ev.Plans != 2 || ev.PlanToDigest != newDig || ev.PlanFromDigest != oldDig {
		t.Fatalf("plans=%d from=%q to=%q, want 2, %q, %q", ev.Plans, ev.PlanFromDigest, ev.PlanToDigest, oldDig, newDig)
	}
	if ev.BackupPath != "/srv/orbit/backups/orbit-20261221-1.tar" || ev.Backups != 1 {
		t.Fatalf("backup = %q (%d lines)", ev.BackupPath, ev.Backups)
	}
}

func TestSuccessProblems(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
		want  string // substring of the one problem expected; "" for none
	}{
		{"healthy update", []string{planLine(oldDig, newDig), backupLine}, ""},
		{"no plan", []string{backupLine}, "no `update plan` line"},
		{"plan names another target", []string{planLine(oldDig, oldDig), backupLine}, "to-digest"},
		{"plan names another origin", []string{planLine(newDig, newDig), backupLine}, "from-digest"},
		{"no backup", []string{planLine(oldDig, newDig)}, "no `update backup path=` line"},
		{"two backups", []string{planLine(oldDig, newDig), backupLine, backupLine}, "2 `update backup path=` lines"},
		{"relative backup", []string{planLine(oldDig, newDig), "update backup path=backups/x.tar"}, "absolute path"},
		{"rolled back", []string{planLine(oldDig, newDig), backupLine, rollbackCompleteLn}, "update rollback"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := successProblems(evidenceFrom("0", c.lines...), oldDig, newDig)
			if c.want == "" {
				if len(got) != 0 {
					t.Fatalf("problems = %v, want none", got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0], c.want) {
				t.Fatalf("problems = %v, want one containing %q", got, c.want)
			}
		})
	}
}

func TestRollbackProblems(t *testing.T) {
	good := []string{planLine(oldDig, newDig), backupLine, rollbackCompleteLn}
	if got := rollbackProblems(evidenceFrom("1", good...), oldDig, newDig); len(got) != 0 {
		t.Fatalf("a complete rollback has problems: %v", got)
	}
	cases := []struct {
		name   string
		status string
		lines  []string
		want   string
	}{
		{"no rollback line", "1", []string{planLine(oldDig, newDig), backupLine}, "not rolled back"},
		{"incomplete", "1", []string{planLine(oldDig, newDig), backupLine,
			"update rollback result=incomplete files=kept containers=stopped data=interrupted backup=/srv/orbit/backups/orbit-20261221-1.tar"}, `result="incomplete"`},
		{"files kept", "1", []string{planLine(oldDig, newDig), backupLine,
			strings.Replace(rollbackCompleteLn, "files=restored", "files=kept", 1)}, `files="kept"`},
		{"containers stopped", "1", []string{planLine(oldDig, newDig), backupLine,
			strings.Replace(rollbackCompleteLn, "containers=previous", "containers=stopped", 1)}, `containers="stopped"`},
		{"data unchanged", "1", []string{planLine(oldDig, newDig), backupLine,
			strings.Replace(rollbackCompleteLn, "data=restored", "data=unchanged", 1)}, `data="unchanged"`},
		{"another backup named", "1", []string{planLine(oldDig, newDig), backupLine,
			strings.Replace(rollbackCompleteLn, "orbit-20261221-1", "orbit-20261221-2", 1)}, "names backup"},
		{"exit 0", "0", good, "want 1"},
		{"two rollbacks", "1", append(append([]string{}, good...), rollbackCompleteLn), "2 `update rollback` lines"},
		{"no plan", "1", good[1:], "no `update plan` line"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := rollbackProblems(evidenceFrom(c.status, c.lines...), oldDig, newDig)
			if len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), c.want) {
				t.Fatalf("problems = %v, want one containing %q", got, c.want)
			}
		})
	}
}

func TestReadTranscript_RequiresTheCopyAndTheStatus(t *testing.T) {
	out := filepath.Join(t.TempDir(), "transcript")
	if _, err := readTranscript(out); err == nil {
		t.Fatal("a transcript that was never written read as empty")
	}
	if err := os.WriteFile(out, []byte("update backup path=/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readTranscript(out); err == nil || !strings.Contains(err.Error(), "exit status") {
		t.Fatalf("a transcript with no status = %v, want the missing status named", err)
	}
	if err := os.WriteFile(out+".status", []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, err := readTranscript(out)
	if err != nil || tr.Status != "1" || !strings.Contains(tr.Stdout, "update backup") || tr.Stderr != "" {
		t.Fatalf("readTranscript = %+v, %v", tr, err)
	}
}

// The wrapper is run for real here, over a stand-in for install.sh: what the
// launcher reads must be exactly what the installer wrote, in both streams,
// with the exit status and the arguments and stdin passed through, and a copy
// kept beside.
func TestTranscriptWrapper_PassesThroughAndKeepsACopy(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	if _, err := exec.LookPath("mkfifo"); err != nil {
		t.Skip("mkfifo not available")
	}
	dir := t.TempDir()
	// A path with a space and a quote in it, as the quoting must survive.
	real := filepath.Join(dir, "it's real install.sh")
	fake := "#!/usr/bin/env bash\n" +
		"echo \"args: $*\"\n" +
		"read -r answer\n" +
		"echo \"stdin: $answer\"\n" +
		"echo '" + backupLine + "'\n" +
		"echo 'a stderr line' >&2\n" +
		"exit 3\n"
	if err := os.WriteFile(real, []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "transcript out")
	wrapper := filepath.Join(dir, "wrapper.sh")
	if err := os.WriteFile(wrapper, []byte(transcriptWrapperScript(real, out)), 0o700); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("bash", wrapper, "--plain", "--update")
	cmd.Stdin = strings.NewReader("yes\n")
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 3 {
		t.Fatalf("the wrapper exited with %v, want the installer's 3", err)
	}
	wantOut := "args: --plain --update\nstdin: yes\n" + backupLine + "\n"
	if stdout.String() != wantOut || stderr.String() != "a stderr line\n" {
		t.Fatalf("passed through stdout %q, stderr %q; want %q and the stderr line", stdout.String(), stderr.String(), wantOut)
	}
	tr, err := readTranscript(out)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Stdout != wantOut || tr.Stderr != "a stderr line\n" || tr.Status != "3" {
		t.Fatalf("transcript = %+v, want stdout %q, the stderr line and status 3", tr, wantOut)
	}
	if ev := readUpdateEvidence(tr); ev.BackupPath != "/srv/orbit/backups/orbit-20261221-1.tar" {
		t.Fatalf("the transcript's backup path = %q", ev.BackupPath)
	}
}

// A TERM sent to the wrapper reaches the installer, which finishes its own
// way; the wrapper waits and exits with its status.
func TestTranscriptWrapper_ForwardsStopsAndWaits(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	if _, err := exec.LookPath("mkfifo"); err != nil {
		t.Skip("mkfifo not available")
	}
	dir := t.TempDir()
	real := filepath.Join(dir, "install.sh")
	fake := "#!/usr/bin/env bash\n" +
		"trap 'sleep 0.5; echo rolled-back; exit 7' TERM\n" +
		"echo started\n" +
		"while true; do sleep 0.1; done\n"
	if err := os.WriteFile(real, []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	wrapper := filepath.Join(dir, "wrapper.sh")
	if err := os.WriteFile(wrapper, []byte(transcriptWrapperScript(real, out)), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", wrapper)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ { // the installer is up once it has printed
		if b, _ := os.ReadFile(out); strings.Contains(string(b), "started") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 7 {
		t.Fatalf("the wrapper exited with %v, want the installer's 7 after its own wind-down", err)
	}
	tr, err := readTranscript(out)
	if err != nil || !strings.Contains(tr.Stdout, "rolled-back") || tr.Status != "7" {
		t.Fatalf("transcript %+v, %v: want the wind-down line and status 7", tr, err)
	}
}

// A second run appends: the plan run and the apply run share one transcript,
// and the status is the last run's.
func TestTranscriptWrapper_AppendsEachRun(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	dir := t.TempDir()
	real := filepath.Join(dir, "install.sh")
	if err := os.WriteFile(real, []byte("#!/usr/bin/env bash\necho \"run $1\"\n[ \"$1\" = apply ] && exit 1\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "t")
	wrapper := filepath.Join(dir, "w.sh")
	if err := os.WriteFile(wrapper, []byte(transcriptWrapperScript(real, out)), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = exec.Command("bash", wrapper, "plan").Run()
	_ = exec.Command("bash", wrapper, "apply").Run()
	tr, err := readTranscript(out)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Stdout != "run plan\nrun apply\n" || tr.Status != "1" {
		t.Fatalf("transcript = %+v, want both runs and the last status 1", tr)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{"plain": "'plain'", "a b": "'a b'", "it's": `'it'\''s'`, "": "''"} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestRealInstallerSource(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if _, _, err := realInstallerSource(env(nil)); err == nil {
		t.Error("no source set must be an error")
	}
	path, url, err := realInstallerSource(env(map[string]string{"ORBIT_LAUNCHER_INSTALL_SCRIPT_URL": " http://127.0.0.1:8765/install.sh "}))
	if err != nil || path != "" || url != "http://127.0.0.1:8765/install.sh" {
		t.Errorf("URL only = %q, %q, %v", path, url, err)
	}
	path, url, err = realInstallerSource(env(map[string]string{
		"ORBIT_LAUNCHER_INSTALL_SCRIPT_PATH": "/x/install.sh", "ORBIT_LAUNCHER_INSTALL_SCRIPT_URL": "http://example.invalid/i.sh"}))
	if err != nil || path != "/x/install.sh" || url != "" {
		t.Errorf("both set = %q, %q, %v; the path must win, as it does for the launcher", path, url, err)
	}
}

func TestBackupFileProblem(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "orbit.tar")
	if err := os.WriteFile(good, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.tar")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		good:                       "",
		empty:                      "is empty",
		filepath.Join(dir, "gone"): "is not there",
		dir:                        "not a regular file",
	} {
		got := backupFileProblem(path)
		if want == "" && got != "" || want != "" && !strings.Contains(got, want) {
			t.Errorf("backupFileProblem(%s) = %q, want %q", path, got, want)
		}
	}
}

func TestLeftoverUpdateState(t *testing.T) {
	dir := t.TempDir()
	if got, err := leftoverUpdateState(dir); err != nil || len(got) != 0 {
		t.Fatalf("an empty folder has leftovers %v or an error %v", got, err)
	}
	stamp := filepath.Join(dir, "orbit-install-backups", "20261221-100000")
	if err := os.MkdirAll(filepath.Join(stamp, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	// The kept pieces of an update are not leftovers: files/ is removed with the record, but update-added and the engine copy are not what is asked about.
	if err := os.WriteFile(filepath.Join(stamp, "update-record.stopped"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := leftoverUpdateState(dir); err != nil || len(got) != 0 {
		t.Fatalf("update-record.stopped is not the record: %v", got)
	}
	record := filepath.Join(stamp, "update-record")
	guard := filepath.Join(dir, ".orbit-install-staging.rollback")
	if err := os.WriteFile(record, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(guard, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := leftoverUpdateState(dir); err != nil || !reflect.DeepEqual(got, []string{guard, record}) {
		t.Fatalf("leftovers = %v, want the guard and the record", got)
	}
}

func TestLeftoverUpdateState_UnreadableFolderIsAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "orbit-install-backups")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
	if got, err := leftoverUpdateState(dir); err == nil {
		t.Fatalf("an unreadable backups folder passed as %v with no error", got)
	}
}

func TestReadTranscriptWithin(t *testing.T) {
	out := filepath.Join(t.TempDir(), "t")
	if err := os.WriteFile(out, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readTranscriptWithin(out, 300*time.Millisecond); err == nil {
		t.Fatal("a transcript with no status was read")
	}
	go func() {
		time.Sleep(400 * time.Millisecond)
		_ = os.WriteFile(out+".status", []byte("1\n"), 0o600)
	}()
	tr, err := readTranscriptWithin(out, 5*time.Second)
	if err != nil || tr.Status != "1" {
		t.Fatalf("a status written late was not waited for: %+v, %v", tr, err)
	}
}

// An empty status file is "not recorded yet" (the writer creates it, then
// writes into it), as a missing one is (#391).
func TestReadTranscriptWithin_EmptyStatusIsNotRecordedYet(t *testing.T) {
	out := filepath.Join(t.TempDir(), "t")
	if err := os.WriteFile(out, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"", " \n\t\n"} {
		if err := os.WriteFile(out+".status", []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readTranscript(out); err == nil || !strings.Contains(err.Error(), "exit status") {
			t.Errorf("status %q read as %v, want the missing status named", body, err)
		}
	}
	if err := os.WriteFile(out+".status", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(400 * time.Millisecond)
		tmp := out + ".tmp"
		_ = os.WriteFile(tmp, []byte("1\n"), 0o600)
		_ = os.Rename(tmp, out+".status")
	}()
	tr, err := readTranscriptWithin(out, 5*time.Second)
	if err != nil || tr.Status != "1" {
		t.Fatalf("an empty status was not waited on: %+v, %v", tr, err)
	}
}

func TestOnImage_MatchesRepoDigestsAndNeverTheOtherImage(t *testing.T) {
	const newD, oldD = "sha256:" + "aa", "sha256:" + "bb"
	cs := []appContainer{
		{ID: "1", Image: "ghcr.io/x/orbit@" + newD},
		{ID: "2", Image: "ghcr.io/x/orbit:v1", RepoDigests: []string{"ghcr.io/x/orbit@" + newD}},
		{ID: "3", Image: "sha256:feed", RepoDigests: []string{"ghcr.io/x/orbit@" + oldD}},
		{ID: "4", Image: "ghcr.io/x/orbit:v0"},
	}
	var ids []string
	for _, c := range onImage(cs, newD) {
		ids = append(ids, c.ID)
	}
	if !reflect.DeepEqual(ids, []string{"1", "2"}) {
		t.Errorf("new image matched %v, want 1 and 2", ids)
	}
	if got := onImage(cs, oldD); len(got) != 1 || got[0].ID != "3" {
		t.Errorf("old image matched %v, want 3 only", got)
	}
}

func TestSnapshotFilesAndLostOrChanged(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".env-orbit", "ORBIT_IMAGE=x\n")
	write("scripts/a.sh", "a")
	write("scripts/sub/b.sh", "b")
	write("data/ignored", "not asked for")
	before, err := snapshotFiles(root, ".env-orbit", "docker-compose.yml", "scripts")
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 3 || before["scripts/sub/b.sh"] == "" || before[".env-orbit"] == "" {
		t.Fatalf("snapshot = %v, want .env-orbit and the two scripts, and nothing for the missing compose file", before)
	}
	// Unchanged, and an added file: nothing to report.
	write("scripts/backup.sh", "added by the update's backup step")
	after, _ := snapshotFiles(root, ".env-orbit", "docker-compose.yml", "scripts")
	if got := lostOrChanged(before, after); len(got) != 0 {
		t.Fatalf("an added file was reported: %v", got)
	}
	// Changed and lost.
	write(".env-orbit", "ORBIT_IMAGE=y\n")
	if err := os.Remove(filepath.Join(root, "scripts/a.sh")); err != nil {
		t.Fatal(err)
	}
	after, _ = snapshotFiles(root, ".env-orbit", "docker-compose.yml", "scripts")
	got := lostOrChanged(before, after)
	if len(got) != 2 || !strings.Contains(got[0], ".env-orbit differs") || !strings.Contains(got[1], "scripts/a.sh is gone") {
		t.Fatalf("lostOrChanged = %v", got)
	}
}

func TestParseAppContainersAndOnImage(t *testing.T) {
	out := "aaa\tregistry.example/orbit@" + oldDig + "\n" +
		"bbb\tregistry.example/orbit@" + newDig + "\n" +
		"\n" +
		"no tab here\n" +
		"ccc\tsha256:abcdef\n"
	cs := parseAppContainers(out)
	if len(cs) != 3 {
		t.Fatalf("parsed %v, want 3 containers", cs)
	}
	if got := onImage(cs, newDig); len(got) != 1 || got[0].ID != "bbb" {
		t.Fatalf("onImage(new) = %v, want only bbb", got)
	}
	if got := onImage(cs, oldDig); len(got) != 1 || got[0].ID != "aaa" {
		t.Fatalf("onImage(old) = %v, want only aaa", got)
	}
	if got := onImage(cs, ""); got != nil {
		t.Fatalf("an empty digest matched %v: a lost digest must kill nothing", got)
	}
}

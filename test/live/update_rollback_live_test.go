//go:build live

package live

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tomlawesome/orbit-launcher/test/internal/vtscreen"
)

// The update leg's steps for the one-step update (#375, #376, #377): the
// confirmation, the installer's own lines, and the forced-unhealthy update
// that must roll back. update_transcript.go holds the pure parts.

// confirmUpdate waits for the Update confirmation and says Yes, the row the
// caret starts on. It matches the question and the Yes row only. A stopped
// screen here means the update ended before it was ever asked to start, which
// fails with the screen shown, never with a guess at why.
func confirmUpdate(t *testing.T, session *liveSession) {
	t.Helper()
	screen := session.expectWithin("expected the update confirmation "+fmt.Sprintf("%q", updateConfirmQuestion),
		vtscreen.ContainsAny(append([]string{updateConfirmQuestion}, screenStopped...)...))
	if !strings.Contains(screen, updateConfirmQuestion) {
		t.Fatalf("the update stopped before it asked to start. Screen:\n%s", screen)
	}
	if !strings.Contains(screen, updateConfirmYes) {
		t.Fatalf("the update confirmation has no %q row. Screen:\n%s", updateConfirmYes, screen)
	}
	session.send("\r") // Yes, selected by default
}

// installerWrapper writes the transcript wrapper around the released
// install.sh the job handed the launcher, and returns the script to give the
// launcher in ORBIT_LAUNCHER_INSTALL_SCRIPT_PATH and the file the wrapper
// copies the installer's output to. The installer is the very file the job
// verified: the path it was given, or its bytes fetched from the loopback
// URL the job serves it on, never edited.
func installerWrapper(t *testing.T) (script, transcript string) {
	t.Helper()
	path, url, err := realInstallerSource(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if url != "" {
		client := &http.Client{Timeout: 30 * time.Second}
		resp, err := client.Get(url)
		if err != nil {
			t.Fatalf("fetch the released install.sh from %s: %v", url, err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("fetch the released install.sh from %s: status %d, error %v", url, resp.StatusCode, err)
		}
		path = filepath.Join(dir, "install.sh")
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatalf("keep the released install.sh: %v", err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || !strings.HasPrefix(string(data), "#!") {
		t.Fatalf("%s is not a script the wrapper can run (read error: %v)", path, err)
	}
	// Beside the raw log when there is one, so CI's artifact keeps it (its
	// glob is live-raw.log.*).
	transcript = filepath.Join(dir, "installer-transcript")
	if raw := os.Getenv("ORBIT_LAUNCHER_LIVE_RAW_LOG"); raw != "" {
		transcript = raw + ".installer-transcript." + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	}
	script = filepath.Join(dir, "install-wrapper.sh")
	if err := os.WriteFile(script, []byte(transcriptWrapperScript(path, transcript)), 0o700); err != nil {
		t.Fatalf("write the transcript wrapper: %v", err)
	}
	return script, transcript
}

// installerEvidence reads what the wrapper kept and logs it where CI keeps it.
func installerEvidence(t *testing.T, transcript string) updateEvidence {
	t.Helper()
	tr, err := readTranscriptWithin(transcript, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ev := readUpdateEvidence(tr)
	t.Logf("installer transcript %s: %d plan line(s), backup %q, rollback line %v, exit status %s",
		transcript, ev.Plans, ev.BackupPath, ev.Rollback != nil, ev.Status)
	return ev
}

// composeAppContainers lists the running orbit-app containers of project.
func composeAppContainers(ctx context.Context, project string) ([]appContainer, error) {
	out, err := exec.CommandContext(ctx, "docker", "ps", "--no-trunc",
		"--filter", "label=com.docker.compose.project="+project,
		"--filter", "label=com.docker.compose.service=orbit-app",
		"--format", "{{.ID}}\t{{.Image}}").Output()
	if err != nil {
		return nil, fmt.Errorf("docker ps: %w", err)
	}
	cs := parseAppContainers(string(out))
	for i := range cs {
		// The image's repo digests name the release however docker ps spells
		// the image. A failed inspect leaves them empty; the docker ps text
		// still matches on its own.
		id, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{.Image}}", cs[i].ID).Output()
		if err != nil || strings.TrimSpace(string(id)) == "" {
			continue
		}
		rds, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", `{{join .RepoDigests "\n"}}`, strings.TrimSpace(string(id))).Output()
		if err == nil {
			cs[i].RepoDigests = strings.Fields(string(rds))
		}
	}
	return cs, nil
}

// assertRunningImage checks which release's app is running in project: the
// image with digest want, and none from the image with digest not.
func assertRunningImage(t *testing.T, project, want, not string) bool {
	t.Helper()
	cs, err := composeAppContainers(context.Background(), project)
	if err != nil {
		t.Errorf("list the running app containers: %v", err)
		return false
	}
	ok := true
	if len(onImage(cs, want)) == 0 {
		ok = false
		t.Errorf("no running orbit-app container is on image %s (running: %v)", want, cs)
	}
	if got := onImage(cs, not); len(got) != 0 {
		ok = false
		t.Errorf("an orbit-app container is still running image %s: %v", not, got)
	}
	return ok
}

// assertNoLeftovers checks the update left no record or guard behind.
func assertNoLeftovers(t *testing.T, dir string) {
	t.Helper()
	left, err := leftoverUpdateState(dir)
	if err != nil {
		t.Errorf("%v", err)
	}
	for _, left := range left {
		t.Errorf("the update left %s behind; only a rollback that could not finish does", left)
	}
}

// appKiller is the fault the rollback leg injects: it kills the orbit-app
// container of the NEW image, each time one is running, from the moment the
// update starts it until the leg stops it.
//
// Why this is an honest way to make the new version unhealthy, and what it
// leaves alone:
//   - It is the operator's fault, not the product's: a container that dies.
//     The installer's own health gate then sees "Orbit stopped before it was
//     ready" (application-startup) and rolls back, which is the path under
//     test. Nothing the installer or launcher checks is touched: not the
//     signed manifest, the cosign verification, the pulled image (the
//     digest the installer pulls and starts is the released one), the gate,
//     its timeouts or the launcher.
//   - It cannot touch the old version. It matches containers by the image
//     digest the container was created from and only the new release's, so
//     the previous image the rollback starts is never killed and passes the
//     same gate that the new one failed. ORBIT_INSTALLER_READINESS_TIMEOUT_SECONDS
//     is not set: it bounds the new version's wait and the rollback's alike.
//   - Orbit's own acceptance (scripts/ci/upgrade-cell-rollback.sh) builds a
//     fixture image that exits on start and publishes it through a test
//     registry and manifest. That replaces the signed image and its
//     verification, which this leg must not do.
//
// It is scoped to the leg's own Compose project, so it cannot reach another
// Orbit on the daemon.
type appKiller struct {
	cancel context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	killed []string
	seen   string // the last orbit-app containers listed that were not the new image's
}

func killNewApp(t *testing.T, project, newDigest string) *appKiller {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	k := &appKiller{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(k.done)
		for ctx.Err() == nil {
			if cs, err := composeAppContainers(ctx, project); err == nil {
				for _, c := range onImage(cs, newDigest) {
					if err := exec.CommandContext(ctx, "docker", "kill", c.ID).Run(); err == nil {
						k.mu.Lock()
						k.killed = append(k.killed, fmt.Sprintf("%s (%s) at %s", c.ID[:min(12, len(c.ID))], c.Image, time.Now().UTC().Format(time.RFC3339)))
						k.mu.Unlock()
					}
				}
			}
			select {
			case <-ctx.Done():
			case <-time.After(250 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() { k.finish() })
	return k
}

// lastSeen is what the injector last saw running, when none of it matched the
// new image (for the failure message of a kill that never happened).
func (k *appKiller) lastSeen() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.seen
}

// finish stops the fault and returns each kill it made.
func (k *appKiller) finish() []string {
	k.cancel()
	<-k.done
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.killed...)
}

// backupVerifies runs the deployment's own `scripts/backup.sh --verify` on
// the backup the update took, as the installer does and as Orbit's own
// rollback cell does. A deployment with no such script is logged, not failed:
// the installer then verified it with the copy from the image.
func backupVerifies(t *testing.T, dir, project, backup string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, "scripts", "backup.sh")); err != nil {
		t.Logf("no scripts/backup.sh in the deployment after the rollback; the installer verified %s with its own copy", backup)
		return
	}
	cmd := exec.Command("bash", "scripts/backup.sh", "--verify", backup)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "COMPOSE_PROJECT_NAME="+project)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("scripts/backup.sh --verify %s: %v: %s", backup, err, strings.TrimSpace(string(out)))
	}
}

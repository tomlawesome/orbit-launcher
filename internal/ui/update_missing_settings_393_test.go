package ui

// #393: an update of a deployment that lacks a required setting must ask
// for it in the launcher. Orbit hands its configuration files over only on
// a configuration-failure exit, and a plan run with machine prompts lists
// the missing settings and exits 0 with nothing handed over. So after such
// a plan the launcher runs the plan once more, without
// ORBIT_CONFIGURE_PROMPTS, to get the files, and collects from those.
//
// Unlike the #375 tests these do not stub prepareConfig: the stub is what
// hid the empty directory. The stand-in install.sh below behaves as Orbit
// does and the real defaultPrepareConfig opens what it handed over.
//
// The stand-in is steered by environment variables the tests set:
//   - ORBIT_TEST_FIRST (machine-prompts plan run): missing (default: names
//     the setting, hands over nothing), clean (names none), handover
//     (names it and hands the files over).
//   - ORBIT_TEST_SECOND (plan run without machine prompts): refuse
//     (default: files and configuration-failure), nofiles (the refusal,
//     no files), ok0 (exit 0), otherfail (fails for another reason).
//   - ORBIT_TEST_GATE: when set, the second run waits for that file to
//     exist before it ends, so a test can look at the screen meanwhile.
//
// Per run it logs "<args>|<channel>|<moved>|<profile>|<scanner>" to
// "$probe.runs" and "<prompts>|<count of the variable>|<tree>|<files in
// the tree at start>|<pid>" to "$probe.meta".

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
)

const standIn393 = `
P="$ORBIT_TEST_PROBE_OUT"
tree=${` + deploy.ConfigTreeEnv + `-}
n=-1; [ -d "$tree" ] && n=$(ls -A "$tree" | wc -l)
pv=$(env | grep -c '^ORBIT_CONFIGURE_PROMPTS=')
echo "$*|${ORBIT_CHANNEL-<unset>}|${ORBIT_INSTALL_FOLDER_MOVED-<unset>}|${ORBIT_INSTALL_PROFILE-<unset>}|${ORBIT_INSTALL_SCANNER-<unset>}" >> "$P.runs"
echo "${ORBIT_CONFIGURE_PROMPTS-<unset>}|$pv|$tree|$n|$$" >> "$P.meta"

write_tree() {
  mkdir -p "$tree/scripts"; chmod 700 "$tree/scripts"
  cat > "$tree/scripts/configure.sh" <<'EOS'
#!/usr/bin/env bash
case "$1" in
--check) printf 'missing OIDC_CLIENT_SECRET\n'; exit 1 ;;
--set-oidc-secret)
  echo "prompt field=OIDC_CLIENT_SECRET kind=secret required=true attempt=1"
  read -r a || { echo "prompt-abort field=OIDC_CLIENT_SECRET"; exit 1; }
  echo "prompt-accept field=OIDC_CLIENT_SECRET"; exit 0 ;;
esac
exit 2
EOS
  chmod 700 "$tree/scripts/configure.sh"
  echo "# installer ui" > "$tree/scripts/installer-ui.sh"; chmod 600 "$tree/scripts/installer-ui.sh"
  echo "APP_URL=" > "$tree/.env-orbit.example"; chmod 600 "$tree/.env-orbit.example"
  echo "example.invalid/orbit@sha256:0000" > "$tree/.orbit-image"; chmod 600 "$tree/.orbit-image"
}
gate() {
  [ -n "${ORBIT_TEST_GATE-}" ] || return 0
  while [ ! -e "$ORBIT_TEST_GATE" ]; do sleep 0.05; done
}
refusal='phase=configuration component=configuration state=failed reason=configuration-failure action=retry elapsed=1s'

case " $* " in
*" --plan "*) ;;
*)
  echo "prompt field=OIDC_CLIENT_SECRET kind=secret required=true attempt=1"
  read -r a
  echo "$a" >> "$P.answer"
  echo "prompt-accept field=OIDC_CLIENT_SECRET"
  sleep 20
  exit 0 ;;
esac

if [ "${ORBIT_CONFIGURE_PROMPTS-}" = machine ]; then
  case "${ORBIT_TEST_FIRST-missing}" in
  clean) echo "$ORBIT_TEST_PLAN" ;;
  handover) write_tree; echo "$ORBIT_TEST_PLAN missing-config=OIDC_CLIENT_SECRET" ;;
  *) echo "$ORBIT_TEST_PLAN missing-config=OIDC_CLIENT_SECRET" ;;
  esac
  exit 0
fi

case "${ORBIT_TEST_SECOND-refuse}" in
nofiles) gate; echo "$refusal"; exit 1 ;;
ok0) gate; echo "$ORBIT_TEST_PLAN missing-config=OIDC_CLIENT_SECRET"; exit 0 ;;
otherfail) gate; echo 'phase=host component=host state=failed reason=host-tools action=retry elapsed=1s'; exit 1 ;;
*) write_tree; gate; echo "$refusal"; exit 1 ;;
esac
`

const secretWords393 = "OIDC client secret"

type h393 struct {
	m     UpdateModel
	cmd   tea.Cmd
	s     *sink
	probe string
	gate  string
	eng   string // where the launcher stages its temporary files
	dir   string
}

// start393 sets up an update of a deployment on the stand-in installer,
// with the second run's gate in place when gated. The model has its
// window size; the caller drives it with h.cmd.
func start393(t *testing.T, first, second string, gated bool) *h393 {
	t.Helper()
	h := &h393{probe: probe375(t), s: newSink()}
	installScriptAt(t, standIn393)
	h.dir = installedDir375(t)
	h.eng = filepath.Join(t.TempDir(), "staging")
	if err := os.Mkdir(h.eng, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", h.eng)
	t.Setenv("ORBIT_TEST_PLAN", planBase375)
	t.Setenv("ORBIT_TEST_FIRST", first)
	t.Setenv("ORBIT_TEST_SECOND", second)
	t.Setenv(deploy.RequireInConsoleConfigEnv, "1")
	t.Setenv("ORBIT_CHANNEL", "beta")
	// Inherited from the launcher's own environment; the second run must
	// still not see it.
	t.Setenv(deploy.ConfigurePromptsEnv, "inherited")
	if gated {
		h.gate = filepath.Join(t.TempDir(), "gate")
		t.Setenv("ORBIT_TEST_GATE", h.gate)
	}
	d := &deploy.Deployment{TargetDir: h.dir, AppURL: "https://mail.example.com", Image: recordedImage}
	m := NewUpdateModel(d, h.dir, "v9.9.9")
	m.recreate = true
	m.seams = engineRunSeams{detect: fakeDetect("https://mail.example.com")}
	m.send = h.s.Send
	m, _ = updateAs(t, m, tea.WindowSizeMsg{Width: 80, Height: 26})
	h.m, h.cmd = m, m.Init()
	t.Cleanup(func() {
		if h.m.run.stream != nil {
			h.m.run.stream.Kill()
		}
	})
	return h
}

func (h *h393) runs() []string { return linesOf393(h.probe + ".runs") }
func (h *h393) meta() []string { return linesOf393(h.probe + ".meta") }

func linesOf393(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

func showing393(words string) func(tea.Model) bool {
	return func(m tea.Model) bool { return strings.Contains(screen(m), words) }
}

// answerSecret393 types the secret at the guided prompt and drives on to
// the end of the plan.
func (h *h393) answerSecret393(t *testing.T, secret string) {
	t.Helper()
	m, cmd := updateAs(t, h.m, tea.KeyPressMsg{Text: secret})
	m, cmd2 := updateAs(t, m, key(tea.KeyEnter))
	h.m = driveUntil(t, m, tea.Batch(cmd, cmd2), planDone375, h.s)
}

// toSecretPrompt drives until the guided secret prompt is on screen.
func (h *h393) toSecretPrompt(t *testing.T) {
	t.Helper()
	h.m = driveUntil(t, h.m, h.cmd, func(m tea.Model) bool { return showing393(secretWords393)(m) || planDone375(m) }, h.s)
	h.cmd = nil
	if !strings.Contains(screen(h.m), secretWords393) {
		t.Fatalf("the guided secret prompt was never reached (state %v, run %v); the screen:\n%s", h.m.state, h.m.run.state, screen(h.m))
	}
}

// noStagedFiles393 waits briefly for the launcher's temporary files to be
// gone, then fails if any are left.
func noStagedFiles393(t *testing.T, eng string) {
	t.Helper()
	var left []os.DirEntry
	for i := 0; i < 60; i++ {
		left, _ = os.ReadDir(eng)
		if len(left) == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	t.Errorf("temporary files left behind: %v", names)
}

func metaField393(line string, i int) string { return strings.Split(line, "|")[i] }

// The journey: the second run, the guided secret prompt, the first plan on
// the confirmation, the folder untouched until Yes, then the apply run.
func TestMissing393_AskedForTheSecretThenConfirmsTheFirstPlan(t *testing.T) {
	h := start393(t, "missing", "refuse", false)
	before := folderSnapshot375(t, h.dir)
	h.toSecretPrompt(t)
	assertSame375(t, before, folderSnapshot375(t, h.dir))
	h.answerSecret393(t, "s3cret-value")
	if h.m.state != updateStatePlanned {
		t.Fatalf("not on the confirmation (state %v, run %v):\n%s", h.m.state, h.m.run.state, screen(h.m))
	}
	s := screen(h.m)
	if !strings.Contains(s, "v0.3.9") || !strings.Contains(s, "v0.3.11") {
		t.Errorf("the confirmation does not show the first plan's releases:\n%s", s)
	}
	assertSame375(t, before, folderSnapshot375(t, h.dir))
	if got := len(h.runs()); got != 2 {
		t.Fatalf("installer ran %d times before Yes, want 2: %q", got, h.runs())
	}

	m, cmd := updateAs(t, h.m, key(tea.KeyEnter)) // Yes
	h.m = driveUntil(t, m, cmd, func(tea.Model) bool { return len(linesOf393(h.probe+".answer")) > 0 }, h.s)
	meta := h.meta()
	if len(meta) != 3 {
		t.Fatalf("installer ran %d times in all, want plan, plan, apply: %q", len(meta), meta)
	}
	if got := metaField393(meta[2], 0); got != "machine" {
		t.Errorf("the apply run saw ORBIT_CONFIGURE_PROMPTS=%q, want machine", got)
	}
	if got := linesOf393(h.probe + ".answer"); len(got) != 1 || got[0] != "s3cret-value" {
		t.Errorf("the apply run was answered %q, want the held secret", got)
	}
}

// The second run is the first in every way but the prompts and the tree.
func TestMissing393_SecondRunIsTheSameButForMachinePromptsAndItsOwnTree(t *testing.T) {
	h := start393(t, "missing", "refuse", false)
	h.toSecretPrompt(t)
	runs, meta := h.runs(), h.meta()
	if len(runs) != 2 || len(meta) != 2 {
		t.Fatalf("installer ran %d times by the secret prompt, want 2: %q", len(runs), runs)
	}
	if runs[0] != runs[1] {
		t.Errorf("the second run differs from the first:\n first  %q\n second %q", runs[0], runs[1])
	}
	for _, want := range []string{"--plan", "|beta|recreate|"} {
		if !strings.Contains(runs[1], want) {
			t.Errorf("second run %q lacks %q", runs[1], want)
		}
	}
	if got := metaField393(meta[0], 0); got != "machine" {
		t.Errorf("first run saw ORBIT_CONFIGURE_PROMPTS=%q, want machine", got)
	}
	if got := metaField393(meta[1], 1); got != "0" {
		t.Errorf("ORBIT_CONFIGURE_PROMPTS is in the second run's environment (%s entries), even empty; want it absent", got)
	}
	tree1, tree2 := metaField393(meta[0], 2), metaField393(meta[1], 2)
	if tree2 == "" || tree1 == tree2 {
		t.Errorf("configuration directories: first %q, second %q; want two different ones", tree1, tree2)
	}
	if got := metaField393(meta[1], 3); got != "0" {
		t.Errorf("the second run's configuration directory held %s entries at its start, want it empty", got)
	}
}

// Nothing stopped or guided shows while the second run is going.
func TestMissing393_NoStoppedOrGuidedScreenWhileTheSecondRunIsGoing(t *testing.T) {
	h := start393(t, "missing", "refuse", true)
	never := []string{"stopped", "in-console configuration required", "How will people sign in?", secretWords393}
	h.m = driveLoop(t, h.m, h.cmd, never, nil, 800*time.Millisecond, h.s)
	h.cmd = nil
	if got := len(h.runs()); got != 2 {
		t.Fatalf("installer ran %d times, want the second run under way: %q\n%s", got, h.runs(), screen(h.m))
	}
	if h.m.state != updateStatePlanning || h.m.run.state != runStreaming {
		t.Errorf("state %v, run %v, want the progress screen (planning, streaming):\n%s", h.m.state, h.m.run.state, screen(h.m))
	}
	// Once it ends the guided configuration comes.
	if err := os.WriteFile(h.gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.m = driveUntil(t, h.m, nil, showing393(secretWords393), h.s)
}

func TestMissing393_HowManyTimesTheInstallerRunsBeforeYes(t *testing.T) {
	t.Run("two when a setting is missing", func(t *testing.T) {
		h := start393(t, "missing", "refuse", false)
		h.toSecretPrompt(t)
		h.answerSecret393(t, "x")
		if got := len(h.runs()); got != 2 {
			t.Errorf("installer ran %d times, want 2: %q", got, h.runs())
		}
	})
	t.Run("one when nothing is missing", func(t *testing.T) {
		h := start393(t, "clean", "refuse", false)
		h.m = driveUntil(t, h.m, h.cmd, planDone375, h.s)
		if h.m.state != updateStatePlanned {
			t.Fatalf("not on the confirmation:\n%s", screen(h.m))
		}
		if got := len(h.runs()); got != 1 {
			t.Errorf("installer ran %d times, want 1: %q", got, h.runs())
		}
	})
	t.Run("one when the first run handed the files over", func(t *testing.T) {
		h := start393(t, "handover", "refuse", false)
		h.toSecretPrompt(t)
		h.answerSecret393(t, "x")
		if h.m.state != updateStatePlanned {
			t.Fatalf("not on the confirmation:\n%s", screen(h.m))
		}
		if got := len(h.runs()); got != 1 {
			t.Errorf("installer ran %d times, want 1: %q", got, h.runs())
		}
	})
}

// A second run that does not hand the files over is today's fallback,
// and is tried once.
func TestMissing393_ASecondRunThatHandsOverNothingFallsBackAsToday(t *testing.T) {
	for _, second := range []string{"ok0", "otherfail", "nofiles"} {
		t.Run(second, func(t *testing.T) {
			h := start393(t, "missing", second, false)
			h.m = driveUntil(t, h.m, h.cmd, runEnded, h.s)
			if got := len(h.runs()); got != 2 {
				t.Errorf("installer ran %d times, want 2 and no third: %q", got, h.runs())
			}
			if h.m.run.state != runFailed || !strings.Contains(screen(h.m), "in-console configuration required") {
				t.Errorf("want the stopped screen \"in-console configuration required\" (run state %v):\n%s", h.m.run.state, screen(h.m))
			}
			h.m = driveQuiet(t, h.m, nil, 400*time.Millisecond, h.s)
			if got := len(h.runs()); got != 2 {
				t.Errorf("installer ran %d times after the fallback, want 2: %q", got, h.runs())
			}
			noStagedFiles393(t, h.eng)
		})
	}
}

// Ctrl-C during the second run stops it and clears both runs' files.
func TestMissing393_QuittingDuringTheSecondRunStopsItAndRemovesBothRunsFiles(t *testing.T) {
	h := start393(t, "missing", "refuse", true)
	h.m = driveLoop(t, h.m, h.cmd, nil, nil, 800*time.Millisecond, h.s)
	h.cmd = nil
	meta := h.meta()
	if len(meta) != 2 {
		t.Fatalf("installer ran %d times, want the second run under way: %q\n%s", len(meta), meta, screen(h.m))
	}
	pid, err := strconv.Atoi(metaField393(meta[1], 4))
	if err != nil {
		t.Fatal(err)
	}
	m, cmd := updateAs(t, h.m, ctrlC())
	h.m = driveQuiet(t, m, cmd, 1500*time.Millisecond, h.s)
	FinishDeferredCleanup()
	dead := false
	for i := 0; i < 60 && !dead; i++ {
		dead = syscall.Kill(pid, 0) != nil
		if !dead {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !dead {
		t.Error("the second run's process is still alive after quitting")
	}
	noStagedFiles393(t, h.eng)
}

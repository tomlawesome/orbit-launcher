package ui

// #394: an update's runs that cannot start, end without a result, or
// report late, on the engine run directly.

import (
	"errors"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
	"github.com/tomlawesome/orbit-launcher/internal/engine"
)

// With no bash to run install.sh, the update says so on the stopped
// screen, and the script it had staged is removed again.
func TestStart394_AnInstallerThatCannotBeStartedIsTheStoppedScreenWithNoFilesLeft(t *testing.T) {
	for _, plan := range []bool{false, true} {
		name := "apply run"
		if plan {
			name = "plan run"
		}
		t.Run(name, func(t *testing.T) {
			installScriptAt(t, "exit 0\n")
			staging := t.TempDir()
			t.Setenv("TMPDIR", staging)
			t.Setenv("PATH", t.TempDir()) // no bash here
			r := newEngineRun(deploy.ActionUpdate, t.TempDir(), "Update", "v9.9.9")
			if plan {
				r = r.withPlan()
			}
			r, cmd := r.start(80, 26)
			ready, ok := cmd().(engineReadyMsg)
			if !ok || ready.err == nil || ready.stream != nil {
				t.Fatalf("the run started without bash: %#v", ready)
			}
			r, _ = runUpdate(t, r, ready)
			if s := runScreen(r); r.state != runFailed || !strings.Contains(s, "Update stopped") {
				t.Errorf("run state %v, want the stopped screen:\n%s", r.state, s)
			}
			if left, _ := os.ReadDir(staging); len(left) != 0 {
				t.Errorf("%d staged files left behind after the failed start", len(left))
			}
		})
	}
}

// A stop's grace timer that fires after the run has already ended changes
// nothing on the screen the person is reading.
func TestStart394_ALateGraceTimerLeavesTheStoppedScreenAlone(t *testing.T) {
	r := startedRun(t, "update", engineRunSeams{})
	r, _ = runUpdate(t, r, engineReadyMsg{err: errors.New("fetch install.sh: timed out")})
	before := runScreen(r)
	if r.state != runFailed {
		t.Fatalf("setup: run state %v", r.state)
	}
	for _, forced := range []bool{false, true} {
		var cmd tea.Cmd
		r, cmd = runUpdate(t, r, engineStoppedMsg{forced: forced})
		if cmd != nil || r.state != runFailed || runScreen(r) != before {
			t.Errorf("forced=%v: a late stop timer changed the screen or asked for something (state %v, cmd %v)", forced, r.state, cmd != nil)
		}
	}
}

// A plan run whose installer could not be waited for (an error, but exit
// code 0) is never read as a plan, even when it printed a good plan line.
func TestStart394_APlanRunWithAWaitFailureIsNotAPlan(t *testing.T) {
	r := startedRun(t, "update", engineRunSeams{})
	r = r.withPlan()
	r.state = runStreaming
	r, _ = runUpdate(t, r, engineStreamMsg{msg: engine.RawLineMsg{Text: planBase375}})
	r, _ = runUpdate(t, r, engineStreamMsg{msg: engine.DoneMsg{ExitCode: 0, Err: errors.New("wait: the installer's pipe broke")}})
	if r.planReady {
		t.Error("a plan run that failed to be waited for was taken as a finished plan")
	}
	if s := runScreen(r); r.state != runFailed || !strings.Contains(s, "Update stopped") {
		t.Errorf("run state %v, want the stopped screen:\n%s", r.state, s)
	}
}

// Ctrl-C while the engine is being prepared, where the preparation then
// reports no engine but staged files: they are removed and the launcher
// ends.
func TestStart394_QuittingWhileTheEngineIsPreparedRemovesFilesAnEmptyResultStaged(t *testing.T) {
	r := startedRun(t, "update", engineRunSeams{})
	r, _ = runUpdate(t, r, ctrlC())
	removed := 0
	r, cmd := runUpdate(t, r, engineReadyMsg{cleanup: func() error { removed++; return nil }})
	if !isQuit(cmd) {
		t.Errorf("the launcher did not end (run state %v)", r.state)
	}
	if removed != 1 {
		t.Errorf("the staged files were removed %d times, want once", removed)
	}
}

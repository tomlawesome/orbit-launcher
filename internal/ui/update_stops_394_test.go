package ui

// #394: the one-step update's stops and failures between and during its
// two plan runs (#393). The stand-in installer and the helpers are
// update_missing_settings_393_test.go's.
//
// To stand in the moment between the runs, the first run's "stream
// closed" message is held back at the sender: the run has then taken the
// plan's end (it knows a second run is wanted) but has not yet seen the
// stream close, which is what starts the second run. The test releases
// that message itself, so no step waits on a clock.

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

type hold394 struct {
	*h393
	ended engineStreamEndedMsg // the first run's, held back
}

// holdBetween394 drives an update to the moment between the two plan
// runs. plan, when set, replaces the stand-in's plan line.
func holdBetween394(t *testing.T, second string, gated bool, plan string) *hold394 {
	t.Helper()
	h := start393(t, "missing", second, gated)
	if plan != "" {
		t.Setenv("ORBIT_TEST_PLAN", plan)
	}
	held := make(chan engineStreamEndedMsg, 1)
	var once atomic.Bool
	h.m.send = func(msg tea.Msg) {
		if e, ok := msg.(engineStreamEndedMsg); ok && once.CompareAndSwap(false, true) {
			held <- e
			return
		}
		h.s.Send(msg)
	}
	h.m = driveUntil(t, h.m, h.cmd, func(m tea.Model) bool { return m.(UpdateModel).run.replanWait }, h.s)
	h.cmd = nil
	var e engineStreamEndedMsg
	select {
	case e = <-held:
	case <-time.After(30 * time.Second):
		t.Fatalf("the first run's stream never closed; the screen:\n%s", screen(h.m))
	}
	if got := len(h.runs()); got != 1 {
		t.Fatalf("installer ran %d times by now, want only the first plan run: %q", got, h.runs())
	}
	if left, _ := os.ReadDir(h.eng); len(left) == 0 {
		t.Fatal("setup: the first run's files should still be held between the runs")
	}
	return &hold394{h393: h, ended: e}
}

// stops394 are the two ways to end the launcher from outside the screen:
// the Ctrl-C key and a hangup or terminate signal.
var stops394 = []struct {
	name string
	msg  tea.Msg
}{
	{"ctrl-c", ctrlC()},
	{"hangup", SignalQuitMsg{}},
}

// untilQuit394 takes what the engine stream pushes, in order, until a
// message leads the run to end the launcher. Commands are the caller's to
// start (here a stream pump and a stop wait have to run beside it): the
// program ends at the first quit, and a drive would feed the late
// messages of a stream that closes after it back in.
func untilQuit394(t *testing.T, m UpdateModel, s *sink) UpdateModel {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		select {
		case msg := <-s.msgs:
			var cmd tea.Cmd
			m, cmd = updateAs(t, m, msg)
			if isQuit(cmd) {
				return m
			}
		case <-deadline:
			t.Fatalf("the launcher never asked to quit; the screen:\n%s", screen(m))
		}
	}
}

// The first run is over and the second not yet started: stopping ends
// the launcher when the first run's stream closes, starts nothing more,
// and leaves no temporary files.
func TestStops394_BetweenThePlanRunsStopEndsTheLauncherWithoutASecondRun(t *testing.T) {
	for _, stop := range stops394 {
		t.Run(stop.name, func(t *testing.T) {
			h := holdBetween394(t, "refuse", false, "")
			m, _ := updateAs(t, h.m, stop.msg)
			h.m = m
			if m.run.state != runStopping {
				t.Fatalf("run state %v after the stop, want stopping:\n%s", m.run.state, screen(m))
			}
			m, cmd := updateAs(t, m, h.ended)
			h.m = m
			if !isQuit(cmd) {
				t.Errorf("the launcher did not end when the closed stream was seen (run state %v):\n%s", m.run.state, screen(m))
			}
			if got := len(h.runs()); got != 1 {
				t.Errorf("installer ran %d times, want no second run after the stop: %q", got, h.runs())
			}
			noStagedFiles393(t, h.eng)
		})
	}
}

// A resumed update is stopped with its longer grace, but between the
// runs nothing is running, so it ends the same way, with no note about a
// forced stop.
func TestStops394_ResumedUpdateStoppedBetweenThePlanRunsEndsCleanly(t *testing.T) {
	for _, stop := range stops394 {
		t.Run(stop.name, func(t *testing.T) {
			h := holdBetween394(t, "refuse", false, resumeLine375(resumeBackup375))
			m, _ := updateAs(t, h.m, stop.msg)
			h.m = m
			if !m.run.resumed() {
				t.Fatal("setup: the held plan is not a resumed update")
			}
			m, cmd := updateAs(t, m, h.ended)
			h.m = m
			if !isQuit(cmd) {
				t.Errorf("the launcher did not end (run state %v):\n%s", m.run.state, screen(m))
			}
			if m.run.exitNote != "" {
				t.Errorf("a stop with nothing running left a forced-stop note: %q", m.run.exitNote)
			}
			noStagedFiles393(t, h.eng)
		})
	}
}

// The first run's stream has closed and the second is being prepared:
// stopping now cancels or kills it as soon as it reports back, and both
// runs' files go.
func TestStops394_WhileTheSecondRunIsPreparedStopEndsTheLauncher(t *testing.T) {
	for _, stop := range stops394 {
		t.Run(stop.name+"/before it starts", func(t *testing.T) {
			h := holdBetween394(t, "refuse", true, "")
			m, prepare := updateAs(t, h.m, h.ended)
			if m.run.state != runPreparing || !m.run.noPrompts {
				t.Fatalf("setup: run state %v, noPrompts %v, want the second run being prepared", m.run.state, m.run.noPrompts)
			}
			if left, _ := os.ReadDir(h.eng); len(left) != 0 {
				t.Errorf("the first run's files were still there as the second was prepared: %d entries", len(left))
			}
			m, _ = updateAs(t, m, stop.msg)
			h.m = m
			ready, ok := prepare().(engineReadyMsg)
			if !ok {
				t.Fatal("the preparation did not report back with an engineReadyMsg")
			}
			if ready.stream != nil {
				t.Fatal("an installer was started after the stop was asked for")
			}
			m, cmd := updateAs(t, m, ready)
			h.m = m
			if !isQuit(cmd) {
				t.Errorf("the launcher did not end when the preparation reported back:\n%s", screen(m))
			}
			if got := len(h.runs()); got != 1 {
				t.Errorf("installer ran %d times, want the second never to start: %q", got, h.runs())
			}
			noStagedFiles393(t, h.eng)
		})
		t.Run(stop.name+"/after it has started", func(t *testing.T) {
			h := holdBetween394(t, "refuse", true, "")
			m, prepare := updateAs(t, h.m, h.ended)
			h.m = m
			ready, ok := prepare().(engineReadyMsg)
			if !ok || ready.err != nil || ready.stream == nil {
				t.Fatalf("the second run did not start: %#v", ready)
			}
			// The stop lands before the model has seen the run start.
			m, _ = updateAs(t, m, stop.msg)
			h.m = m
			if left, _ := os.ReadDir(h.eng); len(left) == 0 {
				t.Fatal("setup: the second run's files should exist before the stop is finished")
			}
			m, cmd := updateAs(t, m, ready)
			h.m = m
			if m.run.state != runStopping {
				t.Fatalf("run state %v, want the started second run stopping:\n%s", m.run.state, screen(m))
			}
			started := cmd()
			batch, ok := started.(tea.BatchMsg) // the stop's wait and the stream's pump
			if !ok || len(batch) != 2 {
				t.Fatalf("the started second run gave %T, want its stop wait and stream pump", started)
			}
			go batch[0]()
			go batch[1]()
			h.m = untilQuit394(t, m, h.s)
			noStagedFiles393(t, h.eng)
		})
	}
}

// A second run that cannot start is the old fallback: the stopped screen
// asking for in-console configuration, with nothing left behind, and no
// third try.
func TestStops394_ASecondRunThatCannotStartFallsBackToTheStoppedScreen(t *testing.T) {
	h := holdBetween394(t, "refuse", false, "")
	m, prepare := updateAs(t, h.m, h.ended)
	h.m = m
	// Staging a script under a TMPDIR that is not a folder fails the start.
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", notDir)
	ready, ok := prepare().(engineReadyMsg)
	if !ok || ready.err == nil {
		t.Fatalf("the second run started although its files cannot be staged: %#v", ready)
	}
	m, cmd := updateAs(t, m, ready)
	h.m = driveUntil(t, m, cmd, runEnded, h.s)
	if h.m.run.state != runFailed || !strings.Contains(screen(h.m), "in-console configuration required") {
		t.Errorf("want the stopped screen \"in-console configuration required\" (run state %v):\n%s", h.m.run.state, screen(h.m))
	}
	if h.m.run.noPrompts {
		t.Error("the run still expects a second plan run after it failed to start")
	}
	h.m = driveQuiet(t, h.m, nil, 400*time.Millisecond, h.s)
	if got := len(h.runs()); got != 1 {
		t.Errorf("installer ran %d times, want only the first plan run: %q", got, h.runs())
	}
	noStagedFiles393(t, h.eng)
}

// A second run whose stream closes without ever saying how it went is
// read as ended: the stopped screen, the run's process and files cleared
// once the person leaves.
func TestStops394_ASecondRunWhoseStreamClosesEarlyFallsBackToTheStoppedScreen(t *testing.T) {
	h := holdBetween394(t, "refuse", true, "")
	m, prepare := updateAs(t, h.m, h.ended)
	h.m = m
	ready, ok := prepare().(engineReadyMsg)
	if !ok || ready.err != nil || ready.stream == nil {
		t.Fatalf("the second run did not start: %#v", ready)
	}
	m, _ = updateAs(t, m, ready)
	h.m = m
	if m.run.state != runStreaming || !m.run.noPrompts {
		t.Fatalf("setup: run state %v, noPrompts %v, want the second run streaming", m.run.state, m.run.noPrompts)
	}
	m, cmd := updateAs(t, m, engineStreamEndedMsg{stream: m.run.stream})
	h.m = driveUntil(t, m, cmd, runEnded, h.s)
	if h.m.run.state != runFailed || !strings.Contains(screen(h.m), "in-console configuration required") {
		t.Errorf("want the stopped screen \"in-console configuration required\" (run state %v):\n%s", h.m.run.state, screen(h.m))
	}
	if h.m.run.noPrompts {
		t.Error("the run still expects a second plan run after its stream closed")
	}
	// Leaving takes the process and the staged files with it.
	m, cmd = updateAs(t, h.m, ctrlC())
	h.m = m
	if !isQuit(cmd) {
		t.Error("Ctrl-C on the stopped screen did not end the launcher")
	}
	noStagedFiles393(t, h.eng)
}

// A resumed update (resume=yes and a backup in the plan line) that lacks a
// setting is asked for it the same way, and shows the resume form of the
// confirmation afterwards; the apply run is answered with the held secret.
func TestStops394_AResumedUpdateWithAMissingSettingAsksThenConfirmsTheResume(t *testing.T) {
	h := start393(t, "missing", "refuse", false)
	t.Setenv("ORBIT_TEST_PLAN", resumeLine375(resumeBackup375))
	h.toSecretPrompt(t)
	h.answerSecret393(t, "resumed-secret")
	if h.m.state != updateStatePlanned {
		t.Fatalf("not on the confirmation (state %v, run %v):\n%s", h.m.state, h.m.run.state, screen(h.m))
	}
	s := screen(h.m)
	if !strings.Contains(s, "Carry on with the update?") || !strings.Contains(s, "was interrupted") {
		t.Errorf("the confirmation is not the resume form:\n%s", s)
	}
	if got := len(h.runs()); got != 2 {
		t.Errorf("installer ran %d times before Yes, want 2: %q", got, h.runs())
	}
	m, cmd := updateAs(t, h.m, key(tea.KeyEnter))
	h.m = driveUntil(t, m, cmd, func(tea.Model) bool { return len(linesOf393(h.probe+".answer")) > 0 }, h.s)
	if got := linesOf393(h.probe + ".answer"); len(got) != 1 || got[0] != "resumed-secret" {
		t.Errorf("the apply run was answered %q, want the held secret", got)
	}
}

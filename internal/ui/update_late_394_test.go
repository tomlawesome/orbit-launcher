package ui

// #394: an update's plan being read while another folder's answer comes,
// and the apply run's prompts answered by the person in the console.

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// The answer that the Orbit running here was started from another folder
// arrives while the plan is still being read (here: the second plan run).
// The screen stays on the progress; once the plan is done the person gets
// the refusal instead of the confirmation, and no apply run starts.
func TestLate394_AnOtherFolderAnswerDuringThePlanRefusesInsteadOfConfirming(t *testing.T) {
	h := start393(t, "missing", "refuse", true)
	h.m = driveUntil(t, h.m, h.cmd, func(m tea.Model) bool {
		u := m.(UpdateModel)
		return u.run.noPrompts && u.run.state == runStreaming
	}, h.s)
	h.cmd = nil
	before := screen(h.m)

	m, _ := updateAs(t, h.m, lateFolderMsg(h.dir))
	if m.state != updateStatePlanning || screen(m) != before {
		t.Fatalf("the answer changed the screen while the plan was read (state %v):\n%s", m.state, screen(m))
	}
	// The plan run Init started is not started again by a second message.
	m, cmd := updateAs(t, m, startPlanMsg{})
	if cmd != nil || screen(m) != before {
		t.Errorf("a second start of the plan run did something (cmd %v)", cmd != nil)
	}
	h.m = m

	if err := os.WriteFile(h.gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.m = driveUntil(t, h.m, nil, showing393(secretWords393), h.s)
	m, cmd = updateAs(t, h.m, tea.KeyPressMsg{Text: "s3cret"})
	m, cmd2 := updateAs(t, m, key(tea.KeyEnter))
	h.m = driveUntil(t, m, tea.Batch(cmd, cmd2), func(m tea.Model) bool { return m.(UpdateModel).state == updateStateOtherFolder }, h.s)
	if s := screen(h.m); !strings.Contains(flat(s), updateOtherFolderBody) || strings.Contains(s, "Carry on") || strings.Contains(s, "v0.3.11") {
		t.Errorf("want the other-folder refusal, not the confirmation:\n%s", s)
	}
	if got := len(h.runs()); got != 2 {
		t.Errorf("installer ran %d times, want the two plan runs and no apply: %q", got, h.runs())
	}
}

// What the apply run prints around a prompt the person answers in the
// console: an ordinary event line while the prompt is open, a rejection
// and a second ask, then the accept.
const promptingAround394 = `
echo "prompt field=OIDC_CLIENT_ID kind=text required=true attempt=1"
echo "installer chatter that is not a prompt"
echo "phase=host component=host state=running reason=host-tools action=check elapsed=1s"
read -r a
echo "one:$a" >> "$ORBIT_TEST_PROBE_OUT.answers"
echo "prompt-reject field=OIDC_CLIENT_ID reason=empty"
echo "prompt field=OIDC_CLIENT_ID kind=text required=true attempt=2"
read -r b
echo "two:$b" >> "$ORBIT_TEST_PROBE_OUT.answers"
echo "prompt-accept field=OIDC_CLIENT_ID"
`

func startPrompting394(t *testing.T, held map[string]string) (UpdateModel, *sink, string, tea.Cmd) {
	t.Helper()
	sc := planFile375(planBase375)
	sc.applyShell = promptingAround394
	sc.hold = true
	m, s, probe := startPlan375(t, 80, 26, sc, opts375{})
	t.Cleanup(func() {
		if m.run.stream != nil {
			m.run.stream.Kill()
		}
	})
	m.held = held
	m, cmd := updateAs(t, m, key(tea.KeyEnter)) // Yes
	return m, s, probe, cmd
}

func type394(t *testing.T, m UpdateModel, text string) (UpdateModel, tea.Cmd) {
	t.Helper()
	m, c1 := updateAs(t, m, tea.KeyPressMsg{Text: text})
	m, c2 := updateAs(t, m, key(tea.KeyEnter))
	return m, tea.Batch(c1, c2)
}

func collecting394(m tea.Model) bool {
	u := m.(UpdateModel)
	return u.run.state == runConfigCollect && u.run.answering
}

// A setting the launcher holds no answer for is asked in the console, and
// the person's answers go to the installer. A rejection shows its reason
// and asks again; an ordinary line arriving meanwhile does not close the
// prompt; the accept gives the screen back to the progress.
func TestLate394_APromptTheLauncherCannotAnswerIsAnsweredByThePersonThroughRejectionAndAccept(t *testing.T) {
	m, s, probe, cmd := startPrompting394(t, nil)
	m = driveUntil(t, m, cmd, func(m tea.Model) bool { return collecting394(m) && m.(UpdateModel).run.sawEvent }, s)
	if !strings.Contains(screen(m), "OIDC client ID") {
		t.Fatalf("the prompt is not on screen:\n%s", screen(m))
	}
	m, cmd = type394(t, m, "first")
	m = driveUntil(t, m, cmd, func(m tea.Model) bool {
		return collecting394(m) && strings.Contains(screen(m), "can't be empty")
	}, s)
	if got := fileLines375(probe + ".answers"); len(got) != 1 || got[0] != "one:first" {
		t.Fatalf("the installer was given %q after the first answer, want one:first", got)
	}
	m, cmd = type394(t, m, "second")
	m = driveUntil(t, m, cmd, func(m tea.Model) bool {
		return !collecting394(m) && len(fileLines375(probe+".answers")) == 2
	}, s)
	if got := fileLines375(probe + ".answers"); got[1] != "two:second" {
		t.Errorf("the installer was given %q, want the second answer last", got)
	}
	if m.run.state != runStreaming || strings.Contains(screen(m), "OIDC client ID") {
		t.Errorf("after the accept: run state %v, screen:\n%s", m.run.state, screen(m))
	}
}

// A held answer the installer rejects is not sent again: the second ask
// for the same setting is the person's.
func TestLate394_ARejectedHeldAnswerIsAskedAgainInTheConsole(t *testing.T) {
	m, s, probe, cmd := startPrompting394(t, map[string]string{"OIDC_CLIENT_ID": "bad-id"})
	m = driveUntil(t, m, cmd, func(m tea.Model) bool {
		return collecting394(m) && strings.Contains(screen(m), "can't be empty")
	}, s)
	if got := fileLines375(probe + ".answers"); len(got) != 1 || got[0] != "one:bad-id" {
		t.Fatalf("the first ask was answered %q, want the held answer", got)
	}
	m, cmd = type394(t, m, "good-id")
	m = driveUntil(t, m, cmd, func(m tea.Model) bool {
		return !collecting394(m) && len(fileLines375(probe+".answers")) == 2
	}, s)
	if got := fileLines375(probe + ".answers"); got[1] != "two:good-id" {
		t.Errorf("the installer was given %q, want the typed answer second", got)
	}
}

// Ctrl-C at such a prompt stops the run: the prompt closes, the pipe is
// closed on the installer, and the launcher ends when it has.
func TestLate394_CtrlCAtAnApplyPromptStopsTheRun(t *testing.T) {
	m, s, _, cmd := startPrompting394(t, nil)
	m = driveUntil(t, m, cmd, collecting394, s)
	m, cmd = updateAs(t, m, ctrlC())
	if m.run.state != runStopping || m.run.answering || m.run.stdin != nil {
		t.Fatalf("after Ctrl-C: run state %v, answering %v, pipe open %v", m.run.state, m.run.answering, m.run.stdin != nil)
	}
	go cmd() // the stop's wait
	untilQuit394(t, m, s)
}

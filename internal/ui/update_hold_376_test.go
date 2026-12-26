package ui

// #376 lows kept for later (note 73041).
//
// A: once the rollback has completed, the run waits for the health gate;
// a stop there is held like the backup's and the rollback's.
//
// B: a complete rollback whose terminal failure carries a recovery
// command shows that command as the next step.
//
// Names assumed (builder implements exactly these): while a stop waits
// out the health gate (from the rollback's completed event until the
// installer's terminal event or exit) the stopping screen's working line
// is "finishing the health check first". Its detail is not pinned.

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

const finishingGate376 = "finishing the health check first"

// gateEvents376 is an apply run whose rollback has completed and which
// now waits for the health gate.
func gateEvents376() []any {
	return []any{hostDone, backupChecking, backupTaking, backupVerified, composeValidated, appStarting, rollbackRunning, rollbackDone}
}

func TestUpdateHold376_StoppingScreenNamesTheHealthGateHold(t *testing.T) {
	r, _, _, _ := stoppingUpdateArmed(t, stubbornScript, gateEvents376()...)
	s := flat(runScreen(r))
	if !strings.Contains(s, finishingGate376) {
		t.Errorf("the stopping screen does not say the stop is held for the health gate:\n%s", runScreen(r))
	}
	for _, other := range []string{stoppingUpdate376, finishingRollback376, finishingBackup376} {
		if strings.Contains(s, other) {
			t.Errorf("the stopping screen shows %q during the gate:\n%s", other, runScreen(r))
		}
	}
}

func TestUpdateHold376_NothingEndsTheGateHoldButTheInstaller(t *testing.T) {
	r, s, _, _ := stoppingUpdateArmed(t, stubbornScript, gateEvents376()...)
	for _, msg := range []tea.Msg{ctrlC(), ctrlC(), key(tea.KeyEsc), key(tea.KeyEnter), SignalQuitMsg{}, engineStoppedMsg{forced: true}} {
		var cmd tea.Cmd
		r, cmd = runUpdate(t, r, msg)
		if isQuit(cmd) {
			t.Fatalf("%#v ended the launcher while the health gate ran", msg)
		}
		if r.state != runStopping {
			t.Fatalf("after %#v the state is %v, want runStopping:\n%s", msg, r.state, runScreen(r))
		}
	}
	if closed(s.Done(), 300*time.Millisecond) {
		t.Error("the installer was killed during the health gate")
	}
	if r.exitNote != "" {
		t.Errorf("a forced-stop note was set: %q", r.exitNote)
	}
}

func TestUpdateHold376_TheStopTakesEffectOnlyAfterTheGateEnds(t *testing.T) {
	r, _, _, _ := stoppingUpdateArmed(t, stubbornScript, gateEvents376()...)
	r = feedNoQuit(t, r, rawLine376(rollbackComplete376), appFailedRetry)
	r, cmd := runUpdate(t, r, engineStreamMsg{msg: exit1(installerLines376...)})
	if isQuit(cmd) || r.state != runFailed {
		t.Fatalf("state %v (quit %v), want the stopped screen once the gate ended:\n%s", r.state, isQuit(cmd), runScreen(r))
	}
	if s := flat(runScreen(r)); !strings.Contains(s, "The update failed. The previous version is running again") {
		t.Errorf("the stopped screen lacks the rollback sentence:\n%s", runScreen(r))
	}
}

// --- B: a complete rollback with a recovery command ------------------------------

func completeWithCommand376Msgs(t *testing.T) []any {
	t.Helper()
	return []any{
		appStarting, rollbackRunning, rollbackDone, rawLine376(rollbackComplete376),
		rawLine376("recovery-command: " + restoreCmd376),
		parsedEvent(t, "phase=application component=application state=failed reason=application-health action=retry elapsed=3s recovery=command"),
		exit1(installerLines376...),
	}
}

func TestUpdateHold376_ACompleteRollbackWithARecoveryCommandShowsItAsTheNextStep(t *testing.T) {
	_, s := updateStopped376(t, 80, 30, true, completeWithCommand376Msgs(t)...)
	if !strings.Contains(flat(s), sentence4a376) {
		t.Errorf("the rollback sentence is missing:\n%s", s)
	}
	if !lowsCHasBox(s) || !strings.Contains(flat(s), restoreCmd376) {
		t.Errorf("the recovery command is not in a box:\n%s", s)
	}
	if strings.Contains(flat(s), "run the update again later") {
		t.Errorf("the screen says only to run the update again later, though a command is waiting:\n%s", s)
	}
	if got := screenLabels(s); !strings.Contains(strings.Join(got, ","), "Copy command") {
		t.Errorf("rows = %q, want a Copy command row", got)
	}
}

func TestUpdateHold376_ACompleteRollbackWithNoCommandKeepsTodaysWording(t *testing.T) {
	_, s := updateStopped376(t, 80, 26, true, rollbackComplete376Msgs()...)
	if !strings.Contains(flat(s), "run the update again later") {
		t.Errorf("the next-step line changed:\n%s", s)
	}
	if lowsCHasBox(s) {
		t.Errorf("a command box appeared with no recovery command:\n%s", s)
	}
}

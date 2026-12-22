package ui

// #376: the backup in the console, held stops, and the update's outcomes
// after the apply run. Written from the design
// 2026-11-27-update-one-step-screens.md (sections 2 to 4, assertions 8 to
// 12) and the #374 parsers, without the implementation.
//
// Names assumed (the builder implements exactly these):
//   - consolePhases gains {"backup", "Backing up"} between identity and
//     assets (so phaseIndex("backup") is identity's + 1).
//   - engineRun.plan (engine.UpdatePlan): the plan the apply run was
//     started from, set by the test on a bare run the way UpdateModel
//     hands it over. Only From, To and BackupDir are read.
//   - Nothing else new: held stops, outcomes and the success note are
//     driven through the existing engineRun.update, engineStreamMsg,
//     engineStoppedMsg, SignalQuitMsg, AppModel and the engine messages
//     (RawLineMsg lines are the installer's `update backup` / `update
//     rollback` stdout lines).
//   - Helpers from update_confirm_375_test.go (updateScript375,
//     probe375, planBase375, ...) and the stop machinery in
//     enginerun_update_rollforward_test.go (stoppingUpdateArmed,
//     interrupted) and enginerun_stop_test.go are reused.

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/tomlawesome/orbit-launcher/internal/ansi"
	"github.com/tomlawesome/orbit-launcher/internal/deploy"
	"github.com/tomlawesome/orbit-launcher/internal/engine"
)

const backupFile376 = "/srv/orbit/backups/orbit-20261127-101500.tar"

var (
	backupChecking = ev("backup", "backup", "starting", "backup-space", "check")
	backupTaking   = ev("backup", "backup", "running", "backup-point", "start")
	backupVerified = ev("backup", "backup", "completed", "backup-verified", "verify")
	appStarting    = ev("application", "application", "starting", "application-health", "start")
	appFailedRetry = ev("application", "application", "failed", "application-health", "retry")
)

func rawLine376(s string) engine.RawLineMsg { return engine.RawLineMsg{Text: s} }

// --- 8: the console ----------------------------------------------------------

func TestUpdateBackup376_BackupIsOneMoreNotchBetweenIdentityAndAssets(t *testing.T) {
	b := phaseIndex("backup")
	if b < 0 || b != phaseIndex("identity")+1 || phaseIndex("assets") != b+1 {
		t.Errorf("phase indexes: identity %d, backup %d, assets %d, want backup between them", phaseIndex("identity"), b, phaseIndex("assets"))
	}
	if len(consolePhases) != 13 {
		t.Errorf("the bar has %d notches, want thirteen", len(consolePhases))
	}
}

func TestUpdateBackup376_TheThreeBackupEventsReadAsTheIssueNamesThem(t *testing.T) {
	c := testConsole()
	c = c.observeEvent(backupChecking.Event)
	if s := ansi.Strip(c.view(80, 26)); !strings.Contains(s, "backup checking room") {
		t.Errorf("no `backup checking room` entry:\n%s", s)
	}
	if got := c.stageWord(); got != "Checking room for the backup" {
		t.Errorf("stage word while checking room = %q, want Checking room for the backup (v0.3.11 design, section 7)", got)
	}
	c = c.observeEvent(backupTaking.Event)
	s := ansi.Strip(c.view(80, 26))
	if !strings.Contains(s, "backup taking") {
		t.Errorf("no `backup taking` entry:\n%s", s)
	}
	if !strings.Contains(s, "· backup checking room") {
		t.Errorf("the superseded entry does not read with the queued glyph:\n%s", s)
	}
	if got := c.stageWord(); got != "Backing up" {
		t.Errorf("stage word while taking = %q, want Backing up", got)
	}
	c = c.observeEvent(backupVerified.Event)
	if s := ansi.Strip(c.view(80, 26)); !strings.Contains(s, "✓ backup verified") {
		t.Errorf("no `✓ backup verified` entry:\n%s", s)
	}
}

func TestUpdateBackup376_ALaterPhaseTakesTheStageWordOffBackingUp(t *testing.T) {
	c := testConsole().observeEvent(backupChecking.Event).observeEvent(backupTaking.Event).observeEvent(backupVerified.Event)
	c = c.observeEvent(ev("assets", "assets", "running", "assets-fetch", "fetch").Event)
	if got := c.stageWord(); got != "Fetching deployment assets" {
		t.Errorf("stage word after an assets event = %q, want Fetching deployment assets", got)
	}
}

func TestUpdateBackup376_ARollbackTakesOverTheStageWordFromTheBackup(t *testing.T) {
	c := testConsole().observeEvent(backupTaking.Event).observeEvent(rollbackRunning.Event)
	if got := c.stageWord(); got != "Rolling back" {
		t.Errorf("stage word = %q, want Rolling back", got)
	}
}

func TestUpdateBackup376_AFailedBackupReadsWithItsReason(t *testing.T) {
	for _, reason := range []string{"backup-space", "backup-failure", "backup-unverified"} {
		c := testConsole().observeEvent(ev("backup", "backup", "failed", reason, "retry").Event)
		if s := ansi.Strip(c.view(80, 26)); !strings.Contains(s, "✗ backup failed — "+reason) {
			t.Errorf("reason %s: no `✗ backup failed — %s` entry:\n%s", reason, reason, s)
		}
		want := "Backing up"
		if reason == "backup-space" {
			want = "Checking room for the backup" // nothing is backed up while the installer measures
		}
		if got := c.progressWord(); got != want {
			t.Errorf("reason %s: the stopped screen's stage word is %q, want %s", reason, got, want)
		}
	}
}

func TestUpdateBackup376_AnyOtherBackupReasonKeepsTodaysStateWords(t *testing.T) {
	for _, c := range []struct{ state, word string }{{"starting", "starting"}, {"running", "running"}, {"completed", "done"}} {
		con := testConsole().observeEvent(ev("backup", "backup", c.state, "something-else", "x").Event)
		if s := ansi.Strip(con.view(80, 26)); !strings.Contains(s, "backup "+c.word) {
			t.Errorf("state %s with another reason: want `backup %s`:\n%s", c.state, c.word, s)
		}
	}
}

func TestUpdateBackup376_TheBackupPathLineIsARawLineShownVerbatim(t *testing.T) {
	line := "update backup path=" + backupFile376
	c := testConsole().observeRaw(line)
	if s := ansi.Strip(c.view(80, 26)); !strings.Contains(s, line) {
		t.Errorf("the raw `update backup` line is not on the console:\n%s", s)
	}
}

// --- 9: held stops ------------------------------------------------------------

const (
	finishingBackup376    = "finishing the backup first"
	backupDetail376       = "the backup is taken and checked before the update stops — nothing has been changed"
	finishingRollback376  = "finishing the rollback first"
	rollbackDetail376     = "the previous version is being put back — this can take several minutes"
	stoppingUpdate376     = "stopping the update"
	committedDetail376    = "the installer finishes the step it is on, then puts the previous version back — this can take a few minutes"
	heldEventsBackup376   = 0
	heldEventsRollback376 = 1
)

func heldEvents376(kind int) []any {
	if kind == heldEventsBackup376 {
		return []any{hostDone, backupChecking, backupTaking}
	}
	return []any{hostDone, backupChecking, backupTaking, backupVerified, composeValidated, appStarting, rollbackRunning}
}

func TestUpdateBackup376_StoppingScreenNamesTheHoldAndWhyItCannotBeCutShort(t *testing.T) {
	for _, c := range []struct {
		name   string
		events []any
		title  string
		detail string
	}{
		{"during the backup", heldEvents376(heldEventsBackup376), finishingBackup376, backupDetail376},
		{"during the rollback", heldEvents376(heldEventsRollback376), finishingRollback376, rollbackDetail376},
		{"after the commit, before any rollback", []any{hostDone, composeValidated}, stoppingUpdate376, committedDetail376},
		{"before the commit, outside a backup", []any{hostDone}, stoppingUpdate376, undoingLine},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _, _, _ := stoppingUpdateArmed(t, stubbornScript, c.events...)
			s := flat(runScreen(r))
			for _, want := range []string{c.title, c.detail} {
				if !strings.Contains(s, want) {
					t.Errorf("the stopping screen lacks %q:\n%s", want, runScreen(r))
				}
			}
			for _, other := range []string{finishingBackup376, finishingRollback376} {
				if other != c.title && strings.Contains(s, other) {
					t.Errorf("the stopping screen shows %q:\n%s", other, runScreen(r))
				}
			}
		})
	}
}

func TestUpdateBackup376_TheStoppingLineMovesWithTheStream(t *testing.T) {
	r, _, _, _ := stoppingUpdateArmed(t, stubbornScript, hostDone, backupChecking, backupTaking)
	if !strings.Contains(runScreen(r), finishingBackup376) {
		t.Fatalf("setup: not holding for the backup:\n%s", runScreen(r))
	}
	r = feedNoQuit(t, r, backupVerified)
	if s := flat(runScreen(r)); strings.Contains(s, finishingBackup376) || !strings.Contains(s, stoppingUpdate376) {
		t.Errorf("after the backup verified the screen is:\n%s", runScreen(r))
	}
	r = feedNoQuit(t, r, composeValidated, appStarting, rollbackRunning)
	if s := flat(runScreen(r)); !strings.Contains(s, finishingRollback376) || !strings.Contains(s, rollbackDetail376) {
		t.Errorf("when the rollback began the screen is:\n%s", runScreen(r))
	}
}

func TestUpdateBackup376_NothingEndsAHoldButTheInstaller(t *testing.T) {
	for _, c := range []struct {
		name   string
		events []any
	}{
		{"backup", heldEvents376(heldEventsBackup376)},
		{"rollback", heldEvents376(heldEventsRollback376)},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, s, _, _ := stoppingUpdateArmed(t, stubbornScript, c.events...)
			for _, msg := range []tea.Msg{ctrlC(), key(tea.KeyEsc), key(tea.KeyEnter), SignalQuitMsg{}, engineStoppedMsg{forced: true}} {
				var cmd tea.Cmd
				r, cmd = runUpdate(t, r, msg)
				if isQuit(cmd) {
					t.Fatalf("%#v ended the launcher during a hold", msg)
				}
				if r.state != runStopping {
					t.Fatalf("after %#v the state is %v, want runStopping:\n%s", msg, r.state, runScreen(r))
				}
			}
			if closed(s.Done(), 300*time.Millisecond) {
				t.Error("the installer was killed during a hold")
			}
			if r.exitNote != "" {
				t.Errorf("a forced-stop note was set: %q", r.exitNote)
			}
		})
	}
}

func TestUpdateBackup376_TheGraceTimerNeverForcesAHold(t *testing.T) {
	shortenStopGrace(t, 50*time.Millisecond)
	r, s, _, cmd := stoppingUpdateArmed(t, stubbornScript, heldEvents376(heldEventsBackup376)...)
	r, stopped, quit := settleStopWithin(t, r, cmd, 800*time.Millisecond)
	if stopped == nil || !stopped.forced {
		t.Fatal("setup: the grace timer never fired")
	}
	if quit || r.state != runStopping {
		t.Errorf("the grace timer ended a held backup (quit %v, state %v)", quit, r.state)
	}
	if closed(s.Done(), 200*time.Millisecond) {
		t.Error("the installer was killed by the grace timer during a hold")
	}
}

func TestUpdateBackup376_AForcedStopOutsideAHoldIsStillForcedAndItsNoteDropsStillWorking(t *testing.T) {
	r, _, _, _ := stoppingUpdateArmed(t, stubbornScript, hostDone, composeValidated)
	r, cmd := runUpdate(t, r, engineStoppedMsg{forced: true})
	if !isQuit(cmd) {
		t.Fatal("a forced stop outside a hold did not end the run")
	}
	if strings.Contains(r.exitNote, "still working") || !strings.Contains(r.exitNote, "still undoing its work") {
		t.Errorf("the note is %q, want today's uncommitted wording", r.exitNote)
	}
}

func TestUpdateBackup376_AHeldBackupThatEndsOnTheInstallersStopShowsTheBackupFailureScreen(t *testing.T) {
	r, _, _, _ := stoppingUpdateArmed(t, stubbornScript, heldEvents376(heldEventsBackup376)...)
	r = feedNoQuit(t, r, ev("backup", "backup", "failed", "backup-failure", "retry"))
	r, cmd := runUpdate(t, r, engineStreamMsg{msg: interrupted(143)})
	if isQuit(cmd) || r.state != runFailed {
		t.Fatalf("state %v (quit %v), want the stopped screen:\n%s", r.state, isQuit(cmd), runScreen(r))
	}
	s := runScreen(r)
	for _, want := range []string{stopUpdateNotChanged, "stage: Backing up"} {
		if !strings.Contains(flat(s), want) {
			t.Errorf("the stopped screen lacks %q:\n%s", want, s)
		}
	}
	if !hasRow(s, "Update again") || caretLabel(s) != "Update again" {
		t.Errorf("want Update again with the caret:\n%s", s)
	}
}

// --- 2c: backup failure --------------------------------------------------------

func TestUpdateBackup376_BackupFailureStopsBeforeWritingWithTheInstallersWords(t *testing.T) {
	const why = "Orbit installer: Not enough room for the backup: about 1.2 GB is needed in /srv/orbit/backups and 0.8 GB is free. Free some space, or set ORBIT_BACKUP_DIR to a folder with room, then run the update again."
	_, s := updateStopped376(t, 80, 26, true,
		hostDone, backupChecking, ev("backup", "backup", "failed", "backup-space", "retry"), exit1(why))
	for _, want := range []string{stopUpdateNotChanged, "stage: Checking room for the backup", "Not enough room for the backup"} {
		if !strings.Contains(flat(s), want) {
			t.Errorf("the stopped screen lacks %q:\n%s", want, s)
		}
	}
	if !hasRow(s, "Update again") || caretLabel(s) != "Update again" {
		t.Errorf("want Update again with the caret:\n%s", s)
	}
}

// --- 4: the outcomes after the apply run ----------------------------------------

// updateStopped376 is an Update apply run fed msgs, drawn at w x h on the
// screen it stops on. withPlan gives the run the plan it was started from.
func updateStopped376(t *testing.T, w, h int, withPlan bool, msgs ...any) (engineRun, string) {
	t.Helper()
	run := newEngineRun(deploy.ActionUpdate, rollbackFolder, "Update to v0.3.11 — mail.example.com", "v1").
		withSeams(engineRunSeams{now: func() time.Time { return time.Time{} }})
	if withPlan {
		p, ok, err := engine.ParseUpdatePlan(planBase375)
		if !ok || err != nil {
			t.Fatalf("setup: plan line: %v", err)
		}
		run.plan = p
	}
	run, _ = run.start(w, h)
	run.state = runStreaming
	for _, msg := range msgs {
		run, _ = run.update(engineStreamMsg{msg: msg})
	}
	if run.state != runFailed {
		t.Fatalf("the run did not stop (state %v)", run.state)
	}
	return run, ansi.Strip(run.view(w, h))
}

const (
	rollbackComplete376   = "update rollback result=complete files=restored containers=previous data=restored backup=" + backupFile376
	rollbackIncomplete376 = "update rollback result=incomplete files=restored containers=stopped data=interrupted backup=" + backupFile376
	sentence4a376         = "The update to v0.3.11 failed. Orbit v0.3.9 is running again, with your settings and data as they were before."
	sentence4aNoPlan376   = "The update failed. The previous version is running again, with your settings and data as they were before."
	step4a376             = "run the update again later; keep the lines above if you ask for help"
	backupRow376          = "backup kept at " + backupFile376
	sentence4b376         = "The update to v0.3.11 failed and couldn't be fully put back. Orbit is stopped."
	step4b376             = "Run this in a terminal from the folder, then choose Update again"
	restoreCmd376         = "bash scripts/restore.sh --recover"
)

var installerLines376 = []string{
	"Orbit installer: the update to v0.3.11 failed: Orbit did not report ready within 300 s.",
	"Orbit installer: the previous version, v0.3.9, is running again with your settings and data as they were before the update.",
}

func rollbackComplete376Msgs() []any {
	return []any{appStarting, rollbackRunning, rollbackDone, rawLine376(rollbackComplete376), appFailedRetry, exit1(installerLines376...)}
}

func TestUpdateBackup376_RollbackCompleteSaysWhatIsRunningAndWhereTheBackupIs(t *testing.T) {
	_, s := updateStopped376(t, 80, 26, true, rollbackComplete376Msgs()...)
	if !strings.Contains(flat(s), sentence4a376) {
		t.Errorf("the sentence is missing:\n%s", s)
	}
	rows := rowsOf(s)
	stage, backup, inst, step := rowIndex375(rows, "stage: Starting Orbit"), rowIndex375(rows, backupRow376), rowIndex375(rows, "Orbit installer:"), rowIndex375(rows, step4a376)
	if stage < 0 || backup < 0 || inst < 0 || step < 0 {
		t.Fatalf("a row is missing (stage %d, backup %d, installer %d, next step %d):\n%s", stage, backup, inst, step, s)
	}
	if !(stage < backup && backup < inst && inst < step) {
		t.Errorf("rows out of order: stage %d, backup %d, installer %d, next step %d:\n%s", stage, backup, inst, step, s)
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Update again,Menu,Exit" || caretLabel(s) != "Update again" {
		t.Errorf("rows = %q with the caret on %q, want Update again, Menu, Exit", got, caretLabel(s))
	}
	if strings.Contains(s, "stopped, but") || strings.Contains(s, "not changed") {
		t.Errorf("an older sentence is on screen:\n%s", s)
	}
}

func TestUpdateBackup376_RollbackCompleteWithNoPlanLeavesTheVersionsOut(t *testing.T) {
	_, s := updateStopped376(t, 80, 26, false, rollbackComplete376Msgs()...)
	if !strings.Contains(flat(s), sentence4aNoPlan376) {
		t.Errorf("the no-plan sentence is missing:\n%s", s)
	}
}

func TestUpdateBackup376_WithNoRollbackLineTheOldSentenceStands(t *testing.T) {
	_, s := updateStopped376(t, 80, 26, true, appStarting, appFailedRetry, exit1("Orbit installer: the update failed."))
	if !strings.Contains(flat(s), stopUpdateNotChanged) {
		t.Errorf("want today's sentence without a rollback line:\n%s", s)
	}
	if strings.Contains(s, "backup kept at") || strings.Contains(s, step4a376) {
		t.Errorf("rollback rows shown with no rollback line:\n%s", s)
	}
}

func TestUpdateBackup376_On24RowsTheInstallersLinesGiveWayFirst(t *testing.T) {
	many := append([]string{}, installerLines376...)
	for i := 0; i < 12; i++ {
		many = append(many, "Orbit installer: line "+strings.Repeat("x", 10+i))
	}
	_, s := updateStopped376(t, 80, 24, true, appStarting, rollbackRunning, rollbackDone, rawLine376(rollbackComplete376), appFailedRetry, exit1(many...))
	if got := len(rowsOf(s)); got > 24 {
		t.Errorf("the screen is %d rows, want at most 24:\n%s", got, s)
	}
	for _, want := range []string{sentence4a376, "stage: Starting Orbit", backupRow376, step4a376} {
		if !strings.Contains(flat(s), want) {
			t.Errorf("%q gave way on 24 rows:\n%s", want, s)
		}
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Update again,Menu,Exit" {
		t.Errorf("rows = %q, want Update again, Menu, Exit", got)
	}
}

func rollbackIncomplete376Msgs(t *testing.T, raw string, command bool) []any {
	t.Helper()
	msgs := []any{appStarting, rollbackRunning, rawLine376(raw)}
	event := "phase=application component=application state=failed reason=application-health action=repair elapsed=3s"
	if command {
		msgs = append(msgs, rawLine376("recovery-command: "+restoreCmd376))
		event += " recovery=command"
	}
	return append(msgs, parsedEvent(t, event), exit1("Orbit installer: the rollback could not finish: the restore was interrupted"))
}

func TestUpdateBackup376_RollbackIncompleteSaysWhatStandsAndBoxesTheCommand(t *testing.T) {
	r, s := updateStopped376(t, 80, 30, true, rollbackIncomplete376Msgs(t, rollbackIncomplete376, true)...)
	if !strings.Contains(flat(s), sentence4b376) {
		t.Errorf("the sentence is missing:\n%s", s)
	}
	rows := rowsOf(s)
	stands := rowIndex375(rows, "files put back · containers stopped · data restore interrupted")
	stage, backup := rowIndex375(rows, "stage: Starting Orbit"), rowIndex375(rows, backupRow376)
	if stands < 0 || !(stands < stage && stage < backup) {
		t.Errorf("want the what-stands row, then stage, then the backup row (got %d, %d, %d):\n%s", stands, stage, backup, s)
	}
	if !lowsCHasBox(s) || !strings.Contains(flat(s), restoreCmd376) {
		t.Errorf("the recovery command is not in a box:\n%s", s)
	}
	if !strings.Contains(flat(s), step4b376) {
		t.Errorf("the next step is missing:\n%s", s)
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Copy command,Open Repair,Menu,Exit" {
		t.Errorf("rows = %q, want Copy command, Open Repair, Menu, Exit", got)
	}
	if copied := groupBDecodeClip(t, lowsCPressEnterOnCopy(t, r, 80, 30)); !strings.Contains(copied, restoreCmd376) {
		t.Errorf("Copy command copied %q, want the raw command %q", copied, restoreCmd376)
	}
}

func TestUpdateBackup376_RollbackIncompleteVocabulary(t *testing.T) {
	for _, c := range []struct{ fields, want string }{
		{"files=kept containers=previous data=unchanged", "files not put back · containers from the previous version · data unchanged"},
		{"files=restored containers=stopped data=restored", "files put back · containers stopped · data restored from the backup"},
	} {
		line := "update rollback result=incomplete " + c.fields + " backup=" + backupFile376
		_, s := updateStopped376(t, 80, 30, true, rollbackIncomplete376Msgs(t, line, true)...)
		var text []string
		for _, r := range rowsOf(s) {
			text = append(text, textOf(r))
		}
		if !strings.Contains(strings.Join(text, " "), c.want) { // rows keep their separators; the row may wrap
			t.Errorf("fields %q: want the row %q:\n%s", c.fields, c.want, s)
		}
	}
}

func TestUpdateBackup376_RollbackIncompleteWithNoCommandSaysToDoWhatTheLinesSay(t *testing.T) {
	_, s := updateStopped376(t, 80, 30, true, rollbackIncomplete376Msgs(t, rollbackIncomplete376, false)...)
	if !strings.Contains(flat(s), "do what the lines above say in a terminal, then choose Update again") {
		t.Errorf("the no-command next step is missing:\n%s", s)
	}
	if lowsCHasBox(s) || hasRow(s, "Copy command") {
		t.Errorf("a command box or Copy command with no command:\n%s", s)
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Open Repair,Menu,Exit" {
		t.Errorf("rows = %q, want Open Repair, Menu, Exit", got)
	}
}

func TestUpdateBackup376_RepairWithNoRollbackLineIsTodaysScreen(t *testing.T) {
	_, s := updateStopped376(t, 80, 30, true, appStarting,
		parsedEvent(t, "phase=application component=application state=failed reason=application-health action=repair elapsed=3s"),
		exit1("Orbit installer: the update failed."))
	if !strings.Contains(flat(s), stopUpdateChanged) || !hasRow(s, "Open Repair") {
		t.Errorf("want today's sentence and Open Repair without a rollback line:\n%s", s)
	}
}

// --- 4c / 12: success ------------------------------------------------------------

const backupNote376 = "backup kept at " + backupFile376 + " — keep it until you're sure of the new version"

func TestUpdateBackup376_SuccessKeepsTheBackupNoteFirstInTheNotesSlot(t *testing.T) {
	run := newEngineRun(deploy.ActionUpdate, rollbackFolder, "Update to v0.3.11", "v1").
		withSeams(engineRunSeams{now: func() time.Time { return time.Time{} }, detect: fakeDetect("https://mail.example.com")})
	run, _ = run.start(80, 26)
	run.state = runStreaming
	for _, msg := range []any{rawLine376("update backup path=" + backupFile376), installCompleted(), engine.DoneMsg{ExitCode: 0}} {
		run, _ = run.update(engineStreamMsg{msg: msg})
	}
	if !run.Succeeded || len(run.ServiceNotes) == 0 || run.ServiceNotes[0] != backupNote376 {
		t.Errorf("Succeeded %v, notes %q, want the backup note first", run.Succeeded, run.ServiceNotes)
	}
}

// updateToSuccess376 drives the whole app through an update from the
// splash to the success screen, the engine a staged script.
func updateToSuccess376(t *testing.T, apply []string) string {
	t.Helper()
	probe375(t)
	sc := planFile375(planBase375)
	sc.apply = append(apply, "phase=complete component=installer state=completed reason=deployment-ready action=complete elapsed=1s")
	installScriptAt(t, sc.body())
	queue := newSink()
	withSender := func(m AppModel) AppModel {
		m = m.WithSender(queue.Send).WithVersion("v9.9.9")
		m.flowSeams = engineRunSeams{detect: fakeDetect("https://mail.example.com")}
		return m
	}
	m := started(t, folderApp(t, installedFolder(t), 80, 26, deploy.HealthResponding, withSender))
	for i := 0; i < 6 && m.splash.menu.sel != menuUpdate; i++ {
		m, _ = updateAs(t, m, key(tea.KeyDown))
	}
	if m.splash.menu.sel != menuUpdate {
		t.Fatalf("setup: cannot select Update:\n%s", screen(m))
	}
	m, cmd := updateAs(t, m, key(tea.KeyEnter))
	m = driveUntil(t, m, cmd, func(mm tea.Model) bool {
		a := mm.(AppModel)
		return a.update.state == updateStatePlanned || runEnded(mm)
	}, queue)
	if m.update.state != updateStatePlanned {
		t.Fatalf("setup: no confirmation:\n%s", screen(m))
	}
	m, cmd = updateAs(t, m, key(tea.KeyEnter)) // Yes
	m = driveUntil(t, m, cmd, onApp(appStateSuccess), queue)
	return screen(m)
}

func TestUpdateBackup376_SuccessScreenShowsTheBackupNoteUnderTheStatusAboveTheRows(t *testing.T) {
	s := updateToSuccess376(t, []string{"update backup path=" + backupFile376})
	if !strings.Contains(flat(s), backupNote376) {
		t.Fatalf("the backup note is not on the success screen:\n%s", s)
	}
	rows := rowsOf(s)
	addr, note, get := rowIndex375(rows, "mail.example.com"), rowIndex375(rows, "backup kept at"), rowIndex375(rows, "Get into Orbit")
	if !(addr >= 0 && addr < note && note < get) {
		t.Errorf("the note is not between the address (%d) and the rows (%d), at %d:\n%s", addr, get, note, s)
	}
}

func TestUpdateBackup376_SuccessWithNoBackupLineHasNoNote(t *testing.T) {
	s := updateToSuccess376(t, nil)
	if strings.Contains(s, "backup kept") || strings.Contains(s, "keep it until") {
		t.Errorf("a backup note with no backup line:\n%s", s)
	}
	if !strings.Contains(s, "Get into Orbit") {
		t.Errorf("not on the success screen:\n%s", s)
	}
}

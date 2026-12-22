package ui

// #375, #376, #378: Update in one step against Orbit v0.3.11 as released.
// Written from the design 2026-12-21 (design-v0311-gaps.md, sections 1 to
// 8) and the released installer contract, without the implementation, plus
// one bug-fix rule: a stop during phase=backup reason=backup-space
// (measuring) is not held; a stop from reason=backup-point until the
// backup ends still is.
//
// Names assumed: none new. Everything is driven through engineRun, its
// plan field, engineStreamMsg, engineStoppedMsg, UpdateModel and the
// rendered screens; ORBIT_FINISH_ROLLBACK is set through t.Setenv.

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/tomlawesome/orbit-launcher/internal/ansi"
	"github.com/tomlawesome/orbit-launcher/internal/deploy"
	"github.com/tomlawesome/orbit-launcher/internal/engine"
)

const finishEnv378 = "ORBIT_FINISH_ROLLBACK"

// finishRollback378 sets the launcher's own ORBIT_FINISH_ROLLBACK for the
// test, or leaves it unset.
func finishRollback378(t *testing.T, value string, set bool) {
	t.Helper()
	t.Setenv(finishEnv378, "x")
	if set {
		t.Setenv(finishEnv378, value)
		return
	}
	os.Unsetenv(finishEnv378)
}

func parsePlan378(t *testing.T, line string) engine.UpdatePlan {
	t.Helper()
	p, ok, err := engine.ParseUpdatePlan(line)
	if !ok || err != nil {
		t.Fatalf("setup: plan line %q: ok=%v err=%v", line, ok, err)
	}
	return p
}

// updateRun378 is an Update run fed msgs and drawn at w x h on the screen
// it stops on. planLine is the plan an apply run was started from (empty
// for none); planRun makes it the plan run instead.
func updateRun378(t *testing.T, w, h int, planLine string, planRun bool, msgs ...any) (engineRun, string) {
	t.Helper()
	run := newEngineRun(deploy.ActionUpdate, rollbackFolder, "Update to v0.3.11 — mail.example.com", "v1").
		withSeams(engineRunSeams{now: func() time.Time { return time.Time{} }})
	if planLine != "" {
		run.plan = parsePlan378(t, planLine)
	}
	if planRun {
		run = run.withPlan()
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

// stopping378 is an Update run on a real stream that ignores SIGTERM, fed
// events and then put in runStopping by Ctrl-C. planLine and planRun as in
// updateRun378.
func stopping378(t *testing.T, planLine string, planRun bool, events ...any) (engineRun, *engine.Stream, tea.Cmd) {
	t.Helper()
	s := stoppableStream(t, stubbornScript)
	r := newEngineRun(deploy.ActionUpdate, t.TempDir(), "Update", "v9.9.9").
		withSeams(engineRunSeams{detect: fakeDetect(stopSuccessURL)})
	if planLine != "" {
		r.plan = parsePlan378(t, planLine)
	}
	if planRun {
		r = r.withPlan()
	}
	r, _ = r.start(80, 26)
	r, _ = runUpdate(t, r, engineReadyMsg{stream: s, cleanup: func() error { return nil }})
	if r.state != runStreaming {
		t.Fatalf("state = %v, want runStreaming", r.state)
	}
	for _, msg := range events {
		r, _ = runUpdate(t, r, engineStreamMsg{msg: msg})
	}
	r, cmd := runUpdate(t, r, ctrlC())
	if r.state != runStopping {
		t.Fatalf("state after Ctrl+C = %v, want runStopping:\n%s", r.state, runScreen(r))
	}
	return r, s, cmd
}

// --- 1: the resume paragraph -----------------------------------------------------

const (
	resumeLead378   = "An earlier update to v0.3.11 was interrupted. This carries on from where it stopped. No new backup is taken: the one above was taken and checked before that update changed anything. "
	endNoStamp378   = "If this run fails or is stopped, that backup is not restored: anything Orbit stored after 27 November 2026, 10:15 would be lost. The next screen says how to go on."
	endNoNoStamp378 = "If this run fails or is stopped, that backup is not restored: anything Orbit stored since it was taken would be lost. The next screen says how to go on."
	endYesStamp378  = "ORBIT_FINISH_ROLLBACK=yes is set: if this run fails or is stopped, that backup may be restored without asking, and anything Orbit stored after 27 November 2026, 10:15 is then lost."
	endYesNoStp378  = "ORBIT_FINISH_ROLLBACK=yes is set: if this run fails or is stopped, that backup may be restored without asking, and anything Orbit stored since it was taken is then lost."
	unstamped378    = "/srv/orbit/backups/mine.tar"
)

func TestUpdateV0311_ResumeParagraphSaysTheBackupIsNotRestoredWithoutTheVariable(t *testing.T) {
	finishRollback378(t, "", false)
	s := planScreen375(t, 80, 30, resumeLine375(resumeBackup375), opts375{})
	if !strings.Contains(flat(s), resumeLead378+endNoStamp378) {
		t.Errorf("the resume paragraph is not the unset-variable one:\n%s", s)
	}
	for _, bad := range []string{"puts the old version back", "healthy within five minutes", "ORBIT_FINISH_ROLLBACK"} {
		if strings.Contains(s, bad) {
			t.Errorf("the screen still holds %q:\n%s", bad, s)
		}
	}
	rows := rowsOf(s)
	first, last := rowIndex375(rows, "An earlier update to v0.3.11 was interrupted."), rowIndex375(rows, "how to go on.")
	if first < 0 || last-first+1 != 5 {
		t.Errorf("the paragraph is %d rows at 80, want 5:\n%s", last-first+1, s)
	}
	q := rowIndex375(rows, "Carry on with the update?")
	if q < last || rowIndex375(rows, "▸ Yes") != q+1 {
		t.Errorf("the question is not directly above Yes with the caret on it:\n%s", s)
	}
}

func TestUpdateV0311_ResumeParagraphWithNoStampNamesNoDate(t *testing.T) {
	finishRollback378(t, "", false)
	s := planScreen375(t, 80, 30, resumeLine375(unstamped378), opts375{})
	if !strings.Contains(flat(s), resumeLead378+endNoNoStamp378) {
		t.Errorf("the no-stamp paragraph is not on screen:\n%s", s)
	}
	if strings.Contains(s, "November") || strings.Contains(s, "2026") {
		t.Errorf("a date appears for a backup with no stamp:\n%s", s)
	}
}

func TestUpdateV0311_ResumeParagraphNamesTheVariableWhenItIsExactlyYes(t *testing.T) {
	finishRollback378(t, "yes", true)
	s := planScreen375(t, 80, 30, resumeLine375(resumeBackup375), opts375{})
	if !strings.Contains(flat(s), resumeLead378+endYesStamp378) {
		t.Errorf("the variable-set paragraph is not on screen:\n%s", s)
	}
	if !strings.Contains(s, "ORBIT_FINISH_ROLLBACK=yes is set:") || strings.Contains(s, "is not restored") {
		t.Errorf("the screen does not say the variable is set:\n%s", s)
	}
	rows := rowsOf(s)
	first, last := rowIndex375(rows, "An earlier update to v0.3.11 was interrupted."), rowIndex375(rows, "is then lost.")
	if first < 0 || last-first+1 != 5 {
		t.Errorf("the paragraph is %d rows at 80, want 5:\n%s", last-first+1, s)
	}
	q := rowIndex375(rows, "Carry on with the update?")
	if q < last || rowIndex375(rows, "▸ Yes") != q+1 {
		t.Errorf("the question and the caret on Yes changed with the variable set:\n%s", s)
	}
	s = planScreen375(t, 80, 30, resumeLine375(unstamped378), opts375{})
	if !strings.Contains(flat(s), resumeLead378+endYesNoStp378) || strings.Contains(s, "November") {
		t.Errorf("the variable-set, no-stamp paragraph is wrong:\n%s", s)
	}
}

// Only the exact word yes counts, as the installer reads it.
func TestUpdateV0311_AnyOtherValueReadsAsUnset(t *testing.T) {
	for _, v := range []string{"1", "YES", "Yes", "true", "", "yes "} {
		t.Run("value "+v, func(t *testing.T) {
			finishRollback378(t, v, true)
			s := planScreen375(t, 80, 30, resumeLine375(resumeBackup375), opts375{})
			if !strings.Contains(flat(s), resumeLead378+endNoStamp378) {
				t.Errorf("ORBIT_FINISH_ROLLBACK=%q did not read as unset:\n%s", v, s)
			}
			if strings.Contains(s, "ORBIT_FINISH_ROLLBACK") {
				t.Errorf("the variable is named with value %q:\n%s", v, s)
			}
		})
	}
}

func TestUpdateV0311_ResumeParagraphHeightsAt80And50(t *testing.T) {
	for _, c := range []struct {
		name, backup, value string
		set                 bool
		last                string
	}{
		{"unset, stamp", resumeBackup375, "", false, "how to go on."},
		{"unset, no stamp", unstamped378, "", false, "how to go on."},
		{"yes, stamp", resumeBackup375, "yes", true, "lost."},
		{"yes, no stamp", unstamped378, "yes", true, "is then lost."},
	} {
		t.Run(c.name, func(t *testing.T) {
			finishRollback378(t, c.value, c.set)
			for _, w := range []int{80, 50} {
				s := planScreen375(t, w, 40, resumeLine375(c.backup), opts375{})
				rows := rowsOf(s)
				first, last := rowIndex375(rows, "An earlier update"), rowIndex375(rows, c.last)
				n := last - first + 1
				if first < 0 || last < first {
					t.Errorf("at %d columns the paragraph's first or last row is missing:\n%s", w, s)
					continue
				}
				if (w == 80 && n != 5) || (w == 50 && n != 8 && n != 9) {
					t.Errorf("at %d columns the paragraph is %d rows, want 5 at 80 and 8 or 9 at 50:\n%s", w, n, s)
				}
				noRowWiderThan375(t, s, w)
			}
		})
	}
}

// The launcher adds the variable in no case and removes it from none: the
// installer's environment is the launcher's.
func TestUpdateV0311_ApplyRunEnvironmentCarriesTheLaunchersVariableExactly(t *testing.T) {
	for _, c := range []struct {
		name, value string
		set         bool
		want        string
	}{
		{"unset", "", false, "<unset>"},
		{"yes", "yes", true, "yes"},
		{"one", "1", true, "1"},
		{"upper", "YES", true, "YES"},
		{"empty", "", true, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			finishRollback378(t, c.value, c.set)
			sc := planFile375(planBase375)
			sc.apply = []string{"phase=host component=host state=running reason=host-tools action=check elapsed=1s"}
			sc.applyExit = 1
			sc.applyShell = `echo "${ORBIT_FINISH_ROLLBACK-<unset>}" >> "$ORBIT_TEST_PROBE_OUT.finish"` + "\n"
			m, s, probe := startPlan375(t, 80, 26, sc, opts375{})
			t.Cleanup(func() {
				if m.run.stream != nil {
					m.run.stream.Kill()
				}
			})
			m, cmd := updateAs(t, m, key(tea.KeyEnter)) // Yes
			m = driveUntil(t, m, cmd, func(tea.Model) bool {
				data, err := os.ReadFile(probe + ".finish")
				return err == nil && strings.Contains(string(data), "\n")
			}, s)
			data, _ := os.ReadFile(probe + ".finish")
			if got := strings.TrimSuffix(string(data), "\n"); got != c.want {
				t.Errorf("the apply run saw ORBIT_FINISH_ROLLBACK = %q, want %q", got, c.want)
			}
		})
	}
}

// The apply run is pinned to the plan's release only when no release
// manifest is named and the launcher's own channel is unset, empty or
// latest; otherwise it gets the launcher's environment unchanged. The plan
// run never has the channel set by the launcher.
func TestUpdateV0311_TheApplyRunIsPinnedOnlyWhenNoManifestAndNoOtherChannel(t *testing.T) {
	manifest := t.TempDir() + "/manifest.json"
	if err := os.WriteFile(manifest, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name       string
		channel    string
		channelSet bool
		manifest   string
		want       string
	}{
		{"unset", "", false, "", "v0.3.11"},
		{"empty", "", true, "", "v0.3.11"},
		{"latest", "latest", true, "", "v0.3.11"},
		{"preview", "preview", true, "", "preview"},
		{"the plan's own release", "v0.3.11", true, "", "v0.3.11"},
		{"another release", "v0.3.10", true, "", "v0.3.10"},
		{"unset with a manifest", "", false, manifest, "<unset>"},
		{"empty with a manifest", "", true, manifest, ""},
		{"latest with a manifest", "latest", true, manifest, "latest"},
		{"an empty manifest is none", "", false, "EMPTY", "v0.3.11"},
	} {
		t.Run(c.name, func(t *testing.T) {
			sc := planFile375(planBase375)
			sc.apply = []string{"phase=host component=host state=running reason=host-tools action=check elapsed=1s"}
			sc.applyExit = 1
			m, s, probe := startPlan375(t, 80, 26, sc, opts375{})
			t.Cleanup(func() {
				if m.run.stream != nil {
					m.run.stream.Kill()
				}
			})
			if lines := probeLines375(probe); len(lines) != 1 || !strings.HasSuffix(lines[0], "|<unset>") {
				t.Fatalf("the plan run saw %q, want ORBIT_CHANNEL unset", lines)
			}
			// The environment the apply run will inherit.
			t.Setenv("ORBIT_CHANNEL", "x")
			if c.channelSet {
				t.Setenv("ORBIT_CHANNEL", c.channel)
			} else {
				os.Unsetenv("ORBIT_CHANNEL")
			}
			switch c.manifest {
			case "":
				t.Setenv("ORBIT_RELEASE_MANIFEST", "x")
				os.Unsetenv("ORBIT_RELEASE_MANIFEST")
			case "EMPTY":
				t.Setenv("ORBIT_RELEASE_MANIFEST", "")
			default:
				t.Setenv("ORBIT_RELEASE_MANIFEST", c.manifest)
			}
			m, cmd := updateAs(t, m, key(tea.KeyEnter)) // Yes
			m = driveUntil(t, m, cmd, func(tea.Model) bool { return len(probeLines375(probe)) >= 2 }, s)
			lines := probeLines375(probe)
			if len(lines) != 2 {
				t.Fatalf("the engine ran %d times, want plan then apply: %q", len(lines), lines)
			}
			if _, channel, _ := strings.Cut(lines[1], "|"); channel != c.want {
				t.Errorf("the apply run saw ORBIT_CHANNEL=%q, want %q", channel, c.want)
			}
		})
	}
}

func TestUpdateV0311_AnInterruptedUpdateIsNeverAlreadyTheCurrentRelease(t *testing.T) {
	line := strings.Replace(resumeLine375(resumeBackup375), "to=v0.3.11", "to=v0.3.9", 1)
	m, _, _ := startPlan375(t, 80, 30, planFile375(line), opts375{})
	s := screen(m)
	if m.state != updateStatePlanned {
		t.Fatalf("state = %v, want the confirmation:\n%s", m.state, s)
	}
	if strings.Contains(s, "is already the current release") || !strings.Contains(s, "Carry on with the update?") {
		t.Errorf("a resume with from equal to to is not the confirmation:\n%s", s)
	}
}

// Guard: a fresh plan with from equal to to is still the dead end.
func TestUpdateV0311_AFreshPlanWithFromEqualToToIsStillTheDeadEnd(t *testing.T) {
	m, _, _ := startPlan375(t, 80, 26, planFile375(plan375("to=v0.3.11", "to=v0.3.9")), opts375{})
	if m.state != updateStateCurrent {
		t.Errorf("state = %v, want updateStateCurrent:\n%s", m.state, screen(m))
	}
}

// --- 2: the stopped screen of a resumed update ------------------------------------

const (
	sentenceResumed378 = "The update to v0.3.11 did not finish. Nothing was put back and no backup was restored; Orbit may not be running."
	stepCarryOn378     = "choose Update again to carry on from here"
	stepFails378       = "if carrying on keeps failing, run ./update.sh from the folder in a terminal: when it fails there, it asks before it puts the previous version back and restores the backup, which loses anything Orbit stored after 27 November 2026, 10:15."
	stepFailsNoStp378  = "if carrying on keeps failing, run ./update.sh from the folder in a terminal: when it fails there, it asks before it puts the previous version back and restores the backup, which loses anything Orbit stored since that backup was taken."
	stepRunThen378     = "Run this in a terminal from the folder, then choose Update again"
)

var (
	appTimedOut378 = ev("application", "application", "failed", "health-timeout", "retry")
	appFailure378  = ev("application", "application", "failed", "failure", "retry")
	lines378       = []string{"Orbit installer: the update to v0.3.11 failed: Orbit did not report ready within 300 s."}
)

func TestUpdateV0311_AResumedUpdateThatEndsWithNothingPutBackSaysSo(t *testing.T) {
	finishRollback378(t, "", false)
	for _, c := range []struct {
		name string
		msgs []any
	}{
		{"health timeout, exit 1", []any{appStarting, appTimedOut378, exit1(lines378...)}},
		{"stop, exit 130", []any{appStarting, appFailure378, interrupted(130)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, s := updateRun378(t, 80, 26, resumeLine375(resumeBackup375), false, c.msgs...)
			if !strings.Contains(flat(s), sentenceResumed378) {
				t.Errorf("the sentence is missing:\n%s", s)
			}
			for _, bad := range []string{"were not changed", "running again", "is stopped"} {
				if strings.Contains(s, bad) {
					t.Errorf("the screen holds %q:\n%s", bad, s)
				}
			}
			if got := screenLabels(s); strings.Join(got, ",") != "Update again,Menu,Exit" || caretLabel(s) != "Update again" {
				t.Errorf("rows = %q with the caret on %q, want Update again, Menu, Exit", got, caretLabel(s))
			}
			rows := rowsOf(s)
			stage, backup := rowIndex375(rows, "stage: Starting Orbit"), rowIndex375(rows, "backup kept at "+resumeBackup375)
			one, two := rowIndex375(rows, stepCarryOn378), rowIndex375(rows, "if carrying on keeps failing")
			if stage < 0 || backup < 0 || one < 0 || two < 0 || !(stage < backup && backup < one && one < two) {
				t.Errorf("rows out of order or missing (stage %d, backup %d, step one %d, step two %d):\n%s", stage, backup, one, two, s)
			}
			if !strings.Contains(flat(s), stepFails378) {
				t.Errorf("the second next step is missing or wrong:\n%s", s)
			}
			if end := rowIndex375(rows, "10:15."); end-two+1 != 4 {
				t.Errorf("the second next step is %d rows at 80, want 4:\n%s", end-two+1, s)
			}
		})
	}
}

func TestUpdateV0311_AResumedStopWithNoStampSaysSinceThatBackupWasTaken(t *testing.T) {
	finishRollback378(t, "", false)
	_, s := updateRun378(t, 80, 26, resumeLine375(unstamped378), false, appStarting, appTimedOut378, exit1(lines378...))
	if !strings.Contains(flat(s), stepFailsNoStp378) || strings.Contains(s, "November") {
		t.Errorf("the no-stamp second step is wrong:\n%s", s)
	}
	if !strings.Contains(s, "backup kept at "+unstamped378) {
		t.Errorf("the backup row is missing:\n%s", s)
	}
}

func TestUpdateV0311_WithTheVariableSetTheWayBackIsLeftOutOfTheStoppedScreen(t *testing.T) {
	finishRollback378(t, "yes", true)
	_, s := updateRun378(t, 80, 26, resumeLine375(resumeBackup375), false, appStarting, appTimedOut378, exit1(lines378...))
	if !strings.Contains(flat(s), sentenceResumed378) || !strings.Contains(flat(s), stepCarryOn378) {
		t.Errorf("the sentence or the first step is missing:\n%s", s)
	}
	if strings.Contains(s, "./update.sh") || strings.Contains(s, "keeps failing") {
		t.Errorf("the terminal way back is shown with the variable set:\n%s", s)
	}
}

func TestUpdateV0311_AResumedStopWithACommandKeepsTheBoxAndTheSecondStep(t *testing.T) {
	finishRollback378(t, "", false)
	const cmd = "bash scripts/restore.sh --recover"
	_, s := updateRun378(t, 80, 30, resumeLine375(resumeBackup375), false, appStarting,
		rawLine376("recovery-command: "+cmd),
		parsedEvent(t, "phase=application component=application state=failed reason=health-timeout action=retry elapsed=3s recovery=command"),
		exit1(lines378...))
	if !strings.Contains(flat(s), sentenceResumed378) {
		t.Errorf("the sentence is missing:\n%s", s)
	}
	if !lowsCHasBox(s) || !strings.Contains(flat(s), cmd) || !strings.Contains(flat(s), stepRunThen378) {
		t.Errorf("the command box and its step are missing:\n%s", s)
	}
	if strings.Contains(s, stepCarryOn378) {
		t.Errorf("the plain first step is shown beside a command:\n%s", s)
	}
	if !strings.Contains(flat(s), stepFails378) {
		t.Errorf("the second step is missing:\n%s", s)
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Copy command,Update again,Menu,Exit" {
		t.Errorf("rows = %q, want Copy command, Update again, Menu, Exit", got)
	}
}

func TestUpdateV0311_AFreshUpdateWithNoRollbackKeepsServicesNotChanged(t *testing.T) {
	finishRollback378(t, "", false)
	_, s := updateRun378(t, 80, 26, planBase375, false, appStarting, appTimedOut378, exit1(lines378...))
	if !strings.Contains(flat(s), stopUpdateNotChanged) {
		t.Errorf("a fresh update lost its sentence:\n%s", s)
	}
	if strings.Contains(s, "keeps failing") || strings.Contains(s, "backup kept at") {
		t.Errorf("resumed-update rows on a fresh update:\n%s", s)
	}
}

func TestUpdateV0311_AResumedStoppedScreenFitsOn24RowsWithTheInstallersLinesGivingWay(t *testing.T) {
	finishRollback378(t, "", false)
	many := append([]string{}, lines378...)
	for i := 0; i < 12; i++ {
		many = append(many, "Orbit installer: line "+strings.Repeat("x", 10+i))
	}
	_, s := updateRun378(t, 80, 24, resumeLine375(resumeBackup375), false, appStarting, appTimedOut378, exit1(many...))
	if got := len(rowsOf(s)); got > 24 {
		t.Errorf("the screen is %d rows, want at most 24:\n%s", got, s)
	}
	for _, want := range []string{sentenceResumed378, "stage: Starting Orbit", "backup kept at " + resumeBackup375, stepCarryOn378, stepFails378} {
		if !strings.Contains(flat(s), want) {
			t.Errorf("%q gave way on 24 rows:\n%s", want, s)
		}
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Update again,Menu,Exit" {
		t.Errorf("rows = %q, want Update again, Menu, Exit", got)
	}
}

// Neighbour: rollback events seen and no rollback line.
func TestUpdateV0311_RollbackEventsWithNoRollbackLineClaimNothingAboutTheServices(t *testing.T) {
	const want = "The update did not finish. The installer began putting the previous version back and did not say how that ended."
	for _, c := range []struct{ name, plan string }{
		{"fresh", planBase375},
		{"resumed", resumeLine375(resumeBackup375)},
	} {
		t.Run(c.name, func(t *testing.T) {
			finishRollback378(t, "", false)
			_, s := updateRun378(t, 80, 26, c.plan, false, appStarting, rollbackRunning, appFailedRetry, exit1("Orbit installer: the update failed."))
			if !strings.Contains(flat(s), want) {
				t.Errorf("the sentence is missing:\n%s", s)
			}
			if strings.Contains(s, "were not changed") || strings.Contains(s, "Nothing was put back") {
				t.Errorf("an older sentence is on screen:\n%s", s)
			}
			if got := screenLabels(s); strings.Join(got, ",") != "Update again,Menu,Exit" {
				t.Errorf("rows = %q, want Update again, Menu, Exit", got)
			}
			if strings.Contains(s, "choose Update again to carry on") || strings.Contains(s, "./update.sh") {
				t.Errorf("a next step is shown:\n%s", s)
			}
		})
	}
}

// Neighbour: a resumed update whose rollback restored the backup.
func TestUpdateV0311_ARestoredBackupSaysWhatWasLost(t *testing.T) {
	restored := "update rollback result=complete files=restored containers=previous data=restored backup=" + resumeBackup375
	msgs := func(line string) []any {
		return []any{appStarting, rollbackRunning, rollbackDone, rawLine376(line), appFailedRetry, exit1(installerLines376...)}
	}
	const want = "The update to v0.3.11 failed. Orbit v0.3.9 is running again, with your settings and data as they were when the backup was taken, 27 November 2026, 10:15. Anything stored after that is lost."
	t.Run("resumed, restored", func(t *testing.T) {
		_, s := updateRun378(t, 80, 30, resumeLine375(resumeBackup375), false, msgs(restored)...)
		if !strings.Contains(flat(s), want) {
			t.Errorf("the restored sentence is missing:\n%s", s)
		}
	})
	t.Run("resumed, no stamp", func(t *testing.T) {
		line := strings.Replace(restored, resumeBackup375, unstamped378, 1)
		_, s := updateRun378(t, 80, 30, resumeLine375(unstamped378), false, msgs(line)...)
		const w = "The update to v0.3.11 failed. Orbit v0.3.9 is running again, with your settings and data as they were when the backup was taken. Anything stored after that is lost."
		if !strings.Contains(flat(s), w) || strings.Contains(s, "November") {
			t.Errorf("the no-stamp restored sentence is wrong:\n%s", s)
		}
	})
	t.Run("resumed, data unchanged", func(t *testing.T) {
		line := strings.Replace(restored, "data=restored", "data=unchanged", 1)
		_, s := updateRun378(t, 80, 30, resumeLine375(resumeBackup375), false, msgs(line)...)
		if !strings.Contains(flat(s), sentence4a376) || strings.Contains(s, "Anything stored after that is lost") {
			t.Errorf("a resumed rollback that restored nothing reads as the plain put-back:\n%s", s)
		}
	})
	t.Run("fresh, restored", func(t *testing.T) {
		_, s := updateRun378(t, 80, 30, planBase375, false, msgs(restored)...)
		if !strings.Contains(flat(s), sentence4a376) || strings.Contains(s, "Anything stored after that is lost") {
			t.Errorf("a fresh update's put-back changed:\n%s", s)
		}
	})
}

// --- 3: stopping a resumed run ------------------------------------------------------

const (
	resumedDetailNo378  = "the installer finishes the step it is on, then stops without restoring the backup — this can take a few minutes"
	resumedDetailYes378 = "the installer finishes the step it is on, then may put the previous version back and restore the backup — this can take several minutes"
)

func TestUpdateV0311_StoppingAResumedRunDoesNotPromiseAPutBack(t *testing.T) {
	for _, c := range []struct {
		name   string
		events []any
	}{
		{"before a commit event", []any{hostDone}},
		{"after a commit event", []any{hostDone, composeValidated}},
	} {
		t.Run(c.name+", variable unset", func(t *testing.T) {
			finishRollback378(t, "", false)
			r, _, _ := stopping378(t, resumeLine375(resumeBackup375), false, c.events...)
			s := runScreen(r)
			if !strings.Contains(flat(s), stoppingUpdate376) || !strings.Contains(flat(s), resumedDetailNo378) {
				t.Errorf("the stopping screen lacks the unset-variable line and detail:\n%s", s)
			}
			for _, bad := range []string{"puts the previous version back", "undoing"} {
				if strings.Contains(s, bad) {
					t.Errorf("the stopping screen holds %q:\n%s", bad, s)
				}
			}
		})
		t.Run(c.name+", variable yes", func(t *testing.T) {
			finishRollback378(t, "yes", true)
			r, _, _ := stopping378(t, resumeLine375(resumeBackup375), false, c.events...)
			s := runScreen(r)
			if !strings.Contains(flat(s), stoppingUpdate376) || !strings.Contains(flat(s), resumedDetailYes378) {
				t.Errorf("the stopping screen lacks the set-variable line and detail:\n%s", s)
			}
			if strings.Contains(s, "undoing") {
				t.Errorf("the stopping screen says undoing:\n%s", s)
			}
		})
	}
}

func TestUpdateV0311_ARollbackEventOnAResumedRunIsHeldAsToday(t *testing.T) {
	for _, v := range []struct {
		value string
		set   bool
	}{{"", false}, {"yes", true}} {
		finishRollback378(t, v.value, v.set)
		r, _, _ := stopping378(t, resumeLine375(resumeBackup375), false, hostDone, composeValidated, appStarting, rollbackRunning)
		s := flat(runScreen(r))
		if !strings.Contains(s, finishingRollback376) || !strings.Contains(s, rollbackDetail376) {
			t.Errorf("variable %q: the rollback hold is not shown:\n%s", v.value, runScreen(r))
		}
	}
}

// Guard: a fresh update keeps today's lines whatever the variable says.
func TestUpdateV0311_AFreshUpdatePastTheCommitKeepsTodaysStoppingWords(t *testing.T) {
	finishRollback378(t, "yes", true)
	r, _, _ := stopping378(t, planBase375, false, hostDone, composeValidated)
	s := flat(runScreen(r))
	if !strings.Contains(s, committedDetail376) || strings.Contains(s, "stops without restoring") || strings.Contains(s, "may put the previous version back") {
		t.Errorf("a fresh update's stopping screen changed:\n%s", runScreen(r))
	}
	r, _, _ = stopping378(t, planBase375, false, hostDone)
	if !strings.Contains(flat(runScreen(r)), undoingLine) {
		t.Errorf("a fresh update before the commit lost its line:\n%s", runScreen(r))
	}
}

func TestUpdateV0311_AForcedStopOnAResumedRunSaysItMayNotBeRunningAndToCarryOn(t *testing.T) {
	finishRollback378(t, "", false)
	for _, events := range [][]any{{hostDone}, {hostDone, composeValidated}} {
		r, _, _ := stopping378(t, resumeLine375(resumeBackup375), false, events...)
		r, cmd := runUpdate(t, r, engineStoppedMsg{forced: true})
		if !isQuit(cmd) {
			t.Fatal("a forced stop outside a hold did not end the run")
		}
		for _, want := range []string{"still working", "carry on with the update"} {
			if !strings.Contains(r.exitNote, want) {
				t.Errorf("the exit note %q lacks %q", r.exitNote, want)
			}
		}
		for _, bad := range []string{"undoing", "open Repair"} {
			if strings.Contains(r.exitNote, bad) {
				t.Errorf("the exit note %q holds %q", r.exitNote, bad)
			}
		}
	}
}

// The grace on a resumed run is the after-commit one even with no commit
// event: the earlier run may be past it.
func TestUpdateV0311_AResumedRunWithNoCommitEventGetsTheAfterCommitGrace(t *testing.T) {
	finishRollback378(t, "", false)
	t.Setenv(composeUpBoundEnv, "")
	shortenStopGrace(t, 40*time.Millisecond)
	old := stopGraceAfterCommit
	stopGraceAfterCommit = 20 * time.Second
	t.Cleanup(func() { stopGraceAfterCommit = old })

	r, s, cmd := stopping378(t, resumeLine375(resumeBackup375), false, hostDone)
	r, stopped, quit := settleStopWithin(t, r, cmd, 25*stopGrace)
	if quit || (stopped != nil && stopped.forced) {
		t.Fatal("the resumed run was given up on within 25 times the short grace")
	}
	if closed(s.Done(), 100*time.Millisecond) {
		t.Fatal("the installer was killed within 25 times the short grace")
	}
	if r.state != runStopping {
		t.Errorf("state = %v, want runStopping", r.state)
	}
}

// Guard: a fresh run before the commit keeps the short grace.
func TestUpdateV0311_AFreshRunBeforeTheCommitKeepsTheShortGrace(t *testing.T) {
	t.Setenv(composeUpBoundEnv, "")
	shortenStopGrace(t, 40*time.Millisecond)
	old := stopGraceAfterCommit
	stopGraceAfterCommit = 20 * time.Second
	t.Cleanup(func() { stopGraceAfterCommit = old })

	r, _, cmd := stopping378(t, planBase375, false, hostDone)
	_, stopped, quit := settleStopWithin(t, r, cmd, 25*stopGrace)
	if stopped == nil || !stopped.forced || !quit {
		t.Errorf("a fresh run before the commit was not forced within the short grace (stopped %v, quit %v)", stopped, quit)
	}
}

// --- 4: containers=unknown -----------------------------------------------------------

func rollbackWith378(containers string) string {
	return "update rollback result=incomplete files=restored containers=" + containers + " data=unchanged backup=" + backupFile376
}

func TestUpdateV0311_ContainersUnknownDoesNotSayOrbitIsStopped(t *testing.T) {
	_, s := updateRun378(t, 80, 30, planBase375, false, rollbackIncomplete376Msgs(t, rollbackWith378("unknown"), true)...)
	const want = "The update to v0.3.11 failed and couldn't be fully put back. Orbit's containers may still be running."
	if !strings.Contains(flat(s), want) {
		t.Errorf("the sentence is missing:\n%s", s)
	}
	var text []string
	for _, r := range rowsOf(s) {
		text = append(text, textOf(r))
	}
	if !strings.Contains(strings.Join(text, " "), "files put back · containers not known to be stopped · data unchanged") {
		t.Errorf("the what-stands row is missing:\n%s", s)
	}
	if strings.Contains(s, "is stopped") {
		t.Errorf("the screen says Orbit is stopped:\n%s", s)
	}
	if !lowsCHasBox(s) || !strings.Contains(flat(s), step4b376) {
		t.Errorf("the command box and next step (section 4b) are missing:\n%s", s)
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Copy command,Open Repair,Menu,Exit" {
		t.Errorf("rows = %q, want Copy command, Open Repair, Menu, Exit", got)
	}
}

func TestUpdateV0311_NotPutBackSentenceEndsByWhatTheInstallerSaidAboutContainers(t *testing.T) {
	for _, c := range []struct{ containers, want, not string }{
		{"stopped", "The update to v0.3.11 failed and couldn't be fully put back. Orbit is stopped.", "may still be running"},
		{"previous", "The update to v0.3.11 failed and couldn't be fully put back.", "Orbit is stopped"},
	} {
		t.Run(c.containers, func(t *testing.T) {
			_, s := updateRun378(t, 80, 30, planBase375, false, rollbackIncomplete376Msgs(t, rollbackWith378(c.containers), true)...)
			if !strings.Contains(flat(s), c.want) {
				t.Errorf("the sentence is missing:\n%s", s)
			}
			if strings.Contains(s, c.not) {
				t.Errorf("the screen holds %q:\n%s", c.not, s)
			}
		})
	}
	// "previous" ends at "put back.": nothing about the containers follows.
	_, s := updateRun378(t, 80, 30, planBase375, false, rollbackIncomplete376Msgs(t, rollbackWith378("previous"), true)...)
	if strings.Contains(flat(s), "put back. Orbit") {
		t.Errorf("a containers clause follows the sentence for containers=previous:\n%s", s)
	}
}

func TestUpdateV0311_ContainersUnknownWithNoPlanLeavesTheVersionsOut(t *testing.T) {
	_, s := updateRun378(t, 80, 30, "", false, rollbackIncomplete376Msgs(t, rollbackWith378("unknown"), true)...)
	if !strings.Contains(flat(s), "The update failed and couldn't be fully put back. Orbit's containers may still be running.") {
		t.Errorf("the no-plan sentence is wrong:\n%s", s)
	}
}

// --- 5: a plan run that finds an interrupted rollback ----------------------------------

const (
	finishCmd378  = "ORBIT_FINISH_ROLLBACK=yes ./update.sh"
	earlier378    = "An earlier update failed, and putting the previous version back was interrupted. Nothing was changed just now."
	cannotGo378   = "The update can't go ahead yet. Nothing was changed just now."
	warnYes378    = "The command below finishes putting it back. It restores the backup that update took: anything Orbit stored after that backup was taken is lost."
	warnNo378     = "The command below finishes putting it back. No backup is restored."
	repairEvent78 = "phase=backup component=backup state=failed reason=failure action=repair elapsed=1s recovery=command"
)

func planCmdMsgs378(t *testing.T, cmd, event string, stderr ...string) []any {
	t.Helper()
	if len(stderr) == 0 {
		stderr = []string{"Orbit installer: an earlier update in this folder, to v0.3.11, failed, and putting the previous version back was interrupted."}
	}
	return []any{rawLine376("recovery-command: " + cmd), parsedEvent(t, event), exit1(stderr...)}
}

func TestUpdateV0311_APlanRunThatFindsAnInterruptedRollbackShowsTheCommandAndTheLoss(t *testing.T) {
	r, s := updateRun378(t, 80, 30, "", true, planCmdMsgs378(t, finishCmd378, repairEvent78)...)
	if !strings.Contains(flat(s), earlier378) {
		t.Errorf("the sentence is missing:\n%s", s)
	}
	rows := rowsOf(s)
	warn := rowIndex375(rows, "anything Orbit stored after that backup was taken is lost")
	top, inst := rowIndex375(rows, "╭"), rowIndex375(rows, "Orbit installer:")
	if warn < 0 || top < 0 || inst < 0 || !(inst < warn && warn == top-1) {
		t.Errorf("want the installer's lines, then the warning directly above the box (installer %d, warning %d, box %d):\n%s", inst, warn, top, s)
	}
	if !strings.Contains(flat(s), warnYes378) {
		t.Errorf("the warning is wrong:\n%s", s)
	}
	if !strings.Contains(flat(s), finishCmd378) || !strings.Contains(flat(s), stepRunThen378) {
		t.Errorf("the box or its step is missing:\n%s", s)
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Copy command,Update again,Menu,Exit" {
		t.Errorf("rows = %q, want Copy command, Update again, Menu, Exit", got)
	}
	for _, bad := range []string{"stage:", "were changed", "Open Repair", "backup kept at"} {
		if strings.Contains(s, bad) {
			t.Errorf("the screen holds %q:\n%s", bad, s)
		}
	}
	if copied := groupBDecodeClip(t, lowsCPressEnterOnCopy(t, r, 80, 30)); copied != finishCmd378 {
		t.Errorf("Copy command copied %q, want the raw command %q", copied, finishCmd378)
	}
}

func TestUpdateV0311_ThePlainUpdateShCommandRestoresNothingAndSaysSo(t *testing.T) {
	_, s := updateRun378(t, 80, 30, "", true, planCmdMsgs378(t, "./update.sh", repairEvent78)...)
	if !strings.Contains(flat(s), earlier378) || !strings.Contains(flat(s), warnNo378) {
		t.Errorf("the sentence or the no-restore warning is missing:\n%s", s)
	}
	if strings.Contains(s, "lost") {
		t.Errorf("a loss is named for a command that restores nothing:\n%s", s)
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Copy command,Update again,Menu,Exit" {
		t.Errorf("rows = %q, want Copy command, Update again, Menu, Exit", got)
	}
	for _, bad := range []string{"stage:", "were changed", "Open Repair"} {
		if strings.Contains(s, bad) {
			t.Errorf("the screen holds %q:\n%s", bad, s)
		}
	}
}

func TestUpdateV0311_TheWarningBoxAndRowsAllFitWithTwelveLongInstallerLines(t *testing.T) {
	var many []string
	for i := 0; i < 12; i++ {
		many = append(many, "Orbit installer: line "+strings.Repeat("x", 60+i))
	}
	_, s := updateRun378(t, 80, 24, "", true, planCmdMsgs378(t, finishCmd378, repairEvent78, many...)...)
	if got := len(rowsOf(s)); got > 24 {
		t.Errorf("the screen is %d rows, want at most 24:\n%s", got, s)
	}
	for _, want := range []string{earlier378, warnYes378, finishCmd378, stepRunThen378} {
		if !strings.Contains(flat(s), want) {
			t.Errorf("%q gave way on 24 rows:\n%s", want, s)
		}
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Copy command,Update again,Menu,Exit" {
		t.Errorf("rows = %q, want Copy command, Update again, Menu, Exit", got)
	}
}

// 5c: any other plan-run refusal that ends action=repair.
func TestUpdateV0311_AnyOtherPlanRunRepairRefusalSaysItCannotGoAheadYet(t *testing.T) {
	for _, cmd := range []string{
		"bash scripts/repair.sh --check",
		"bash scripts/restore.sh --recover",
		"./update.sh --other",
		"ORBIT_FINISH_ROLLBACK=1 ./update.sh",
	} {
		t.Run(cmd, func(t *testing.T) {
			_, s := updateRun378(t, 80, 30, "", true, planCmdMsgs378(t, cmd, repairEvent78)...)
			if !strings.Contains(flat(s), cannotGo378) {
				t.Errorf("the sentence is missing:\n%s", s)
			}
			if !strings.Contains(flat(s), cmd) || !strings.Contains(flat(s), stepRunThen378) {
				t.Errorf("the box or its step is missing:\n%s", s)
			}
			if got := screenLabels(s); strings.Join(got, ",") != "Copy command,Open Repair,Menu,Exit" {
				t.Errorf("rows = %q, want Copy command, Open Repair, Menu, Exit", got)
			}
			if !strings.Contains(s, "stage:") {
				t.Errorf("the stage line is missing:\n%s", s)
			}
			for _, bad := range []string{"were changed", "finishes putting it back", "An earlier update failed"} {
				if strings.Contains(s, bad) {
					t.Errorf("the screen holds %q:\n%s", bad, s)
				}
			}
		})
	}
}

func TestUpdateV0311_APlanRunRepairRefusalWithNoCommandSaysToDoWhatTheLinesSay(t *testing.T) {
	_, s := updateRun378(t, 80, 30, "", true,
		parsedEvent(t, "phase=backup component=backup state=failed reason=failure action=repair elapsed=1s"),
		exit1("Orbit installer: the backup folder is not usable."))
	if !strings.Contains(flat(s), cannotGo378) || !strings.Contains(flat(s), "do what the lines above say in a terminal, then choose Update again") {
		t.Errorf("the sentence or the no-command step is missing:\n%s", s)
	}
	if lowsCHasBox(s) || hasRow(s, "Copy command") || strings.Contains(s, "were changed") {
		t.Errorf("a box, a Copy row or the old sentence is shown:\n%s", s)
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Open Repair,Menu,Exit" {
		t.Errorf("rows = %q, want Open Repair, Menu, Exit", got)
	}
}

// With a rollback event the run is not the interrupted-rollback case.
func TestUpdateV0311_ARollbackEventMeansItIsNotTheInterruptedRollbackScreen(t *testing.T) {
	msgs := append([]any{rollbackRunning}, planCmdMsgs378(t, finishCmd378, repairEvent78)...)
	_, s := updateRun378(t, 80, 30, "", true, msgs...)
	if strings.Contains(s, "An earlier update failed") {
		t.Errorf("a run that began a rollback is shown as an interrupted earlier one:\n%s", s)
	}
}

// 5d: a plan run ending action=retry with a command.
func TestUpdateV0311_APlanRunRetryWithACommandSaysItCannotGoAheadYet(t *testing.T) {
	const cmd = "ORBIT_VERSION=v0.3.12 ./update.sh"
	_, s := updateRun378(t, 80, 30, "", true,
		planCmdMsgs378(t, cmd, "phase=backup component=backup state=failed reason=failure action=retry elapsed=1s recovery=command")...)
	if !strings.Contains(flat(s), cannotGo378) {
		t.Errorf("the sentence is missing:\n%s", s)
	}
	rows := rowsOf(s)
	top, step := rowIndex375(rows, "╭"), rowIndex375(rows, stepRunThen378)
	if top < 0 || !strings.Contains(flat(s), cmd) || step < top {
		t.Errorf("want the command in a box with the step under it (box %d, step %d):\n%s", top, step, s)
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Copy command,Update again,Menu,Exit" {
		t.Errorf("rows = %q, want Copy command, Update again, Menu, Exit", got)
	}
	if strings.Contains(s, "were changed") || strings.Contains(s, "finishes putting it back") {
		t.Errorf("an older or interrupted-rollback sentence is shown:\n%s", s)
	}
}

// --- 6: sizes ------------------------------------------------------------------------

func TestUpdateV0311_FiguresAreTheInstallersBinaryUnitsWithOneDecimal(t *testing.T) {
	s := planScreen375(t, 80, 26, planBase375, opts375{})
	if rowIndex375(rowsOf(s), "Backup to   /srv/orbit/backups  (needs about 1.2 GB; 48.0 GB free)") < 0 {
		t.Errorf("the Backup row is not in the installer's units:\n%s", s)
	}
}

func TestUpdateV0311_NeedsRoundsUpAndFreeRoundsDown(t *testing.T) {
	line := plan375("rollback-room=yes", "rollback-room=no", "free=51539607552", "free=1288490188") + " rollback-needs=2576980377"
	s := planScreen375(t, 80, 30, line, opts375{})
	if rowIndex375(rowsOf(s), "(needs about 1.2 GB; 1.1 GB free)") < 0 {
		t.Errorf("the Backup row is not `needs about 1.2 GB; 1.1 GB free`:\n%s", s)
	}
	if text, _ := fifthLine375(t, s, lastBackupRow375(t, s)); text != "If the update had to be rolled back, about 1.3 GB more would be needed here; the rollback would then stop and say what to do instead." {
		t.Errorf("the fifth line reads %q, want `about 1.3 GB more`:\n%s", text, s)
	}
}

func TestUpdateV0311_AFigureAloneIsStillShownInTheNewUnits(t *testing.T) {
	s := planScreen375(t, 80, 26, plan375("free=51539607552", "free=unknown"), opts375{})
	if rowIndex375(rowsOf(s), "Backup to   /srv/orbit/backups  (needs about 1.2 GB)") < 0 {
		t.Errorf("needs alone is wrong:\n%s", s)
	}
	s = planScreen375(t, 80, 26, plan375("needs=1288490188", "needs=unknown"), opts375{})
	if rowIndex375(rowsOf(s), "Backup to   /srv/orbit/backups  (48.0 GB free)") < 0 {
		t.Errorf("free alone is wrong:\n%s", s)
	}
}

func TestUpdateV0311_TheEdgesOfTheUnits(t *testing.T) {
	for _, c := range []struct{ name, line, want string }{
		{"one byte needs 0.1 MB", plan375("needs=1288490188", "needs=1"), "needs about 0.1 MB"},
		{"free just under a GB rounds down", plan375("free=51539607552", "free=1073741823"), "1023.9 MB free"},
		{"exactly a GB", plan375("needs=1288490188", "needs=1073741824"), "needs about 1.0 GB"},
		{"fifty megabytes", plan375("needs=1288490188", "needs=52428800"), "needs about 50.0 MB"},
		{"the largest figure does not overflow", plan375("free=51539607552", "free=999999999999999999"), "GB free"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := planScreen375(t, 120, 30, c.line, opts375{})
			if !strings.Contains(flat(s), c.want) {
				t.Errorf("the screen lacks %q:\n%s", c.want, s)
			}
			for _, bad := range []string{"kB", "unknown"} {
				if strings.Contains(s, bad) {
					t.Errorf("the screen holds %q:\n%s", bad, s)
				}
			}
		})
	}
}

func TestUpdateV0311_AWideDetailBreaksAtTheSemicolonAt50WithNoFigureCut(t *testing.T) {
	// needs rounds up to 1023.9 MB; free rounds down to 1023.9 MB: the
	// detail is 38 cells, wider than the value column at 50.
	line := plan375("needs=1288490188", "needs=1073636966", "free=51539607552", "free=1073741823")
	s := planScreen375(t, 50, 30, line, opts375{})
	rows := rowsOf(s)
	i := rowIndex375(rows, "needs about 1023.9 MB")
	j := rowIndex375(rows, "1023.9 MB free")
	if i < 0 || j < 0 {
		t.Fatalf("a figure is cut or missing at 50 columns:\n%s", s)
	}
	if j != i+1 && j != i {
		t.Errorf("the second half is on row %d, want directly under the first (row %d):\n%s", j, i, s)
	}
	f := rowIndex375(rows, "Folder ")
	base := col375(rows[f], "Folder") + 12
	if j == i+1 && col375(rows[j], "1023.9 MB") != base {
		t.Errorf("the second detail row starts at column %d, want the value column %d:\n%s", col375(rows[j], "1023.9 MB"), base, s)
	}
	for _, r := range rows {
		if w := lipgloss.Width(textOf(r)); w > 46 {
			t.Errorf("a row's text is %d cells, want at most 46: %q", w, r)
		}
	}
}

// --- 7: measuring --------------------------------------------------------------------

var (
	backupWaiting378 = ev("backup", "backup", "waiting", "backup-space", "check")
	backupMeasuring  = ev("backup", "backup", "running", "backup-space", "check")
)

func TestUpdateV0311_WhileMeasuringTheStageWordIsCheckingRoom(t *testing.T) {
	for _, e := range []engine.EventMsg{backupChecking, backupWaiting378, backupMeasuring} {
		c := testConsole().observeEvent(e.Event)
		if got := c.stageWord(); got != "Checking room for the backup" {
			t.Errorf("state %s: stage word = %q, want Checking room for the backup", e.Event.State, got)
		}
		if s := ansi.Strip(c.view(80, 26)); !strings.Contains(s, "backup checking room") && e.Event.State != "running" {
			t.Errorf("state %s: no `backup checking room` entry:\n%s", e.Event.State, s)
		}
	}
	c := testConsole().observeEvent(backupChecking.Event).observeEvent(backupWaiting378.Event)
	if got := c.stageWord(); got != "Checking room for the backup" {
		t.Errorf("after starting then waiting the stage word is %q", got)
	}
}

func TestUpdateV0311_TheBackupPointEndsTheCheckingRoomWord(t *testing.T) {
	c := testConsole().observeEvent(backupChecking.Event).observeEvent(backupTaking.Event)
	if got := c.stageWord(); got != "Backing up" {
		t.Errorf("after backup-point the stage word is %q, want Backing up", got)
	}
	c = testConsole().observeEvent(backupChecking.Event).observeEvent(ev("assets", "assets", "running", "assets-fetch", "fetch").Event)
	if got := c.stageWord(); got != "Fetching deployment assets" {
		t.Errorf("after a later phase the stage word is %q", got)
	}
}

func TestUpdateV0311_ARollbackOutranksCheckingRoom(t *testing.T) {
	c := testConsole().observeEvent(backupChecking.Event).observeEvent(rollbackRunning.Event)
	if got := c.stageWord(); got != "Rolling back" {
		t.Errorf("stage word = %q, want Rolling back", got)
	}
}

func TestUpdateV0311_AMeasuringRefusalOnAPlanRunStopsAtCheckingRoomWithServicesNotChanged(t *testing.T) {
	_, s := updateRun378(t, 80, 26, "", true,
		hostDone, backupChecking, backupWaiting378,
		ev("backup", "backup", "failed", "backup-space", "retry"),
		exit1("Orbit installer: Not enough room for the backup."))
	for _, want := range []string{stopUpdateNotChanged, "stage: Checking room for the backup"} {
		if !strings.Contains(flat(s), want) {
			t.Errorf("the stopped screen lacks %q:\n%s", want, s)
		}
	}
	if got := screenLabels(s); !strings.Contains(strings.Join(got, ","), "Update again") {
		t.Errorf("rows = %q, want Update again", got)
	}
}

// A refusal while measuring on a resumed apply run is section 2's screen.
func TestUpdateV0311_AMeasuringStopOnAResumedApplyRunIsTheResumedScreen(t *testing.T) {
	finishRollback378(t, "", false)
	_, s := updateRun378(t, 80, 26, resumeLine375(resumeBackup375), false,
		hostDone, backupChecking, ev("backup", "backup", "failed", "backup-space", "retry"), exit1("Orbit installer: Not enough room for the backup."))
	if !strings.Contains(flat(s), sentenceResumed378) || strings.Contains(s, "were not changed") {
		t.Errorf("the resumed sentence is missing:\n%s", s)
	}
	if !strings.Contains(s, "stage: Checking room for the backup") {
		t.Errorf("the stage line is wrong:\n%s", s)
	}
}

// --- the bug fix: a stop while measuring is not held --------------------------------

func TestUpdateV0311_AStopWhileMeasuringIsNotHeld(t *testing.T) {
	for _, run := range []struct {
		name     string
		planRun  bool
		planLine string
	}{
		{"plan run", true, ""},
		{"apply run", false, planBase375},
	} {
		for _, e := range []engine.EventMsg{backupChecking, backupWaiting378} {
			t.Run(run.name+" "+e.Event.State, func(t *testing.T) {
				r, s, _ := stopping378(t, run.planLine, run.planRun, hostDone, e)
				screenText := flat(runScreen(r))
				if strings.Contains(screenText, finishingBackup376) || strings.Contains(screenText, backupDetail376) {
					t.Errorf("a stop while measuring is held:\n%s", runScreen(r))
				}
				if !strings.Contains(screenText, stoppingUpdate376) || !strings.Contains(screenText, undoingLine) {
					t.Errorf("the stopping screen is not today's default:\n%s", runScreen(r))
				}
				var cmd tea.Cmd
				r, cmd = runUpdate(t, r, ctrlC())
				if !isQuit(cmd) {
					t.Errorf("a second Ctrl-C did not end an unheld stop:\n%s", runScreen(r))
				}
				if !closed(s.Done(), 3*time.Second) {
					t.Error("the installer was not killed by the second Ctrl-C")
				}
			})
		}
	}
}

func TestUpdateV0311_TheGraceTimerEndsAStopWhileMeasuring(t *testing.T) {
	for _, planRun := range []bool{true, false} {
		shortenStopGrace(t, 50*time.Millisecond)
		line := planBase375
		if planRun {
			line = ""
		}
		r, _, cmd := stopping378(t, line, planRun, hostDone, backupChecking)
		_, stopped, quit := settleStopWithin(t, r, cmd, 800*time.Millisecond)
		if stopped == nil || !stopped.forced || !quit {
			t.Errorf("plan run %v: the grace timer did not end the stop (stopped %v, quit %v)", planRun, stopped, quit)
		}
	}
}

// Guard: the stop from backup-point until the backup ends is still held,
// also when the measuring events came first.
func TestUpdateV0311_AStopFromTheBackupPointIsStillHeld(t *testing.T) {
	for _, events := range [][]any{
		{hostDone, backupChecking, backupTaking},
		{hostDone, backupChecking, backupWaiting378, backupTaking},
	} {
		r, s, _ := stopping378(t, planBase375, false, events...)
		if st := flat(runScreen(r)); !strings.Contains(st, finishingBackup376) || !strings.Contains(st, backupDetail376) {
			t.Errorf("the backup hold is not shown:\n%s", runScreen(r))
		}
		var cmd tea.Cmd
		r, cmd = runUpdate(t, r, ctrlC())
		if isQuit(cmd) || r.state != runStopping || closed(s.Done(), 200*time.Millisecond) {
			t.Errorf("a second Ctrl-C ended the held backup")
		}
	}
}

// A measuring event that arrives after the backup point does not end the
// backup: the hold stays, so a stop cannot cut the backup short, and the
// stage word stays Backing up.
func TestUpdateV0311_ALateMeasuringEventDoesNotReleaseTheBackupHold(t *testing.T) {
	for _, late := range []engine.EventMsg{backupChecking, backupWaiting378, backupMeasuring} {
		t.Run(late.Event.State, func(t *testing.T) {
			c := testConsole().observeEvent(backupChecking.Event).observeEvent(backupTaking.Event).observeEvent(late.Event)
			if got := c.stageWord(); got != "Backing up" {
				t.Errorf("stage word = %q, want Backing up", got)
			}
			r, s, _ := stopping378(t, planBase375, false, hostDone, backupChecking, backupTaking, late)
			if st := flat(runScreen(r)); !strings.Contains(st, finishingBackup376) || !strings.Contains(st, backupDetail376) {
				t.Errorf("the backup hold is not shown:\n%s", runScreen(r))
			}
			var cmd tea.Cmd
			r, cmd = runUpdate(t, r, ctrlC())
			if isQuit(cmd) || r.state != runStopping || closed(s.Done(), 200*time.Millisecond) {
				t.Errorf("a second Ctrl-C ended the held backup")
			}
		})
	}
}

// An apply run can be the one that finds the interrupted rollback: that
// refusal changed nothing either, so it is the same screen, and the command
// is never shown without what it costs.
func TestUpdateV0311_AnApplyRunThatFindsAnInterruptedRollbackShowsTheLossToo(t *testing.T) {
	finishRollback378(t, "", false)
	for _, plan := range []string{planBase375, resumeLine375(resumeBackup375)} {
		for cmd, warning := range map[string]string{finishCmd378: warnYes378, "./update.sh": warnNo378} {
			r, s := updateRun378(t, 80, 30, plan, false, planCmdMsgs378(t, cmd, repairEvent78)...)
			if !strings.Contains(flat(s), earlier378) || !strings.Contains(flat(s), stepRunThen378) {
				t.Errorf("%s: the sentence or the step is missing:\n%s", cmd, s)
			}
			rows := rowsOf(s)
			last := strings.Fields(warning)
			warn, top := rowIndex375(rows, last[len(last)-1]), rowIndex375(rows, "╭")
			if !strings.Contains(flat(s), warning) || top < 0 || warn < 0 || warn >= top {
				t.Errorf("%s: want the warning above the box (warning %d, box %d):\n%s", cmd, warn, top, s)
			}
			if got := screenLabels(s); strings.Join(got, ",") != "Copy command,Update again,Menu,Exit" {
				t.Errorf("%s: rows = %q, want Copy command, Update again, Menu, Exit", cmd, got)
			}
			if copied := groupBDecodeClip(t, lowsCPressEnterOnCopy(t, r, 80, 30)); copied != cmd {
				t.Errorf("Copy command copied %q, want %q", copied, cmd)
			}
		}
	}
}

// 5d with the command's own line lost: the step points at the installer's
// lines, since there is no box to point at.
func TestUpdateV0311_APlanRunRetryWhoseCommandWasLostStillSaysWhatToDo(t *testing.T) {
	_, s := updateRun378(t, 80, 30, "", true,
		parsedEvent(t, "phase=backup component=backup state=failed reason=failure action=retry elapsed=1s recovery=command"),
		exit1("Orbit installer: the update can't start yet."))
	if !strings.Contains(flat(s), cannotGo378) || !strings.Contains(flat(s), "do what the lines above say in a terminal, then choose Update again") {
		t.Errorf("the sentence or the step is missing:\n%s", s)
	}
	if lowsCHasBox(s) || hasRow(s, "Copy command") {
		t.Errorf("a box or a Copy row is shown with no command to copy:\n%s", s)
	}
}

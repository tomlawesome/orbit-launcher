package ui

// #400: Update meets a plan that ends forward=yes (a fresh install over an
// unfinished update, started in a terminal), and a plan-only refusal that
// can never be cleared from the launcher. Written from the issue alone.
//
// These tests do not use engine.UpdatePlan.Forward: they look at what the
// person sees and at which engine runs were started.

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
)

const (
	fwdSentence400   = "An earlier update was started in a terminal and did not finish. Nothing was changed just now."
	fwdStep400       = "run ./update.sh from the folder in a terminal to finish it; the previous version can't be put back"
	retryStep400     = "if you have done what the lines above say and Update again says the same, run ./update.sh from the folder in a terminal"
	planOnlyText400  = "Orbit installer: an earlier update in this folder did not finish, and its record's fields cannot be used, so nothing was touched. A plan-only run records nothing: run the update itself, which records the reason for Repair."
	backupRetry400   = "phase=backup component=backup state=failed reason=failure action=retry"
	todaysNoCmdStep  = "do what the lines above say in a terminal, then choose Update again"
	putsBackPhrase   = "puts the old version back"
	signInScreen400  = "How will people sign in?"
	confirmPrompt400 = "Start the update?"
)

// fwd400 is the plan line of a forward update: base with each old=new pair
// applied, then the trailing fields.
func fwd400(trailing string, pairs ...string) string {
	return plan375(pairs...) + trailing
}

var (
	// The database is down: the three counts are empty.
	fwdDown400 = fwd400(" rollback-needs= missing-config= forward=yes", "needs=1288490188", "needs=", "free=51539607552", "free=")
	// The database is up: real figures.
	fwdUp400 = fwd400(" rollback-needs=2576980376 missing-config= forward=yes")
	// Settings are missing (none are to be collected).
	fwdMissing400 = fwd400(" rollback-needs=2576980376 missing-config=OIDC_ISSUER%20APP_URL forward=yes")
	// The target release is not usable.
	fwdNone400 = fwd400(" rollback-needs= missing-config= forward=yes", "needs=1288490188", "needs=", "free=51539607552", "free=", "to=v0.3.11", "to=none")
)

// startForward400 is startPlan375 that also looks at every screen on the
// way for the words a forward plan must never show.
func startForward400(t *testing.T, w, h int, sc updateScript375) (UpdateModel, *sink, string) {
	t.Helper()
	probe := probe375(t)
	installScriptAt(t, sc.body())
	return driveForwardModel400(t, w, h, probe)
}

func driveForwardModel400(t *testing.T, w, h int, probe string) (UpdateModel, *sink, string) {
	t.Helper()
	dir := t.TempDir()
	d := &deploy.Deployment{TargetDir: dir, AppURL: "https://mail.example.com", Image: recordedImage}
	m := NewUpdateModel(d, dir, "v9.9.9")
	// prepareConfig is the seam that would open the guided configuration
	// for missing settings; a forward plan must never reach it.
	m.seams = engineRunSeams{detect: fakeDetect("https://mail.example.com"), prepareConfig: planned(true, false)}
	s := newSink()
	m.send = s.Send
	m, _ = updateAs(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	never := []string{confirmPrompt400, putsBackPhrase, signInScreen400}
	m = driveWatchingUntil(t, m, m.Init(), never, planDone375, s)
	return m, s, probe
}

// checkStopped400 is what every forward screen must be.
func checkStopped400(t *testing.T, m UpdateModel, probe, sentence string) string {
	t.Helper()
	s := screen(m)
	if m.state == updateStatePlanned || m.run.planReady {
		t.Fatalf("the plan was reported ready (state %v, planReady %v):\n%s", m.state, m.run.planReady, s)
	}
	if m.run.state == runConfigSignInMode {
		t.Fatalf("the guided configuration was opened:\n%s", s)
	}
	if !runEnded(m) {
		t.Fatalf("no stopped screen (run state %v):\n%s", m.run.state, s)
	}
	// The plan's release is not the one that update was for.
	for _, bad := range []string{"v0.3.11", confirmPrompt400, putsBackPhrase, signInScreen400, "already up to date", "Yes"} {
		if strings.Contains(flat(s), bad) {
			t.Errorf("the screen holds %q:\n%s", bad, s)
		}
	}
	if !strings.Contains(flat(s), sentence) {
		t.Errorf("the sentence %q is missing:\n%s", sentence, s)
	}
	if !strings.Contains(flat(s), fwdStep400) {
		t.Errorf("the next step %q is missing:\n%s", fwdStep400, s)
	}
	if got := screenLabels(s); strings.Join(got, ",") != "Update again,Menu,Exit" {
		t.Errorf("rows = %q, want Update again, Menu, Exit:\n%s", got, s)
	}
	lines := probeLines375(probe)
	if len(lines) != 1 || !strings.Contains(lines[0], "--plan") {
		t.Errorf("engine runs = %q, want the one plan run and no apply run", lines)
	}
	return s
}

func TestForward400_DatabaseDownStopsWithTheSentenceAndTheNextStep(t *testing.T) {
	m, _, probe := startForward400(t, 80, 30, planFile375(fwdDown400))
	checkStopped400(t, m, probe, fwdSentence400)
}

func TestForward400_DatabaseUpDoesNotOfferTheConfirmation(t *testing.T) {
	m, _, probe := startForward400(t, 80, 30, planFile375(fwdUp400))
	checkStopped400(t, m, probe, fwdSentence400)
}

func TestForward400_MissingConfigCollectsNothingAndStartsNothing(t *testing.T) {
	m, _, probe := startForward400(t, 80, 30, planFile375(fwdMissing400))
	s := checkStopped400(t, m, probe, fwdSentence400)
	for _, name := range []string{"OIDC_ISSUER", "APP_URL"} {
		if strings.Contains(s, name) {
			t.Errorf("the screen names the setting %s; none are collected:\n%s", name, s)
		}
	}
	if lines := probeLines375(probe + ".prompts"); len(lines) > 1 {
		t.Errorf("a second engine run was prepared: %q", lines)
	}
}

func TestForward400_NoUsableVersionLeavesTheVersionOut(t *testing.T) {
	m, _, probe := startForward400(t, 80, 30, planFile375(fwdNone400))
	s := checkStopped400(t, m, probe, fwdSentence400)
	if strings.Contains(flat(s), "none") {
		t.Errorf("the screen names a version that is not there:\n%s", s)
	}
}

// Whatever else the line says: a forward plan whose versions match is not
// the "already current" dead end either.
func TestForward400_SameFromAndToIsStillTheStoppedScreen(t *testing.T) {
	line := fwd400(" rollback-needs=2576980376 missing-config= forward=yes", "to=v0.3.11", "to=v0.3.9")
	m, _, probe := startForward400(t, 80, 30, planFile375(line))
	checkStopped400(t, m, probe, fwdSentence400)
}

func TestForward400_TheScreenFitsAt80x24(t *testing.T) {
	for name, line := range map[string]string{"down": fwdDown400, "up": fwdUp400, "missing": fwdMissing400, "none": fwdNone400} {
		t.Run(name, func(t *testing.T) {
			m, _, probe := startForward400(t, 80, 24, planFile375(line))
			s := checkStopped400(t, m, probe, fwdSentence400)
			if got := len(rowsOf(s)); got > 24 {
				t.Errorf("the screen is %d rows, want at most 24:\n%s", got, s)
			}
			noRowWiderThan375(t, s, 80)
		})
	}
}

// Update again from the stopped screen starts a fresh check; a normal plan
// then reaches the ordinary confirmation with nothing left over.
func TestForward400_UpdateAgainChecksAfreshAndANormalPlanReachesTheConfirmation(t *testing.T) {
	probe := probe375(t)
	counter := probe + ".count"
	body := fmt.Sprintf(`echo "$*|${ORBIT_CHANNEL-<unset>}" >> "$ORBIT_TEST_PROBE_OUT"
n=$(cat %[1]s 2>/dev/null || echo 0)
n=$((n+1))
echo $n > %[1]s
case " $* " in *" --plan "*)
if [ "$n" = 1 ]; then
printf '%%s\n' %[2]s
else
printf '%%s\n' %[3]s
fi
exit 0 ;;
esac
exit 0
`, shq375(counter), shq375(fwdDown400), shq375(planBase375))
	installScriptAt(t, body)
	m, s, _ := driveForwardModel400(t, 80, 30, probe)
	checkStopped400(t, m, probe, fwdSentence400)
	if got := caretLabel(screen(m)); got != "Update again" {
		t.Fatalf("the caret is on %q, want Update again", got)
	}
	m, cmd := updateAs(t, m, key(tea.KeyEnter))
	// cmd is run once, by the drive: isQuit would run it, and so the check.
	m = driveUntil(t, m, cmd, func(x tea.Model) bool {
		u := x.(UpdateModel)
		return u.state == updateStatePlanned || u.state == updateStateCurrent
	}, s)
	out := screen(m)
	if m.state != updateStatePlanned {
		t.Fatalf("the fresh plan did not reach the confirmation (state %v):\n%s", m.state, out)
	}
	for _, want := range []string{"Start the update?", "Folder      /srv/orbit", "Update to   v0.3.11", "Backup to   /srv/orbit/backups"} {
		if !strings.Contains(out, want) {
			t.Errorf("the confirmation lacks %q:\n%s", want, out)
		}
	}
	for _, stale := range []string{"did not finish", "started in a terminal", "can't be put back", "./update.sh"} {
		if strings.Contains(flat(out), stale) {
			t.Errorf("stale words %q from the first check are still shown:\n%s", stale, out)
		}
	}
	lines := probeLines375(probe)
	if len(lines) != 2 || !strings.Contains(lines[0], "--plan") || !strings.Contains(lines[1], "--plan") {
		t.Errorf("engine runs = %q, want two plan runs and no apply run", lines)
	}
}

// --- part 2: a plan-only refusal the launcher can never clear ----------------------------

func planOnlyRefusal400(t *testing.T, event string, planRun bool, extra ...any) string {
	t.Helper()
	msgs := append(append([]any{}, extra...), parsedEvent(t, event), exit1(planOnlyText400))
	_, s := updateRun378(t, 80, 24, "", planRun, msgs...)
	return s
}

func TestForward400_APlanOnlyRefusalWithNoCommandAddsTheTerminalStep(t *testing.T) {
	for name, event := range map[string]string{
		"with elapsed": backupRetry400 + " elapsed=1s",
	} {
		t.Run(name, func(t *testing.T) {
			s := planOnlyRefusal400(t, event, true)
			if !strings.Contains(flat(s), retryStep400) {
				t.Errorf("the next step %q is missing:\n%s", retryStep400, s)
			}
			if got := len(rowsOf(s)); got > 24 {
				t.Errorf("the screen is %d rows, want at most 24:\n%s", got, s)
			}
			if got := screenLabels(s); !strings.Contains(strings.Join(got, ","), "Update again") {
				t.Errorf("rows = %q, want Update again among them", got)
			}
		})
	}
}

// Every negative keeps today's words: the new step is not added.
func TestForward400_OtherRefusalsKeepTodaysWords(t *testing.T) {
	for name, tc := range map[string]struct {
		event   string
		planRun bool
		extra   []any
	}{
		"the same event in an apply run": {backupRetry400 + " elapsed=1s", false, nil},
		"a different phase":              {"phase=files component=backup state=failed reason=failure action=retry elapsed=1s", true, nil},
		"a different reason":             {"phase=backup component=backup state=failed reason=backup-failure action=retry elapsed=1s", true, nil},
		"a different action (abort)":     {"phase=backup component=backup state=failed reason=failure action=abort elapsed=1s", true, nil},
		"a different action (repair)":    {"phase=backup component=backup state=failed reason=failure action=repair elapsed=1s", true, nil},
		"the same event with a command": {backupRetry400 + " elapsed=1s recovery=command", true,
			[]any{rawLine376("recovery-command: ORBIT_VERSION=v0.3.12 ./update.sh")}},
	} {
		t.Run(name, func(t *testing.T) {
			s := planOnlyRefusal400(t, tc.event, tc.planRun, tc.extra...)
			if strings.Contains(flat(s), retryStep400) || strings.Contains(flat(s), "Update again says the same") {
				t.Errorf("the new step is shown:\n%s", s)
			}
		})
	}
}

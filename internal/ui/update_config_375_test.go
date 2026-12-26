package ui

// #375 review decisions (note 73041, points 2 and 3): the plan run and the
// apply run both run with machine prompts; settings the plan lists as
// missing are collected before the confirmation and held in the launcher;
// nothing is written to the deployment folder before Yes; on Yes the apply
// run's machine prompts are answered from the held answers.
//
// Names assumed (the builder implements exactly these):
//   - UpdateModel.held map[string]string: the answers the launcher holds,
//     field name (the prompt's `field=`) to value. The guided collection
//     fills it; tests set it directly on a model that is on the
//     confirmation, because driving the collection screens is covered by
//     the configcollect tests.
//   - The apply run answers `prompt field=<F> ...` lines on the engine's
//     stdout by writing the held value for F and a newline to the
//     installer's stdin, without leaving the console and without showing a
//     collection screen. A prompt for a field not held is not answered
//     that way: the run goes to the in-console collection
//     (runConfigCollect) for it.
//   - The stand-in script (updateScript375) logs ORBIT_CONFIGURE_PROMPTS,
//     one line per run, in "$ORBIT_TEST_PROBE_OUT.prompts".

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// folderSnapshot375 is every path under dir with its mode and content.
func folderSnapshot375(t *testing.T, dir string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		body := ""
		if !info.IsDir() {
			data, rerr := os.ReadFile(p)
			if rerr != nil {
				return rerr
			}
			body = string(data)
		}
		snap[rel] = info.Mode().String() + "|" + body + "|" + info.ModTime().String()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func assertSame375(t *testing.T, before, after map[string]string) {
	t.Helper()
	for p, v := range after {
		if b, ok := before[p]; !ok {
			t.Errorf("%q was written into the deployment folder", p)
		} else if b != v {
			t.Errorf("%q in the deployment folder was changed", p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			t.Errorf("%q was removed from the deployment folder", p)
		}
	}
}

// installedDir375 is a deployment folder holding a record, for a test to
// show is left alone.
func installedDir375(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env-orbit"), []byte("APP_URL=https://mail.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func fileLines375(path string) []string { return probeLines375(path) }

// 1: both runs carry machine prompts.
func TestUpdateConfig375_PlanAndApplyRunsBothCarryMachinePrompts(t *testing.T) {
	sc := planFile375(planBase375)
	// A line after the probe's, so the drive looks again before the sleep.
	sc.apply = []string{"phase=host component=host state=running reason=host-tools action=check elapsed=1s"}
	sc.hold = true
	m, s, probe := startPlan375(t, 80, 26, sc, opts375{})
	t.Cleanup(func() {
		if m.run.stream != nil {
			m.run.stream.Kill()
		}
	})
	m, cmd := updateAs(t, m, key(tea.KeyEnter))
	driveUntil(t, m, cmd, func(tea.Model) bool { return len(fileLines375(probe+".prompts")) >= 2 }, s)
	got := fileLines375(probe + ".prompts")
	if len(got) != 2 {
		t.Fatalf("the engine ran %d times, want plan then apply: %q", len(got), got)
	}
	for i, run := range []string{"plan run", "apply run"} {
		if got[i] != "machine" {
			t.Errorf("the %s saw ORBIT_CONFIGURE_PROMPTS=%q, want machine", run, got[i])
		}
	}
}

// 2: missing settings are collected before the confirmation, and nothing
// reaches the folder before Yes.
func TestUpdateConfig375_CollectingMissingSettingsWritesNothingToTheFolder(t *testing.T) {
	dir := installedDir375(t)
	before := folderSnapshot375(t, dir)
	line := planBase375 + " missing-config=ORBIT_BASE_URL%20OIDC_ISSUER"
	m, _, _ := startPlan375(t, 80, 26, planFile375(line), opts375{dir: dir, seams: engineRunSeams{prepareConfig: planned(true, false)}})
	if m.run.state != runConfigSignInMode {
		t.Fatalf("setup: not collecting (run state %v):\n%s", m.run.state, screen(m))
	}
	assertSame375(t, before, folderSnapshot375(t, dir))
	m, _ = updateAs(t, m, key(tea.KeyEsc))
	if o := m.Outcome(); !leftForMenu(o) {
		t.Errorf("outcome after Esc = %+v, want back to the menu", o)
	}
	assertSame375(t, before, folderSnapshot375(t, dir))
}

func TestUpdateConfig375_ChoosingNoAfterAnswersAreHeldLeavesTheFolderAsItWas(t *testing.T) {
	dir := installedDir375(t)
	before := folderSnapshot375(t, dir)
	m, _, _ := startPlan375(t, 80, 26, planFile375(planBase375), opts375{dir: dir})
	m.held = map[string]string{"ORBIT_BASE_URL": "https://mail.example.com", "OIDC_ISSUER": "https://id.example.com"}
	m, _ = updateAs(t, m, key(tea.KeyDown), key(tea.KeyEnter)) // No
	if o := m.Outcome(); !leftForMenu(o) {
		t.Fatalf("outcome after No = %+v, want back to the menu", o)
	}
	assertSame375(t, before, folderSnapshot375(t, dir))
}

// 3: the configuration-failure refusal on the plan run writes nothing and
// does not open the old guided path.
func TestUpdateConfig375_ARefusedPlanRunWritesNothingIntoTheFolder(t *testing.T) {
	dir := installedDir375(t)
	before := folderSnapshot375(t, dir)
	sc := updateScript375{
		plan:     []string{"phase=configuration component=configuration state=failed reason=configuration-failure action=retry elapsed=1s"},
		planExit: 1,
	}
	m, _, _ := startPlan375(t, 80, 26, sc, opts375{dir: dir, seams: engineRunSeams{prepareConfig: planned(true, false)}})
	s := screen(m)
	if m.run.state != runFailed || strings.Contains(s, "How will people sign in?") {
		t.Errorf("want today's refusal on the stopped screen, not guided configuration (run state %v):\n%s", m.run.state, s)
	}
	assertSame375(t, before, folderSnapshot375(t, dir))
}

// 4: the apply run's prompts are answered from the held answers.
const promptingApply375 = `
echo "prompt field=ORBIT_BASE_URL kind=url required=true attempt=1"
read -r a
echo "first:$a" >> "$ORBIT_TEST_PROBE_OUT.answers"
echo "prompt-accept field=ORBIT_BASE_URL"
echo "prompt field=OIDC_CLIENT_ID kind=text required=true attempt=1"
read -r b
echo "second:$b" >> "$ORBIT_TEST_PROBE_OUT.answers"
`

func TestUpdateConfig375_ApplyPromptsAreAnsweredFromTheHeldAnswers(t *testing.T) {
	sc := planFile375(planBase375)
	sc.applyShell = promptingApply375
	sc.hold = true
	m, s, probe := startPlan375(t, 80, 26, sc, opts375{})
	t.Cleanup(func() {
		if m.run.stream != nil {
			m.run.stream.Kill()
		}
	})
	m.held = map[string]string{"ORBIT_BASE_URL": "https://mail.example.com"}
	m, cmd := updateAs(t, m, key(tea.KeyEnter)) // Yes
	never := []string{"How will people sign in?"}
	m = driveWatchingUntil(t, m, cmd, never, func(tea.Model) bool { return len(fileLines375(probe+".answers")) >= 1 }, s)
	got := fileLines375(probe + ".answers")
	if len(got) < 1 || got[0] != "first:https://mail.example.com" {
		t.Fatalf("the installer was answered %q, want the held answer first", got)
	}
	if strings.Contains(screen(m), "ORBIT_BASE_URL") {
		t.Errorf("the collection screen is showing for a held setting:\n%s", screen(m))
	}
}

func TestUpdateConfig375_APromptForASettingNotHeldFallsBackToInConsoleCollection(t *testing.T) {
	sc := planFile375(planBase375)
	sc.applyShell = promptingApply375
	sc.hold = true
	m, s, probe := startPlan375(t, 80, 26, sc, opts375{})
	t.Cleanup(func() {
		if m.run.stream != nil {
			m.run.stream.Kill()
		}
	})
	m.held = map[string]string{"ORBIT_BASE_URL": "https://mail.example.com"}
	m, cmd := updateAs(t, m, key(tea.KeyEnter))
	m = driveQuiet(t, m, cmd, 1500*time.Millisecond, s)
	for _, line := range fileLines375(probe + ".answers") {
		if strings.HasPrefix(line, "second:") {
			t.Errorf("a setting that is not held was answered anyway: %q", line)
		}
	}
	if m.run.state != runConfigCollect {
		t.Errorf("run state = %v, want the in-console collection for the setting not held:\n%s", m.run.state, screen(m))
	}
}

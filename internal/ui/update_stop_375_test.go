package ui

// #375: stopping an Update apply run is the stop the person asked for,
// even when the installer, its input closed, answers with a prompt abort
// and then the configuration refusal. Assumed behaviour (builder to
// implement): once the run is stopping, a prompt-abort line and a
// `configuration-failure` terminal event neither open the guided
// configuration nor write .env-orbit, and the run ends exactly as the
// same stop does with no prompt open (the baseline in each test: the
// installer's DoneMsg alone, exit 130), in whichever order the abort,
// the refusal and the exit arrive. Also: Update again after a failed
// apply run keeps the held answers, and an empty
// ORBIT_LAUNCHER_INSTALL_SCRIPT_PATH counts as unset.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
	"github.com/tomlawesome/orbit-launcher/internal/engine"
)

type discardCloser375 struct{}

func (discardCloser375) Write(p []byte) (int, error) { return len(p), nil }
func (discardCloser375) Close() error                { return nil }

var (
	abortLine375    = engine.RawLineMsg{Text: "prompt-abort field=OIDC_CLIENT_ID"}
	refusalEvent375 = ev("configuration", "configuration", "failed", "configuration-failure", "retry")
)

// armStop375 is an Update apply run on a real stream, stopping the way
// how says: ctrl-c, esc-at-prompt, backup-hold or signal.
func armStop375(t *testing.T, how string) (engineRun, *engine.Stream) {
	t.Helper()
	s := stoppableStream(t, optionalWaitScript)
	r := startedRun(t, "update", engineRunSeams{detect: fakeDetect(stopSuccessURL)})
	r, _ = runUpdate(t, r, engineReadyMsg{stream: s, stdin: discardCloser375{}, cleanup: func() error { return nil }})
	if r.state != runStreaming {
		t.Fatalf("state = %v, want runStreaming", r.state)
	}
	switch how {
	case "ctrl-c":
		r, _ = runUpdate(t, r, ctrlC())
	case "backup-hold":
		r, _ = runUpdate(t, r, engineStreamMsg{msg: backupTaking})
		r, _ = runUpdate(t, r, ctrlC())
	case "signal":
		r, _ = runUpdate(t, r, SignalQuitMsg{Signal: syscall.SIGTERM})
	case "esc-at-prompt":
		r, _ = runUpdate(t, r, engineStreamMsg{msg: engine.RawLineMsg{Text: "prompt field=OIDC_CLIENT_ID kind=text required=true attempt=1"}})
		if r.state != runConfigCollect || !r.answering {
			t.Fatalf("setup: no prompt is open (state %v)", r.state)
		}
		r, _ = runUpdate(t, r, tea.KeyPressMsg{Code: tea.KeyEsc})
	default:
		t.Fatalf("unknown stop %q", how)
	}
	if r.state != runStopping {
		t.Fatalf("state after the stop = %v, want runStopping:\n%s", r.state, runScreen(r))
	}
	return r, s
}

type end375 struct {
	run    engineRun
	quit   bool
	screen string
}

// endStop375 feeds msgs to the stopping run (stream messages, the last
// of them its DoneMsg) and reports where it ended.
func endStop375(t *testing.T, r engineRun, msgs ...any) end375 {
	t.Helper()
	quit := false
	for _, msg := range msgs {
		var cmd tea.Cmd
		r, cmd = runUpdate(t, r, engineStreamMsg{msg: msg})
		quit = quit || isQuit(cmd)
	}
	return end375{r, quit, flat(runScreen(r))}
}

func TestUpdateStop375_AbortAndRefusalAfterAStopAreTheStopNotGuidedConfiguration(t *testing.T) {
	orders := map[string][]any{
		"abort, refusal, then exit 1":   {abortLine375, refusalEvent375, interrupted(1)},
		"abort, refusal, then exit 130": {abortLine375, refusalEvent375, interrupted(130)},
		"exit 130, then abort, refusal": {interrupted(130), abortLine375, refusalEvent375},
		"refusal alone, then exit 130":  {refusalEvent375, interrupted(130)},
	}
	for _, how := range []string{"ctrl-c", "esc-at-prompt", "backup-hold", "signal"} {
		for name, msgs := range orders {
			t.Run(how+"/"+name, func(t *testing.T) {
				br, _ := armStop375(t, how)
				want := endStop375(t, br, interrupted(130))

				r, _ := armStop375(t, how)
				got := endStop375(t, r, msgs...)

				if got.run.state == runConfigSignInMode || got.run.state == runConfigCollect || strings.Contains(got.screen, "How will people sign in?") {
					t.Errorf("the stop opened the guided configuration (state %v):\n%s", got.run.state, got.screen)
				}
				if got.quit != want.quit || got.run.state != want.run.state || got.run.Done != want.run.Done || got.run.Succeeded != want.run.Succeeded {
					t.Errorf("outcome differs from the same stop with no prompt open: quit %v state %v done %v, want quit %v state %v done %v:\n%s",
						got.quit, got.run.state, got.run.Done, want.quit, want.run.state, want.run.Done, got.screen)
				}
				if want.run.state == runFailed && got.screen != want.screen {
					t.Errorf("the stopped screen differs from a stop with no prompt open:\n%s\nwant:\n%s", got.screen, want.screen)
				}
				if _, err := os.Stat(filepath.Join(got.run.targetDir, ".env-orbit")); err == nil {
					t.Error(".env-orbit was written by a stop")
				}
				if entries, _ := os.ReadDir(got.run.targetDir); len(entries) != 0 {
					t.Errorf("the stop wrote %d entries into the deployment folder", len(entries))
				}
			})
		}
	}
}

// After a failed apply run, Update again still has the held answers.
func TestUpdateStop375_UpdateAgainAfterAFailedApplyKeepsTheHeldAnswers(t *testing.T) {
	sc := planFile375(planBase375)
	sc.apply = []string{"phase=update component=app state=failed reason=failure action=retry elapsed=1s"}
	sc.applyExit = 1
	m, s, _ := startPlan375(t, 80, 26, sc, opts375{})
	held := map[string]string{"ORBIT_BASE_URL": "https://mail.example.com", "OIDC_ISSUER": "https://id.example.com"}
	m.held = held
	m, cmd := updateAs(t, m, key(tea.KeyEnter)) // Yes
	m = driveUntil(t, m, cmd, func(x tea.Model) bool {
		u := x.(UpdateModel)
		return u.state == updateStateRunning && u.run.state == runFailed
	}, s)
	moved := false
	for i := 0; i < 8 && !moved; i++ {
		if caretLabel(screen(m)) == updateAgain {
			moved = true
			break
		}
		m, _ = updateAs(t, m, key(tea.KeyDown))
	}
	if !moved {
		t.Fatalf("no Update again row on the stopped screen:\n%s", screen(m))
	}
	m, cmd = updateAs(t, m, key(tea.KeyEnter))
	m = driveWatchingUntil(t, m, cmd, []string{"How will people sign in?"}, planDone375, s)
	if m.state != updateStatePlanned {
		t.Fatalf("Update again did not reach a fresh confirmation (state %v):\n%s", m.state, screen(m))
	}
	for k, v := range held {
		if m.held[k] != v {
			t.Errorf("held answer %s = %q after Update again, want %q: the person would be asked again", k, m.held[k], v)
		}
	}
}

// An empty ORBIT_LAUNCHER_INSTALL_SCRIPT_PATH is unset: the fetch is made.
func TestUpdateStop375_AnEmptyInstallScriptPathCountsAsUnset(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("#!/bin/sh\nexit 0\n"))
	}))
	t.Cleanup(srv.Close)
	t.Setenv(deploy.InstallScriptPathEnv, "")
	t.Setenv(deploy.InstallScriptURLEnv, srv.URL)

	ready := defaultPrepareEngine(context.Background(), t.TempDir(), "update")
	if ready.err != nil {
		t.Fatalf("prepare with an empty script path: %v", ready.err)
	}
	awaitEnd(t, ready.stream)
	_ = ready.cleanup()
	if got := hits.Load(); got != 1 {
		t.Errorf("the script was fetched %d times, want once (an empty path is unset)", got)
	}
}

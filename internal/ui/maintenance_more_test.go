package ui

// Further paths of the maintenance screens (#384), after the specification
// in #242. Where #242 is silent the test says so and pins today's behaviour.

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
	"github.com/tomlawesome/orbit-launcher/internal/engine"
)

// preparing fails with err; the confirm screen's first row starts the run.
func maintPrepareFails(t *testing.T, err error) (MaintenanceModel, *sink) {
	t.Helper()
	m, _, s := newMaint(t, startedLine)
	m.prepareMaintenance = func(context.Context, string, bool, string, string) (*engine.Stream, error) {
		return nil, err
	}
	return m, s
}

func TestMaintenanceModel_PrepareNoDeploymentIsTheNotFoundDeadEnd(t *testing.T) {
	m, s := maintPrepareFails(t, fmt.Errorf("prepare: %w", deploy.ErrNoDeployment))
	m = runTo(t, toConfirm(t, m, "", ""), s, "nothing to put into maintenance")
	has(t, m, "No Orbit deployment found in", "Install is the way to get into Orbit first.")
	lacks(t, m, "Couldn't close Orbit", "Try again")
}

func TestMaintenanceModel_PrepareMaintenanceUnavailableNeedsANewerOrbit(t *testing.T) {
	for _, canReopen := range []bool{true, false} {
		t.Run(fmt.Sprintf("canReopen=%v", canReopen), func(t *testing.T) {
			m, s := maintPrepareFails(t, fmt.Errorf("prepare: %w", deploy.ErrMaintenanceUnavailable))
			m.canReopen = canReopen
			m = runTo(t, toConfirm(t, m, "", ""), s, "Maintenance needs a newer Orbit")
			has(t, m, "This Orbit release doesn't ship its maintenance commands yet. Update brings them.")
			lacks(t, m, "Couldn't close Orbit", "Try again")
			if canReopen {
				has(t, m, "bash scripts/end-maintenance.sh")
			} else {
				lacks(t, m, "bash scripts/")
			}
			if got := maintRows(screen(m)); !slices.Equal(got, []string{"Menu", "Exit"}) {
				t.Errorf("rows = %q, want Menu, Exit", got)
			}
		})
	}
}

// #242 is silent on an engine that ends with an error but no exit code;
// today it is a failed run, as a non-zero exit would be.
func TestMaintenanceModel_EngineErrorWithExitZeroIsAFailedRun(t *testing.T) {
	m, _, _ := newMaint(t, startedLine)
	m.state, m.start = maintWorking, true
	m, _ = updateAs(t, m, maintStreamMsg{msg: engine.DoneMsg{Err: fmt.Errorf("lost the process"), ExitCode: 0}})
	has(t, m, "Couldn't close Orbit", "Orbit didn't report an outcome")
	lacks(t, m, "Orbit is closed for maintenance")
	if got := maintRows(screen(m)); !slices.Equal(got, []string{"Try again", "Menu", "Exit"}) {
		t.Errorf("rows = %q, want the failure menu", got)
	}
}

// The notice screen never lets an empty notice through, so reaching the run
// with none is only possible by state; the run still gets the default text.
func TestMaintenanceModel_StartWithAnEmptyNoticePassesTheDefault(t *testing.T) {
	m, calls, _ := newMaint(t, startedLine)
	m = toConfirm(t, m, "", "")
	m.noticeText = ""
	_, _ = updateAs(t, m, key(tea.KeyEnter))
	if len(*calls) != 1 || (*calls)[0].notice != defaultMaintenanceNotice || !(*calls)[0].start {
		t.Errorf("calls = %+v, want one start with %q", *calls, defaultMaintenanceNotice)
	}
}

func TestMaintenanceModel_PasteIntoTheWhenFieldFillsIt(t *testing.T) {
	m, _, _ := newMaint(t, startedLine)
	m = toWhen(t, m, "x")
	m, _ = updateAs(t, m, tea.PasteMsg{Content: "22:30"})
	if got := m.when.String(); got != "22:30" {
		t.Errorf("when field = %q, want 22:30", got)
	}
	has(t, m, "22:30")
	// The pasted time is what the confirm screen then shows.
	m, _ = updateAs(t, m, key(tea.KeyEnter))
	has(t, m, titleConfirm, "Back by Tuesday 1 July, 22:30 Europe/London (server time)")
}

func TestMaintenanceModel_PasteIntoTheNoticeFieldFillsItAndClearsARefusal(t *testing.T) {
	m, _, _ := newMaint(t, startedLine)
	m = toNotice(t, m)
	m.refusal = "stale"
	m, _ = updateAs(t, m, tea.PasteMsg{Content: "Back soon"})
	if got := m.notice.String(); got != "Back soon" {
		t.Errorf("notice field = %q, want Back soon", got)
	}
	lacks(t, m, "stale")
}

func TestMaintenanceModel_PasteOnAMenuScreenChangesNothing(t *testing.T) {
	m, _, _ := newMaint(t, startedLine)
	before := screen(m)
	m, _ = updateAs(t, m, tea.PasteMsg{Content: "22:30"})
	if screen(m) != before || m.when.String() != "" || m.notice.String() != "" {
		t.Errorf("a paste on the menu changed the model")
	}
}

func TestMaintenanceModel_CtrlCQuitsFromEveryAskingScreen(t *testing.T) {
	m, _, _ := newMaint(t, startedLine)
	for name, at := range map[string]MaintenanceModel{
		"notice":  toNotice(t, m),
		"when":    toWhen(t, m, "x"),
		"confirm": toConfirm(t, m, "x", ""),
		"reopen":  toReopen(t, m),
	} {
		if _, cmd := updateAs(t, at, ctrlC()); !isQuit(cmd) {
			t.Errorf("%s: Ctrl-C did not quit", name)
		}
	}
}

func TestMaintenanceModel_StarTickAdvancesTheAnimationAndSchedulesTheNext(t *testing.T) {
	m, _, _ := newMaint(t, startedLine)
	frame := m.frame
	m, cmd := updateAs(t, m, tickMsg(time.Time{}))
	if m.frame != nextFrame(frame) {
		t.Errorf("frame = %v, want %v", m.frame, nextFrame(frame))
	}
	if cmd == nil {
		t.Error("a tick scheduled no further tick")
	}
}

func TestMaintenanceModel_ZoneWestOfUTCShowsAMinusOffset(t *testing.T) {
	cases := []struct {
		zone *time.Location
		want string
	}{
		{time.FixedZone("x", -5*3600), "Server time zone: UTC-5 · now 08:05"},
		{time.FixedZone("x", -3*3600-30*60), "Server time zone: UTC-3:30 · now 09:35"},
	}
	for _, c := range cases {
		m, _, _ := newMaint(t, startedLine)
		m.zone, m.zoneName = c.zone, ""
		m = toWhen(t, m, "x")
		has(t, m, c.want)
	}
}

// A stream that ends unread is a failed run; a signal that arrived while the
// step worked then quits. #242 is silent; this is today's behaviour.
func TestMaintenanceModel_AnUnreadableRunFailsAndAPendingSignalQuits(t *testing.T) {
	m, _, _ := newMaint(t, startedLine)
	m.state, m.start = maintWorking, true
	m, _ = updateAs(t, m, SignalQuitMsg{})
	m2, cmd := updateAs(t, m, maintStreamEndedMsg{reason: fmt.Errorf("no reader wired")})
	has(t, m2, "Couldn't close Orbit", "no reader wired")
	if !isQuit(cmd) {
		t.Error("the pending signal did not quit once the run failed")
	}
}

func TestMaintenanceModel_SignalQuitWhenIdleQuitsAtOnce(t *testing.T) {
	m, _, _ := newMaint(t, startedLine)
	if _, cmd := updateAs(t, m, SignalQuitMsg{}); !isQuit(cmd) {
		t.Error("a quit signal on the choose screen did not quit")
	}
}

func TestMaintenanceModel_StrayMessagesChangeNothing(t *testing.T) {
	m, _, _ := newMaint(t, startedLine)
	before := screen(m)
	// A run's output arriving when no run is under way is dropped, and so
	// is a message the screens do not know.
	m, cmd := updateAs(t, m, maintStreamMsg{msg: engine.DoneMsg{ExitCode: 1}}, struct{}{})
	if cmd != nil || screen(m) != before {
		t.Errorf("stray messages changed the screen or scheduled work:\n%s", screen(m))
	}
}

func TestMaintenanceModel_ConfirmWithoutAZoneNameLabelsTheEndWithItsOffset(t *testing.T) {
	m, _, _ := newMaint(t, startedLine)
	m.zoneName = ""
	m = toConfirm(t, m, "x", "22:30")
	has(t, m, "Back by Tuesday 1 July, 22:30 UTC+1 (server time)")
}

// Moving the cursor left keeps the text on both sides of it on screen.
func TestMaintenanceModel_TypingAfterMovingLeftEditsInPlace(t *testing.T) {
	m, _, _ := newMaint(t, startedLine)
	m = typed(t, toWhen(t, m, "x"), "2h")
	m, _ = updateAs(t, m, key(tea.KeyLeft))
	m = typed(t, m, "3")
	if got := m.when.String(); got != "23h" {
		t.Errorf("when field = %q, want 23h", got)
	}
	has(t, m, "23▏h") // the cursor sits between 23 and h
}

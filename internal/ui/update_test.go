package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
	"github.com/tomlawesome/orbit-launcher/internal/engine"
)

// newTestUpdateModel mirrors newTestInstallModel: the model gets the
// sender AppModel would give it, and the sink it pushes into (#159).
func newTestUpdateModel(d *deploy.Deployment, seams engineRunSeams) (UpdateModel, *sink) {
	m := NewUpdateModel(d, "/opt/orbit", "v9.9.9")
	m.seams = seams
	s := newSink()
	m.send = s.Send
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 26})
	return updated.(UpdateModel), s
}

func testDeployment() *deploy.Deployment {
	return &deploy.Deployment{
		TargetDir: "/opt/orbit",
		AppURL:    "https://mail.example.com",
		Image:     "ghcr.io/tomlawesome/orbit@sha256:abc",
	}
}

// The no-deployment screen is a one-row menu: Menu goes back to the main
// menu, and no other key quits (#228 C2; #226).
func TestUpdateModel_NoDeploymentReachesNotFoundAndOffersMenuOnly(t *testing.T) {
	m, _ := newTestUpdateModel(nil, engineRunSeams{})
	if m.state != updateStateNotFound {
		t.Fatalf("state = %v, want updateStateNotFound", m.state)
	}
	if got := screenLabels(screen(m)); !slices.Equal(got, []string{"Menu"}) {
		t.Fatalf("not-found rows = %q, want just Menu", got)
	}
	m2, cmd := m.Update(key(tea.KeyEnter))
	if isQuit(cmd) {
		t.Fatal("Enter on the not-found screen quit; its one row is Menu")
	}
	if o := m2.(UpdateModel).Outcome(); !leftForMenu(o) {
		t.Fatalf("outcome after Enter = %+v, want back to the menu", o)
	}
}

// The no-deployment screen is the flow's first: Esc is back to the main
// menu (#210, owner 4a); no other key quits (#228).
func TestUpdateModel_EscOnNotFoundGoesBackToTheMenu(t *testing.T) {
	m, _ := newTestUpdateModel(nil, engineRunSeams{})
	updated, cmd := m.Update(key(tea.KeyEsc))
	if cmd != nil {
		t.Fatal("Esc on the not-found screen should run nothing")
	}
	if o := updated.(UpdateModel).Outcome(); !leftForMenu(o) {
		t.Fatalf("outcome after Esc = %+v, want back to the menu", o)
	}
}

// versionedDeployment is testDeployment with its recorded version.
func versionedDeployment(version string) *deploy.Deployment {
	d := testDeployment()
	d.Version = version
	return d
}

// refusingSeams flags any engine start and refuses it.
func refusingSeams(called *bool) engineRunSeams {
	return engineRunSeams{prepareEngine: func(context.Context, string, string) (*engine.Stream, func() error, error) {
		*called = true
		return nil, nil, errors.New("not wanted")
	}}
}

// testPlanLine is a plan run's plan for a fresh update (#375).
const testPlanLine = "update plan folder=/opt/orbit from=v0.3.6 from-digest=sha256:ab12 to=v0.3.7 to-digest=sha256:cd34 backup-dir=/opt/orbit/backups needs=1288490188 free=51539607552 rollback-room=yes resume=no"

// planFirst answers the first engine start with testPlanLine and a clean
// exit, as the plan run Update opens with (#375); every later start is
// next's.
func planFirst(next prepareEngineFunc) prepareEngineFunc {
	return planFirstFor("/opt/orbit", next)
}

// planFirstFor is planFirst for a plan whose folder is dir.
func planFirstFor(dir string, next prepareEngineFunc) prepareEngineFunc {
	line := strings.ReplaceAll(testPlanLine, "/opt/orbit", dir)
	calls := 0
	return func(ctx context.Context, dir, action string) (*engine.Stream, func() error, error) {
		calls++
		if calls > 1 {
			return next(ctx, dir, action)
		}
		ch := make(chan any, 2)
		ch <- engine.RawLineMsg{Text: line}
		ch <- engine.DoneMsg{ExitCode: 0}
		close(ch)
		return &engine.Stream{C: ch}, func() error { return nil }, nil
	}
}

// toConfirmation runs m's plan run to the confirmation; m's engine seam
// must answer the plan (planFirst).
func toConfirmation(t *testing.T, m UpdateModel, s *sink) UpdateModel {
	t.Helper()
	m = driveUntil(t, m, m.Init(), planDone375, s)
	if m.state != updateStatePlanned {
		t.Fatalf("the plan run did not reach the confirmation (state %v):\n%s", m.state, screen(m))
	}
	return m
}

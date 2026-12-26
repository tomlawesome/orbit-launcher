package ui

import (
	"fmt"
	"io"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
	"github.com/tomlawesome/orbit-launcher/internal/engine"
	"github.com/tomlawesome/orbit-launcher/internal/release"
	"github.com/tomlawesome/orbit-launcher/internal/ui/starfield"
	"github.com/tomlawesome/orbit-launcher/internal/ui/style"
)

type updateState int

const (
	updateStateNotFound updateState = iota
	// updateStatePlanning is the plan run in the mission console (#375):
	// install.sh --update --plan, which reports what the update would do
	// and changes nothing. Its stopped screen is the run's.
	updateStatePlanning
	// updateStatePlanned is the confirmation: the plan's rows and Yes/No.
	updateStatePlanned
	// updateStateRunning is the apply run, pinned to the plan's release.
	updateStateRunning
	// updateStateOtherFolder is the dead end for a deployment whose app
	// container was started from another folder (#316).
	updateStateOtherFolder
	// updateStateCurrent is the dead end for a plan whose release is the
	// installed one: Update is not a refresh, Repair is (#336, owner 17b).
	updateStateCurrent
)

// UpdateModel is the Update flow (#375): show the plan, then apply
// exactly that plan, as terraform plan/apply does. Choosing Update runs
// install.sh --plain --update --plan in the mission console; its plan
// line is the confirmation's rows; Yes runs install.sh --plain --update
// pinned to the plan's release (ORBIT_CHANNEL=<to>), so install.sh
// verifies and installs the release shown or refuses. The checkpoint,
// apply, verify and rollback are the installer's; the console shows its
// stages, and the stopped screen how a rollback ended (#376).
type UpdateModel struct {
	width, height int
	star          starfield.Model
	targetDir     string
	version       string
	deployment    *deploy.Deployment
	detectErr     error // deploy.Detect's error for targetDir; see RemoveModel
	state         updateState
	// planned is the confirmation's rows: plannedRows, or
	// launcherPlannedRows with launcherVersion.
	planned menu
	// plan is the plan run's plan, shown on the confirmation and handed
	// to the apply run.
	plan engine.UpdatePlan
	// held is the answers held for install.sh's machine prompts (#375):
	// field name to value, collected while the plan run's missing
	// settings were asked for, and given to the apply run, which answers
	// its prompts from them. Never written to the folder.
	held map[string]string
	// started is the plan run having been started: the Init message
	// starts it once.
	started bool
	// lateMismatch is a running answer naming another folder that came
	// while the plan run was reading: the refusal then replaces the
	// confirmation the plan would have shown (#316).
	lateMismatch *deploy.Mismatch

	// launcherVersion is the newer launcher the splash's check found, ""
	// when none is known (#349): the confirmation then shows the
	// installer command in a copyable box. clipboard and copied are as
	// RemoveModel's.
	launcherVersion string
	// dead is the dead end screens' caret (#354).
	dead      menu
	clipboard io.Writer
	copied    bool

	// refusal is updateStateOtherFolder's screen: the folder the app
	// container was started from and its rows (#316, #334).
	refusal folderRefusal
	// carriedOn is the person's "Carry on from this folder" (#334): while
	// it is set, a running answer whose folder is still gone is no
	// mismatch. It lives as long as this flow.
	carriedOn bool
	// recreate is set by "Run from this folder" (#1576): the engine runs
	// are asked, in their environment, to make the containers again here.
	recreate bool
	// leaveNote is "Move it back"'s line for AppModel (#1576).
	leaveNote string

	// left is Esc, No or Menu on a screen that started nothing: back to
	// the main menu with nothing started (#210).
	left bool

	run engineRun

	seams engineRunSeams

	// send is the run's way back into the event loop, for the engine
	// stream reader; set by AppModel from the program's sender.
	send func(tea.Msg)
}

// NewUpdateModel constructs the Update flow for a detected deployment. A
// nil deployment means Update was chosen with nothing installed here —
// the model honestly says so rather than pretending there's something to
// update.
func NewUpdateModel(d *deploy.Deployment, targetDir, version string) UpdateModel {
	state := updateStatePlanning
	if d == nil {
		state = updateStateNotFound
	}
	return UpdateModel{deployment: d, targetDir: targetDir, version: version, state: state, planned: newMenu(plannedRows...)}
}

// plannedRows are the confirmation's rows: upstream's answers to its
// question (#375, note §6 point 1).
var plannedRows = []string{"Yes", "No"}

// launcherPlannedRows add Copy command when a newer launcher is known.
var launcherPlannedRows = []string{"Yes", removeCopy, "No"}

// launcherInstallURL is Orbit's launcher installer, the one place it is
// written (#349).
const launcherInstallURL = "https://raw.githubusercontent.com/tomlawesome/orbit/main/scripts/get-orbit.sh"

// launcherInstallWords is the command that updates the launcher.
func launcherInstallWords() []string {
	return []string{"curl", "-fsSL", launcherInstallURL, "|", "bash"}
}

// withLauncherUpdate hands the flow the newer launcher version the splash
// knows, which adds the installer command to the confirmation (#349).
func (m UpdateModel) withLauncherUpdate(version string) UpdateModel {
	if version != "" {
		m.launcherVersion = version
		m.planned = newMenu(launcherPlannedRows...)
	}
	return m
}

// launcherKnown says the confirmation offers the launcher's command.
func (m UpdateModel) launcherKnown() bool { return m.launcherVersion != "" }

// launcherDeadEndLine leads the command on Update's dead ends (#354); the
// confirmation words it its own way.
const launcherDeadEndLine = "to update the launcher, copy and run"

// writeLauncherOffer is the block Update's dead ends carry when a newer
// launcher is known: the faint line, the command box, a blank row (#354).
func writeLauncherOffer(b *strings.Builder, width int) {
	writeWrappedIn(b, style.Tagline, launcherDeadEndLine, measure(width, proseWidth), textArea(width))
	writeCommandBox(b, wrapShellCommand(launcherInstallWords(), width-8))
	fmt.Fprintln(b)
}

// copiedRows is rows with Copy command reading as copied.
func copiedRows(rows []string) []string {
	out := append([]string{}, rows...)
	for i, r := range out {
		if r == removeCopy {
			out[i] = removeCopy + style.Separator + "copied"
		}
	}
	return out
}

// launcherDeadEndRows are a dead end's rows when a newer launcher is known.
var launcherDeadEndRows = []string{removeCopy, "Menu"}

// deadEndKeys is the dead end screens' rows with their caret, as keys
// read them: plain labels, so Copy command matches after a copy (#354).
func (m UpdateModel) deadEndKeys() menu {
	rows := deadEndRows
	if m.launcherKnown() {
		rows = launcherDeadEndRows
	}
	return m.dead.over(rows)
}

// deadEnd is the same rows as drawn: Copy command reads copied once used.
func (m UpdateModel) deadEnd() menu {
	d := m.deadEndKeys()
	if m.copied {
		d = d.over(copiedRows(d.items))
	}
	return d
}

// copyLauncher is the Copy command row: the installer command to the
// clipboard and the row reading copied; nothing else changes.
func (m UpdateModel) copyLauncher() (UpdateModel, tea.Cmd) {
	m.copied = true
	w := io.Writer(os.Stdout)
	if m.clipboard != nil {
		w = m.clipboard
	}
	return m, copyToClipboard(w, strings.Join(launcherInstallWords(), " "))
}

// deadEndRows are a dead end's one row, Update's and Remove's not-found
// screens: back to the main menu (#228).
var deadEndRows = []string{"Menu"}

// updateOtherFolderBody is the refusal's first body line.
const updateOtherFolderBody = "Update here would act on that folder's Orbit, and Orbit's installer refuses it."

// refuseOtherFolder turns the flow into the screen that names the folder
// the container was started from (#316): a dead end, or with that folder
// gone the offer to carry on from this one (#334). A carry-on plans
// afresh.
func (m UpdateModel) refuseOtherFolder(mm deploy.Mismatch) UpdateModel {
	m.recreate = false
	m.state, m.refusal, m.carriedOn, m.lateMismatch = updateStateOtherFolder, newRunHereRefusal(mm), false, nil
	if m.launcherKnown() {
		m.refusal = m.refusal.withLauncher()
	}
	return m
}

// lateFolderRefusal says whether a running answer that arrives after the
// flow has opened turns its screen into the refusal (#316, #334): the
// answer is for this folder and names another one, and a folder still
// gone is no mismatch once the person carried on. Update and Configure
// share it.
func lateFolderRefusal(r runningResultMsg, targetDir string, carriedOn bool) bool {
	return r.dir == targetDir && r.mismatch.Kind == deploy.MismatchFolder &&
		!(carriedOn && r.mismatch.FolderGone && !r.mismatch.BuildDiffers)
}

// carryOn is the row (#334): the flow goes on as from the container's own
// folder, to the plan run, which carries the same signal the apply run
// will. It writes, relabels and asks Docker nothing itself.
func (m UpdateModel) carryOn() (tea.Model, tea.Cmd) {
	m.carriedOn, m.recreate = true, true
	return m.startPlan()
}

// Outcome surfaces the flow's result to AppModel: back to the menu when
// the person left on a screen that started nothing, nothing on the
// confirmation and the dead end, otherwise the engine run's.
func (m UpdateModel) Outcome() flowOutcome {
	if m.leaveNote != "" {
		return flowOutcome{LeaveNote: m.leaveNote}
	}
	if m.left {
		return backToMenu
	}
	if m.state != updateStatePlanning && m.state != updateStateRunning {
		return flowOutcome{}
	}
	return outcomeOf(m.run)
}

// startPlanMsg is Init's: the flow starts its plan run.
type startPlanMsg struct{}

// Init implements tea.Model: with a deployment and nothing refused, the
// plan run starts (#375).
func (m UpdateModel) Init() tea.Cmd {
	if m.state != updateStatePlanning || m.started {
		return nil
	}
	return func() tea.Msg { return startPlanMsg{} }
}

// withPlan makes the run an update's plan run (#375).
func (r engineRun) withPlan() engineRun {
	r.planOnly = true
	return r
}

// identityTitle adds the deployment's address to a console title; only
// an address names it: without one, "deployment detected" adds nothing.
func (m UpdateModel) identityTitle(title string) string {
	if m.deployment != nil && m.deployment.AppURL != "" {
		title += " — " + deploymentIdentity(m.deployment)
	}
	return title
}

// startPlan starts the plan run in the console: Update, nothing else
// (the person asked to update, and the pull is the update's first act).
// The answers held from a previous plan stay with it (held, #375).
func (m UpdateModel) startPlan() (tea.Model, tea.Cmd) {
	m.run = newEngineRun(deploy.ActionUpdate, m.targetDir, m.identityTitle("Update"), m.version).
		withSeams(m.seams).withSend(m.send).withPlan()
	m.run.answers = m.held
	if m.recreate {
		m.run = m.run.withFolderMoved("recreate")
	}
	m.state, m.started, m.lateMismatch, m.copied = updateStatePlanning, true, nil, false
	var cmd tea.Cmd
	m.run, cmd = m.run.start(m.width, m.height)
	return m, cmd
}

// showPlan takes the plan run's plan: the refusal when a late answer named
// another folder, the confirmation for an interrupted update (never
// "already current", whatever its releases), the already-current dead end
// when the plan names the installed release, otherwise the confirmation,
// caret on Yes.
func (m UpdateModel) showPlan() UpdateModel {
	m.plan, m.held = m.run.plan, m.run.answers
	switch {
	case m.lateMismatch != nil:
		m = m.refuseOtherFolder(*m.lateMismatch)
	case m.plan.From == m.plan.To && !m.plan.Resume:
		m.state, m.dead = updateStateCurrent, menu{}
	default:
		m.state = updateStatePlanned
		m.planned.sel = 0
	}
	return m
}

// Update implements tea.Model. Once the flow is left or has ended, the
// held answers are dropped: they can hold a secret, and nothing is left
// to give them to (#375).
func (m UpdateModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	if u, ok := next.(UpdateModel); ok && (u.held != nil || u.run.answers != nil) {
		if o := u.Outcome(); o.Done || o.WantsMenu || o.WantsRepair || o.LeaveNote != "" {
			u.held, u.run.answers = nil, nil
			return u, cmd
		}
	}
	return next, cmd
}

func (m UpdateModel) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// See InstallModel.Update: neither message is consumed here, a resize
	// arms no tick chain, and the engine run re-arms the one chain while
	// it owns the screen.
	if resized, ok := msg.(tea.WindowSizeMsg); ok {
		m.width, m.height = resized.Width, resized.Height
		m.star = newSky(resized.Width, resized.Height)
	}
	if _, ok := msg.(tickMsg); ok {
		m.star = m.star.Advance()
		if !m.runOwnsScreen() {
			return m, tick()
		}
	}
	if _, ok := msg.(startPlanMsg); ok {
		if m.state != updateStatePlanning || m.started {
			return m, nil
		}
		return m.startPlan()
	}

	// The running check may answer after the flow has opened. On the
	// confirmation another folder's container turns it into the refusal,
	// and while the plan is read the refusal waits to replace it; once
	// the apply run has started, the installer's own refusal is the net.
	// After carrying on, a folder still gone is what was carried past; one
	// that is back refuses (#334). An answer for another folder is not
	// this flow's.
	if r, ok := msg.(runningResultMsg); ok {
		if lateFolderRefusal(r, m.targetDir, m.carriedOn) {
			switch m.state {
			case updateStatePlanned:
				m = m.refuseOtherFolder(r.mismatch)
			case updateStatePlanning:
				mm := r.mismatch
				m.lateMismatch = &mm
			}
		}
		return m, nil
	}

	if m.runOwnsScreen() {
		var cmd tea.Cmd
		m.run, cmd = m.run.update(msg)
		switch {
		case m.state == updateStatePlanning && m.run.planReady && m.run.signalQuit:
			// A signal while the plan was read: nobody is left to answer.
			return m, tea.Quit
		case m.state == updateStatePlanning && m.run.planReady:
			return m.showPlan(), cmd
		case m.run.replanWanted:
			return m.startPlan()
		}
		return m, cmd
	}

	// Outside a run a signal is the Ctrl-C key: nothing is working.
	if _, ok := msg.(SignalQuitMsg); ok {
		return m.handleKey(ctrlCPress)
	}

	if key, ok := msg.(tea.KeyPressMsg); ok {
		return m.handleKey(key)
	}
	return m, nil
}

// runOwnsScreen says an engine run, the plan's or the apply's, has the
// screen and every message.
func (m UpdateModel) runOwnsScreen() bool {
	return (m.state == updateStatePlanning && m.started) || m.state == updateStateRunning
}

func (m UpdateModel) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if isCtrlC(msg) {
		return m, tea.Quit
	}
	switch m.state {
	case updateStateNotFound, updateStateCurrent:
		// The dead end: its one row and Esc both go back to the menu,
		// and no other key does anything (#228).
		var chosen string
		var back bool
		m.dead, chosen, back = m.deadEndKeys().onScreen(msg)
		switch {
		case back || chosen == "Menu":
			m.left = true
		case chosen == removeCopy && m.launcherKnown():
			return m.copyLauncher()
		}
		return m, nil
	case updateStateOtherFolder:
		var copy, carry, leave, back bool
		if m.launcherKnown() {
			m.refusal = m.refusal.withLauncher()
		}
		m.refusal, copy, carry, leave, back = m.refusal.press(msg)
		if copy {
			return m.copyLauncher()
		}
		if back {
			m.leaveNote = moveBackNote(m.refusal.mismatch.Folder)
			return m, tea.Quit
		}
		if carry {
			return m.carryOn()
		}
		m.left = leave
		return m, nil
	case updateStatePlanned:
		var chosen string
		var back bool
		m.planned, chosen, back = m.planned.onScreen(msg)
		switch {
		case back, chosen == "No":
			m.left = true
		case chosen == removeCopy && m.launcherKnown():
			return m.copyLauncher()
		case chosen == "Yes":
			return m.startApply()
		}
	}
	return m, nil
}

// startApply is Yes: the update, its title naming the release (#336 answer
// 18a). It is pinned to the plan's release, so install.sh verifies it,
// only where install.sh would otherwise read the latest release
// (release.PinsApply); with a manifest file or a channel of the person's
// own, the environment is the launcher's unchanged. Its machine prompts are
// answered from the held answers over its stdin (#375); nothing is handed in.
func (m UpdateModel) startApply() (tea.Model, tea.Cmd) {
	m.run = newEngineRun(deploy.ActionUpdate, m.targetDir, m.identityTitle("Update to "+shownVersion(m.plan.To)), m.version).
		withSeams(m.seams).withSend(m.send)
	if release.PinsApply(os.Getenv) {
		m.run = m.run.withChannel(m.plan.To)
	}
	m.run.plan, m.run.answers, m.run.replan = m.plan, m.held, true
	if m.recreate {
		m.run = m.run.withFolderMoved("recreate")
	}
	m.state = updateStateRunning
	var cmd tea.Cmd
	m.run, cmd = m.run.start(m.width, m.height)
	return m, cmd
}

// View implements tea.Model.
func (m UpdateModel) View() tea.View { return tea.NewView(m.view()) }

// view renders the screen's content.
func (m UpdateModel) view() string {
	if m.width == 0 {
		return ""
	}
	switch m.state {
	case updateStateNotFound:
		return m.viewNotFound()
	case updateStatePlanning:
		if !m.started {
			return skyBlock(m.star, m.width, m.height, "")
		}
		return m.run.view(m.width, m.height)
	case updateStatePlanned:
		return m.viewPlanned()
	case updateStateRunning:
		return m.run.view(m.width, m.height)
	case updateStateOtherFolder:
		if m.launcherKnown() {
			m.refusal = m.refusal.withLauncher()
		}
		return m.refusal.view(m.star, m.width, m.height, updateOtherFolderBody)
	case updateStateCurrent:
		return m.viewCurrent()
	}
	return ""
}

// The flow screens speak the same starchart grammar as every other
// screen (design/DECISIONS.md): centred block, ⟡ mark and bold title,
// muted prose, individually-centred stacked menu, no keybind hints.

func (m UpdateModel) viewNotFound() string {
	if m.detectErr != nil {
		return viewUnreadableDeploymentOffering(m.star, m.width, m.height, m.targetDir, m.detectErr, m.deadEnd(), m.launcherKnown())
	}
	return viewNoDeploymentOffering(m.star, m.width, m.height, m.targetDir, m.deadEnd(), m.launcherKnown(),
		"There's nothing to update in this directory —",
		"Install is the way to get into Orbit first.")
}

// scannerRow is the read-only fact that the scanner is off, read from the
// record (#340); empty while it is on, the common case. Nothing on Update
// changes it: the engine keeps the deployment's own setting.
func (m UpdateModel) scannerRow() string {
	if m.deployment != nil && m.deployment.ScanMode == deploy.ScanModeDisabled {
		return "virus scanner off by choice"
	}
	return ""
}

// shownVersion is a version as a screen shows it: escaped, since the
// installed one is read from the deployment's file, and cut to 10 cells
// so every title fits in 48.
func shownVersion(v string) string { return endCut(visibleText(v), 10) }

// viewCurrent is the dead end for a plan whose release is the installed
// one, in the no-deployment grammar: there is nothing to update to, and
// Repair is what checks or fixes a deployment (#336, owner 17b).
func (m UpdateModel) viewCurrent() string {
	return m.viewDeadEnd("Orbit "+shownVersion(m.plan.From)+" is already the current release",
		"There is no newer release to update to.",
		"To check or fix this deployment, use Repair.")
}

// viewDeadEnd is a release dead end: the accent mark and title, its
// muted rows, the faint promise, and the one Menu row.
func (m UpdateModel) viewDeadEnd(title string, rows ...string) string {
	var b strings.Builder
	writeHeader(&b, style.AccentText.Render(style.SymbolMark), title)
	// Every row runs to errorWidth, as the other-folder refusal's do: a
	// fact row is one line at 80 columns and wraps at spaces at 50.
	limit, edge := measure(m.width, errorWidth), textArea(m.width)
	for _, row := range rows {
		writeWrappedIn(&b, style.MutedText, row, limit, edge)
	}
	writeWrappedIn(&b, style.Tagline, otherFolderUntouched, limit, edge)
	fmt.Fprintln(&b)
	if m.launcherKnown() {
		writeLauncherOffer(&b, m.width)
	}
	m.deadEnd().write(&b)
	return skyBlock(m.star, m.width, m.height, b.String())
}

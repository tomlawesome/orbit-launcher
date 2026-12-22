package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
	"github.com/tomlawesome/orbit-launcher/internal/release"
	"github.com/tomlawesome/orbit-launcher/internal/ui/starfield"
	"github.com/tomlawesome/orbit-launcher/internal/ui/style"
)

type configureState int

const (
	// configureStateNotFound: nothing here, or a .env-orbit that could not
	// be read (detectErr says which).
	configureStateNotFound configureState = iota
	// configureStatePrepared: .env-orbit but no Compose file; Install is the way in.
	configureStatePrepared
	// configureStateUnsupported: a profile the launcher cannot change.
	configureStateUnsupported
	configureStateProfile
	configureStateConfirm
	// configureStateUnavailable: Agent or Full, Install's own dead end.
	configureStateUnavailable
	configureStateRunning
	// configureStateUnchanged: the run succeeded but the profile did not
	// change (an Orbit release that predates profile changes on update).
	configureStateUnchanged
	// configureStateOtherFolder is the dead end for a deployment whose app
	// container was started from another folder (#316, #334), as Update's.
	configureStateOtherFolder
)

// configureOtherFolderBody is the refusal's first body line.
const configureOtherFolderBody = "Configure here would act on that folder's Orbit, and Orbit's installer refuses it."

// ConfigureModel is the Configure flow (#286): change an installed
// deployment's profile. It draws the same profile table as Install, asks
// for confirmation, then runs the engine as an update carrying the
// requested profile (deploy.WithProfile) in the mission console, and
// finally checks .env-orbit to see that the profile really changed.
type ConfigureModel struct {
	width, height int
	star          starfield.Model
	targetDir     string
	version       string
	deployment    *deploy.Deployment
	detectErr     error // deploy.Detect's error for targetDir; see RemoveModel
	state         configureState
	// opening is the state NewConfigureModel picked; carryOn returns to it.
	opening configureState

	profileChoice // the table; current is the deployment's own profile

	// note is the one line under the table after Enter on the current
	// row; a move clears it.
	note string

	// requested is the profile the confirm screen is about and the run
	// asks for; kept is the profile the deployment still has after a
	// successful run that did not change it.
	requested string
	kept      string

	confirm menu // configureConfirmRows, the Change row first

	// The other-folder refusal, as UpdateModel's: refusal is its screen,
	// carriedOn the person's "Run from this folder", recreate the signal
	// the run then sends, leaveNote "Move it back"'s line (#316, #334, #1576).
	refusal   folderRefusal
	carriedOn bool
	recreate  bool
	leaveNote string

	// The release the confirm line names (#336): lookupTarget is Update's
	// seam (nil: none); targetKnown is set once it has answered.
	target       release.Target
	targetErr    error
	targetKnown  bool
	lookupTarget func(context.Context) (release.Target, error)

	// left is Esc, Cancel or Menu on a screen that started nothing: back
	// to the main menu (#210).
	left bool

	// installedAt and lookupInstalledAt: see RemoveModel.
	installedAt       time.Time
	lookupInstalledAt func(context.Context, *deploy.Deployment) time.Time

	run   engineRun
	seams engineRunSeams

	// send is the run's way back into the event loop, for the engine
	// stream reader; set by AppModel from the program's sender.
	send func(tea.Msg)
}

// NewConfigureModel constructs the Configure flow for a detected
// deployment. A nil deployment means nothing is here; a deployment
// without a Compose file is only prepared; a profile the launcher cannot
// change (deploy.CurrentProfile) is a dead end, each with its own words.
// The state it picks is remembered in opening, for "Run from this folder".
func NewConfigureModel(d *deploy.Deployment, targetDir, version string) ConfigureModel {
	memory, known := deploy.HostMemory()
	m := ConfigureModel{deployment: d, targetDir: targetDir, version: version}
	switch current, ok := deploy.CurrentProfile(d); {
	case d == nil:
		m.state = configureStateNotFound
	case !deploy.Installed(targetDir):
		m.state = configureStatePrepared
	case !ok:
		m.state = configureStateUnsupported
	default:
		m.state = configureStateProfile
		// The table never shows the scanner row, and its memory need counts
		// the deployment's own scanner setting: Configure runs as an update,
		// which never sends the scanner choice (#340).
		m.profileChoice = newCurrentProfileChoice(memory, known, current, d.ScanMode != deploy.ScanModeDisabled)
	}
	m.opening = m.state
	return m
}

func configureConfirmRows(to string) []string { return []string{"Change to " + to, "Cancel"} }

// Outcome surfaces the flow's result to AppModel: back to the menu when
// the person left before anything ran, otherwise the engine run's. The
// unchanged-profile screen is not a success, so it reports nothing.
func (m ConfigureModel) Outcome() flowOutcome {
	if m.leaveNote != "" {
		return flowOutcome{LeaveNote: m.leaveNote}
	}
	if m.left {
		return backToMenu
	}
	if m.state == configureStateUnchanged {
		return flowOutcome{}
	}
	return outcomeOf(m.run)
}

// Init implements tea.Model: on the profile screen it starts the
// read-only install-date lookup, as UpdateModel.Init does.
func (m ConfigureModel) Init() tea.Cmd {
	if m.state != configureStateProfile {
		return nil
	}
	return tea.Batch(installedAtCmd(m.lookupInstalledAt, m.deployment), targetLookupCmd(m.lookupTarget, m.targetKnown))
}

// refuseOtherFolder turns the flow into the screen that names the folder
// the container was started from, as Update's does (#316, #334).
func (m ConfigureModel) refuseOtherFolder(mm deploy.Mismatch) ConfigureModel {
	m.recreate = false
	m.state, m.refusal, m.carriedOn = configureStateOtherFolder, newRunHereRefusal(mm), false
	return m
}

// carryOn is "Run from this folder": the screen NewConfigureModel picked,
// as from the container's own folder. Only the profile screen goes on to
// a run, which asks the engine to recreate; Init then starts its lookups.
func (m ConfigureModel) carryOn() (tea.Model, tea.Cmd) {
	m.state, m.carriedOn = m.opening, true
	m.recreate = m.opening == configureStateProfile
	return m, m.Init()
}

// Update implements tea.Model.
func (m ConfigureModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// See InstallModel.Update: neither message is consumed here, a resize
	// arms no tick chain, and the engine run re-arms the one chain while
	// it owns the screen.
	if resized, ok := msg.(tea.WindowSizeMsg); ok {
		m.width, m.height = resized.Width, resized.Height
		m.star = newSky(resized.Width, resized.Height)
	}
	if _, ok := msg.(tickMsg); ok {
		m.star = m.star.Advance()
		if m.state != configureStateRunning {
			return m, tick()
		}
	}

	// The lookup may answer after the run has started; it is this
	// model's message, never the engine run's.
	if at, ok := msg.(installedAtMsg); ok {
		m.installedAt = at.at
		return m, nil
	}
	if t, ok := msg.(targetMsg); ok {
		m.target, m.targetErr, m.targetKnown = t.target, t.err, true
		return m, nil
	}

	// The running check may answer after the flow has opened: as Update's,
	// before the run starts another folder's container is the refusal.
	if r, ok := msg.(runningResultMsg); ok {
		switch m.state {
		case configureStateProfile, configureStateConfirm, configureStateUnavailable:
			if lateFolderRefusal(r, m.targetDir, m.carriedOn) {
				m = m.refuseOtherFolder(r.mismatch)
			}
		}
		return m, nil
	}

	if m.state == configureStateRunning {
		var cmd tea.Cmd
		m.run, cmd = m.run.update(msg)
		return m.checkChanged(), cmd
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

// checkChanged looks at a run that just succeeded: .env-orbit is read
// again, and if the deployment still has the profile it had, the run is
// not shown as a success (an Orbit release that ignores the request on
// update would otherwise look like it worked).
func (m ConfigureModel) checkChanged() ConfigureModel {
	if m.state != configureStateRunning || !m.run.Done || !m.run.Succeeded || m.run.signalQuit {
		return m
	}
	detect := m.seams.detect
	if detect == nil {
		detect = deploy.Detect
	}
	d, err := detect(m.targetDir)
	if err != nil || d == nil {
		return m
	}
	if now, ok := deploy.CurrentProfile(d); ok && now != m.requested {
		m.kept = now
		m.state = configureStateUnchanged
	}
	return m
}

func (m ConfigureModel) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if isCtrlC(msg) {
		return m, tea.Quit
	}
	switch m.state {
	case configureStateNotFound, configureStatePrepared, configureStateUnsupported, configureStateUnchanged:
		// The dead end: its one row and Esc both go back to the menu,
		// and no other key does anything (#228).
		if _, chosen, back := newMenu(deadEndRows...).onScreen(msg); back || chosen == "Menu" {
			m.left = true
		}
		return m, nil
	case configureStateUnavailable:
		if _, chosen, back := newMenu(installUnavailableRows...).onScreen(msg); back || chosen == "Back" {
			m.state = configureStateProfile
		}
		return m, nil
	case configureStateOtherFolder:
		var carry, leave, back bool
		m.refusal, carry, leave, back = m.refusal.key(msg)
		if back {
			m.leaveNote = moveBackNote(m.refusal.mismatch.Folder)
			return m, tea.Quit
		}
		if carry {
			return m.carryOn()
		}
		m.left = leave
		return m, nil
	case configureStateProfile:
		return m.handleProfileKey(msg)
	case configureStateConfirm:
		return m.handleConfirmKey(msg)
	}
	return m, nil
}

func (m ConfigureModel) handleProfileKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var chosen string
	var back bool
	m.profile, chosen, back = m.profile.onScreen(msg)
	m.note = ""
	switch {
	case back:
		m.left = true
	case chosen == "":
		// a move, or a key the menu does not use
	default:
		p := m.rowNamed(chosen)
		switch {
		case m.isCurrent(p):
			m.note = fmt.Sprintf("Orbit already runs the %s profile here — choose another to change it.", p.name)
		case p.profile == "":
			// Install's dead end, with its Back row: back is this table.
			m.state = configureStateUnavailable
		case m.shortOfMemory(p):
			// "not enough": the caret rests here but Enter does nothing,
			// and the line under the table says why.
		default:
			m.requested = p.profile
			m.state = configureStateConfirm
			m.confirm = newMenu(configureConfirmRows(p.name)...)
		}
	}
	return m, nil
}

func (m ConfigureModel) handleConfirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var chosen string
	var back bool
	m.confirm, chosen, back = m.confirm.onScreen(msg)
	switch {
	case back, chosen == "Cancel":
		// One step back (#210): the profile screen, caret on the current row.
		m.state = configureStateProfile
		m.requested = ""
		m.note = ""
		m.profileChoice = m.toCurrent()
	case chosen != "":
		m.state = configureStateRunning
		title := "Configure — " + m.requestedRow()
		m.run = newEngineRun(deploy.ActionUpdate, m.targetDir, title, m.version).withProfile(m.requested).withSeams(m.seams).withSend(m.send)
		m.run = m.run.pinnedTo(namedTargetVersion(m.targetKnown, m.targetErr, m.target), m.target.Pin)
		if m.recreate {
			m.run = m.run.withFolderMoved("recreate")
		}
		var cmd tea.Cmd
		m.run, cmd = m.run.start(m.width, m.height)
		return m, cmd
	}
	return m, nil
}

// rowOf is the table row whose profile is the given one.
func rowOf(profile string) installProfile {
	for _, p := range installProfileTable {
		if p.profile != "" && p.profile == profile {
			return p
		}
	}
	return installProfile{}
}

// requestedRow is the name of the row the run asks for.
func (m ConfigureModel) requestedRow() string { return rowOf(m.requested).name }

// View implements tea.Model.
func (m ConfigureModel) View() tea.View { return tea.NewView(m.view()) }

// view renders the screen's content.
func (m ConfigureModel) view() string {
	if m.width == 0 {
		return ""
	}
	switch m.state {
	case configureStateNotFound:
		return m.viewNotFound()
	case configureStatePrepared:
		return m.viewPrepared()
	case configureStateUnsupported:
		return m.viewUnsupported()
	case configureStateProfile:
		return m.viewProfile()
	case configureStateConfirm:
		return m.viewConfirm()
	case configureStateUnavailable:
		return viewUnavailableProfile(m.star, m.width, m.height)
	case configureStateRunning:
		return m.run.view(m.width, m.height)
	case configureStateUnchanged:
		return m.viewUnchanged()
	case configureStateOtherFolder:
		return m.refusal.view(m.star, m.width, m.height, configureOtherFolderBody)
	}
	return ""
}

// The flow screens speak the same starchart grammar as every other
// screen (design/DECISIONS.md): centred block, ⟡ mark and bold title,
// muted prose, individually-centred stacked menu, no keybind hints.

func (m ConfigureModel) viewNotFound() string {
	if m.detectErr != nil {
		return viewUnreadableDeployment(m.star, m.width, m.height, m.targetDir, m.detectErr)
	}
	return viewNoDeployment(m.star, m.width, m.height, m.targetDir,
		"There's nothing to configure here yet — Install chooses the profile as it goes in.")
}

func (m ConfigureModel) viewPrepared() string {
	var b strings.Builder
	writeHeader(&b, style.AccentText.Render(style.SymbolMark),
		wrapWordsIn("Orbit isn't installed here yet, only prepared — Install is the way in.", measure(m.width, proseWidth), textArea(m.width))...)
	writeStackedMenu(&b, deadEndRows, 0)
	return skyBlock(m.star, m.width, m.height, b.String())
}

func (m ConfigureModel) viewUnsupported() string {
	var b strings.Builder
	writeHeader(&b, style.DegradedText.Render(style.SymbolMark),
		wrapWordsIn("This deployment's profile can't be changed from the launcher yet", measure(m.width, proseWidth), textArea(m.width))...)
	writeWrappedIn(&b, style.MutedText, "It uses a local model, or a mix the launcher doesn't recognise. Orbit's own installer at a terminal can change it.",
		measure(m.width, proseWidth), textArea(m.width))
	fmt.Fprintln(&b)
	writeStackedMenu(&b, deadEndRows, 0)
	return skyBlock(m.star, m.width, m.height, b.String())
}

func (m ConfigureModel) viewUnchanged() string {
	var b strings.Builder
	writeHeader(&b, style.DegradedText.Render(style.SymbolMark), "The profile didn't change")
	writeWrappedIn(&b, style.MutedText,
		fmt.Sprintf("Orbit updated but kept the %s profile: this Orbit release predates profile changes from the launcher. Try again after Orbit's next release.", rowOf(m.kept).name),
		measure(m.width, proseWidth), textArea(m.width))
	fmt.Fprintln(&b)
	writeStackedMenu(&b, deadEndRows, 0)
	return skyBlock(m.star, m.width, m.height, b.String())
}

// identity is the deployment's identity line, as Update's confirm screen draws it.
func (m ConfigureModel) identity() string {
	return style.Ink.Render(identityLine(m.deployment, m.installedAt, measure(m.width, proseWidth)))
}

func (m ConfigureModel) viewProfile() string {
	var b strings.Builder
	writeHeader(&b, style.AccentText.Render(style.SymbolMark), "Choose a deployment profile")
	fmt.Fprintln(&b, m.identity())
	fmt.Fprintln(&b)
	m.writeProfileTable(&b, m.width)
	for _, line := range []string{m.memoryReason(), m.note} {
		if line == "" {
			continue
		}
		m.writeTableGap(&b, m.width)
		m.writeUnderTable(&b, line, m.width)
	}
	return skyBlock(m.star, m.width, m.height, b.String())
}

func (m ConfigureModel) viewConfirm() string {
	var b strings.Builder
	writeHeader(&b, style.AccentText.Render(style.SymbolMark), "Change this deployment's profile")
	fmt.Fprintln(&b, m.identity())
	fmt.Fprintln(&b, style.Ink.Render(rowOf(m.current).name+" → "+m.requestedRow()))
	fmt.Fprintln(&b)
	effect := "This starts the attachment reader (orbit-tika), using about 1 GB more memory."
	if m.requested == deploy.ProfileStandard {
		effect = "This stops the attachment reader (orbit-tika), freeing about 1 GB. Attachments are no longer read for text; nothing stored is deleted."
	}
	// Each line wraps on its own, as Update's do, at the screen's edge.
	edge := measure(m.width, m.width)
	writeWrappedIn(&b, style.MutedText, effect, edge, textArea(m.width))
	writeWrappedIn(&b, style.MutedText, "It runs as an update inside the mission console, right here: Orbit restarts briefly on the latest Orbit release. Your settings and data are kept.", edge, textArea(m.width))
	fmt.Fprintln(&b)
	// Its own line (owner, 5a): a profile change is an update run, so it
	// also moves Orbit to its newest release. It names the version when
	// Update's release lookup (#336) knows it, written as Update's confirm
	// writes it; with the lookup failed or unanswered, it names none.
	also := "This also updates Orbit to its newest release"
	if v := namedTargetVersion(m.targetKnown, m.targetErr, m.target); v != "" {
		also += ", " + shownVersion(v)
	}
	writeWrappedIn(&b, style.Ink, also+".", edge, textArea(m.width))
	fmt.Fprintln(&b)
	m.confirm.write(&b)
	return skyBlock(m.star, m.width, m.height, b.String())
}

// targetMsg is the release lookup's answer (#336).
type targetMsg struct {
	target release.Target
	err    error
}

// targetLookupCmd is the release lookup as a command: nil with no seam
// or once answered. The lookup bounds its own call (release.ResolveTarget).
func targetLookupCmd(lookup func(context.Context) (release.Target, error), known bool) tea.Cmd {
	if lookup == nil || known {
		return nil
	}
	return func() tea.Msg {
		target, err := lookup(context.Background())
		return targetMsg{target: target, err: err}
	}
}

// pinnedTo pins the run to the release the screen named, when the lookup
// said the run must be (#336).
func (r engineRun) pinnedTo(version string, pin bool) engineRun {
	if version != "" && pin {
		return r.withChannel(version)
	}
	return r
}

// namedTargetVersion is the release the lookup named, "" while it has
// not answered or could not say.
func namedTargetVersion(known bool, err error, t release.Target) string {
	if !known || err != nil {
		return ""
	}
	return t.Version
}

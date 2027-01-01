package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
	"github.com/tomlawesome/orbit-launcher/internal/engine"
	"github.com/tomlawesome/orbit-launcher/internal/ui/style"
)

// engineRun drives one engine run for the Install and Update flows:
// the mission console over the piped plain-mode event stream first,
// and — on the engine's configuration-required refusal — guided
// configuration, then the outcome.
//
// Configuration stays the engine's domain (the #51 principle,
// orbit-launcher#73): the launcher never invents a field name, a
// validation rule, or a file format. With a contract-era engine
// (orbit#297) the collection happens in-console over the machine
// prompt protocol — configure.sh names each field, validates each
// answer with its own validators, and writes its own files, with the
// launcher relaying answers over stdin and adopting the produced
// configuration into the target (see configcollect.go). A legacy
// engine that doesn't speak the protocol fails fast with no prompt
// line, and the flow falls back to the same tea.ExecProcess terminal
// handoff as before — capability detected by behaviour, never by
// version sniffing. The piped engine run itself cannot prompt by
// construction (deploy.BuildEngineCommand detaches it from the
// controlling terminal, engaging the engine's documented
// non-interactive contract), and success and failure are keyed off
// events plus exit codes, never scraped prose.
type engineRunState int

const (
	runPreparing engineRunState = iota
	runStreaming
	runConfigSignInMode
	runConfigCollect
	runHandoffRunning
	runFailed
	runSucceeded
	// runStopping is Ctrl-C mid-run: the engine has been asked to stop
	// and the launcher waits, bounded by stopGrace, for its own rollback.
	runStopping
	// runLeft is a configuration session cancelled with Esc: the run is
	// on its way to the main menu and draws nothing more.
	runLeft
)

// stopGrace is how long a Ctrl-C mid-run waits for the installer to undo
// what it started before killing it. Its cleanup is a docker rm, a file
// rollback and an rm -rf — seconds; the bound is for a wedged daemon.
// A variable so tests can shorten it.
var stopGrace = 15 * time.Second

// stopGraceAfterCommit is the default wait for a run stopped after the
// installer's commit. From there compose up runs under a 300 s bound of
// its own that no signal reaches, and only then does an Update roll
// forward or a fresh Install roll back, so the launcher allows that
// bound plus a margin before killing it (orbit docs/engine-events.md,
// "install.sh after the commit", #1518, #297). A second Ctrl-C still
// kills at once.
var stopGraceAfterCommit = 300*time.Second + 30*time.Second

// composeUpBoundEnv moves Orbit's compose-up bound (1-900 s); the
// installer inherits the launcher's environment, so the launcher reads
// the same value (orbit docs/engine-events.md, #297).
const composeUpBoundEnv = "ORBIT_INSTALLER_COMPOSE_UP_TIMEOUT_SECONDS"

// afterCommitStopGrace is the wait for an Install or Update stopped
// after the commit: Orbit's compose-up bound, from composeUpBoundEnv
// when it holds 1 to 900, plus the same 30 s margin; otherwise
// stopGraceAfterCommit. A value install.sh would refuse falls back to
// the default rather than guessing.
func afterCommitStopGrace(getenv func(string) string) time.Duration {
	n, err := strconv.Atoi(getenv(composeUpBoundEnv))
	if err != nil || n < 1 || n > 900 {
		return stopGraceAfterCommit
	}
	return time.Duration(n)*time.Second + 30*time.Second
}

// Seam types: the overridable dependencies an engine run needs, so
// flow tests never touch the network or a real terminal.
type (
	prepareEngineFunc  func(ctx context.Context, targetDir, action string) (*engine.Stream, func() error, error)
	prepareInstallFunc func(ctx context.Context, targetDir string) (*exec.Cmd, func() error, error)
	runHandoffFunc     func(cmd *exec.Cmd) tea.Cmd
	detectFunc         func(dir string) (*deploy.Deployment, error)
	nowFunc            func() time.Time
)

// flowOutcome is what a flow's engine run reports upward to AppModel.
type flowOutcome struct {
	Done      bool
	Succeeded bool
	WantsMenu bool
	// WantsRepair is the stopped screen's Open Repair: the app opens
	// Repair on the same folder.
	WantsRepair bool
	URL         string
	Elapsed     time.Duration
	// ExitNote is printed by main after the screen closes.
	ExitNote string
	// SignalStop is the signal that quit an Update past its commit.
	SignalStop os.Signal
	// LeaveNote is printed by main after the screen closes, exit 0 (#1576).
	LeaveNote string
	// MailRetired asks the success screen for the fixed outgoing-mail
	// note (#339).
	MailRetired bool
}

// backToMenu is leaving a flow for the main menu before anything has
// run: Esc on the flow's first screen, or the Cancel or Back row there,
// which is the same act (#210, owner decision 4a). Ctrl-C is never this;
// it quits.
var backToMenu = flowOutcome{Done: true, WantsMenu: true}

func outcomeOf(r engineRun) flowOutcome {
	if r.signalQuit {
		// The launcher is quitting: a finished run has no screen to go
		// to, and the app must not replace the quit with one.
		return flowOutcome{ExitNote: r.exitNote, SignalStop: r.signalStop}
	}
	return flowOutcome{
		Done:        r.Done,
		Succeeded:   r.Succeeded,
		WantsMenu:   r.WantsMenu,
		WantsRepair: r.WantsRepair,
		URL:         r.URL,
		Elapsed:     r.Elapsed,
		ExitNote:    r.exitNote,
		SignalStop:  r.signalStop,

		MailRetired: r.Succeeded && r.mailRetired,
	}
}

// mailLinePrefix starts the engine's completion line saying it retired the
// old SMTP mail lines. Only the prefix is read; the engine's text after it
// is never shown (#339).
const mailLinePrefix = "Outgoing mail:"

// mailRetiredNote is the one fixed line the launcher shows for it.
const mailRetiredNote = "Outgoing mail: the old SMTP mail lines were removed; Orbit keeps mail settings itself now."

// serviceLabels are the names install.sh's completion lines give the
// optional services (its optional_service_not_ready labels), by the
// component their events carry. The lines are prose, so they are only
// ever shown, and only for a service whose events say it ended waiting.
var serviceLabels = map[string]string{
	"clamav": "Scanner: ",
	"tika":   "Document processing: ",
	"ollama": "Local model service: ",
}

// optionalStillWaiting reports whether e is an optional service's
// ending that did not fail the install: still starting, or stopped.
func optionalStillWaiting(e engine.Event) bool {
	return e.State == engine.StateWaiting && e.Reason == "optional-status" && e.Action == engine.ActionContinue
}

// engineReadyMsg carries the started engine stream (or the error that
// prevented it — fetch failure, unwritable temp dir).
type engineReadyMsg struct {
	stream *engine.Stream
	// configTree is the directory the engine was handed for its
	// configuration tree (deploy.ConfigTreeDir); cleanup removes it.
	configTree string
	cleanup    func() error
	// script is the install.sh the engine was started from, kept for
	// the run's retry.
	script []byte
	// stdin is the apply run's prompt pipe (an update's run that is not
	// its plan run): install.sh asks over it for settings it is missing.
	stdin io.WriteCloser
	err   error
}

// engineStoppedMsg ends the wait after Ctrl-C: the engine has exited
// (forced false) or the grace ran out with it still running (forced).
type engineStoppedMsg struct{ forced bool }

// engineStreamMsg wraps one message from the engine stream's channel.
type engineStreamMsg struct{ msg any }

// engineStreamEndedMsg reports the engine stream closing. Arriving
// while the run is still streaming, it means the engine stopped without
// ever saying how the run went.
type engineStreamEndedMsg struct {
	reason error
	// stream is the stream that ended: a retry's run ignores the
	// previous run's late ending (#296). Nil means the current one.
	stream *engine.Stream
}

// errNoEngineSender is what a run reports when it was built without a
// way to deliver engine output. It names the launcher, not the engine:
// the engine did nothing wrong.
var errNoEngineSender = errors.New("the launcher couldn't read the engine's output")

// errEngineStoppedEarly is the one reason every flow gives for a stream
// that closed before its DoneMsg.
var errEngineStoppedEarly = errors.New("the engine stopped without reporting how the run finished")

// errStillIncomplete is the failure when the engine refuses for
// configuration again on the retry that followed guided configuration.
//
//lint:ignore ST1005 shown as a whole sentence on the failure screen
var errStillIncomplete = errors.New("Orbit still says the configuration is incomplete.")

// streamWrap names the owning flow's messages for what the engine
// stream reader sees: one message from the stream, and the stream's
// end (reason is nil for an ordinary close). ended is handed the
// stream so a flow that starts several in turn can tell a superseded
// one's ending from its current one's.
type streamWrap struct {
	msg   func(msg any) tea.Msg
	ended func(s *engine.Stream, reason error) tea.Msg
}

// engineRunStream is the install/update run's wrapping.
var engineRunStream = streamWrap{
	msg:   func(msg any) tea.Msg { return engineStreamMsg{msg: msg} },
	ended: func(s *engine.Stream, reason error) tea.Msg { return engineStreamEndedMsg{reason: reason, stream: s} },
}

type engineRun struct {
	action    deploy.Action // the engine flag
	targetDir string
	title     string
	version   string
	// profile is the deployment profile an install requests
	// (deploy.ProfileEnv), sent on every start and retry; empty sends
	// none, as an update does.
	profile string
	// scanner is the virus-scanner choice an install carries
	// (deploy.ScannerEnv), sent on every start and retry; empty sends
	// none, as an update does.
	scanner string
	// channel is the release an update is pinned to (deploy.ChannelEnv),
	// sent on every start and retry; empty sends none, leaving
	// install.sh's own channel (#336).
	channel string
	// folderMoved is deploy.FolderMovedEnv's value (#1576), sent on every
	// start and retry; empty sends none.
	folderMoved string

	// planOnly makes this an update's plan run (#375, withPlan): install.sh
	// --update --plan, which changes nothing. Its end is not a success
	// screen: a plan is resolved from planLines and the exit code, and
	// planReady tells the UpdateModel to show it. A plan that names
	// missing settings is held (planHeld) while the guided configuration
	// collects them, then made ready.
	planOnly  bool
	planLines []string
	planReady bool
	planHeld  bool
	// noPrompts is the plan run made again without machine prompts
	// (#393), to get the configuration files Orbit hands over only on a
	// refusal; only its end and a failed start are read, and its lines
	// and events are dropped. replanTried keeps it to once per plan;
	// replanWait is the first run's stream not yet closed: it is
	// waited out before the second starts.
	noPrompts   bool
	replanTried bool
	replanWait  bool
	// planErr is a plan run that gave no usable plan (no plan line, a
	// malformed one, a usage error): the stopped screen says the update
	// can't go ahead, with these words.
	planErr error
	// forwardUnfinished is a plan run whose plan says forward=yes (#400):
	// an update begun in a terminal that cannot put the previous version
	// back. Only a terminal finishes it, so it is never offered here.
	forwardUnfinished bool
	// plan is the plan: the plan run's own once resolved, or the one the
	// apply run was started from (From, To and BackupDir for its
	// outcomes, #376).
	plan engine.UpdatePlan
	// replan makes the stopped screen's Update again ask for a fresh plan
	// run (replanWanted) instead of rerunning this one: the apply run's,
	// so the figures are read again and confirmed before a second backup.
	replan       bool
	replanWanted bool
	// backupPath is the apply run's `update backup path=` line;
	// rollback its `update rollback` line (#376). backingUp and
	// rollingBack are a backup or rollback under way, which a stop waits
	// out and never cuts short (held stops, #376); measuring the backup's
	// room is not a backup, and a stop then ends at once.
	backupPath  string
	rollback    *engine.UpdateRollback
	backingUp   bool
	rollingBack bool
	// gating is the health gate after a completed rollback, until the
	// installer's terminal event or exit: a stop waits it out (#376).
	gating bool

	state   engineRunState
	console ConsoleModel

	// width/height are remembered so an in-flow restart (the retry
	// after in-console configuration) rebuilds the console at size.
	width, height int

	stream  *engine.Stream
	cleanup func() error
	// script is the install.sh this run fetched. The retry after guided
	// configuration starts from it rather than fetching again, so a
	// network blip then cannot read as bad answers, and the retry runs
	// the same script that asked for the configuration.
	script []byte
	// configTree is where this run's engine copies its verified
	// configuration tree on a configuration refusal (ai/orbit#1225). It
	// lives until cleanup runs, which a refusal defers until the
	// configuration that follows it is over (releaseRunFiles).
	configTree string

	// cancelPrepare cancels the in-flight fetch-and-start. A Ctrl-C
	// while preparing cancels it and sets quitting; the run then quits
	// only when the preparation reports back, killing anything it
	// managed to start, so no engine is ever left running unobserved.
	cancelPrepare context.CancelFunc
	quitting      bool
	// handoffPending is the terminal handoff's preparation still
	// running: its staged files arrive only in installPreparedMsg, so a
	// Ctrl-C meanwhile waits for that message, as one while preparing
	// the engine does.
	handoffPending bool

	// cfg is the in-console configuration session, live while state is
	// runConfigCollect.
	cfg configCollect

	// retriedAfterConfig is set once guided configuration has led to an
	// engine retry in this run. A retry that refuses for configuration
	// again goes to the failure screen rather than round the same
	// session for ever; a fresh start from the menu is a new run.
	retriedAfterConfig bool

	// answers is the answers an update holds for install.sh's machine
	// prompts (#375): field name to value, filled while the plan run's
	// missing settings are collected, and read by the apply run, which is
	// answered from it over stdin. Nothing of it is written to the folder.
	answers map[string]string
	// stdin is the apply run's prompt pipe; answering is an apply-run
	// prompt the held answers do not cover, collected in the console
	// (runConfigCollect) while the engine waits for its answer.
	stdin     io.WriteCloser
	answering bool
	// pipe is the apply run's prompt exchange while the launcher answers
	// it from answers, unseen.
	pipe promptSession

	// collected is the guided configuration kept for the launcher
	// session (collectedConfig, owned by the InstallModel): every start,
	// the retry and Install again included, seeds the run's fresh
	// configuration tree from it. Nil until something is collected.
	collected *collectedConfig

	// Outcome evidence, gathered from events and the exit code.
	// waiting holds the optional services whose last event was
	// optionalStillWaiting; completed is the success event seen, after
	// which completion holds the stdout lines that may name them (a few:
	// one per service is what the installer prints).
	waiting    map[string]bool
	completed  bool
	completion []string
	// mailRetired is set when a completion line starts mailLinePrefix.
	mailRetired   bool
	configRefused bool
	lastFailed    *engine.Event
	stderrTail    []string
	runErr        error

	// pendingCommand is the command of a recovery-command line that was
	// the last stdout line; recoveryCommand is it adopted by the terminal
	// failure that followed with recovery=command (orbit
	// docs/engine-events.md, "Recovery command (v0)"). copiedCommand is
	// the failure screen's Copy command row having copied it.
	pendingCommand  string
	recoveryCommand string
	copiedCommand   bool

	// signalQuit is a SignalQuitMsg that has reached the run: the
	// launcher quits when the run ends, in outcomeOf's place.
	signalQuit bool

	// How the run stopped, as far as the launcher can tell (stopKind):
	// sawEvent is any event having arrived; rollbackSeen a rollback-phase
	// one; optionalSeen an optional-phase one; committed one from after
	// the installer's commit (engine.Event.AfterCommit), past which a
	// stopped Update rolls forward instead of undoing anything; startFailed the launcher's own failure to fetch or start the
	// installer; exited the installer's failing exit ending the run, and
	// streamCut its stream closing before it said how the run went.
	// handoffRefused is the strict mode's refusal of the terminal
	// handoff. folderEntries is the folder's listing, read once by a
	// command on entering the screen when nothing was written to it:
	// folderRead is that read (nil when none was started), folderPending
	// it not having answered yet, folderFailed its error or no answer in
	// time (readFolderCmd).
	sawEvent       bool
	rollbackSeen   bool
	optionalSeen   bool
	committed      bool
	startFailed    bool
	exited         bool
	streamCut      bool
	handoffRefused bool
	folderEntries  []string
	folderRead     *folderRead
	folderPending  bool
	folderFailed   bool

	// handoffByHand is the terminal handoff chosen from the failure
	// screen rather than reached as a fallback; handoffErr is why its
	// preparation failed, shown below the failure it was meant to answer.
	handoffByHand bool
	handoffErr    error

	// exitNote is set only when the launcher killed an installer that
	// was still undoing its work; main prints it after the screen closes
	// and exits 1. Empty means a clean stop, or no stop.
	exitNote string

	// signalStop is the signal that quit an Update past its commit.
	signalStop os.Signal

	// menu is the cursor on whichever post-run screen is showing; each
	// screen names its own rows (stoppedRows).
	menu menu

	// Done/Succeeded/WantsMenu/WantsRepair are read by the owning flow
	// model and AppModel. URL, Elapsed and ServiceNotes feed the success
	// screen.
	Done         bool
	Succeeded    bool
	WantsMenu    bool
	WantsRepair  bool
	URL          string
	Elapsed      time.Duration
	ServiceNotes []string

	// send pushes a message into the event loop from outside it, for
	// the engine stream reader. Production wires this from the program;
	// a run without it cannot read the engine at all and says so.
	send func(tea.Msg)

	// Test seams; nil gets the real implementations.
	engineRunSeams
}

func newEngineRun(action deploy.Action, targetDir, title, version string) engineRun {
	return engineRun{
		action:    action,
		targetDir: targetDir,
		title:     title,
		version:   version,
	}
}

// start begins the run: the console starts its clock now, and the
// engine is fetched and launched in the background.
func (r engineRun) start(width, height int) (engineRun, tea.Cmd) {
	r.state = runPreparing
	r.width, r.height = width, height
	if !r.noPrompts {
		// The plan run made again (#393) carries on the first one's screen.
		r.console = newConsole(r.title, r.version, r.now)
	}
	r.console = r.console.setSize(width, height)
	prepare := r.prepareEngine
	targetDir, action, script, profile, scanner, channel, folderMoved, plan := r.targetDir, string(r.action), r.script, r.profile, r.scanner, r.channel, r.folderMoved, r.planOnly
	noPrompts := r.noPrompts
	seed := r.collected.seed()
	ctx, cancel := context.WithCancel(context.Background())
	r.cancelPrepare = cancel
	return r, func() tea.Msg {
		if prepare == nil {
			if script != nil {
				return startEngine(ctx, script, targetDir, action, profile, scanner, channel, folderMoved, seed, plan, noPrompts)
			}
			return prepareEngineAs(ctx, targetDir, action, profile, scanner, channel, folderMoved, seed, plan, noPrompts)
		}
		stream, cleanup, err := prepare(ctx, targetDir, action)
		return engineReadyMsg{stream: stream, cleanup: cleanup, err: err}
	}
}

// defaultPrepareEngine fetches install.sh and starts it as the
// detached, piped, plain-mode engine run, reporting the configuration tree
// directory the engine was handed.
func defaultPrepareEngine(ctx context.Context, targetDir, action string) engineReadyMsg {
	return prepareEngineAs(ctx, targetDir, action, "", "", "", "", "", false, false)
}

// prepareEngineAs is defaultPrepareEngine for a run that requests a
// deployment profile (deploy.ProfileEnv; empty requests none), carries the
// scanner choice (deploy.ScannerEnv; empty sends none), is pinned
// to channel (deploy.ChannelEnv; empty pins nothing) and hands in the
// configuration collected at seed (empty hands in none); plan makes it an
// update's plan run (deploy.WithPlan).
func prepareEngineAs(ctx context.Context, targetDir, action, profile, scanner, channel, folderMoved, seed string, plan, noPrompts bool) engineReadyMsg {
	script, err := deploy.FetchInstallScript(ctx)
	if err != nil {
		return engineReadyMsg{err: err}
	}
	return startEngine(ctx, script, targetDir, action, profile, scanner, channel, folderMoved, seed, plan, noPrompts)
}

// startEngine stages script and starts it as the engine run, carrying
// profile, scanner and channel in the environment when there are, and seeding the
// run's configuration tree from seed when it is set.
func startEngine(ctx context.Context, script []byte, targetDir, action, profile, scanner, channel, folderMoved, seed string, plan, noPrompts bool) engineReadyMsg {
	// A cancel that lands after the script arrived must still stop the
	// engine from starting: once started, only the model can kill it.
	if err := ctx.Err(); err != nil {
		return engineReadyMsg{err: err}
	}
	cmd, cleanup, err := deploy.BuildEngineCommandWithConfig(script, targetDir, deploy.Action(action), seed)
	if err != nil {
		return engineReadyMsg{err: err}
	}
	update := deploy.Action(action) == deploy.ActionUpdate
	if plan {
		deploy.WithPlan(cmd)
	}
	if update && noPrompts {
		// The plan again, as install.sh then refuses and hands the
		// configuration over (#393).
		deploy.WithoutMachinePrompts(cmd)
	} else if update {
		// Both of an update's runs ask in machine prompts (#375): the
		// plan run lists the missing settings, and the apply run asks
		// for them over its stdin.
		deploy.WithMachinePrompts(cmd)
	}
	deploy.WithProfile(cmd, profile)
	deploy.WithScanner(cmd, scanner)
	deploy.WithChannel(cmd, channel)
	deploy.WithFolderMoved(cmd, folderMoved)
	var stream *engine.Stream
	var stdin io.WriteCloser
	if update && !plan {
		stream, stdin, err = engine.StartInteractive(cmd)
	} else {
		stream, err = engine.Start(cmd)
	}
	if err != nil {
		cleanup()
		return engineReadyMsg{err: err}
	}
	return engineReadyMsg{stream: stream, configTree: deploy.ConfigTreeDir(cmd), cleanup: cleanup, script: script, stdin: stdin}
}

// releaseRunFiles removes what the engine run staged — install.sh and
// its configuration tree — once nothing needs them any more. A
// configuration refusal holds them past the run's end, for the
// configuration session; every way out of that (a retry, the terminal
// handoff, leaving, quitting, a failure) comes through here. While the
// configuration session's preparation is still writing into the tree,
// the removal waits for it to finish (configLate).
func (r *engineRun) releaseRunFiles() {
	if r.cleanup != nil {
		cleanup := r.cleanup
		r.cleanup = nil
		release := func() { _ = cleanup() }
		if r.cfg.late == nil || !r.cfg.late.releaseRunFilesAfter(release) {
			release()
		}
	}
	r.configTree = ""
	r.endPrompts()
}

// readEngineStream starts the one long-lived reader for an engine
// stream, and is the only code that reads one: the install/update run,
// Repair and in-console configuration all come through here, each with
// its own wrapping (#206).
//
// It replaces a chain of one-shot commands, where each message was
// fetched by a command that had to hand back a fresh one (#159). That
// chain held a single token, and every path that failed to pass it on
// stopped the run for good: the engine kept writing, the channel kept
// filling, and nothing ever read it again. Because the launcher runs
// with no tick chain under ORBIT_LAUNCHER_NO_ANIMATION, the program
// then had nothing at all left to wake it, and looked frozen while
// being merely idle.
//
// A re-arm inside the message handler could not fix that, as the
// compat run on 2026-09-10 showed: the handler only runs when a message
// arrives, and the only thing that delivers messages is the pump it was
// meant to revive.
//
// A goroutine reading until the channel closes holds no token to lose.
// It ends by saying so, so a stream that stops early becomes a failure
// the operator can see rather than a screen that never changes.
//
// Messages reach the flow in the order the engine wrote them, because
// send delivers each one before the next is read; the flows' state
// guards depend on that order.
func readEngineStream(send func(tea.Msg), s *engine.Stream, wrap streamWrap) tea.Cmd {
	if send == nil {
		// Every production path sets this. A nil sender means the flow
		// was built without one, and the run would otherwise wait in
		// silence for messages nothing can deliver — the exact failure
		// this reader exists to remove, so it fails loudly instead.
		logDiag("engine stream: no sender wired for this run")
		return func() tea.Msg {
			return wrap.ended(s, errNoEngineSender)
		}
	}
	return func() tea.Msg {
		go func() {
			for msg := range s.C {
				send(wrap.msg(msg))
			}
			send(wrap.ended(s, nil))
		}()
		return nil
	}
}

// update handles every message while an engine run owns the screen. A
// SignalQuitMsg is remembered (signalQuit): nobody may be left to see how
// the run ended, so the launcher quits as soon as it has, as Remove's and
// Repair's flows do, whether it finished (a stop that came after the
// installer disarmed its rollback ends in success) or stopped.
func (r engineRun) update(msg tea.Msg) (engineRun, tea.Cmd) {
	if _, ok := msg.(SignalQuitMsg); ok {
		// Handled as the Ctrl-C key is, which decides this message.
		r.signalQuit = true
		return r.handle(msg)
	}
	r, cmd := r.handle(msg)
	if r.signalQuit && (r.Done || r.state == runFailed) {
		return r.quitNow(false)
	}
	return r, cmd
}

func (r engineRun) handle(msg tea.Msg) (engineRun, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		r.width, r.height = msg.Width, msg.Height
		r.console = r.console.setSize(msg.Width, msg.Height)
		return r, nil

	case tickMsg:
		r.console = r.console.advance()
		return r, tick()

	case engineReadyMsg:
		if r.quitting {
			if msg.stream != nil {
				// The engine started after all: stop it as Ctrl-C stops a
				// running one, so its EXIT trap can roll back what it began.
				r.stream, r.cleanup, r.configTree, r.stdin = msg.stream, msg.cleanup, msg.configTree, msg.stdin
				r, stop := r.beginStop()
				return r, tea.Batch(stop, readEngineStream(r.send, r.stream, engineRunStream))
			}
			if msg.cleanup != nil {
				_ = msg.cleanup()
			}
			return r, tea.Quit
		}
		if msg.err != nil && r.noPrompts {
			// The plan can't be run again: collect from an empty
			// directory, which falls back as before (#393).
			r.noPrompts = false
			return r.beginConfigCollect()
		}
		if msg.err != nil {
			r.runErr = msg.err
			r.startFailed = true
			return r.enterStopped()
		}
		r.stream = msg.stream
		r.cleanup = msg.cleanup
		r.configTree = msg.configTree
		r.stdin = msg.stdin
		if msg.script != nil {
			r.script = msg.script
		}
		r.state = runStreaming
		return r, readEngineStream(r.send, r.stream, engineRunStream)

	case engineStreamMsg:
		if d, done := msg.msg.(engine.DoneMsg); done && r.state == runStopping {
			// A stop that reaches the installer after it disarmed its
			// rollback (database and application ready — orbit
			// docs/engine-events.md) only ends the optional waits: the
			// run finishes with its completion event and exit 0 and
			// nothing is undone, so it is the success it is, keyed as
			// every outcome is off the event plus the exit code.
			if d.Err == nil && r.completed {
				return r.handleStream(msg.msg)
			}
			// An Update stopped after its commit undoes nothing: the
			// installer finishes the step it was in and ends with one
			// terminal failure naming it, action retry before any
			// container was started and repair from compose up on
			// (orbit docs/engine-events.md, "install.sh after the
			// commit", #1518). That is where the deployment was left,
			// so the person sees it on the stopped screen rather than
			// a quit that hides it.
			if r.action == deploy.ActionUpdate && d.Err != nil && r.lastFailed != nil {
				return r.handleStream(msg.msg)
			}
			// The installer finished its own stop. Whatever it exited
			// with, the operator asked for this: not a failure.
			return r.quitNow(false)
		}
		return r.handleStream(msg.msg)

	case engineStoppedMsg:
		if r.state != runStopping {
			return r, nil
		}
		if !msg.forced || r.held() {
			// The installer's exit is not the end of its stream: its
			// last lines and its DoneMsg are still on the way (bounded
			// by the command's WaitDelay), and that DoneMsg says
			// whether the stop undid the run or finished it. A backup or
			// rollback under way is never cut short (#376): the grace
			// running out then kills nothing, and the stream still
			// brings the DoneMsg when install.sh ends.
			return r, nil
		}
		return r.quitNow(true)

	case engineStreamEndedMsg:
		return r.handleStreamEnded(msg)

	case folderReadMsg:
		return r.gotFolder(msg), nil

	case configPlanMsg, configStepMsg, configStreamMsg, configStreamEndedMsg, configRecheckMsg, configAdoptedMsg, issuerCheckedMsg:
		return r.handleConfigMsg(msg)

	case installPreparedMsg:
		r.handoffPending = false
		if r.quitting {
			if msg.cleanup != nil {
				_ = msg.cleanup()
			}
			return r, tea.Quit
		}
		if msg.err != nil && r.handoffByHand {
			// Chosen on the failure screen: that failure still stands,
			// and the preparation's error goes beneath it.
			r.handoffErr = msg.err
			r.state = runFailed
			return r, nil
		}
		if msg.err != nil {
			// The preparation's own error, not an earlier refusal the
			// handoff was meant to answer.
			r.forgetStop()
			r.runErr = msg.err
			r.state = runFailed
			return r, nil
		}
		r.cleanup = msg.cleanup
		handoff := r.runHandoff
		if handoff == nil {
			handoff = defaultRunHandoff
		}
		return r, handoff(msg.cmd)

	case installFinishedMsg:
		if r.cleanup != nil {
			r.cleanup()
			r.cleanup = nil
		}
		if msg.err != nil {
			// The handoff's own result, not the failure it answered.
			r.forgetStop()
			r.runErr = msg.err
			r.state = runFailed
			return r, nil
		}
		return r.succeed()

	case tea.KeyPressMsg:
		return r.handleKey(msg)

	case SignalQuitMsg:
		// An Update past its commit is left to finish: an interrupt
		// would undo nothing (orbit docs/engine-events.md, "install.sh
		// after the commit", #1518), and nobody may be left to wait for
		// it. The installer leads its own session, so the hangup did not
		// reach it either; the launcher sends it nothing and quits.
		// Quitting closes the installer's stdout pipe: it survives that
		// only because Orbit's install.sh ignores SIGPIPE (trap '' PIPE).
		if r.state == runStreaming && r.action == deploy.ActionUpdate && r.committed {
			r.signalStop = msg.Signal
			return r.quitNow(false)
		}
		// A hangup or terminate that repeats while the stop it asked for
		// is running is the same request again, not the force a second
		// Ctrl-C is: the installer keeps its grace to roll back, and the
		// grace timer still kills one that ignores it.
		if r.state == runStopping {
			return r, nil
		}
		return r.handleKey(ctrlCPress)

	case tea.PasteMsg:
		// Only the configuration prompt takes a paste (#222), and not
		// while an OIDC issuer answer is held for its check (#314).
		if r.state == runConfigCollect && !r.cfg.issuer.busy() {
			r.cfg.session = r.cfg.session.paste(msg.Content)
		}
		return r, nil
	}
	return r, nil
}

func (r engineRun) handleStream(msg any) (engineRun, tea.Cmd) {
	if r.noPrompts {
		// The plan run made again (#393): only its end counts, whatever
		// the exit, and the held plan is left alone.
		if _, done := msg.(engine.DoneMsg); done {
			r.noPrompts = false
			return r.beginConfigCollect()
		}
		return r, nil
	}
	switch m := msg.(type) {
	case engine.EventMsg:
		if r.state == runStopping && m.Event.NeedsConfiguration() {
			// A stop closes the prompt pipe, and an installer that was
			// asking answers with the configuration refusal: that is the
			// stop the person asked for, not a refusal to collect for, so
			// it ends as the same stop with no prompt open does (#375).
			return r, nil
		}
		r.console = r.console.observeEvent(m.Event)
		r.sawEvent = true
		if m.Event.Phase == engine.PhaseRollback {
			r.rollbackSeen = true
		}
		switch m.Event.Phase {
		case engine.PhaseBackup:
			// The hold starts with the backup itself: measuring the room
			// (reason=backup-space) takes nothing and a stop ends it at once.
			// A late non-terminal measuring event leaves a hold already
			// begun alone; a terminal backup event ends it.
			if !backupSpaceUnderway(m.Event) {
				r.backingUp = (m.Event.State == engine.StateStarting || m.Event.State == engine.StateRunning) &&
					m.Event.Reason != engine.ReasonBackupSpace
			}
		case engine.PhaseRollback:
			switch m.Event.State {
			case engine.StateRunning:
				r.rollingBack = true
			case engine.StateCompleted, engine.StateFailed, engine.StateBlocked:
				r.rollingBack = false
			}
			// A completed rollback is followed by the health gate, which
			// runs until the installer's terminal event or exit.
			r.gating = m.Event.State == engine.StateCompleted
		}
		if m.Event.IsTerminalFailure() || m.Event.IsSuccess() {
			r.gating = false
		}
		if m.Event.Phase == engine.PhaseOptional {
			r.optionalSeen = true
		}
		if m.Event.AfterCommit() {
			r.committed = true
		}
		// The command counts only when its line came just before the
		// terminal failure that says it was printed.
		if m.Event.IsTerminalFailure() && m.Event.Recovery == engine.RecoveryHasCommand {
			r.recoveryCommand = r.pendingCommand
		}
		r.pendingCommand = ""
		if _, optional := serviceLabels[m.Event.Component]; optional {
			if r.waiting == nil {
				r.waiting = map[string]bool{}
			}
			r.waiting[m.Event.Component] = optionalStillWaiting(m.Event)
		}
		if m.Event.IsSuccess() {
			r.completed = true
		}
		if m.Event.NeedsConfiguration() {
			r.configRefused = true
		}
		if m.Event.IsTerminalFailure() {
			failed := m.Event
			r.lastFailed = &failed
		}
		return r, nil

	case engine.RawLineMsg:
		if r.stdin != nil && !m.Truncated {
			if r, ok := r.answerPrompt(m.Text); ok {
				return r, nil
			}
		}
		r.console = r.console.observeRaw(m.Text)
		// Only a whole recovery-command line is a command: any other
		// line, or a line the reader cut, clears one that came before.
		r.pendingCommand = ""
		if command, ok := engine.RecoveryCommand(m.Text); ok && !m.Truncated {
			r.pendingCommand = command
		}
		if !m.Truncated {
			if r.planOnly && len(r.planLines) < maxConsoleEntries {
				if _, ok, _ := engine.ParseUpdatePlan(m.Text); ok {
					r.planLines = append(r.planLines, m.Text)
				}
			}
			if b, ok, err := engine.ParseUpdateBackup(m.Text); ok && err == nil {
				r.backupPath = b.Path
			}
			if rb, ok, err := engine.ParseUpdateRollback(m.Text); ok && err == nil {
				r.rollback = &rb
			}
		}
		if r.completed && strings.HasPrefix(m.Text, mailLinePrefix) {
			r.mailRetired = true
		}
		if r.completed && len(r.completion) < 2*len(serviceLabels) && serviceLine(m.Text) {
			r.completion = append(r.completion, m.Text)
		}
		return r, nil

	case engine.DoneMsg:
		r.stderrTail = m.StderrTail
		r.gating = false
		r.endPrompts()
		if r.planOnly {
			// A plan run's configuration refusal is a refusal like any
			// other: the plan run runs with machine prompts, so missing
			// settings come as missing-config, and nothing is collected
			// or adopted into the folder before Yes (#375).
			return r.resolvePlan(m)
		}
		if m.Err == nil || !r.configRefused {
			r.releaseRunFiles()
		}
		if m.Err == nil {
			return r.succeed()
		}
		r.runErr = m.Err
		if r.configRefused && r.retriedAfterConfig {
			// Guided configuration already ran and the engine still
			// refuses: another session would ask the same again.
			r.releaseRunFiles()
			// The refusal event would otherwise be shown instead.
			r.lastFailed = nil
			r.runErr = errStillIncomplete
			r.state = runFailed
			r.menu = menu{}
			return r, nil
		}
		if r.configRefused {
			// The engine's documented configuration-required refusal:
			// the target was rolled back, and the fix is the guided
			// configuration, which starts at once — in-console from the
			// configuration tree the engine just handed over, which is
			// why the run's files are kept until that is over.
			return r.beginConfigCollect()
		}
		r.exited = true
		return r.enterStopped()
	}
	return r, nil
}

// resolvePlan ends a plan run (#375): engine.ResolveUpdatePlan decides
// from the plan lines and the exit code. A plan is made ready for the
// UpdateModel, or held first while the guided configuration collects
// the settings it names missing; no plan is the stopped screen. A
// failing exit with a terminal event is read as every update failure
// is (failedKind), and one without is the installer dying unexplained:
// the run's own events stand in for the event lines, which planLines
// does not keep.
func (r engineRun) resolvePlan(done engine.DoneMsg) (engineRun, tea.Cmd) {
	exit := done.ExitCode
	if done.Err == nil {
		exit = 0
	} else if exit == 0 {
		exit = 1 // a wait or start failure: never read as a plan
	}
	plan, err := engine.ResolveUpdatePlan(r.planLines, exit)
	var failure *engine.UpdateFailure
	switch {
	case err == nil && plan.Forward:
		r.releaseRunFiles()
		r.forwardUnfinished = true
		return r.enterStopped()
	case err == nil && plan.MissingConfigKnown && len(plan.MissingConfig) > 0:
		// The tree install.sh handed over is the session's, kept until
		// the collection is over; the answers are held (answers), and the
		// tree is dropped unadopted (adoptAndRetry).
		r.plan, r.planHeld = plan, true
		// A stubbed prepareConfig (tests) decides for itself what is there.
		if !r.replanTried && r.prepareConfig == nil && !configHandedOver(r.configTree) {
			// Machine prompts made the plan succeed, so Orbit handed
			// nothing over: run the plan once more without them (#393).
			r.replanTried, r.replanWait = true, true
			return r, nil
		}
		return r.beginConfigCollect()
	case err == nil:
		r.releaseRunFiles()
		r.plan = plan
		return r.readyPlan(), nil
	case errors.As(err, &failure), errors.Is(err, engine.ErrNoTerminalEvent):
		r.releaseRunFiles()
		r.runErr = done.Err
		r.exited = true
		return r.enterStopped()
	}
	r.releaseRunFiles()
	r.runErr = done.Err
	r.planErr = err
	return r.enterStopped()
}

// configHandedOver reports whether dir holds any of the files install.sh
// hands over.
func configHandedOver(dir string) bool {
	entries, err := os.ReadDir(dir)
	return dir != "" && err == nil && len(entries) > 0
}

// readyPlan marks the plan run finished with its plan, for the
// UpdateModel to show: not a success, and no outcome of its own.
func (r engineRun) readyPlan() engineRun {
	r.planReady, r.planHeld = true, false
	r.state = runSucceeded
	return r
}

// handleStreamEnded closes out a run whose stream has stopped.
//
// Arriving after the run resolved, it is the ordinary case: DoneMsg was
// handled and the channel closed behind it, so there is nothing to do.
// Arriving while the run is still streaming, or stopping (the installer
// exited by itself and its stream closed before its DoneMsg came), the
// engine stopped without reporting an outcome, and the honest thing is
// to say so — a run that cannot be reported on has failed, whatever it
// managed to do first. The stopping screen has nothing left to wait for.
func (r engineRun) handleStreamEnded(msg engineStreamEndedMsg) (engineRun, tea.Cmd) {
	if r.state != runStreaming && r.state != runStopping {
		return r, nil
	}
	if msg.stream != nil && msg.stream != r.stream {
		return r, nil // the previous run's stream, ending after the retry started (#296)
	}
	if r.replanWait && r.state == runStopping {
		// Stopped between the two plan runs: nothing is left to end.
		return r.quitNow(false)
	}
	if r.replanWait && r.state == runStreaming {
		// The first plan run's stream has closed: start the second (#393).
		r.replanWait, r.noPrompts = false, true
		r.releaseRunFiles()
		return r.start(r.width, r.height)
	}
	if r.noPrompts && r.state == runStreaming {
		// The plan run made again closed early: as if it had ended (#393).
		r.noPrompts = false
		return r.beginConfigCollect()
	}
	if r.state == runStopping && errors.Is(msg.reason, errNoEngineSender) {
		// Nobody was reading the stream, so it has not been seen to
		// close; the stop's own messages end the run.
		return r, nil
	}
	logDiag("engine stream: closed before the run finished")
	if r.cleanup != nil {
		r.cleanup()
		r.cleanup = nil
	}
	r.runErr = msg.reason
	if r.runErr == nil {
		r.runErr = errEngineStoppedEarly
	}
	r.streamCut = true
	return r.enterStopped()
}

// succeed resolves the deployment's URL and finishes the run.
func (r engineRun) succeed() (engineRun, tea.Cmd) {
	detect := r.detect
	if detect == nil {
		detect = deploy.Detect
	}
	if d, err := detect(r.targetDir); err == nil && d != nil {
		r.URL = d.AppURL
	}
	r.ServiceNotes = r.serviceNotes()
	if r.backupPath != "" {
		// First in the notes slot (#376).
		r.ServiceNotes = append([]string{updateBackupNote(r.backupPath)}, r.ServiceNotes...)
	}
	r.Elapsed = r.console.elapsed()
	r.state = runSucceeded
	r.Done = true
	r.Succeeded = true
	return r, nil
}

// serviceLine reports whether line starts with an optional service's label.
func serviceLine(line string) bool {
	for _, label := range serviceLabels {
		if strings.HasPrefix(line, label) {
			return true
		}
	}
	return false
}

// serviceNotes are the completion lines naming an optional service its
// events say is still starting or stopped, in the installer's order.
func (r engineRun) serviceNotes() []string {
	var notes []string
	for _, line := range r.completion {
		for component, label := range serviceLabels {
			if r.waiting[component] && strings.HasPrefix(line, label) {
				notes = append(notes, line)
			}
		}
	}
	return notes
}

// beginHandoff hands the real terminal to the interactive installer —
// the config collection stretch. Deliberately flagless: install.sh's
// own menus pick the right action for whatever state the target is in,
// on any engine generation.
//
// Under ORBIT_LAUNCHER_REQUIRE_IN_CONSOLE_CONFIG the handoff is
// refused outright and the run stops on the failure screen instead.
// The gate sits here rather than at each fallback so that the menu
// row offering the handoff by hand cannot quietly reopen the path the
// variable exists to close — with it set, this process never reaches
// install.sh's interactive prompts, which is what lets CI treat one of
// those prompts appearing as proof of the in-console path.
func (r engineRun) beginHandoff() (engineRun, tea.Cmd) {
	r.handoffByHand = false
	r.handoffErr = nil
	// The handoff stages its own install.sh and configuration tree; a
	// refused run's are done with.
	r.releaseRunFiles()
	if requireInConsoleConfig() {
		logDiag("refusing the terminal handoff: " + requireInConsoleEnv + " is set")
		// The strict refusal is now the reason this run stopped, so
		// the earlier evidence must not render in its place.
		r.forgetStop()
		r.handoffRefused = true
		// The variable's name is in the diagnostic line above.
		r.runErr = errors.New("in-console configuration required — terminal handoff refused")
		r.state = runFailed
		r.menu = menu{}
		return r, nil
	}
	r.state = runHandoffRunning
	prepare := r.prepareInstall
	if prepare == nil {
		prepare = defaultPrepareInstall
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancelPrepare = cancel
	r.handoffPending = true
	return r, prepareInstallCmd(ctx, prepare, r.targetDir)
}

func (r engineRun) handleKey(msg tea.KeyPressMsg) (engineRun, tea.Cmd) {
	if isCtrlC(msg) {
		if r.state == runPreparing || (r.state == runHandoffRunning && r.handoffPending) {
			// Nothing to kill yet: cancel the preparation and quit when
			// it reports back (the engineReadyMsg and installPreparedMsg
			// cases), which is when its staged files can be removed.
			r.quitting = true
			if r.cancelPrepare != nil {
				r.cancelPrepare()
			}
			return r, nil
		}
		if r.state == runConfigCollect && r.answering {
			r.endPrompting()
		}
		if r.state == runStreaming && r.stream != nil {
			return r.beginStop()
		}
		if r.state == runStopping && r.held() {
			// A second Ctrl-C never cuts a backup or rollback short.
			return r, nil
		}
		// Anything else, including a second Ctrl-C while stopping, is
		// the usual force.
		return r.quitNow(true)
	}

	switch r.state {
	case runConfigSignInMode:
		return r.handleConfigSignInModeKey(msg)

	case runConfigCollect:
		return r.handleConfigKey(msg)

	case runFailed:
		return r.handleMenuKey(msg, r.stoppedRows(), func(label string) (engineRun, tea.Cmd) {
			switch label {
			case removeCopy:
				// Stays on the screen and copies again on every Enter,
				// as Remove's does.
				r.copiedCommand = true
				return r, copyToClipboard(os.Stdout, strings.Join(visibleWords(r.recoveryCommand), " "))
			case installAgain, updateAgain:
				if r.replan {
					// An apply run's Update again is a fresh plan, the
					// UpdateModel's to start (#375).
					r.releaseRunFiles()
					r.replanWanted = true
					return r, nil
				}
				// The same run again, in-flow: the profile and the
				// notice stand. After an unfinished rollback the
				// installer finishes putting the folder back first.
				return r.retryEngine()
			case openRepair:
				// The services are in place: Repair, on this folder.
				r.releaseRunFiles()
				r.Done = true
				r.WantsRepair = true
				return r, nil
			case guidedInstaller:
				r, cmd := r.beginHandoff()
				r.handoffByHand = true
				return r, cmd
			case "Menu":
				r.Done = true
				r.WantsMenu = true
				return r, nil
			default: // Exit
				return r, tea.Quit
			}
		})
	}
	return r, nil
}

// beginStop is Ctrl-C mid-run: SIGTERM so install.sh's EXIT trap can
// roll the run back, then a wait on the engine's exit bounded by
// stopGrace (the pattern of docker stop and systemd's TimeoutStopSec),
// or by afterCommitStopGrace past the commit, where compose up runs to
// its own bound first: an Update then rolls forward, a fresh Install
// rolls back (#297). A resumed Update takes it too, commit event or not:
// the earlier run may already be past the commit.
// Nothing here cancels a context the engine was built on: its
// detachedCommand cancel would SIGKILL the group before the trap ran,
// and BuildEngineCommand builds it on context.Background().
func (r engineRun) beginStop() (engineRun, tea.Cmd) {
	stream, grace := r.stream, stopGrace
	if r.committed || r.resumed() {
		grace = afterCommitStopGrace(os.Getenv)
	}
	// A prompt waiting on the apply run's stdin gets the protocol's
	// end-of-input abort, so the installer stops at once rather than
	// waiting out the grace (#375).
	r.endPrompts()
	stream.Terminate()
	r.state = runStopping
	return r, func() tea.Msg {
		select {
		case <-stream.Done():
			return engineStoppedMsg{}
		case <-time.After(grace):
			return engineStoppedMsg{forced: true}
		}
	}
}

// resumed says this is an update carrying on an interrupted one with the
// backup it took (resumes, on the plan the apply run was handed).
func (r engineRun) resumed() bool {
	return r.action == deploy.ActionUpdate && resumes(r.plan)
}

// held says a stop is waiting out an update's backup, rollback or the
// health gate after a completed rollback, which the launcher never cuts
// short (#376).
func (r engineRun) held() bool {
	return r.action == deploy.ActionUpdate && (r.backingUp || r.rollingBack || r.gating)
}

// quitNow ends the run and the launcher, killing the engine first if
// force is set (it is a no-op once the engine has been reaped).
func (r engineRun) quitNow(force bool) (engineRun, tea.Cmd) {
	killed := false
	if r.stream != nil && force {
		killed = r.stream.Kill()
	}
	// The alt screen is gone by the time anyone could read this, so the
	// note rides out on the final model and main prints it. Only a kill
	// that landed on a live installer earns the note: a second Ctrl-C or
	// the grace timer can arrive after the installer has already exited
	// by itself, and that stop was clean. The note is never overwritten:
	// the killed installer's own DoneMsg can still be handled before the
	// quit.
	if killed && r.state == runStopping && r.exitNote == "" {
		r.exitNote = forcedStopNote(r.action, r.resumed())
	}
	r.cfg.close()
	// A removal this defers to a configuration preparation still
	// running is finished before the process exits
	// (FinishDeferredCleanup, from cmd/orbit-launcher).
	r.releaseRunFiles()
	return r, tea.Quit
}

// forcedStopNote is the owner's wording for a stop whose installer was
// still undoing its work when the launcher ended it. A stopped update
// says "before updating again" (decision 21a) and names Orbit's services
// rather than the folder. A forced stop can land only outside a backup
// or rollback, which are never cut short (#376), so an update's note
// reads the same before and after its commit. A resumed update's claims no
// undoing and nothing put back: the earlier run may have got further.
func forcedStopNote(action deploy.Action, resumed bool) string {
	if resumed {
		return "the update was stopped, but Orbit's installer was still working when the launcher stopped waiting and ended it. " +
			"Orbit's services may not all be running — choose Update again to carry on with the update."
	}
	if action == deploy.ActionUpdate {
		return "the update was stopped, but Orbit's installer was still undoing its work when the launcher stopped waiting and ended it. " +
			"Orbit's services may not all be running — open Repair to check them before updating again."
	}
	return "the " + string(action) + " was stopped, but Orbit's installer was still undoing its work when the launcher stopped waiting and ended it. " +
		"The folder and the Docker containers and volumes it created may be half restored — check them before installing again."
}

// handleMenuKey drives a post-run screen's menu over items: Esc is back
// to the main menu, and Enter hands choose the selected row's label.
func (r engineRun) handleMenuKey(msg tea.KeyPressMsg, items []string, choose func(string) (engineRun, tea.Cmd)) (engineRun, tea.Cmd) {
	var chosen string
	var back bool
	r.menu, chosen, back = r.menu.over(items).onScreen(msg)
	if back {
		r.releaseRunFiles()
		r.Done = true
		r.WantsMenu = true
		return r, nil
	}
	if chosen == "" {
		return r, nil
	}
	return choose(chosen)
}

// The stopped screen's rows (#257). Each way a run can stop offers only
// the rows that can move the person on, then Menu and Exit.
const (
	// installAgain and updateAgain run the same step again, in-flow.
	installAgain = "Install again"
	updateAgain  = "Update again"
	// openRepair is offered when the services were left in place.
	openRepair = "Open Repair"
	// guidedInstaller hands the terminal to install.sh's own prompts:
	// the honest remedy only for an installer that reports nothing, or
	// for configuration still refused, since anywhere else it runs the
	// same install.sh into the same refusal.
	guidedInstaller = "Open the guided installer"
)

// stopKind is how a run stopped, as far as the launcher can tell from
// the facts it has: the terminal failure's action, a rollback seen, a
// recovery command, any event at all, its own failure to start the
// installer. Never the installer's prose, which the contract says is
// unstable.
type stopKind int

const (
	// stoppedOther is a failure of the configuration session or of the
	// guided installer: its own words, as before.
	stoppedOther stopKind = iota
	// stoppedBeforeWriting is a retry with no rollback: the installer arms
	// its rollback only once it may write, so nothing was written.
	stoppedBeforeWriting
	// stoppedUndone is a retry after a rollback: the folder and Docker are
	// as they were.
	stoppedUndone
	// stoppedUndoneButDocker is a retry whose rollback left one command to
	// run (#261).
	stoppedUndoneButDocker
	// stoppedNotFullyUndone is an abort after a rollback, or with a
	// recovery command: the folder could not be put back.
	stoppedNotFullyUndone
	// stoppedCannotGoAhead is an abort before anything was written, or an
	// action the launcher does not know.
	stoppedCannotGoAhead
	// stoppedNotReady is a repair: the services were left in place.
	stoppedNotReady
	// stoppedDied is events, then the installer ending without a terminal
	// event.
	stoppedDied
	// stoppedSaidNothing is a failing exit with no event at all: an older
	// install.sh.
	stoppedSaidNothing
	// stoppedCouldNotStart is the launcher's own failure to fetch or start
	// the installer.
	stoppedCouldNotStart
	// stoppedHandoffRefused is the strict mode's refusal of the terminal
	// handoff.
	stoppedHandoffRefused
	// stoppedRollbackUnfinished is an update that found an earlier update's
	// rollback interrupted (a plan run, or an apply run that meets it): one
	// command finishes it.
	stoppedRollbackUnfinished
	// stoppedForwardUnfinished is a plan run that found an unfinished
	// update only a terminal can finish (forwardUnfinished).
	stoppedForwardUnfinished
)

// stopKind reads how the run stopped.
func (r engineRun) stopKind() stopKind {
	switch {
	case r.handoffRefused:
		return stoppedHandoffRefused
	case r.startFailed:
		return stoppedCouldNotStart
	case r.forwardUnfinished:
		return stoppedForwardUnfinished
	case r.planErr != nil:
		return stoppedCannotGoAhead
	case r.lastFailed != nil:
		return r.failedKind(*r.lastFailed)
	case (r.sawEvent || r.planOnly) && (r.exited || r.streamCut):
		return stoppedDied
	case r.exited:
		return stoppedSaidNothing
	}
	return stoppedOther
}

// failedKind reads a terminal failure by its action. An action the
// launcher does not know is read as abort: never a rerun it cannot
// vouch for.
//
// recovery=command alone counts as a command left to run, even when its
// recovery-command line never arrived: the folder or Docker is not as it
// was, so the screen must not say it is.
func (r engineRun) failedKind(e engine.Event) stopKind {
	if _, ok := r.rollbackUnfinished(e); ok {
		return stoppedRollbackUnfinished
	}
	command := r.recoveryCommand != "" || e.Recovery == engine.RecoveryHasCommand
	switch e.Action {
	case engine.ActionRetry:
		switch {
		case command:
			return stoppedUndoneButDocker
		case r.rollbackSeen:
			return stoppedUndone
		}
		return stoppedBeforeWriting
	case engine.ActionRepair:
		return stoppedNotReady
	}
	if command || r.rollbackSeen {
		return stoppedNotFullyUndone
	}
	return stoppedCannotGoAhead
}

// The two commands the installer prints when an earlier update's rollback
// was interrupted (orbit docs/engine-events.md, "Finishing an interrupted
// rollback"): the first restores that update's backup, the second restores
// nothing.
const (
	finishRollbackCommand = finishRollbackEnv + "=yes ./update.sh"
	plainUpdateCommand    = "./update.sh"
)

// backupSpaceUnderway says a backup event is the installer measuring the
// room and not over (any state but failed, blocked or completed).
func backupSpaceUnderway(e engine.Event) bool {
	if e.Phase != engine.PhaseBackup || e.Reason != engine.ReasonBackupSpace {
		return false
	}
	switch e.State {
	case engine.StateFailed, engine.StateBlocked, engine.StateCompleted:
		return false
	}
	return true
}

// rollbackUnfinished says an update ended with an earlier update's
// rollback interrupted: a terminal failure with action=repair and
// recovery=command, no rollback line and no rollback event, whose command
// is exactly one of the two above (never parsed, never the installer's
// prose). restores says the command restores the backup. Anything else is
// the other refusals.
func (r engineRun) rollbackUnfinished(e engine.Event) (restores, ok bool) {
	if r.action != deploy.ActionUpdate || r.rollback != nil || r.rollbackSeen ||
		e.Action != engine.ActionRepair || e.Recovery != engine.RecoveryHasCommand {
		return false, false
	}
	switch strings.TrimSpace(r.recoveryCommand) {
	case finishRollbackCommand:
		return true, true
	case plainUpdateCommand:
		return false, true
	}
	return false, false
}

// rollbackUnfinishedNow is rollbackUnfinished for the run's terminal event.
func (r engineRun) rollbackUnfinishedNow() (restores, ok bool) {
	if r.lastFailed == nil {
		return false, false
	}
	return r.rollbackUnfinished(*r.lastFailed)
}

// resumedNothingPutBack says an apply run of a resumed update ended with
// nothing put back: a retry with no rollback event and no rollback line,
// failure or stop alike (the launcher cannot tell which side of the commit
// it was on).
func (r engineRun) resumedNothingPutBack(kind stopKind) bool {
	return !r.planOnly && r.resumed() && !r.rollbackSeen && r.rollback == nil &&
		(kind == stoppedBeforeWriting || kind == stoppedUndoneButDocker)
}

// forgetStop drops what a stop left behind, for a failure that is the
// launcher's or the guided installer's own, or a fresh run.
func (r *engineRun) forgetStop() {
	r.lastFailed = nil
	r.stderrTail = nil
	// optionalSeen too: it is what lets the stopping line say nothing is
	// being undone, and a retried install has its rollback armed again
	// until its own phase=optional event arrives.
	r.sawEvent, r.rollbackSeen, r.optionalSeen, r.committed, r.startFailed = false, false, false, false, false
	r.exited, r.streamCut, r.handoffRefused = false, false, false
	r.pendingCommand, r.recoveryCommand, r.copiedCommand = "", "", false
	r.folderEntries, r.folderRead, r.folderPending, r.folderFailed = nil, nil, false, false
	r.planLines, r.planErr, r.planReady, r.planHeld = nil, nil, false, false
	r.forwardUnfinished = false
	r.noPrompts, r.replanTried, r.replanWait = false, false, false
	r.backupPath, r.rollback, r.backingUp, r.rollingBack, r.replanWanted = "", nil, false, false, false
}

// enterStopped puts the run on the stopped screen, the caret on its
// first row. An Install that stopped before writing reads the folder
// once, by the command it returns, so the screen can say what is in it
// (#277 L3): never on the screen's own thread.
func (r engineRun) enterStopped() (engineRun, tea.Cmd) {
	r.state = runFailed
	r.menu = menu{}
	r.folderEntries, r.folderRead, r.folderPending, r.folderFailed = nil, nil, false, false
	if r.action == deploy.ActionInstall && r.stopKind() == stoppedBeforeWriting {
		r.folderRead = &folderRead{dir: r.targetDir}
		r.folderPending = true
		return r, r.readFolderCmd()
	}
	return r, nil
}

// folderReadLimit is how long the stopped screen waits for the folder's
// listing, as long as Repair waits for the services (A4).
const folderReadLimit = 4 * time.Second

// folderRead names one read of the folder: its answer is kept only while
// the run still holds the same read, so one landing after Install again
// or Menu is dropped. It is never zero-sized, so two reads never share
// an address.
type folderRead struct{ dir string }

// folderReadMsg is a folder read's answer: the names the screen lists,
// or failed for an error or no answer within the limit.
type folderReadMsg struct {
	read   *folderRead
	names  []string
	failed bool
}

// readFolderCmd lists the folder off the screen's thread, waiting at most
// folderLimit, as readServices does: the reader runs on a goroutine of
// its own with a buffered slot for its answer, so one that is late (or
// never returns) costs only that goroutine, and its answer is dropped.
func (r engineRun) readFolderCmd() tea.Cmd {
	list, read := r.listFolder, r.folderRead
	if list == nil {
		list = os.ReadDir
	}
	limit := r.folderLimit
	if limit <= 0 {
		limit = folderReadLimit
	}
	return func() tea.Msg {
		type answer struct {
			entries []os.DirEntry
			err     error
		}
		answered := make(chan answer, 1)
		go func() {
			entries, err := list(read.dir)
			answered <- answer{entries, err}
		}()
		select {
		case a := <-answered:
			if a.err != nil {
				return folderReadMsg{read: read, failed: true}
			}
			return folderReadMsg{read: read, names: folderNames(a.entries)}
		case <-time.After(limit):
			return folderReadMsg{read: read, failed: true}
		}
	}
}

// gotFolder keeps a folder read's answer if the run still holds that
// read and is still on its stopped screen.
func (r engineRun) gotFolder(msg folderReadMsg) engineRun {
	if msg.read == nil || msg.read != r.folderRead || !r.folderPending || r.state != runFailed || r.Done {
		return r
	}
	r.folderPending = false
	r.folderEntries, r.folderFailed = msg.names, msg.failed
	return r
}

// folderNames lists the folder's entries as the stopped screen names
// them: sorted, directories ending "/", without the installer's own
// files (.env-orbit, .orbit-secrets, and orbit-install-backups when it
// is a real directory; a file or link of that name the installer
// refuses, so it is listed).
func folderNames(entries []os.DirEntry) []string {
	var names []string
	for _, e := range entries {
		name := e.Name()
		if name == deploy.EnvFile || name == deploy.SecretsDir || (name == deploy.BackupsDir && e.IsDir()) {
			continue
		}
		if e.IsDir() {
			name += "/"
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// folderListing is the stopped screen's line about the folder: a few
// names, then how many more (owner, 15a), never a long list, ending in
// the fact that holds whichever check refused (#277 W5). It names as
// many entries, up to three, as keep the whole line within limit, so it
// takes the one row "reading the folder" held for it (#277 L3). When
// even one name does not fit, it keeps one name and the line wraps
// between words.
func folderListing(names []string, limit int) string {
	const most, tail = 3, " — the installer needs it empty"
	line := func(shown int) string {
		if shown >= len(names) {
			return "in the folder: " + strings.Join(names, ", ") + tail
		}
		return fmt.Sprintf("in the folder: %s and %d more", strings.Join(names[:shown], ", "), len(names)-shown) + tail
	}
	for shown := min(most, len(names)); shown > 1; shown-- {
		if l := line(shown); lipgloss.Width(visibleText(l)) <= limit {
			return l
		}
	}
	return line(1)
}

// stoppedRows are the stopped screen's rows for how the run stopped.
func (r engineRun) stoppedRows() []string {
	var rows []string
	if r.recoveryCommand != "" {
		rows = append(rows, removeCopy)
	}
	switch r.stopKind() {
	case stoppedCouldNotStart:
		if errors.Is(r.runErr, deploy.ErrFolderNameControl) {
			// A rerun from the same folder fails the same way (#277 W3).
			break
		}
		fallthrough
	case stoppedBeforeWriting, stoppedUndone, stoppedUndoneButDocker, stoppedDied, stoppedRollbackUnfinished, stoppedForwardUnfinished:
		again := installAgain
		if r.action == deploy.ActionUpdate {
			again = updateAgain
		}
		rows = append(rows, again)
	case stoppedNotReady:
		rows = append(rows, openRepair)
	case stoppedSaidNothing, stoppedOther:
		rows = append(rows, guidedInstaller)
	}
	return append(rows, "Menu", "Exit")
}

// stopSentence is the one sentence saying what happened to the folder
// and Docker; "" where the failure's own words stand instead. An
// update's sentences key off the action, and after a rollback off the
// installer's rollback line (rollbackOutcome, #376); with no such line
// they never say anything was put back.
func (r engineRun) stopSentence(kind stopKind) string {
	switch kind {
	case stoppedDied:
		return "The installer stopped without saying how it ended."
	case stoppedSaidNothing:
		return "The installer stopped without saying what went wrong."
	case stoppedCouldNotStart:
		return "The launcher couldn't start the installer."
	case stoppedForwardUnfinished:
		// No version: the plan names the release a run would install now,
		// not the one that update was for.
		return "An earlier update was started in a terminal and did not finish. Nothing was changed just now."
	}
	if r.action == deploy.ActionUpdate {
		to, from := r.planVersions()
		switch r.rollbackOutcome(kind) {
		case rollbackPutBack:
			if r.resumed() && r.rollback.Data == "restored" {
				// The backup of the earlier update was restored: say what
				// that costs (the installer does so only when told to).
				when := "as they were when the backup was taken. Anything stored after that is lost."
				if taken := backupTaken(r.plan.Backup); taken != "" {
					when = "as they were when the backup was taken, " + taken + ". Anything stored after that is lost."
				}
				if to == "" {
					return "The update failed. The previous version is running again, with your settings and data " + when
				}
				return "The update to " + to + " failed. Orbit " + from + " is running again, with your settings and data " + when
			}
			if to == "" {
				return "The update failed. The previous version is running again, with your settings and data as they were before."
			}
			return "The update to " + to + " failed. Orbit " + from + " is running again, with your settings and data as they were before."
		case rollbackNotPutBack:
			// Only the installer's own "stopped" earns "Orbit is stopped".
			clause := ""
			switch r.rollback.Containers {
			case "stopped":
				clause = " Orbit is stopped."
			case "unknown":
				clause = " Orbit's containers may still be running."
			}
			if to == "" {
				return "The update failed and couldn't be fully put back." + clause
			}
			return "The update to " + to + " failed and couldn't be fully put back." + clause
		}
		switch {
		case kind == stoppedRollbackUnfinished:
			return "An earlier update failed, and putting the previous version back was interrupted. Nothing was changed just now."
		case r.planOnly && r.rollback == nil && (kind == stoppedNotReady || kind == stoppedUndoneButDocker):
			// A plan run changes nothing: whatever it refused, it refused
			// before touching anything.
			return "The update can't go ahead yet. Nothing was changed just now."
		case r.resumedNothingPutBack(kind):
			if r.plan.To == "" {
				return "The update did not finish. Nothing was put back and no backup was restored; Orbit may not be running."
			}
			return "The update to " + shownVersion(r.plan.To) + " did not finish. Nothing was put back and no backup was restored; Orbit may not be running."
		case r.rollbackSeen && r.rollback == nil && (kind == stoppedUndone || kind == stoppedUndoneButDocker):
			return "The update did not finish. The installer began putting the previous version back and did not say how that ended."
		}
		switch kind {
		case stoppedBeforeWriting, stoppedUndone, stoppedUndoneButDocker:
			return "The update did not finish. Orbit's services were not changed."
		case stoppedNotReady:
			return "The update did not finish. Orbit's services were changed and may not all be running."
		case stoppedNotFullyUndone, stoppedCannotGoAhead:
			return "The update can't go ahead; nothing was changed."
		}
		return ""
	}
	switch kind {
	case stoppedBeforeWriting:
		return "Nothing was changed in " + r.targetDir + "."
	case stoppedUndone:
		return "The install was undone: " + r.targetDir + " and Docker are as they were."
	case stoppedUndoneButDocker:
		return "The install was undone in the folder, but something it started in Docker is still there."
	case stoppedNotFullyUndone:
		return "The install couldn't be fully undone; the lines below say what is left."
	case stoppedCannotGoAhead:
		return "The install can't go ahead here; nothing was changed."
	case stoppedNotReady:
		return "Orbit is installed but not ready; its services are still running."
	}
	return ""
}

// nextSteps are the muted lines saying what to do next, one per line;
// an Update's screen has one only after a rollback it has the line for
// (#376). After a recovery command the first is the line under its box.
func (r engineRun) nextSteps(kind stopKind) []string {
	if r.action == deploy.ActionUpdate {
		switch r.rollbackOutcome(kind) {
		case rollbackPutBack:
			if r.recoveryCommand != "" {
				// The installer left a command to run: that is the next
				// step, under its box, before an update again.
				return []string{"Run this in a terminal from the folder, then choose Update again"}
			}
			return []string{"run the update again later; keep the lines above if you ask for help"}
		case rollbackNotPutBack:
			if r.recoveryCommand != "" {
				return []string{"Run this in a terminal from the folder, then choose Update again"}
			}
			return []string{"do what the lines above say in a terminal, then choose Update again"}
		}
		const runThen = "Run this in a terminal from the folder, then choose Update again"
		switch {
		case kind == stoppedRollbackUnfinished:
			return []string{runThen}
		case kind == stoppedForwardUnfinished:
			return []string{"run ./update.sh from the folder in a terminal to finish it; the previous version can't be put back"}
		case r.planOnly && kind == stoppedBeforeWriting && unmatchedRecord(r.lastFailed):
			return []string{"if you have done what the lines above say and Update again says the same, run ./update.sh from the folder in a terminal"}
		case r.planOnly && r.rollback == nil && (kind == stoppedNotReady || kind == stoppedUndoneButDocker):
			if r.recoveryCommand != "" {
				return []string{runThen}
			}
			// The command's line never arrived: the lines above say what to do.
			return []string{"do what the lines above say in a terminal, then choose Update again"}
		case r.resumedNothingPutBack(kind):
			// The box's step replaces the first; the second stays, unless the
			// person has said yes to a restore already.
			steps := []string{"choose Update again to carry on from here"}
			if r.recoveryCommand != "" {
				steps[0] = runThen
			}
			if !finishRollbackSet(os.Getenv) {
				loss := "since that backup was taken."
				if taken := backupTaken(r.plan.Backup); taken != "" {
					loss = "after " + taken + "."
				}
				steps = append(steps, "if carrying on keeps failing, run ./update.sh from the folder in a terminal: when it fails there, it asks before it puts the previous version back and restores the backup, which loses anything Orbit stored "+loss)
			}
			return steps
		}
		return nil
	}
	const fixNamed = "fix what the installer names above, then install again"
	switch kind {
	case stoppedBeforeWriting:
		// Never "move them out" as the cause: the launcher can't tell a
		// Docker refusal from a not-empty one, so the listing carries the
		// folder's fact and this line stays the general one (#277 W5).
		return []string{fixNamed, "to use another folder, exit and run the launcher from there"}
	case stoppedUndone:
		return []string{fixNamed}
	case stoppedUndoneButDocker:
		return []string{"Run this in a terminal, then choose Install again"}
	case stoppedNotFullyUndone:
		if r.recoveryCommand != "" {
			return []string{"Run this in a terminal, then choose Install from the menu"}
		}
		return []string{"do what the lines above say in a terminal, then choose Install from the menu"}
	case stoppedCannotGoAhead:
		return []string{"do what the installer says above, then choose Install from the menu"}
	case stoppedNotReady:
		return []string{"Repair can look at it"}
	case stoppedDied:
		return []string{"installing again is safe: the installer checks the folder first"}
	}
	return nil
}

// unmatchedRecord says a plan run's refusal has the fields of Orbit's "does
// not match its record" one (#400). A plan run never records the reason
// Repair needs, so Update again alone would be refused for ever. Other
// refusals share the fields, so the step that follows comes after what the
// installer's own lines ask for.
func unmatchedRecord(e *engine.Event) bool {
	return e != nil && e.Phase == engine.PhaseBackup && e.Component == engine.ComponentBackup &&
		e.State == engine.StateFailed && e.Reason == engine.ReasonFailure && e.Action == engine.ActionRetry
}

// rollbackOutcome is how an update's rollback ended, as its stopped
// screen tells it (#376): put back is a retry after a rollback whose
// line says complete, not put back a repair whose line says incomplete.
// Anything else, a missing or cut rollback line included, is none, and
// the screen keeps the words it had before.
type rollbackOutcome int

const (
	rollbackNone rollbackOutcome = iota
	rollbackPutBack
	rollbackNotPutBack
)

func (r engineRun) rollbackOutcome(kind stopKind) rollbackOutcome {
	if r.action != deploy.ActionUpdate || r.rollback == nil {
		return rollbackNone
	}
	switch {
	case r.rollback.Result == "complete" && (kind == stoppedUndone || kind == stoppedUndoneButDocker):
		return rollbackPutBack
	case r.rollback.Result == "incomplete" && kind == stoppedNotReady:
		return rollbackNotPutBack
	}
	return rollbackNone
}

// planVersions are the plan's To and From as a screen shows them, both
// "" unless the plan names both releases.
func (r engineRun) planVersions() (to, from string) {
	if r.plan.To == "" || r.plan.From == "" || r.plan.From == "none" {
		return "", ""
	}
	return shownVersion(r.plan.To), shownVersion(r.plan.From)
}

// rollbackStands is the row under a not-put-back sentence: what the
// rollback line says stands, in plain words, joined by the separator.
func rollbackStands(rb engine.UpdateRollback) string {
	words := map[string]string{
		"files=restored":      "files put back",
		"files=kept":          "files not put back",
		"containers=previous": "containers from the previous version",
		"containers=stopped":  "containers stopped",
		"containers=unknown":  "containers not known to be stopped",
		"data=restored":       "data restored from the backup",
		"data=unchanged":      "data unchanged",
		"data=interrupted":    "data restore interrupted",
	}
	var facts []string
	for _, f := range []string{"files=" + rb.Files, "containers=" + rb.Containers, "data=" + rb.Data} {
		if w, ok := words[f]; ok {
			facts = append(facts, w)
		}
	}
	return strings.Join(facts, style.Separator)
}

// updateBackupNote is the success screen's note naming the backup the
// update took (#376).
func updateBackupNote(path string) string {
	return "backup kept at " + visibleText(path) + " — keep it until you're sure of the new version"
}

// view renders whichever screen the run is on.
func (r engineRun) view(width, height int) string {
	if width == 0 {
		return ""
	}
	switch r.state {
	case runPreparing, runStreaming:
		return r.console.view(width, height)
	case runStopping:
		detail := strings.Join(wrapWordsIn("the installer is undoing what it started — a few seconds",
			measure(width, proseWidth), textArea(width)), "\n")
		// phase=optional is only emitted after the installer has disarmed
		// its rollback, so a stop then undoes nothing (orbit
		// docs/engine-events.md).
		// An Update past its commit undoes nothing (orbit
		// docs/engine-events.md, "install.sh after the commit", #1518):
		// the working line stands alone.
		text := "stopping the " + string(r.action)
		if r.action == deploy.ActionUpdate {
			// A backup or rollback under way is waited out (#376); past
			// the commit a fresh update's installer finishes its step,
			// then puts the previous version back, and a resumed one
			// restores its backup only when ORBIT_FINISH_ROLLBACK=yes.
			var words string
			switch {
			case r.backingUp:
				text, words = "finishing the backup first", "the backup is taken and checked before the update stops — nothing has been changed"
			case r.rollingBack:
				text, words = "finishing the rollback first", "the previous version is being put back — this can take several minutes"
			case r.gating:
				text, words = "finishing the health check first", "the previous version is back and being checked before the update stops — this can take a few minutes"
			case r.resumed():
				// The earlier run may be past the commit, so this one
				// never says it undoes anything; only a set
				// ORBIT_FINISH_ROLLBACK lets the installer restore.
				words = "the installer finishes the step it is on, then stops without restoring the backup — this can take a few minutes"
				if finishRollbackSet(os.Getenv) {
					words = "the installer finishes the step it is on, then may put the previous version back and restore the backup — this can take several minutes"
				}
			case r.committed:
				words = "the installer finishes the step it is on, then puts the previous version back — this can take a few minutes"
			}
			if words != "" {
				detail = strings.Join(wrapWordsIn(words, measure(width, proseWidth), textArea(width)), "\n")
			}
		}
		if r.action == deploy.ActionInstall && r.committed && !r.optionalSeen {
			// Past the commit the installer lets compose up run to its
			// end (its own 300 s bound, no signal reaches it) and only
			// then rolls back, and beginStop waits that out
			// (afterCommitStopGrace): a promise of seconds here reads as
			// a hang and invites the second Ctrl-C that kills the
			// rollback (orbit docs/engine-events.md, "install.sh after
			// the commit"; #297).
			detail = strings.Join(wrapWordsIn("the installer has to finish the step it is on first, then it will undo what it started — this can take a few minutes",
				measure(width, proseWidth), textArea(width)), "\n")
		}
		if r.action == deploy.ActionInstall && r.optionalSeen {
			// Too long for one row on a narrow screen: it wraps inside
			// the padding, never past the screen (#288).
			detail = strings.Join(wrapWordsIn("Orbit is already installed; the installer is finishing without waiting for the optional services",
				measure(width, proseWidth), textArea(width)), "\n")
		}
		return skyBlock(r.console.sky, width, height,
			workingLine(r.console.spinner, text, detail))
	case runConfigSignInMode:
		return r.viewConfigSignInMode(width, height)
	case runConfigCollect:
		return r.viewConfigCollect(width, height)
	case runHandoffRunning:
		// The line wraps inside the padding, never past the screen (#288).
		lines := wrapWordsIn("in the installer — you'll return here when it finishes", measure(width, proseWidth), textArea(width))
		return lipgloss.NewStyle().Padding(1, 2).Render(style.Tagline.Render(strings.Join(lines, "\n")))
	case runFailed:
		return r.viewFailed(width, height)
	}
	return ""
}

// viewFailed is the stopped screen (#257): the title, one sentence
// saying what happened to the folder and Docker, the stage the run
// stopped in, the installer's own lines, the folder's listing, the next
// step, then the rows. Never the engine's reason, action or phase
// tokens.
func (r engineRun) viewFailed(width, height int) string {
	// b is the rows above the installer's message; after is every row
	// below it, laid out first so the message knows its room.
	var b, after strings.Builder
	writeInlineHeader(&b, style.ErrorText.Render(style.SymbolFailure), flowStoppedTitle(r.action))
	// Docker's words, at Docker's length: wrapped, never cut at the edge.
	limit := measure(width, errorWidth)
	kind := r.stopKind()
	if sentence := r.stopSentence(kind); sentence != "" {
		// Plain ink: the ✗ carries the red (owner, 17a). The sentence can
		// hold the folder, so it is laid out as a folder's sentence is.
		for _, row := range wrapHard(sentence, limit, width-4, folderRows) {
			fmt.Fprintln(&b, style.Ink.Render(row))
		}
	}
	outcome := r.rollbackOutcome(kind)
	if outcome == rollbackNotPutBack {
		if stands := rollbackStands(*r.rollback); stands != "" {
			writeWrappedIn(&b, style.MutedText, stands, limit, textArea(width))
		}
	}
	if r.planErr != nil {
		writeWrappedIn(&b, style.Tagline, errorWords(r.planErr), limit, textArea(width))
	}
	switch kind {
	case stoppedCouldNotStart, stoppedOther, stoppedHandoffRefused:
		if r.runErr != nil {
			writeWrappedIn(&b, style.Tagline, errorWords(r.runErr), limit, textArea(width))
		}
	default:
		// An interrupted rollback found by a plan run has no stage of its
		// own: the event's phase is the backup's, and nothing was backed up.
		// Nor has a plan run that ended well (stoppedForwardUnfinished).
		if r.sawEvent && kind != stoppedRollbackUnfinished && kind != stoppedForwardUnfinished {
			// The step that failed, not "Rolling back" (#257, owner 2a).
			writeWrappedIn(&b, style.MutedText, "stage: "+r.console.progressWord(), limit, textArea(width))
		}
	}
	kept := ""
	switch {
	case outcome != rollbackNone:
		kept = r.rollback.Backup
	case r.resumedNothingPutBack(kind):
		// No rollback line: the plan names the backup that is kept.
		kept = visibleText(r.plan.Backup)
	}
	if kept != "" {
		// The path is laid out as the sentence is: it may be long.
		for _, row := range wrapHard("backup kept at "+kept, limit, width-4, folderRows) {
			fmt.Fprintln(&b, style.MutedText.Render(row))
		}
	}
	if r.handoffErr != nil {
		writeWrappedIn(&after, style.Tagline, visibleLines(r.handoffErr.Error()), limit, textArea(width))
	}
	// The listing's slot: one muted row while the read is out, so the
	// menu sits where a one-row listing leaves it (#277 L3); a read that
	// finds nothing to list leaves the row blank, so the menu stays put.
	switch {
	case r.folderPending:
		writeWrappedIn(&after, style.MutedText, "reading the folder", limit, textArea(width))
	case r.folderFailed:
		writeWrappedIn(&after, style.MutedText, "the folder could not be read", limit, textArea(width))
	case len(r.folderEntries) > 0:
		for _, row := range wrapHard(folderListing(r.folderEntries, limit), limit, width-4, folderRows) {
			fmt.Fprintln(&after, style.MutedText.Render(row))
		}
	case r.folderRead != nil:
		fmt.Fprintln(&after)
	}
	if r.recoveryCommand != "" {
		// Verbatim, as the contract asks: framed like Remove's box and
		// broken between its words only, so it reads whole; Copy command
		// copies the raw line.
		fmt.Fprintln(&after)
		if restores, ok := r.rollbackUnfinishedNow(); ok {
			// What the command does, in ink, directly above it: it may cost
			// the person what Orbit stored since the backup was taken.
			warning := "The command below finishes putting it back. No backup is restored."
			if restores {
				warning = "The command below finishes putting it back. It restores the backup that update took: anything Orbit stored after that backup was taken is lost."
			}
			writeWrappedIn(&after, style.Ink, warning, limit, textArea(width))
		}
		for _, line := range commandBox(r.recoveryCommand, width) {
			fmt.Fprintln(&after, line)
		}
	}
	for _, step := range r.nextSteps(kind) {
		writeWrappedIn(&after, style.MutedText, step, limit, textArea(width))
	}
	fmt.Fprintln(&after)
	// The copy row says so once it has copied; the label Enter answers
	// with stays the same.
	rows := r.stoppedRows()
	if r.copiedCommand {
		rows = append([]string{removeCopy + style.Separator + "copied"}, rows[1:]...)
	}
	r.menu.over(rows).write(&after)

	// The installer's message gets the rows the screen has left once
	// every other row has its place, as Remove's box does: newest lines
	// kept, one "…" row standing for those dropped (#261 ruling 1). A
	// line that is the recovery command is not repeated: the box shows it.
	var stderr []string
	tail := r.stderrTail
	if line, ok := r.updatePathRefusal(); ok {
		tail = []string{line}
	}
	for _, line := range tail {
		if r.recoveryCommand != "" && strings.TrimSpace(line) == strings.TrimSpace(r.recoveryCommand) {
			continue
		}
		stderr = append(stderr, line)
	}
	room := max(height-strings.Count(b.String(), "\n")-strings.Count(after.String(), "\n")-2, 1)
	// The installer's lines carry the backup folder's path: a word that
	// fits the text area stays whole, a wider one is cut at the measure,
	// every character kept (#277 L4).
	for _, line := range fitTail(stderr, limit, textArea(width), room) {
		fmt.Fprintln(&b, style.Tagline.Render(line))
	}
	b.WriteString(after.String())
	return skyBlock(r.console.sky, width, height, b.String())
}

// updatePathRefusal is install.sh's refusal of an update from a release
// too old to update to directly (#332): the last stderr line that starts
// "Orbit installer: ", without that prefix. It is false for any other
// failure, and when no stderr line has the prefix.
func (r engineRun) updatePathRefusal() (string, bool) {
	if r.lastFailed == nil || r.lastFailed.Reason != "update-path" || r.lastFailed.Action != "abort" {
		return "", false
	}
	const prefix = "Orbit installer: "
	for i := len(r.stderrTail) - 1; i >= 0; i-- {
		if rest, ok := strings.CutPrefix(r.stderrTail[i], prefix); ok {
			return rest, true
		}
	}
	return "", false
}

// errorWords is an error's text as a screen shows it: visibleLines,
// except for text escaped as it was built, since visibleText is not
// idempotent (a backslash is shown doubled). That is a shownText, and
// deploy's refusal of a folder whose name holds a control character,
// which names the character as its escape and holds no raw one.
func errorWords(err error) string {
	var shown shownText
	if errors.As(err, &shown) || errors.Is(err, deploy.ErrFolderNameControl) {
		return err.Error()
	}
	return visibleLines(err.Error())
}

// fitTail lays out stderr lines, wrapped at limit within a text area edge
// cells wide (wrapWordsIn), in at most room rows.
// When they need more, the newest whole lines are kept behind one "…"
// row; a newest line that alone needs more keeps its last rows.
func fitTail(lines []string, limit, edge, room int) []string {
	wrapped := make([][]string, len(lines))
	total := 0
	for i, line := range lines {
		wrapped[i] = wrapWordsIn(line, limit, edge)
		if len(wrapped[i]) == 0 {
			wrapped[i] = []string{""}
		}
		total += len(wrapped[i])
	}
	if total <= room {
		var out []string
		for _, w := range wrapped {
			out = append(out, w...)
		}
		return out
	}
	keep := room - 1 // the "…" row takes one
	var kept []string
	for i := len(wrapped) - 1; i >= 0; i-- {
		if len(kept)+len(wrapped[i]) > keep {
			if len(kept) == 0 {
				kept = wrapped[i][len(wrapped[i])-keep:]
			}
			break
		}
		kept = append(slices.Clone(wrapped[i]), kept...)
	}
	return append([]string{"…"}, kept...)
}

// commandBox frames a shell command the way printf %q quotes it, like
// Remove's box: the text gets width-8, and rows break only between
// words (shellWords), each continued row ending " \", "&&" starting its
// own row, continuation rows indented two cells and an option kept with
// its value where it fits. Words are shown escaped for the terminal,
// backslashes as written. It always boxes (#277 L4): a command holding a
// word too wide for a row is laid out by wrapShellCommand, which cuts
// that word with the shell's own continuation, so the box still reads
// back as the command.
func commandBox(command string, width int) []string {
	limit := width - 8
	const indent, cont = "  ", " \\"
	words := visibleWords(command)
	var lines []string
	if one := strings.Join(words, " "); lipgloss.Width(one) <= limit {
		lines = []string{one}
	} else {
		fits := func(u string) bool { return lipgloss.Width(indent+u)+len(cont) <= limit }
		var units []string
		for i := 0; i < len(words); i++ {
			u := words[i]
			if strings.HasPrefix(u, "-") && i+1 < len(words) && !strings.HasPrefix(words[i+1], "-") && words[i+1] != "&&" && fits(u+" "+words[i+1]) {
				u += " " + words[i+1]
				i++
			}
			if !fits(u) {
				units = nil
				break
			}
			units = append(units, u)
		}
		if units == nil {
			lines = wrapShellCommand(words, limit)
		} else {
			line := ""
			for _, u := range units {
				if line != "" && line != indent && (u == "&&" || lipgloss.Width(line)+1+lipgloss.Width(u)+len(cont) > limit) {
					lines = append(lines, line+cont)
					line = indent
				}
				if line != "" && line != indent {
					line += " "
				}
				line += u
			}
			lines = append(lines, line)
		}
	}
	boxW := 0
	for i, l := range lines {
		boxW = max(boxW, lipgloss.Width(l))
		lines[i] = style.Ink.Render(l)
	}
	return drawBox(lipgloss.NewStyle().Foreground(style.Border), boxW+4, lines)
}

// shellWords splits a shell command at its word breaks: the spaces that
// are not escaped by a backslash (a space after an odd run of
// backslashes is part of the word) and not inside quotes ('…', "…" or
// $'…'), so a quoted folder with spaces in it is one word, as the shell
// reads it. Runs of spaces are one break; an unclosed quote runs to the
// end.
func shellWords(command string) []string {
	var words []string
	start := -1
	for i := 0; i < len(command); {
		c := command[i]
		if c == ' ' {
			if start >= 0 {
				words = append(words, command[start:i])
				start = -1
			}
			i++
			continue
		}
		if start < 0 {
			start = i
		}
		switch {
		case c == '\\':
			i += 2
		case c == '\'':
			i = quoteEnd(command, i+1, '\'', false)
		case c == '"':
			i = quoteEnd(command, i+1, '"', true)
		case c == '$' && i+1 < len(command) && command[i+1] == '\'':
			i = quoteEnd(command, i+2, '\'', true)
		default:
			i++
		}
	}
	if start >= 0 && start < len(command) {
		words = append(words, command[start:])
	}
	return words
}

// quoteEnd is the index just past the quote closing at or after i, a
// backslash escaping the next byte when escapes is set; len(s) when the
// quote never closes.
func quoteEnd(s string, i int, quote byte, escapes bool) int {
	for i < len(s) {
		switch {
		case escapes && s[i] == '\\':
			i += 2
		case s[i] == quote:
			return i + 1
		default:
			i++
		}
	}
	return len(s)
}

// writeStackedMenu writes menu rows in the centred grammar: each label
// centres on the screen axis (via the per-line centring downstream),
// the selected row's caret riding two cells left of its label.
func writeStackedMenu(b *strings.Builder, items []string, selected int) {
	for i, label := range items {
		fmt.Fprintln(b, menuRow(label, i == selected))
	}
}

// visibleWords is the command as the recovery box shows it and Copy
// command copies it: its shell words (shellWords), each escaped by
// visibleCommand, joined by single spaces.
func visibleWords(command string) []string {
	words := shellWords(command)
	for i, w := range words {
		words[i] = visibleCommand(w)
	}
	return words
}

// visibleCommand shows one shell word of a command nobody vetted so the
// terminal draws it safely and a shell still reads it as the same word:
// a character the screen would have to escape (a control character, a
// bidi override, an invalid byte) becomes bash's $'\xHH' form, written
// as its UTF-8 bytes (bash reads \xHH the same in every locale, \u not
// in the C locale; owner answer 15a on #277). What stands in a quoted
// part closes that quote for the escape and opens it again, so the word
// still reads as one. Backslashes and printable text stay as written:
// they are the quoting printf %q wrote, and doubling them would show a
// different command from the one copied.
func visibleCommand(command string) string {
	var b strings.Builder
	// quote is the quote the scan is inside: 0 for none, ' or " for a
	// quoted part, $ for a $'...' part.
	var quote byte
	hidden := func(r rune, n int) bool { return r == utf8.RuneError && n == 1 || !strconv.IsPrint(r) }
	for i := 0; i < len(command); {
		r, n := utf8.DecodeRuneInString(command[i:])
		switch {
		case hidden(r, n):
			b.WriteString(escapeInQuote(command[i:i+n], r, quote))
			i += n
			continue
		case quote == 0 && command[i] == '$' && i+1 < len(command) && command[i+1] == '\'':
			quote = '$'
			b.WriteString("$'")
			i += 2
			continue
		case command[i] == '\\' && quote != '\'' && i+1 < len(command):
			// A backslash keeps the rune it quotes, unless that rune is
			// itself hidden: then the escape takes its place, or follows
			// a literal backslash where a quote part reads one.
			next, m := utf8.DecodeRuneInString(command[i+1:])
			if hidden(next, m) {
				if quote == '$' || quote == '"' {
					b.WriteString(`\\`)
				}
				b.WriteString(escapeInQuote(command[i+1:i+1+m], next, quote))
			} else {
				b.WriteString(command[i : i+1+m])
			}
			i += 1 + m
			continue
		case command[i] == '\'' && quote == 0:
			quote = '\''
		case command[i] == '"' && quote == 0:
			quote = '"'
		case quote == '$' && command[i] == '\'', quote == '"' && command[i] == '"', quote == '\'' && command[i] == '\'':
			quote = 0
		}
		b.WriteString(command[i : i+n])
		i += n
	}
	return b.String()
}

// escapeInQuote is a hidden character (raw, an invalid byte or a rune)
// as $'...' text, for a place inside quote (see visibleCommand): bare
// after an open $'...', and otherwise a $'...' word of its own, the
// open quote closed around it.
func escapeInQuote(raw string, r rune, quote byte) string {
	var esc strings.Builder
	if r < utf8.RuneSelf && r != utf8.RuneError {
		q := strconv.QuoteRune(r)
		esc.WriteString(q[1 : len(q)-1])
	} else {
		for _, c := range []byte(raw) {
			fmt.Fprintf(&esc, `\x%02x`, c)
		}
	}
	switch quote {
	case '$':
		return esc.String()
	case '\'', '"':
		return string(quote) + "$'" + esc.String() + "'" + string(quote)
	}
	return "$'" + esc.String() + "'"
}

func flowStoppedTitle(action deploy.Action) string {
	if action == deploy.ActionUpdate {
		return "Update stopped"
	}
	return "Install stopped"
}

func tailLines(lines []string, n int) []string {
	if len(lines) <= n {
		return lines
	}
	return lines[len(lines)-n:]
}

// centreBlock places a plain content block on an empty screen using
// the same vertical rhythm as the scene screens.
func centreBlock(width, height int, content string) string {
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	topOffset := topOffsetFor(height-1, len(lines))
	var b strings.Builder
	for i := 0; i < topOffset; i++ {
		b.WriteString("\n")
	}
	for _, line := range lines {
		pad := (width - lipgloss.Width(line)) / 2
		if pad < 0 {
			pad = 0
		}
		b.WriteString(strings.Repeat(" ", pad) + line + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

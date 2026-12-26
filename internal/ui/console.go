package ui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/tomlawesome/orbit-launcher/internal/ansi"
	"github.com/tomlawesome/orbit-launcher/internal/engine"
	"github.com/tomlawesome/orbit-launcher/internal/ui/starfield"
	"github.com/tomlawesome/orbit-launcher/internal/ui/style"
)

// The mission console (design/mockups-v5.html section 02): the engine
// runs inside a big rounded rectangle in the TUI, its event stream
// rendered as styled lines, with a stage bar (no percentage — its fill
// is the engine's own phase progression, never an estimate), a stage
// word, and an elapsed clock. Everything shown is derived from engine
// event stream v0 enums or is verbatim raw output; success and failure
// are decided elsewhere, off events plus exit codes, never off prose
// (orbit-launcher#73 guardrails). The three optional parts show by plain
// name (componentNames, #340); every other component is its token.

// consolePhases is the engine's canonical phase order (orbit
// docs/engine-events.md vocabulary) with the stage word each phase
// shows. The bar's fill is the furthest phase reached.
var consolePhases = []struct{ token, word string }{
	{"bootstrap", "Preparing"},
	{"host", "Checking host"},
	{"identity", "Resolving image identity"},
	// An update's backup is taken after the pull and digest check,
	// before the engine stages anything (#376).
	{"backup", "Backing up"},
	{"assets", "Fetching deployment assets"},
	{"configuration", "Configuration"},
	{"oidc", "Verifying sign-in provider"},
	{"compose", "Validating services"},
	{"preparation", "Preparing services"},
	{"database", "Waking the database"},
	{"application", "Starting Orbit"},
	{"optional", "Optional services"},
	{"complete", "Orbit achieved"},
}

func phaseIndex(token string) int {
	for i, p := range consolePhases {
		if p.token == token {
			return i
		}
	}
	return -1
}

// stateWords maps known engine states to the console's display words;
// most show as the engine's own word, completed reads as "done". An
// unknown state renders as its literal token, unstyled — the contract's
// renderable-but-unstyled rule.
var stateWords = map[string]string{
	engine.StateWaiting:   engine.StateWaiting,
	engine.StateStarting:  engine.StateStarting,
	engine.StateRunning:   engine.StateRunning,
	engine.StateHealthy:   engine.StateHealthy,
	engine.StateCompleted: "done",
	engine.StateSkipped:   engine.StateSkipped,
	engine.StateFailed:    engine.StateFailed,
	engine.StateBlocked:   engine.StateBlocked,
}

// consoleEntry is one displayed line: a parsed event or a raw
// (non-event) stdout line shown verbatim.
type consoleEntry struct {
	isEvent bool
	event   engine.Event
	raw     string
}

// ConsoleModel is the shared mission-console component embedded in the
// Install and Update flows. It is presentation only: it observes the
// engine stream and renders; it never decides outcomes.
type ConsoleModel struct {
	title   string // e.g. "Install — Standard"
	version string

	entries  []consoleEntry
	phaseIdx int  // furthest known phase reached; -1 before any event
	rollback bool // a rollback-phase event was seen
	// backing is an update's backup under way: a backup event starting
	// or running, not yet followed by its completed or failed event or
	// by an event of another known phase (#376). The stage word reads
	// from it, not from the bar's index: the apply run's engine may have
	// reported later phases during its own plan.
	backing bool
	// measuring is the latest backup event being the installer's
	// measurement of the room (reason=backup-space), in any state: the
	// stage reads "Checking room for the backup" until another reason or
	// phase arrives.
	measuring bool

	// unknownStage carries the literal token of an unknown phase — the
	// contract's renderable-but-unstyled rule applies to the stage word
	// too. Cleared when a known phase advances past it.
	unknownStage string

	startedAt time.Time
	now       func() time.Time // injectable clock for deterministic tests
	spinner   int

	// The sky shows in the box's margins — the console stays part of
	// the same scene as the splash, not a separate world.
	sky      starfield.Model
	skyReady bool
}

func newConsole(title, version string, now func() time.Time) ConsoleModel {
	if now == nil {
		now = time.Now
	}
	return ConsoleModel{
		title:     title,
		version:   version,
		phaseIdx:  -1,
		now:       now,
		startedAt: now(),
	}
}

// maxConsoleEntries bounds memory on chatty legacy engines; the view
// shows only what fits anyway.
const maxConsoleEntries = 200

// observeEvent records a parsed engine event.
func (c ConsoleModel) observeEvent(e engine.Event) ConsoleModel {
	c.entries = appendEntry(c.entries, consoleEntry{isEvent: true, event: e})
	c.measuring = false
	switch {
	case backupSpaceUnderway(e):
		// A late measuring event does not end a backup already under way.
		c.measuring = !c.backing
	case e.Phase == engine.PhaseBackup && e.Reason == engine.ReasonBackupSpace:
		c.measuring, c.backing = true, false
	case e.Phase == engine.PhaseBackup:
		c.backing = e.State == engine.StateStarting || e.State == engine.StateRunning
	case phaseIndex(e.Phase) >= 0:
		c.backing = false
	}
	if e.Phase == engine.PhaseRollback {
		c.rollback = true
		return c
	}
	idx := phaseIndex(e.Phase)
	switch {
	case idx == -1:
		// An unknown phase is newest information; show its literal
		// token, control codes as text, until a known phase moves
		// things forward again.
		c.unknownStage = visibleText(e.Phase)
	case idx >= c.phaseIdx:
		c.phaseIdx = idx
		c.unknownStage = ""
	}
	return c
}

// observeRaw records a non-event stdout line — legacy-engine prose,
// displayed dim after being made safe to draw: a carriage return or
// cursor escape would otherwise move the terminal cursor and
// overwrite the box border.
func (c ConsoleModel) observeRaw(line string) ConsoleModel {
	line = cleanLine(ansi.Strip(line))
	if strings.TrimSpace(line) == "" {
		return c // an all-escape line is not an entry
	}
	c.entries = appendEntry(c.entries, consoleEntry{raw: line})
	return c
}

func appendEntry(entries []consoleEntry, e consoleEntry) []consoleEntry {
	entries = append(entries, e)
	if len(entries) > maxConsoleEntries {
		entries = entries[len(entries)-maxConsoleEntries:]
	}
	return entries
}

// setSize (re)builds the background sky for the given screen size.
func (c ConsoleModel) setSize(width, height int) ConsoleModel {
	c.sky = newSky(width, height)
	c.skyReady = true
	return c
}

// advance moves the spinner and the sky one frame (called on the
// shared UI tick).
func (c ConsoleModel) advance() ConsoleModel {
	c.spinner = (c.spinner + 1) % len(style.SpinnerFrames)
	if c.skyReady {
		c.sky = c.sky.Advance()
	}
	return c
}

// elapsed is the console's own wall clock — also the "Orbit achieved
// in" figure, so the number the user celebrates is the number they
// watched tick.
func (c ConsoleModel) elapsed() time.Duration {
	return c.now().Sub(c.startedAt)
}

// checkingRoomWord is the stage while the installer measures the backup's
// room (reason=backup-space): nothing is being backed up yet.
const checkingRoomWord = "Checking room for the backup"

// stageWord is the text under the bar. Before any event it is honest
// about what's happening (the engine buffers early events until its UI
// helper loads, and a legacy engine emits none at all).
func (c ConsoleModel) stageWord() string {
	switch {
	case c.rollback:
		return "Rolling back"
	case c.measuring:
		return checkingRoomWord
	case c.backing:
		return "Backing up"
	}
	return c.progressWord()
}

// progressWord is the furthest stage the run reached, a rollback aside:
// the step that failed, as the stopped screen names it (#257, owner 2a).
func (c ConsoleModel) progressWord() string {
	if c.measuring {
		return checkingRoomWord
	}
	if c.unknownStage != "" {
		return c.unknownStage
	}
	if c.phaseIdx >= 0 {
		return consolePhases[c.phaseIdx].word
	}
	if len(c.entries) > 0 {
		return "Working" // a legacy engine: output but no telemetry
	}
	return "Contacting the engine"
}

// componentNames are the console's plain names for the three optional
// parts (#340); every other component shows as its token. Console only:
// the engine's tokens are untouched.
var componentNames = map[string]string{
	"clamav": "scanner",
	"tika":   "text extraction",
	"ollama": "local model",
}

// componentName is what the console shows for an event's component.
func componentName(component string) string {
	if name, ok := componentNames[component]; ok {
		return name
	}
	return visibleText(component)
}

// backupWords are the backup component's state words, by reason: the
// three states read as #376 names them. A failure keeps the failed
// grammar with its reason, and any other reason keeps stateWords.
var backupWords = map[string]string{
	engine.ReasonBackupSpace:    "checking room",
	engine.ReasonBackupPoint:    "taking",
	engine.ReasonBackupVerified: "verified",
}

// entryLine renders one console entry to fit interior width w.
func (c ConsoleModel) entryLine(e consoleEntry, latest bool) string {
	if !e.isEvent {
		return style.Tagline.Render(e.raw)
	}

	ev := e.event
	var glyph string
	switch ev.State {
	case engine.StateCompleted, engine.StateHealthy:
		glyph = style.SuccessText.Render(style.SymbolSuccess)
	case engine.StateSkipped:
		// Done, faintly, by choice: not pending.
		glyph = style.Tagline.Render(style.SymbolSuccess)
	case engine.StateFailed:
		glyph = style.ErrorText.Render(style.SymbolFailure)
	case engine.StateBlocked:
		glyph = style.DegradedText.Render(style.SymbolFailure)
	case engine.StateWaiting, engine.StateStarting, engine.StateRunning:
		if latest {
			glyph = style.WarmText.Render(string(style.SpinnerFrames[c.spinner]))
		} else {
			glyph = style.Tagline.Render(style.SymbolQueued)
		}
	default:
		// Unknown state: renderable but unstyled, and no glyph guess.
		glyph = " "
	}

	word, known := stateWords[ev.State]
	if !known {
		word = visibleText(ev.State)
	}
	if ev.State == engine.StateSkipped && ev.Action == engine.ActionSkip {
		word = "off by choice"
	}
	if w, ok := backupWords[ev.Reason]; ok && ev.Component == engine.ComponentBackup && known &&
		ev.State != engine.StateFailed && ev.State != engine.StateBlocked {
		word = w
	}
	line := glyph + " " + style.MutedText.Render(componentName(ev.Component)) + " "
	if known {
		switch ev.State {
		case engine.StateCompleted, engine.StateHealthy:
			line += style.MutedText.Render(word)
		case engine.StateFailed:
			line += style.ErrorText.Render(word) + style.Tagline.Render(" — "+visibleText(ev.Reason))
		case engine.StateBlocked:
			line += style.DegradedText.Render(word) + style.Tagline.Render(" — "+visibleText(ev.Reason))
		default:
			line += style.Tagline.Render(word)
		}
	} else {
		line += word
	}
	if ev.Simulation {
		line += style.Tagline.Render("  simulation")
	}
	return line
}

// view renders the full console screen at the given size: the content
// block composited over the sky, plus the footer row.
func (c ConsoleModel) view(width, height int) string {
	lines := c.contentLines(width, height)
	rows := compositeScene(c.sky, c.skyReady, width, height-1, lines, 1)
	return strings.Join(rows, "\n") + "\n" + footerRow(width, footVersion(c.version))
}

// contentLines builds the console's centred content block.
func (c ConsoleModel) contentLines(width, height int) []string {
	boxWidth := width - 4
	if boxWidth > 76 {
		boxWidth = 76
	}
	if boxWidth < 20 {
		boxWidth = width
		if boxWidth < 2 {
			return nil
		}
	}
	interior := boxWidth - 4 // "│ " and " │"
	if interior < 0 {
		interior = 0 // a 2- or 3-column box has borders and nothing else
	}

	// Rows: title, blank, box top, interior…, box bottom, blank, bar,
	// stage word. The footer row is the caller's.
	boxInterior := height - 1 - 8
	if boxInterior < 3 {
		boxInterior = 3
	}

	var lines []string

	// Title row: "ORBIT · <title>" left, elapsed clock right.
	lines = append(lines, c.titleRow(boxWidth))
	lines = append(lines, strings.Repeat(" ", boxWidth))

	visible := c.entries
	if len(visible) > boxInterior {
		visible = visible[len(visible)-boxInterior:]
	}
	// Padding rows first, so the log sits at the bottom of the box.
	rows := make([]string, boxInterior-len(visible), boxInterior)
	for i, e := range visible {
		// With no room inside the frame (interior 0) drawBox draws the
		// row as its borders, the same as a padding row.
		rows = append(rows, truncateStyled(c.entryLine(e, i == len(visible)-1), interior))
	}
	lines = append(lines, drawBox(lipgloss.NewStyle().Foreground(style.Border), boxWidth, rows)...)
	lines = append(lines, strings.Repeat(" ", boxWidth))

	// The stage bar: fill is phases reached out of the canonical
	// sequence — engine truth, not an estimate, hence no percentage.
	fill := 0
	if c.phaseIdx >= 0 {
		fill = (c.phaseIdx + 1) * boxWidth / len(consolePhases)
	}
	if fill > boxWidth {
		fill = boxWidth
	}
	barStyle := style.AccentText
	if c.rollback {
		barStyle = style.DegradedText
	}
	lines = append(lines, drawBar(fill, boxWidth, barStyle))

	stage := truncateStyled(style.MutedText.Render(c.stageWord()), boxWidth)
	gap := boxWidth - lipgloss.Width(stage)
	if gap < 0 {
		gap = 0
	}
	lines = append(lines, stage+strings.Repeat(" ", gap))

	return lines
}

// titleRow renders "ORBIT · <title>" left and the elapsed clock right,
// always exactly boxWidth cells. When the box is too narrow for all of
// it, the parts go in a fixed order (#187): the title text is cut to
// what fits, then dropped with its separator once under four cells of
// it would show, then the ORBIT mark goes, and the clock is cut only
// when it is the last thing left. The clock is the one live sign that
// the install is still moving, the mark says which screen this is, and
// the title repeats a choice the user made a moment ago — so it goes
// first. Cuts are plain, as truncateStyled's are.
func (c ConsoleModel) titleRow(boxWidth int) string {
	const mark, sep, minTitle = "ORBIT", style.Separator, 4
	clock := formatClock(c.elapsed())
	clockWidth := lipgloss.Width(clock)
	room := boxWidth - clockWidth - 1 // the left side, keeping a 1-cell gap
	left := ""
	switch titleRoom := room - lipgloss.Width(mark) - lipgloss.Width(sep); {
	case titleRoom >= lipgloss.Width(c.title):
		left = style.MutedText.Render(mark) + style.AccentText.Render(sep) + style.MutedText.Render(c.title)
	case titleRoom >= minTitle:
		title := []rune(c.title)
		for lipgloss.Width(string(title)) > titleRoom {
			title = title[:len(title)-1]
		}
		left = style.MutedText.Render(mark) + style.AccentText.Render(sep) + style.MutedText.Render(string(title))
	case room >= lipgloss.Width(mark):
		left = style.MutedText.Render(mark)
	}
	if left == "" {
		if clockWidth > boxWidth {
			clock = string([]rune(clock)[:boxWidth])
			clockWidth = boxWidth
		}
		return strings.Repeat(" ", boxWidth-clockWidth) + style.Tagline.Render(clock)
	}
	gap := boxWidth - lipgloss.Width(left) - clockWidth
	return left + strings.Repeat(" ", gap) + style.Tagline.Render(clock)
}

// formatClock renders the elapsed clock as m:ss (h:mm:ss past an hour).
func formatClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Seconds())
	if total >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", total/3600, (total%3600)/60, total%60)
	}
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

// formatAchieved renders the success footer's duration: "Nm NNs", or
// "NNs" under a minute (design handover 06).
func formatAchieved(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Seconds())
	if total < 60 {
		return fmt.Sprintf("%ds", total)
	}
	return fmt.Sprintf("%dm %02ds", total/60, total%60)
}

// truncateStyled bounds a styled line to w cells. Styled segments make
// exact truncation fiddly; entries are built to fit, so this is a
// guard: over-wide lines fall back to their plain text, cut to the
// whole grapheme clusters that fit in w cells, measured as
// lipgloss.Width measures them (a wide character is two cells; an emoji
// with its variation selector, a keycap or a ZWJ family is one cluster).
// It walks clusters the way lipgloss.Width does (xansi.Truncate does
// not: it counts ASCII bytes one by one, so "1" and its keycap mark are
// measured apart). The cut is one pass, stopping at the first cluster
// that does not fit: an engine line can be a hundred thousand
// characters of carriage-return progress (#157).
func truncateStyled(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	plain := ansi.Strip(s)
	i, cells := 0, 0
	for i < len(plain) {
		cluster, cw := xansi.FirstGraphemeCluster(plain[i:], xansi.GraphemeWidth)
		if cells+cw > w {
			break
		}
		cells += cw
		i += len(cluster)
	}
	return plain[:i]
}

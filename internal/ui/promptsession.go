package ui

import (
	"fmt"
	"io"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/tomlawesome/orbit-launcher/internal/engine"
	"github.com/tomlawesome/orbit-launcher/internal/ui/style"
)

// secretMaskWidth is how many bullets a secret prompt's mask shows.
const secretMaskWidth = 8

// promptSession is one machine-prompt session (#211): the engine asks
// for a field, the person types an answer, the engine rejects, accepts
// or gives up. In-console configuration and Repair's credential
// rotation both speak this grammar and draw it the same way; what Esc
// does and what surrounds the prompt stay with each flow.
type promptSession struct {
	prompt *engine.Prompt // non-nil while one answer is being typed
	reason string         // honest words for the last rejection
	// detail is a second reason row, drawn in ink under reason (the
	// issuer the provider publishes, #314); "" draws none.
	detail string
	// frozen draws the answer muted with no cursor while a flow holds
	// it (the issuer check, #314); the flow keeps keys from it.
	frozen bool
	// last and aborted name the field last asked for and not yet
	// accepted, and the one the engine gave up on (its prompt-abort
	// line); "" until they happen.
	last, aborted string
	// sawPrompt records that the engine spoke the protocol at all:
	// configuration tells a legacy configure.sh apart by its absence.
	sawPrompt bool
	// ended is the last line taken having closed the field for good: an
	// accept or the engine's give-up, not a rejection that asks again.
	ended bool
	input inputLine
}

// applyLine takes one line of the engine's output. ok is false when the
// line is not a prompt line, so the caller can read it as its own.
func (s promptSession) applyLine(text string) (_ promptSession, ok bool) {
	parsed, ok := engine.ParsePromptLine(text)
	if !ok {
		return s, false
	}
	s.ended = false
	switch p := parsed.(type) {
	case engine.Prompt:
		prompt := p
		s.prompt = &prompt
		s.last = p.Field
		s.sawPrompt = true
		s.input = inputLine{}
	case engine.PromptReject:
		s.reason, s.detail = rejectionWords(p.Reason), ""
		s.prompt = nil
	case engine.PromptAccept:
		s.reason, s.detail = "", ""
		s.prompt = nil
		// An accepted field is no longer being asked for, so a later
		// give-up must not name it.
		s.last = ""
		s.ended = true
	case engine.PromptAbort:
		// The engine gives up (third rejection or closed input) and
		// exits through its refusal path.
		s.aborted = p.Field
		s.prompt = nil
		s.ended = true
	}
	return s, true
}

// key applies one key press while a prompt is open; with none open it
// does nothing. Enter writes the answer and its newline to stdin (when
// there is one) and closes the prompt, returning the field answered and
// the answer so a flow can keep what it needs (configuration's origin);
// field is "" for every other key. Esc is the caller's, and never
// reaches here.
func (s promptSession) key(msg tea.KeyPressMsg, stdin io.Writer) (_ promptSession, field, answer string) {
	if s.prompt == nil {
		return s, "", ""
	}
	if msg.Code == tea.KeyEnter {
		return s.submit(s.input.String(), stdin)
	}
	s.input, _ = s.input.edit(msg)
	return s, "", ""
}

// submit is the one way an answer reaches the engine: value and its
// newline go to stdin (when there is one) and the prompt closes. It
// returns the field answered and value, as key does. With no prompt
// open it does nothing.
func (s promptSession) submit(value string, stdin io.Writer) (_ promptSession, field, answer string) {
	if s.prompt == nil {
		return s, "", ""
	}
	field = s.prompt.Field
	if stdin != nil {
		fmt.Fprintln(stdin, value)
	}
	s.prompt, s.input, s.frozen = nil, inputLine{}, false
	return s, field, value
}

// asking is the field open for an answer and the answer typed so far;
// field is "" with no prompt open.
func (s promptSession) asking() (field, answer string) {
	if s.prompt == nil {
		return "", ""
	}
	return s.prompt.Field, s.input.String()
}

// attempt is the open prompt's attempt number (1-based), 0 with none
// open.
func (s promptSession) attempt() int {
	if s.prompt == nil {
		return 0
	}
	return s.prompt.Attempt
}

// hold freezes the answer while a flow checks it: drawn without a
// cursor, the earlier reason rows gone.
func (s promptSession) hold() promptSession {
	s.frozen, s.reason, s.detail = true, "", ""
	return s
}

// reopen opens the held answer for typing again, kept as it was, with
// reason and detail as its reason rows.
func (s promptSession) reopen(reason, detail string) promptSession {
	s.frozen, s.reason, s.detail = false, reason, detail
	return s
}

// paste adds a paste to the answer while a prompt is open (inputLine.
// paste); it never submits, whatever the text holds. With no prompt
// open it does nothing.
func (s promptSession) paste(text string) promptSession {
	if s.prompt != nil {
		s.input = s.input.paste(text)
	}
	return s
}

// view writes the session's part of the screen: the waiting words, or
// the field's label, guidance, input row, rejection and attempt count.
// origin is the accepted APP_URL, for guidance that names this
// deployment's callback URL ("" when the flow has none). width is the
// screen's: an answer too long for the input row shows by its end, so
// the cursor stays in view (#223); 0 (not yet sized) shows it whole.
// frame is the flow's spinner frame, for the working line shown while
// no prompt is open.
func (s promptSession) view(b *strings.Builder, origin string, width, frame int) {
	p := s.prompt
	if p == nil {
		fmt.Fprintln(b, workingLine(frame, "talking to the engine", ""))
		return
	}

	label, hint, notes := promptWords(p.Field, origin)
	fmt.Fprintln(b, style.Ink.Render(label))
	// The hint and each note wrap at spaces to the screen's width, as
	// other prose does (#269); an unsized screen (width 0) prints them
	// whole. A word that fits the text area (a long example URL) stays
	// on one line, and a longer one is cut by wrapWordsIn (#277); the
	// cut at the screen's edge here is a backstop.
	prose := func(ink lipgloss.Style, text string) {
		if width <= 0 {
			fmt.Fprintln(b, ink.Render(text))
			return
		}
		for _, row := range wrapWordsIn(text, measure(width, errorWidth), textArea(width)) {
			for _, part := range strings.Split(xansi.Hardwrap(row, width, true), "\n") {
				fmt.Fprintln(b, ink.Render(part))
			}
		}
	}
	if hint != "" {
		prose(style.Tagline, hint)
	}
	for _, note := range notes {
		prose(style.MutedText, note)
	}
	fmt.Fprintln(b)

	// The input row. A secret is never echoed — not even its length: once
	// the answer holds anything the row shows a fixed mask of eight
	// bullets, however long the answer is (#252).
	caret := style.MenuCaret.Render(style.SymbolSelected) + " "
	cursor := style.AccentText.Render(style.SymbolCursor)
	// Nor, for a secret, where the cursor sits (#258): it stays drawn
	// in one place (after the mask, if any), wherever the editing keys
	// have moved it.
	var before, after string
	inkBefore := style.Ink
	switch {
	case s.frozen:
		// Held while it is checked: muted, with no cursor, shown by its
		// end like the answer being typed.
		cursor = ""
		inkBefore = style.MutedText
		before = s.input.String()
		if over := lipgloss.Width(before) - max(width-lipgloss.Width(caret), 0); width > 0 && over > 0 {
			before = xansi.TruncateLeft(before, over, "")
		}
	case p.Kind == "secret":
		// after stays empty, so the cursor stays drawn after the mask.
		if !s.input.empty() {
			before = strings.Repeat(style.SymbolMasked, secretMaskWidth)
			inkBefore = style.MutedText
		}
	case width > 0:
		before, after = s.input.around(max(width-lipgloss.Width(caret)-lipgloss.Width(cursor), 0))
	default:
		before, after = s.input.around(lipgloss.Width(s.input.String()))
	}
	row := caret + inkBefore.Render(before) + cursor
	if after != "" { // a cursor at the end draws the row byte for byte as before
		row += style.Ink.Render(after)
	}
	fmt.Fprintln(b, row)

	if s.reason != "" {
		fmt.Fprintln(b)
		fmt.Fprintln(b, style.DegradedText.Render(s.reason))
	}
	if s.detail != "" {
		for _, row := range valueRows(s.detail, width) {
			fmt.Fprintln(b, style.Ink.Render(row))
		}
	}
	if p.Attempt > 1 {
		fmt.Fprintln(b, style.Tagline.Render(fmt.Sprintf("attempt %d of %d", p.Attempt, engine.PromptMaxAttempts)))
	}
}

// shownText is an error whose text is ready for the screen: every
// outside value in it already went through visibleText.
type shownText string

func (e shownText) Error() string { return string(e) }

// giveUpWords is the failure screen's reason when the engine gave up: the
// field it stopped asking for (the abort line's, else the last one asked)
// and, if it had rejected an answer, the rejection's words on a row
// of their own. origin is as
// for view.
func (s promptSession) giveUpWords(origin string) string {
	field := s.aborted
	if field == "" {
		field = s.last
	}
	if field == "" {
		return "Orbit's setup stopped before the configuration was finished."
	}
	label, _, _ := promptWords(field, origin)
	words := "Orbit's setup stopped asking for " + label + "."
	if s.reason != "" {
		// Its own row, so wrapping never splits the reason.
		words += "\nLast answer: " + s.reason
	}
	return words
}

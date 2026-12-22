package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/tomlawesome/orbit-launcher/internal/engine"
	"github.com/tomlawesome/orbit-launcher/internal/ui/style"
)

// The confirmation (#375, design 2026-11-27-update-one-step-screens §1b):
// the plan run's plan as four aligned fact rows, the rollback-room line
// when a rollback would run out of room, the scanner row, the paragraph
// saying what happens, the launcher offer, then upstream's question and
// Yes/No. Every value is the installer's stdout, so it is escaped before
// it is cut.

// planLabelWidth is the label column: every value starts 12 cells right
// of its label.
const planLabelWidth = 12

// planRow is one fact row: a muted label, an ink value (muted when it
// says a fact is missing) and an optional muted detail.
type planRow struct {
	label, value, detail string
	valueInk             lipgloss.Style
}

// planParagraph is what a fresh update does, upstream's words.
const planParagraph = "Orbit stops for a few minutes while a backup is taken and checked, then starts on the new version. If the new version is not healthy within five minutes, the update puts the old version back, with your settings and data as they were."

// finishRollbackEnv is the installer's own variable: set to exactly "yes",
// it restores an earlier run's backup without asking (orbit
// docs/engine-events.md, "Finishing an interrupted rollback"). The
// launcher never sets or removes it; the installer inherits the launcher's.
const finishRollbackEnv = "ORBIT_FINISH_ROLLBACK"

// finishRollbackSet says the variable is exactly "yes": any other value is
// unset, as the installer reads it.
func finishRollbackSet(getenv func(string) string) bool { return getenv(finishRollbackEnv) == "yes" }

// backupTaken is when a backup was taken as a screen shows it, "" for a
// name that carries no stamp.
func backupTaken(backup string) string {
	if t, ok := backupStamp(backup); ok {
		return t.Format("2 January 2006, 15:04")
	}
	return ""
}

// resumeParagraph is what a resumed update does: upstream's words with
// the release substituted, ending by what a failure or a stop does to the
// backup, which v0.3.11 restores only when told to (ORBIT_FINISH_ROLLBACK).
// taken is backupTaken's time, "" when the name has none.
func resumeParagraph(to, taken string, yes bool) string {
	after := "since it was taken"
	if taken != "" {
		after = "after " + taken
	}
	start := "An earlier update to " + to + " was interrupted. This carries on from where it stopped. No new backup is taken: the one above was taken and checked before that update changed anything. "
	if yes {
		return start + finishRollbackEnv + "=yes is set: if this run fails or is stopped, that backup may be restored without asking, and anything Orbit stored " + after + " is then lost."
	}
	return start + "If this run fails or is stopped, that backup is not restored: anything Orbit stored " + after + " would be lost. The next screen says how to go on."
}

const (
	rollbackRoomFigure   = "If the update had to be rolled back, about %s more would be needed here; the rollback would then stop and say what to do instead."
	rollbackRoomNoFigure = "If the update had to be rolled back, there would not be enough room here; the rollback would then stop and say what to do instead."
)

// resumes says the plan carries on an interrupted update with the backup
// it took; resume=yes without a backup reads as a fresh update.
func resumes(p engine.UpdatePlan) bool { return p.Resume && p.Backup != "" }

var fullDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// shortDigest is a build's digest as a row shows it: the algorithm and
// the first 12 hex characters, as Docker's short id, so two builds can be
// told apart. Anything else is shown escaped and cut to 20 cells, never
// dropped.
func shortDigest(d string) string {
	if fullDigest.MatchString(d) {
		return d[:len("sha256:")+12] + "…"
	}
	return endCut(visibleText(d), 20)
}

// sizeWords is a byte count as install.sh's human_size reads it (so one
// figure never shows as two): binary units labelled MB and GB, one decimal,
// GB from 1024.0 MB, rounded up or, with down, down to the tenth. Whole
// numbers only: the plan's figures go up to 999999999999999999, so n*10
// would overflow.
func sizeWords(n int64, down bool) string {
	var up int64 = 1
	if down {
		up = 0
	}
	tenths := func(unit int64) int64 { return n/unit*10 + (n%unit*10+up*(unit-1))/unit }
	const mb, gb = 1 << 20, 1 << 30
	label, t := "MB", tenths(mb)
	if t >= 10240 {
		label, t = "GB", tenths(gb)
	}
	return fmt.Sprintf("%d.%d %s", t/10, t%10, label)
}

// needsBytes is a figure the update needs, rounded up to the tenth.
func needsBytes(n int64) string { return sizeWords(n, false) }

// freeBytes is a figure that is free, rounded down to the tenth, so a
// refusal never reads "1.2 GB needed, 1.2 GB free".
func freeBytes(n int64) string { return sizeWords(n, true) }

var backupStampName = regexp.MustCompile(`orbit-(\d{8}-\d{6})\.tar$`)

// backupStamp is when a backup was taken, read from the stamp every
// backup's file name carries (orbit-YYYYMMDD-HHMMSS.tar), local time.
// The launcher stats nothing: a name without the stamp has no time.
func backupStamp(path string) (time.Time, bool) {
	m := backupStampName.FindStringSubmatch(filepath.Base(path))
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("20060102-150405", m[1], time.Local)
	return t, err == nil
}

// versionRow is Installed or Update to: the version and its build, or
// "not recorded" when the installer has none.
func versionRow(label, version, digest string) planRow {
	if version == "none" {
		return planRow{label: label, value: "not recorded", valueInk: style.MutedText}
	}
	row := planRow{label: label, value: shownVersion(version), valueInk: style.Ink}
	if digest != "none" && digest != "" {
		row.detail = "(build " + shortDigest(digest) + ")"
	}
	return row
}

// updatePlanRows are the four fact rows, fresh or resume form. A figure the
// installer does not know is left out, never shown as a word or a zero.
func updatePlanRows(p engine.UpdatePlan) []planRow {
	rows := []planRow{
		{label: "Folder", value: visibleText(filepath.Clean(p.Folder)), valueInk: style.Ink},
		versionRow("Installed", p.From, p.FromDigest),
		versionRow("Update to", p.To, p.ToDigest),
	}
	if resumes(p) {
		backup := planRow{label: "Backup", value: visibleText(filepath.Clean(p.Backup)), valueInk: style.Ink}
		if t, ok := backupStamp(p.Backup); ok {
			backup.detail = "(taken " + t.Format("2 January 2006, 15:04") + ")"
		}
		return append(rows, backup)
	}
	backup := planRow{label: "Backup to", value: visibleText(filepath.Clean(p.BackupDir)), valueInk: style.Ink}
	var figures []string
	if p.NeedsKnown {
		figures = append(figures, "needs about "+needsBytes(p.Needs))
	}
	if p.FreeKnown {
		figures = append(figures, freeBytes(p.Free)+" free")
	}
	if len(figures) > 0 {
		backup.detail = "(" + strings.Join(figures, "; ") + ")"
	}
	return append(rows, backup)
}

// detailRows is a detail on rows of its own, at most room cells wide: whole
// when it fits, else broken after each "; " that does not, so a figure is
// never cut. A piece still too wide is cut at its end.
func detailRows(detail string, room int) []string {
	var rows []string
	cur := ""
	for _, part := range strings.SplitAfter(detail, "; ") {
		if cur != "" && lipgloss.Width(strings.TrimRight(cur+part, " ")) > room {
			rows = append(rows, strings.TrimRight(cur, " "))
			cur = ""
		}
		cur += part
	}
	rows = append(rows, strings.TrimRight(cur, " "))
	for i := range rows {
		rows[i] = endCut(rows[i], room)
	}
	return rows
}

// planBlock lays the rows out as one block at most edge cells wide: the
// label padded to the label column, the value, two spaces, the detail. A
// row that does not fit puts its detail on rows of its own at the value
// column (detailRows), and a value wider than its room is cut from the start, so a
// path's last components read. Every row is padded to the widest, so the
// block centres as one unit and its columns align.
func planBlock(rows []planRow, edge int) []string {
	room := max(edge-planLabelWidth, 1)
	type line struct {
		text  string
		width int
	}
	var lines []line
	pad := func(w int) string { return strings.Repeat(" ", max(w, 0)) }
	for _, r := range rows {
		label := style.MutedText.Render(r.label) + pad(planLabelWidth-lipgloss.Width(r.label))
		value := startCut(r.value, room)
		one := planLabelWidth + lipgloss.Width(value)
		if r.detail != "" && one+2+lipgloss.Width(r.detail) <= edge {
			lines = append(lines, line{label + r.valueInk.Render(value) + "  " + style.MutedText.Render(r.detail), one + 2 + lipgloss.Width(r.detail)})
			continue
		}
		lines = append(lines, line{label + r.valueInk.Render(value), one})
		if r.detail != "" {
			for _, detail := range detailRows(r.detail, room) {
				lines = append(lines, line{pad(planLabelWidth) + style.MutedText.Render(detail), planLabelWidth + lipgloss.Width(detail)})
			}
		}
	}
	widest := 0
	for _, l := range lines {
		widest = max(widest, l.width)
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.text + pad(widest-l.width)
	}
	return out
}

// rollbackRoomLine is the line under the rows when a rollback would run
// out of room (rollback-room=no): the figure is the engine's
// rollback-needs less the free room, or, without both figures, the
// sentence that names none. Unknown room is not "no": no line.
func rollbackRoomLine(p engine.UpdatePlan) string {
	if p.RollbackRoom != engine.RollbackRoomNo {
		return ""
	}
	if p.RollbackNeedsKnown && p.FreeKnown && p.RollbackNeeds > p.Free {
		return fmt.Sprintf(rollbackRoomFigure, needsBytes(p.RollbackNeeds-p.Free))
	}
	return rollbackRoomNoFigure
}

// launcherFoldedLead is the launcher offer folded on a short screen: the
// box goes and the Copy command row still copies the whole command.
const launcherFoldedLead = "to update the launcher as well, Copy command copies the installer command"

// viewPlanned is the confirmation. On a screen too short for it the
// launcher offer folds to one lead line; nothing else gives way.
func (m UpdateModel) viewPlanned() string {
	p := m.plan
	edge := textArea(m.width)
	var top, para strings.Builder
	writeHeader(&top, style.AccentText.Render(style.SymbolMark), "Update Orbit")
	for _, row := range planBlock(updatePlanRows(p), edge) {
		fmt.Fprintln(&top, row)
	}
	if line := rollbackRoomLine(p); line != "" {
		writeWrappedIn(&top, style.MutedText, line, measure(m.width, errorWidth), edge)
	}
	if row := m.scannerRow(); row != "" {
		fmt.Fprintln(&top, style.Tagline.Render(endCut(row, measure(m.width, proseWidth))))
	}

	paragraph, question := planParagraph, "Start the update?"
	if resumes(p) {
		paragraph, question = resumeParagraph(shownVersion(p.To), backupTaken(p.Backup), finishRollbackSet(os.Getenv)), "Carry on with the update?"
	}
	// At the screen's edge, as the confirmation's prose always wrapped (#274).
	writeWrappedIn(&para, style.MutedText, paragraph, measure(m.width, m.width), edge)

	// bottomPart is the launcher offer, the question and the rows; folded,
	// the offer is one faint lead naming the Copy command row, with no box.
	bottomPart := func(folded bool) string {
		var b strings.Builder
		if m.launcherKnown() {
			if folded {
				writeWrappedIn(&b, style.Tagline, launcherFoldedLead, measure(m.width, m.width), edge) // at the edge, as the paragraph
			} else {
				// Wrapped and boxed as Remove's done screen is (#271, #277).
				writeWrappedIn(&b, style.Tagline, "to update the launcher as well, copy and run", measure(m.width, proseWidth), edge)
				writeCommandBox(&b, wrapShellCommand(launcherInstallWords(), m.width-8))
			}
			fmt.Fprintln(&b)
		}
		fmt.Fprintln(&b, style.Ink.Render(question))
		rows := m.planned
		if m.copied {
			rows = rows.over(copiedRows(rows.items))
		}
		rows.write(&b)
		return b.String()
	}

	// The one yield (design §1b Height): when the block is taller than
	// the body the launcher offer folds. Blank rows never yield.
	head := top.String() + "\n" + para.String() + "\n"
	bottom := bottomPart(false)
	if strings.Count(head+bottom, "\n") > m.height {
		bottom = bottomPart(true)
	}
	return skyBlock(m.star, m.width, m.height, head+bottom)
}

package ui

import (
	"fmt"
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

// resumeParagraph is what a resumed update does, upstream's words with
// the release substituted.
func resumeParagraph(to string) string {
	return "An earlier update to " + to + " was interrupted. This carries on from where it stopped. No new backup is taken: the one above was taken and checked before that update changed anything. If the new version is not healthy within five minutes, the update puts the old version back, with your settings and data as they were when that backup was taken."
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

// humanBytes is a byte count in decimal units: one decimal under 10, none
// from 10 ("about" is in the words, so no rounding note).
func humanBytes(n int64) string {
	units := []string{"B", "kB", "MB", "GB", "TB"}
	v, i := float64(n), 0
	for v >= 1000 && i < len(units)-1 {
		v /= 1000
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%d B", n)
	case v < 10:
		return fmt.Sprintf("%.1f %s", v, units[i])
	}
	return fmt.Sprintf("%.0f %s", v, units[i])
}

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
		figures = append(figures, "needs about "+humanBytes(p.Needs))
	}
	if p.FreeKnown {
		figures = append(figures, humanBytes(p.Free)+" free")
	}
	if len(figures) > 0 {
		backup.detail = "(" + strings.Join(figures, "; ") + ")"
	}
	return append(rows, backup)
}

// planBlock lays the rows out as one block at most edge cells wide: the
// label padded to the label column, the value, two spaces, the detail. A
// row that does not fit puts its detail on a row of its own at the value
// column, and a value wider than its room is cut from the start, so a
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
			detail := endCut(r.detail, room)
			lines = append(lines, line{pad(planLabelWidth) + style.MutedText.Render(detail), planLabelWidth + lipgloss.Width(detail)})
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
		return fmt.Sprintf(rollbackRoomFigure, humanBytes(p.RollbackNeeds-p.Free))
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
		paragraph, question = resumeParagraph(shownVersion(p.To)), "Carry on with the update?"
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

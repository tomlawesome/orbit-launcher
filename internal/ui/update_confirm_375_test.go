package ui

// #375: Update in one step, the plan run and the confirmation screen.
// Written from the design 2026-11-27-update-one-step-screens.md (section 5
// and the "Changes since note 72931" list) and the #374 parsers, without
// the implementation.
//
// Names assumed (the builder implements exactly these):
//   - updateStatePlanned: the UpdateModel state that shows the
//     confirmation. updateStateRunning (exists) is the apply run's. The
//     existing updateStateCurrent is the already-current dead end.
//   - NewUpdateModel(...).Init() starts the plan run (the window size has
//     been given first, as AppModel does), so a freshly built model needs
//     no key to begin planning. The plan run is install.sh with
//     `--plain --update --plan`, no ORBIT_CHANNEL; the apply run is
//     `--plain --update` with ORBIT_CHANNEL=<plan.To>.
//   - The guided configuration a plan with missing-config opens is the
//     existing runConfigSignInMode first screen ("How will people sign
//     in?"), reached through the existing prepareConfig seam.
//   - Nothing else: the engine runs are real (a staged install.sh script
//     through installScriptAt), so no new seam is assumed. The script
//     records its arguments and ORBIT_CHANNEL, one line per run, in the
//     file named by ORBIT_TEST_PROBE_OUT (see probe375).
//
// The helpers here (updateScript375, startPlan375, probeLines375, row
// helpers) are also used by update_backup_376_test.go.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
	"github.com/tomlawesome/orbit-launcher/internal/engine"
)

const planBase375 = "update plan folder=/srv/orbit from=v0.3.9 from-digest=sha256:ab12 to=v0.3.11 to-digest=sha256:cd34 backup-dir=/srv/orbit/backups needs=1288490188 free=51539607552 rollback-room=yes resume=no"

// plan375 is planBase375 with each old=new pair applied.
func plan375(pairs ...string) string {
	line := planBase375
	for i := 0; i+1 < len(pairs); i += 2 {
		if !strings.Contains(line, pairs[i]) {
			panic("plan375: no " + pairs[i])
		}
		line = strings.Replace(line, pairs[i], pairs[i+1], 1)
	}
	return line
}

// updateScript375 is a staged install.sh: stdout lines and exit code for
// the --plan run and for the apply run, and the apply run's stderr.
type updateScript375 struct {
	plan        []string
	planExit    int
	apply       []string
	applyStderr []string
	applyExit   int
	hold        bool // the apply run then sleeps, so it is still streaming
	// applyShell is shell run by the apply run after its stdout lines
	// (a script that prompts, for instance).
	applyShell string
}

func shq375(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func printf375(lines []string, stderr bool) string {
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("printf '%s\\n'")
	for _, l := range lines {
		b.WriteString(" " + shq375(l))
	}
	if stderr {
		b.WriteString(" >&2")
	}
	b.WriteString("\n")
	return b.String()
}

func (sc updateScript375) body() string {
	var b strings.Builder
	b.WriteString("echo \"$*|${ORBIT_CHANNEL-<unset>}\" >> \"$ORBIT_TEST_PROBE_OUT\"\n")
	b.WriteString("echo \"${ORBIT_CONFIGURE_PROMPTS-<unset>}\" >> \"$ORBIT_TEST_PROBE_OUT.prompts\"\n")
	b.WriteString("case \" $* \" in *\" --plan \"*)\n")
	b.WriteString(printf375(sc.plan, false))
	fmt.Fprintf(&b, "exit %d ;;\nesac\n", sc.planExit)
	b.WriteString(printf375(sc.apply, false))
	b.WriteString(printf375(sc.applyStderr, true))
	b.WriteString(sc.applyShell)
	if sc.hold {
		b.WriteString("sleep 20\n")
	}
	fmt.Fprintf(&b, "exit %d\n", sc.applyExit)
	return b.String()
}

// planFile375 is the plan the way a successful --plan run prints it.
func planFile375(line string) updateScript375 {
	return updateScript375{plan: []string{line}}
}

// probe375 points the staged script's probe at a fresh file and clears an
// inherited ORBIT_CHANNEL; probeLines375 reads it back: one
// "<args>|<channel>" line per run, in order.
func probe375(t *testing.T) string {
	t.Helper()
	t.Setenv("ORBIT_CHANNEL", "x")
	os.Unsetenv("ORBIT_CHANNEL")
	t.Setenv("ORBIT_CONFIGURE_PROMPTS", "x")
	os.Unsetenv("ORBIT_CONFIGURE_PROMPTS")
	out := filepath.Join(t.TempDir(), "probe")
	t.Setenv("ORBIT_TEST_PROBE_OUT", out)
	return out
}

func probeLines375(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

// planDone375 ends a drive when the plan run has been dealt with: the
// confirmation, the already-current dead end, or a stopped screen.
func planDone375(m tea.Model) bool {
	u := m.(UpdateModel)
	return u.state == updateStatePlanned || u.state == updateStateCurrent || u.run.state == runConfigSignInMode || runEnded(m)
}

type opts375 struct {
	scanOff  bool
	launcher bool
	seams    engineRunSeams
	dir      string // the deployment folder; a fresh temp folder when empty
}

// startPlan375 builds an Update model for a deployment, runs the plan run
// from the script to its end and returns the model, its sink and the
// probe file.
func startPlan375(t *testing.T, w, h int, sc updateScript375, o opts375) (UpdateModel, *sink, string) {
	t.Helper()
	probe := probe375(t)
	installScriptAt(t, sc.body())
	dir := o.dir
	if dir == "" {
		dir = t.TempDir()
	}
	d := &deploy.Deployment{TargetDir: dir, AppURL: "https://mail.example.com", Image: recordedImage}
	if o.scanOff {
		d.ScanMode = deploy.ScanModeDisabled
	}
	m := NewUpdateModel(d, dir, "v9.9.9")
	if o.launcher {
		m = m.withLauncherUpdate("v10.0.0")
	}
	o.seams.detect = fakeDetect("https://mail.example.com")
	m.seams = o.seams
	s := newSink()
	m.send = s.Send
	m, _ = updateAs(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	m = driveUntil(t, m, m.Init(), planDone375, s)
	return m, s, probe
}

// planScreen375 is the confirmation for a plan line at w x h.
func planScreen375(t *testing.T, w, h int, line string, o opts375) string {
	t.Helper()
	m, _, _ := startPlan375(t, w, h, planFile375(line), o)
	if m.state != updateStatePlanned {
		t.Fatalf("the plan did not reach the confirmation (state %v):\n%s", m.state, screen(m))
	}
	return screen(m)
}

// --- row helpers -----------------------------------------------------------

// rowIndex375 is the first row holding sub, or -1.
func rowIndex375(rows []string, sub string) int {
	for i, r := range rows {
		if strings.Contains(r, sub) {
			return i
		}
	}
	return -1
}

func mustRow375(t *testing.T, s, sub string) (int, []string) {
	t.Helper()
	rows := rowsOf(s)
	i := rowIndex375(rows, sub)
	if i < 0 {
		t.Fatalf("no row holds %q:\n%s", sub, s)
	}
	return i, rows
}

// col375 is the screen column (cells) where sub starts in row.
func col375(row, sub string) int {
	i := strings.Index(row, sub)
	if i < 0 {
		return -1
	}
	return lipgloss.Width(row[:i])
}

func blank375(row string) bool { return strings.TrimSpace(textOf(row)) == "" }

func noRowWiderThan375(t *testing.T, s string, w int) {
	t.Helper()
	for _, r := range rowsOf(s) {
		if cw := lipgloss.Width(r); cw > w {
			t.Errorf("a row is %d cells, want at most %d: %q", cw, w, r)
		}
	}
}

const paragraph375 = "Orbit stops for a few minutes while a backup is taken and checked, then starts on the new version. If the new version is not healthy within five minutes, the update puts the old version back, with your settings and data as they were."

const (
	fifthWith375 = "If the update had to be rolled back, about %s more would be needed here; the rollback would then stop and say what to do instead."
	fifthNone375 = "If the update had to be rolled back, there would not be enough room here; the rollback would then stop and say what to do instead."
)

// fifthLine375 is the fifth line's rows on s (joined), and how many rows
// it takes; it must be directly under the row at index after.
func fifthLine375(t *testing.T, s string, after int) (text string, n int) {
	t.Helper()
	rows := rowsOf(s)
	start := rowIndex375(rows, "If the update had")
	if start < 0 {
		return "", 0
	}
	if start != after+1 {
		t.Errorf("the fifth line starts at row %d, want directly under the Backup row (row %d):\n%s", start, after, s)
	}
	end := start
	for end < len(rows) && !strings.Contains(rows[end], "instead.") {
		end++
	}
	return flat(strings.Join(rows[start:min(end+1, len(rows))], "\n")), end - start + 1
}

// lastBackupRow375 is the index of the last row of the Backup row (its
// detail may be on a row of its own).
func lastBackupRow375(t *testing.T, s string) int {
	t.Helper()
	i, rows := mustRow375(t, s, "Backup")
	if i+1 < len(rows) && strings.Contains(rows[i+1], "(") && !strings.Contains(rows[i], "(") && col375(rows[i+1], "(") >= col375(rows[i], "Backup")+12 {
		return i + 1
	}
	return i
}

// --- 1: the rows -----------------------------------------------------------

func TestUpdateConfirm375_PlanScreenHoldsExactlyTheFactRows(t *testing.T) {
	s := planScreen375(t, 80, 26, planBase375, opts375{})
	for _, want := range []string{
		"Update Orbit",
		"Folder      /srv/orbit",
		"Installed   v0.3.9  (build sha256:ab12)",
		"Update to   v0.3.11  (build sha256:cd34)",
		"Backup to   /srv/orbit/backups  (needs about 1.3 GB; 52 GB free)",
		"Start the update?",
	} {
		if rowIndex375(rowsOf(s), want) < 0 {
			t.Errorf("no row holds %q:\n%s", want, s)
		}
	}
	if !strings.Contains(flat(s), paragraph375) {
		t.Errorf("the paragraph is not on screen:\n%s", s)
	}
	first, rows := mustRow375(t, s, "Orbit stops for a few minutes")
	last := rowIndex375(rows, "as they were.")
	if last-first+1 != 4 {
		t.Errorf("the paragraph is %d rows at 80, want 4:\n%s", last-first+1, s)
	}
	labels := []string{}
	for _, r := range rows {
		switch tr := screenRow(r); tr {
		case "Yes", "No":
			labels = append(labels, tr)
		}
	}
	if !slices.Equal(labels, []string{"Yes", "No"}) {
		t.Errorf("menu rows = %q, want Yes then No:\n%s", labels, s)
	}
	if got := rowIndex375(rows, "▸ Yes"); got < 0 {
		t.Errorf("the caret is not on Yes:\n%s", s)
	}
	q := rowIndex375(rows, "Start the update?")
	if q < last || rowIndex375(rows, "Yes") != q+1 {
		t.Errorf("the question is not directly above Yes, below the paragraph:\n%s", s)
	}
	for _, bad := range []string{"preserved", "Nothing is deleted", "mission console", "installed 20", "update this deployment", "Cancel"} {
		if strings.Contains(s, bad) {
			t.Errorf("the old confirmation's %q is still on screen:\n%s", bad, s)
		}
	}
	if n := strings.Count(s, "Update Orbit"); n != 1 || rowIndex375(rows, "Update Orbit") > rowIndex375(rows, "Folder") {
		t.Errorf("Update Orbit appears %d times, want once as the title above the rows:\n%s", n, s)
	}
}

func TestUpdateConfirm375_LabelAndValueColumnsAlign(t *testing.T) {
	s := planScreen375(t, 80, 26, planBase375, opts375{})
	rows := rowsOf(s)
	var labelCols, valueCols []int
	for _, c := range []struct{ label, value string }{
		{"Folder", "/srv/orbit"}, {"Installed", "v0.3.9"}, {"Update to", "v0.3.11"}, {"Backup to", "/srv/orbit/backups"},
	} {
		i := rowIndex375(rows, c.label+" ")
		if i < 0 {
			t.Fatalf("no %s row:\n%s", c.label, s)
		}
		lc, vc := col375(rows[i], c.label), col375(rows[i], c.value)
		if vc-lc != 12 {
			t.Errorf("%s: value starts %d cells after its label, want 12: %q", c.label, vc-lc, rows[i])
		}
		labelCols, valueCols = append(labelCols, lc), append(valueCols, vc)
	}
	for _, cols := range [][]int{labelCols, valueCols} {
		for _, c := range cols {
			if c != cols[0] {
				t.Errorf("columns %v are not one column", cols)
			}
		}
	}
	// The four rows sit one under another.
	f := rowIndex375(rows, "Folder ")
	for k, l := range []string{"Installed ", "Update to ", "Backup to "} {
		if rowIndex375(rows, l) != f+1+k {
			t.Errorf("%s is not on row %d:\n%s", l, f+1+k, s)
		}
	}
}

func TestUpdateConfirm375_ShortDigestOfAFullDigest(t *testing.T) {
	full := func(prefix string) string { return "sha256:" + prefix + strings.Repeat("0", 52) }
	line := plan375("sha256:ab12", full("ab12cd34ef56"), "sha256:cd34", full("cd34ef567890"))
	s := planScreen375(t, 80, 26, line, opts375{})
	for _, want := range []string{
		"Installed   v0.3.9  (build sha256:ab12cd34ef56…)",
		"Update to   v0.3.11  (build sha256:cd34ef567890…)",
	} {
		if rowIndex375(rowsOf(s), want) < 0 {
			t.Errorf("no row holds %q:\n%s", want, s)
		}
	}
}

func TestUpdateConfirm375_AMalformedDigestIsShownEscapedAndCutNeverDropped(t *testing.T) {
	bad := "sha256:" + strings.Repeat("z", 40)
	s := planScreen375(t, 80, 26, plan375("sha256:ab12", bad), opts375{})
	i, rows := mustRow375(t, s, "Installed ")
	_, rest, ok := strings.Cut(rows[i], "(build ")
	if !ok {
		t.Fatalf("the digest was dropped from the Installed row: %q", rows[i])
	}
	token := strings.TrimSpace(strings.SplitN(rest, ")", 2)[0])
	if token == "" || !strings.HasPrefix(token, "sha256:") {
		t.Errorf("digest shown as %q, want it cut but present", token)
	}
	if w := lipgloss.Width(token); w > 20 {
		t.Errorf("the digest is %d cells, want at most 20: %q", w, token)
	}
}

// --- 2: the fifth line ------------------------------------------------------

func TestUpdateConfirm375_FifthLineFigureIsRollbackNeedsMinusFree(t *testing.T) {
	line := plan375("rollback-room=yes", "rollback-room=no", "free=51539607552", "free=1288490188") + " rollback-needs=2576980377"
	for _, c := range []struct{ w, rows int }{{80, 2}, {50, 3}} {
		s := planScreen375(t, c.w, 30, line, opts375{})
		text, n := fifthLine375(t, s, lastBackupRow375(t, s))
		if want := fmt.Sprintf(fifthWith375, "1.3 GB"); text != want {
			t.Errorf("at %d columns the fifth line reads %q, want %q:\n%s", c.w, text, want, s)
		}
		if n != c.rows {
			t.Errorf("at %d columns the fifth line takes %d rows, want %d:\n%s", c.w, n, c.rows, s)
		}
	}
}

func TestUpdateConfirm375_FifthLineWithoutAFigureIsTheNoFigureSentence(t *testing.T) {
	no := plan375("rollback-room=yes", "rollback-room=no")
	for name, line := range map[string]string{
		"no rollback-needs field": no,
		"free unknown":            strings.Replace(no, "free=51539607552", "free=unknown", 1) + " rollback-needs=2576980377",
	} {
		t.Run(name, func(t *testing.T) {
			for _, c := range []struct{ w, rows int }{{80, 2}, {50, 3}} {
				s := planScreen375(t, c.w, 30, line, opts375{})
				text, n := fifthLine375(t, s, lastBackupRow375(t, s))
				if text != fifthNone375 {
					t.Errorf("at %d columns the fifth line reads %q, want %q:\n%s", c.w, text, fifthNone375, s)
				}
				if n != c.rows {
					t.Errorf("at %d columns the fifth line takes %d rows, want %d", c.w, n, c.rows)
				}
				if strings.Contains(text, "about") {
					t.Errorf("the no-figure line holds a figure: %q", text)
				}
			}
		})
	}
}

func TestUpdateConfirm375_NoFifthLineUnlessRoomIsNo(t *testing.T) {
	for _, room := range []string{"yes", "unknown"} {
		line := plan375("rollback-room=yes", "rollback-room="+room) + " rollback-needs=2576980377"
		s := planScreen375(t, 80, 26, line, opts375{})
		if strings.Contains(s, "rolled back") {
			t.Errorf("rollback-room=%s adds a fifth line:\n%s", room, s)
		}
	}
}

// --- 2b: unknown figures, none ---------------------------------------------

func TestUpdateConfirm375_UnknownFiguresAreNeverShownAsWordsOrZeros(t *testing.T) {
	for _, c := range []struct {
		name, line, row string
		paren           string
	}{
		{"all unknown", plan375("needs=1288490188", "needs=unknown", "free=51539607552", "free=unknown", "rollback-room=yes", "rollback-room=unknown"), "Backup to   /srv/orbit/backups", ""},
		{"free unknown", plan375("free=51539607552", "free=unknown"), "Backup to   /srv/orbit/backups  (needs about 1.3 GB)", "(needs about 1.3 GB)"},
		{"needs unknown", plan375("needs=1288490188", "needs=unknown"), "Backup to   /srv/orbit/backups  (52 GB free)", "(52 GB free)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := planScreen375(t, 80, 26, c.line, opts375{})
			i, rows := mustRow375(t, s, "Backup to")
			if !strings.Contains(rows[i], c.row) {
				t.Errorf("the Backup row is %q, want it to hold %q", rows[i], c.row)
			}
			if c.paren == "" && strings.Contains(rows[i], "(") {
				t.Errorf("the Backup row has a parenthesis with nothing known: %q", rows[i])
			}
			for _, bad := range []string{"unknown", "0 B"} {
				if strings.Contains(s, bad) {
					t.Errorf("the screen holds %q:\n%s", bad, s)
				}
			}
			if strings.Contains(s, "rolled back") {
				t.Errorf("a fifth line with the room not known to be no:\n%s", s)
			}
		})
	}
}

func TestUpdateConfirm375_NoRecordedVersionReadsNotRecorded(t *testing.T) {
	s := planScreen375(t, 80, 26, plan375("from=v0.3.9", "from=none", "from-digest=sha256:ab12", "from-digest=none"), opts375{})
	i, rows := mustRow375(t, s, "Installed ")
	if !strings.Contains(rows[i], "Installed   not recorded") || strings.Contains(rows[i], "(build") {
		t.Errorf("the Installed row is %q, want `not recorded` with no build", rows[i])
	}
	if rowIndex375(rows, "Update to   v0.3.11  (build sha256:cd34)") < 0 {
		t.Errorf("the Update to row changed:\n%s", s)
	}
}

func TestUpdateConfirm375_ADigestOfNoneShowsTheVersionAlone(t *testing.T) {
	s := planScreen375(t, 80, 26, plan375("from-digest=sha256:ab12", "from-digest=none"), opts375{})
	i, rows := mustRow375(t, s, "Installed ")
	if !strings.Contains(rows[i], "Installed   v0.3.9") || strings.Contains(rows[i], "(build") || strings.Contains(rows[i], "none") {
		t.Errorf("the Installed row is %q, want the version alone", rows[i])
	}
}

// --- 3, 4: scanner row, launcher offer, height -------------------------------

func fullest375() (string, opts375) {
	line := plan375("rollback-room=yes", "rollback-room=no", "free=51539607552", "free=1288490188") + " rollback-needs=2576980377"
	return line, opts375{scanOff: true, launcher: true}
}

const foldedLead375 = "to update the launcher as well, Copy command copies the installer command"

// offerRows375 checks the common facts of the fullest form with the
// launcher offer: the scanner row under the fifth line, and the rows Yes,
// Copy command, No in that order. It returns the screen's rows.
func offerRows375(t *testing.T, s string) []string {
	t.Helper()
	rows := rowsOf(s)
	_, n := fifthLine375(t, s, lastBackupRow375(t, s))
	fifthEnd := lastBackupRow375(t, s) + n
	if sc := rowIndex375(rows, "virus scanner off by choice"); sc != fifthEnd+1 {
		t.Errorf("the scanner row is on row %d, want directly under the fifth line (row %d):\n%s", sc, fifthEnd+1, s)
	}
	yes, cp, no := -1, -1, -1
	for i, r := range rows {
		switch screenRow(r) {
		case "Yes":
			yes = i
		case "Copy command":
			cp = i
		case "No":
			no = i
		}
	}
	if !(yes >= 0 && yes < cp && cp < no) {
		t.Errorf("rows Yes, Copy command, No are at %d, %d, %d, want that order:\n%s", yes, cp, no, s)
	}
	return rows
}

// At 80x26 the fullest form is too tall for the box: the offer folds.
func TestUpdateConfirm375_ScannerRowAndLauncherOffer(t *testing.T) {
	line, o := fullest375()
	s := planScreen375(t, 80, 26, line, o)
	rows := offerRows375(t, s)
	lead := rowIndex375(rows, foldedLead375)
	if lead < 0 {
		t.Fatalf("no folded launcher row:\n%s", s)
	}
	if got := lead - rowIndex375(rows, "they were."); got != 2 {
		t.Errorf("the folded row is %d rows under the paragraph's end, want 2:\n%s", got, s)
	}
	for _, bad := range []string{"curl", "╭", "╰", "to update the launcher as well, copy and run"} {
		if strings.Contains(s, bad) {
			t.Errorf("the folded screen still shows %q:\n%s", bad, s)
		}
	}
}

// At 80x30 the box shows whole: four lines that read back as the command.
func TestUpdateConfirm375_At30RowsTheFullestFormShowsTheWholeBox(t *testing.T) {
	line, o := fullest375()
	s := planScreen375(t, 80, 30, line, o)
	rows := offerRows375(t, s)
	lead := rowIndex375(rows, "to update the launcher as well, copy and run")
	if lead < 0 {
		t.Fatalf("no launcher lead row:\n%s", s)
	}
	if got := lead - rowIndex375(rows, "they were."); got != 2 {
		t.Errorf("the lead is %d rows under the paragraph's end, want 2 (one blank between):\n%s", got, s)
	}
	top, bottom := rowIndex375(rows, "╭"), rowIndex375(rows, "╰")
	if top != lead+1 || bottom-top != 5 {
		t.Errorf("box spans rows %d..%d after the lead at %d, want a four-line box directly under it:\n%s", top, bottom, lead, s)
	}
	if got := narrowReadBack(narrowBoxInside(t, s)); got != launcherCmd349 {
		t.Errorf("the box reads back as %q, want %q:\n%s", got, launcherCmd349, s)
	}
	if bottom+2 >= len(rows) || !blank375(rows[bottom+1]) || !strings.Contains(rows[bottom+2], "Start the update?") {
		t.Errorf("want a blank row under the box, then the question:\n%s", s)
	}
}

func TestUpdateConfirm375_ScannerRowSitsUnderTheBlockWithNoFifthLine(t *testing.T) {
	s := planScreen375(t, 80, 26, planBase375, opts375{scanOff: true})
	i, rows := mustRow375(t, s, "virus scanner off by choice")
	if got := lastBackupRow375(t, s); i != got+1 {
		t.Errorf("the scanner row is on row %d, want directly under the Backup row (%d):\n%s", i, got, s)
	}
	if strings.Contains(planScreen375(t, 80, 26, planBase375, opts375{}), "virus scanner") {
		t.Errorf("the scanner row shows with the scanner on")
	}
	_ = rows
}

func TestUpdateConfirm375_At24RowsTheOfferFoldsAndNoStays(t *testing.T) {
	line, o := fullest375()
	s := planScreen375(t, 80, 24, line, o)
	rows := offerRows375(t, s)
	if rowIndex375(rows, "▸ Yes") < 0 {
		t.Errorf("the caret row Yes is missing at 80x24:\n%s", s)
	}
	hasNo := false
	for _, r := range rows {
		if screenRow(r) == "No" {
			hasNo = true
		}
	}
	if !hasNo {
		t.Errorf("the row No is not on screen at 80x24:\n%s", s)
	}
	if _, n := fifthLine375(t, s, lastBackupRow375(t, s)); n != 2 {
		t.Errorf("the fifth line is %d rows at 80x24, want 2 (it never clips):\n%s", n, s)
	}
	lead := rowIndex375(rows, foldedLead375)
	if lead < 0 || strings.Contains(s, "curl") {
		t.Fatalf("the offer is not the folded row:\n%s", s)
	}
	if got := lead - rowIndex375(rows, "they were."); got != 2 {
		t.Errorf("the folded row is %d rows under the paragraph's end, want 2 (the blank stays):\n%s", got, s)
	}
	if q := rowIndex375(rows, "Start the update?"); q-lead != 2 {
		t.Errorf("the question is %d rows under the folded row, want 2:\n%s", q-lead, s)
	}
}

// --- 5: narrow -------------------------------------------------------------

func TestUpdateConfirm375_At50TheDetailMovesToItsOwnRow(t *testing.T) {
	full := func(prefix string) string { return "sha256:" + prefix + strings.Repeat("0", 52) }
	line := plan375("sha256:ab12", full("ab12cd34ef56"), "sha256:cd34", full("cd34ef567890"))
	s := planScreen375(t, 50, 30, line, opts375{})
	rows := rowsOf(s)
	f := rowIndex375(rows, "Folder ")
	base := col375(rows[f], "Folder")
	for _, c := range []struct{ label, detail string }{
		{"Installed ", "(build sha256:ab12cd34ef56…)"},
		{"Update to ", "(build sha256:cd34ef567890…)"},
		{"Backup to ", "(needs about 1.3 GB; 52 GB free)"},
	} {
		i := rowIndex375(rows, c.label)
		if i < 0 || i+1 >= len(rows) {
			t.Fatalf("no %s row:\n%s", c.label, s)
		}
		if strings.Contains(rows[i], "(") {
			t.Errorf("%s: the detail is still on the value's row at 50: %q", c.label, rows[i])
		}
		if !strings.Contains(rows[i+1], c.detail) || col375(rows[i+1], "(") != base+12 {
			t.Errorf("%s: the next row is %q, want %q at column %d", c.label, rows[i+1], c.detail, base+12)
		}
	}
	for _, r := range rows {
		if w := lipgloss.Width(textOf(r)); w > 46 {
			t.Errorf("a row's text is %d cells, want at most 46: %q", w, r)
		}
	}
}

func TestUpdateConfirm375_At50LongPathsAreCutFromTheStart(t *testing.T) {
	folder := "/srv/" + strings.Repeat("abcdefgh/", 9) + "orbit-prod"
	backup := "/srv/" + strings.Repeat("abcdefgh/", 9) + "backups-prod"
	if lipgloss.Width(folder) < 90 {
		t.Fatalf("setup: folder is %d cells", lipgloss.Width(folder))
	}
	line := plan375("folder=/srv/orbit", "folder="+folder, "backup-dir=/srv/orbit/backups", "backup-dir="+backup)
	s := planScreen375(t, 50, 30, line, opts375{})
	rows := rowsOf(s)
	for _, c := range []struct{ label, last string }{{"Folder", "orbit-prod"}, {"Backup to", "backups-prod"}} {
		i := rowIndex375(rows, c.label+" ")
		fields := strings.Fields(rows[i][strings.Index(rows[i], c.label):])
		value := fields[1]
		if c.label == "Backup to" {
			value = fields[2]
		}
		if !strings.HasPrefix(value, "…") || !strings.HasSuffix(value, c.last) {
			t.Errorf("%s value is %q, want it to start with … and end with %s", c.label, value, c.last)
		}
		if w := lipgloss.Width(value); w > 34 {
			t.Errorf("%s value is %d cells, want at most 34 (46 less the label column)", c.label, w)
		}
	}
	for _, r := range rows {
		if w := lipgloss.Width(textOf(r)); w > 46 {
			t.Errorf("a row's text is %d cells, want at most 46: %q", w, r)
		}
	}
}

func TestUpdateConfirm375_NoRowIsWiderThanTheScreenAt50And80And120(t *testing.T) {
	fullLine, fullOpts := fullest375()
	resume := plan375("resume=no", "resume=yes", "needs=1288490188", "needs=0") + " backup=/srv/orbit/backups/orbit-20261127-101500.tar"
	for _, w := range []int{50, 80, 120} {
		noRowWiderThan375(t, planScreen375(t, w, 30, planBase375, opts375{}), w)
		noRowWiderThan375(t, planScreen375(t, w, 40, fullLine, fullOpts), w)
		noRowWiderThan375(t, planScreen375(t, w, 40, resume, opts375{}), w)
	}
}

// --- 6: keys and the commands they start ------------------------------------

func TestUpdateConfirm375_InitRunsThePlanOnlyWithNoChannel(t *testing.T) {
	_, _, probe := startPlan375(t, 80, 26, planFile375(planBase375), opts375{})
	lines := probeLines375(probe)
	if len(lines) != 1 {
		t.Fatalf("the engine ran %d times before any key, want the plan run once: %q", len(lines), lines)
	}
	args, channel, _ := strings.Cut(lines[0], "|")
	f := strings.Fields(args)
	if !slices.Contains(f, "--update") || !slices.Contains(f, "--plan") {
		t.Errorf("the plan run's arguments are %q, want --update and --plan", args)
	}
	if channel != "<unset>" {
		t.Errorf("the plan run saw ORBIT_CHANNEL=%q, want it unset", channel)
	}
}

func TestUpdateConfirm375_YesStartsTheApplyRunPinnedToThePlansRelease(t *testing.T) {
	sc := planFile375(planBase375)
	sc.apply = []string{"phase=host component=host state=running reason=host-tools action=check elapsed=1s"}
	sc.hold = true
	m, s, probe := startPlan375(t, 80, 26, sc, opts375{})
	t.Cleanup(func() {
		if m.run.stream != nil {
			m.run.stream.Kill()
		}
	})
	m, cmd := updateAs(t, m, key(tea.KeyEnter)) // Yes is preselected
	if m.state != updateStateRunning {
		t.Fatalf("state after Yes = %v, want updateStateRunning", m.state)
	}
	m = driveUntil(t, m, cmd, func(mm tea.Model) bool {
		return runIn(runStreaming)(mm) && strings.Contains(screen(mm), "Update to v0.3.11") && len(probeLines375(probe)) >= 2
	}, s)
	lines := probeLines375(probe)
	if len(lines) != 2 {
		t.Fatalf("the engine ran %d times, want plan then apply: %q", len(lines), lines)
	}
	args, channel, _ := strings.Cut(lines[1], "|")
	f := strings.Fields(args)
	if !slices.Contains(f, "--update") || slices.Contains(f, "--plan") {
		t.Errorf("the apply run's arguments are %q, want --update and not --plan", args)
	}
	if channel != "v0.3.11" {
		t.Errorf("the apply run saw ORBIT_CHANNEL=%q, want v0.3.11", channel)
	}
	if !strings.Contains(screen(m), "Update to v0.3.11 — mail.example.com") {
		t.Errorf("the console title is not `Update to v0.3.11 — mail.example.com`:\n%s", screen(m))
	}
}

func TestUpdateConfirm375_NoAndEscGoBackToTheMenuAndStartNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		keys []tea.KeyPressMsg
	}{
		{"Enter on No", []tea.KeyPressMsg{key(tea.KeyDown), key(tea.KeyEnter)}},
		{"Esc", []tea.KeyPressMsg{key(tea.KeyEsc)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _, probe := startPlan375(t, 80, 26, planFile375(planBase375), opts375{})
			for _, k := range c.keys {
				var cmd tea.Cmd
				m, cmd = updateAs(t, m, k)
				if isQuit(cmd) {
					t.Fatal("the key quit the launcher")
				}
			}
			if o := m.Outcome(); !leftForMenu(o) {
				t.Errorf("outcome = %+v, want back to the menu", o)
			}
			if lines := probeLines375(probe); len(lines) != 1 {
				t.Errorf("the engine ran %d times, want only the plan run: %q", len(lines), lines)
			}
		})
	}
}

// --- 7: how a plan run can end ----------------------------------------------

func TestUpdateConfirm375_PlanRunOutcomes(t *testing.T) {
	const pullRetry = "phase=identity component=image state=failed reason=image-pull action=retry elapsed=2s"
	const pullAbort = "phase=identity component=image state=failed reason=image-pull action=abort elapsed=2s"
	for _, c := range []struct {
		name  string
		sc    updateScript375
		words []string
		rows  []string
		not   []string
	}{
		{"exit 1 with a terminal event", updateScript375{plan: []string{pullRetry}, planExit: 1},
			[]string{stopUpdateNotChanged, "stage: Resolving image identity"}, []string{"Update again"}, nil},
		{"exit 3 with an abort event", updateScript375{plan: []string{pullAbort}, planExit: 3},
			[]string{stopUpdateCannot}, []string{"Menu"}, []string{"Update again"}},
		{"exit 0 with no plan line", updateScript375{planExit: 0},
			[]string{stopUpdateCannot, engine.ErrNoUpdatePlan.Error()}, []string{"Menu", "Exit"}, []string{"Update again"}},
		{"exit 1 with no event", updateScript375{planExit: 1},
			[]string{stopDied}, []string{"Update again"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _, _ := startPlan375(t, 80, 26, c.sc, opts375{})
			s := screen(m)
			if m.state == updateStatePlanned {
				t.Fatalf("a plan run that gave no plan reached the confirmation:\n%s", s)
			}
			for _, w := range c.words {
				if !strings.Contains(flat(s), w) {
					t.Errorf("the screen lacks %q:\n%s", w, s)
				}
			}
			for _, r := range c.rows {
				if !hasRow(s, r) {
					t.Errorf("the screen lacks the row %q:\n%s", r, s)
				}
			}
			for _, r := range c.not {
				if hasRow(s, r) {
					t.Errorf("the screen has the row %q:\n%s", r, s)
				}
			}
		})
	}
}

func TestUpdateConfirm375_UpdateAgainAfterAPlanFailureRunsThePlanAgain(t *testing.T) {
	sc := updateScript375{plan: []string{"phase=identity component=image state=failed reason=image-pull action=retry elapsed=2s"}, planExit: 1}
	m, s, probe := startPlan375(t, 80, 26, sc, opts375{})
	if got := caretLabel(screen(m)); got != "Update again" {
		t.Fatalf("the caret is on %q, want Update again:\n%s", got, screen(m))
	}
	m, cmd := updateAs(t, m, key(tea.KeyEnter))
	driveUntil(t, m, cmd, func(tea.Model) bool { return len(probeLines375(probe)) >= 2 }, s)
	lines := probeLines375(probe)
	if len(lines) < 2 || !slices.Contains(strings.Fields(strings.SplitN(lines[1], "|", 2)[0]), "--plan") {
		t.Errorf("Update again ran %q, want the plan run again", lines)
	}
}

func TestUpdateConfirm375_FromEqualToIsTheAlreadyCurrentDeadEnd(t *testing.T) {
	m, _, _ := startPlan375(t, 80, 26, planFile375(plan375("to=v0.3.11", "to=v0.3.9")), opts375{})
	s := screen(m)
	if m.state != updateStateCurrent {
		t.Fatalf("state = %v, want updateStateCurrent:\n%s", m.state, s)
	}
	if !strings.Contains(flat(s), "Orbit v0.3.9 is already the current release") {
		t.Errorf("the dead end lacks its words:\n%s", s)
	}
	if strings.Contains(s, "Start the update?") {
		t.Errorf("the confirmation shows for an update to the same release:\n%s", s)
	}
}

// --- 14: missing settings ----------------------------------------------------

func TestUpdateConfirm375_MissingConfigOpensGuidedConfigurationBeforeTheConfirmation(t *testing.T) {
	line := planBase375 + " missing-config=ORBIT_BASE_URL%20OIDC_ISSUER"
	seams := opts375{seams: engineRunSeams{prepareConfig: planned(true, false)}}
	probe := probe375(t)
	installScriptAt(t, planFile375(line).body())
	dir := t.TempDir()
	d := &deploy.Deployment{TargetDir: dir, AppURL: "https://mail.example.com", Image: recordedImage}
	m := NewUpdateModel(d, dir, "v9.9.9")
	seams.seams.detect = fakeDetect("https://mail.example.com")
	m.seams = seams.seams
	s := newSink()
	m.send = s.Send
	m, _ = updateAs(t, m, tea.WindowSizeMsg{Width: 80, Height: 26})
	never := []string{"Start the update?", "Backup to", "Installed "}
	m = driveWatchingUntil(t, m, m.Init(), never, func(mm tea.Model) bool {
		return mm.(UpdateModel).run.state == runConfigSignInMode || planDone375(mm)
	}, s)
	if m.run.state != runConfigSignInMode || !strings.Contains(screen(m), "How will people sign in?") {
		t.Fatalf("not in guided configuration (run state %v):\n%s", m.run.state, screen(m))
	}
	if m.state == updateStatePlanned {
		t.Error("the confirmation state is entered before the settings are collected")
	}
	m, cmd := updateAs(t, m, key(tea.KeyEsc))
	if cmd != nil && isQuit(cmd) {
		t.Fatal("Esc in the session quit the launcher")
	}
	if o := m.Outcome(); !leftForMenu(o) {
		t.Errorf("outcome after Esc = %+v, want back to the menu", o)
	}
	if lines := probeLines375(probe); len(lines) != 1 {
		t.Errorf("the engine ran %d times, want only the plan run: %q", len(lines), lines)
	}
}

func TestUpdateConfirm375_EmptyOrAbsentMissingConfigGoesStraightToTheConfirmation(t *testing.T) {
	for name, line := range map[string]string{
		"empty list":   planBase375 + " missing-config=",
		"absent field": planBase375,
	} {
		t.Run(name, func(t *testing.T) {
			s := planScreen375(t, 80, 26, line, opts375{seams: engineRunSeams{prepareConfig: planned(true, false)}})
			if !strings.Contains(s, "Start the update?") || strings.Contains(s, "How will people sign in?") {
				t.Errorf("not straight to the confirmation:\n%s", s)
			}
		})
	}
}

// --- 15, 16: the resume form -------------------------------------------------

const resumeBackup375 = "/srv/orbit/backups/orbit-20261127-101500.tar"

func resumeLine375(backup string, extra ...string) string {
	return plan375("resume=no", "resume=yes", "needs=1288490188", "needs=0") + " backup=" + backup + strings.Join(append([]string{""}, extra...), " ")
}

const resumeParagraph375 = "An earlier update to v0.3.11 was interrupted. This carries on from where it stopped. No new backup is taken: the one above was taken and checked before that update changed anything. If the new version is not healthy within five minutes, the update puts the old version back, with your settings and data as they were when that backup was taken."

func TestUpdateConfirm375_ResumeFormAt80(t *testing.T) {
	s := planScreen375(t, 80, 30, resumeLine375(resumeBackup375), opts375{})
	rows := rowsOf(s)
	if strings.Contains(s, "Backup to") || strings.Contains(s, "needs about") {
		t.Errorf("the resume form shows the fresh Backup row:\n%s", s)
	}
	b := rowIndex375(rows, "Backup ")
	if b < 0 || !strings.Contains(rows[b], resumeBackup375) {
		t.Fatalf("no Backup row with the path:\n%s", s)
	}
	f := rowIndex375(rows, "Folder ")
	base := col375(rows[f], "Folder")
	if col375(rows[b], resumeBackup375)-col375(rows[b], "Backup") != 12 {
		t.Errorf("the path is not at the value column: %q", rows[b])
	}
	if !strings.Contains(rows[b+1], "(taken 27 November 2026, 10:15)") || col375(rows[b+1], "(taken") != base+12 {
		t.Errorf("the row under the path is %q, want (taken 27 November 2026, 10:15) at the value column", rows[b+1])
	}
	if !strings.Contains(flat(s), resumeParagraph375) {
		t.Errorf("the resume paragraph is not on screen:\n%s", s)
	}
	first := rowIndex375(rows, "An earlier update to v0.3.11 was interrupted.")
	last := rowIndex375(rows, "when that backup was taken.")
	if first < 0 || last-first+1 != 5 {
		t.Errorf("the resume paragraph is %d rows at 80, want 5:\n%s", last-first+1, s)
	}
	if strings.Contains(s, "Orbit stops for a few minutes") || strings.Contains(s, "Start the update?") {
		t.Errorf("the fresh paragraph or question shows on the resume form:\n%s", s)
	}
	q := rowIndex375(rows, "Carry on with the update?")
	if q < last || rowIndex375(rows, "Yes") != q+1 {
		t.Errorf("the question is not directly above Yes:\n%s", s)
	}
}

func TestUpdateConfirm375_ResumeTakenIsOnTheBackupRowAt120(t *testing.T) {
	s := planScreen375(t, 120, 30, resumeLine375(resumeBackup375), opts375{})
	i, rows := mustRow375(t, s, "Backup ")
	if !strings.Contains(rows[i], resumeBackup375+"  (taken 27 November 2026, 10:15)") {
		t.Errorf("at 120 the Backup row is %q, want the path and (taken …) on one row", rows[i])
	}
}

func TestUpdateConfirm375_ResumeBackupWithNoStampShowsNoParenthesis(t *testing.T) {
	s := planScreen375(t, 80, 30, resumeLine375("/srv/orbit/backups/mine.tar"), opts375{})
	i, rows := mustRow375(t, s, "Backup ")
	if !strings.Contains(rows[i], "/srv/orbit/backups/mine.tar") || strings.Contains(s, "(taken") || strings.Contains(rows[i], "(") {
		t.Errorf("a backup with no stamp shows %q, want the path alone:\n%s", rows[i], s)
	}
}

func TestUpdateConfirm375_ResumeWithRoomNoAddsTheFifthLine(t *testing.T) {
	line := resumeLine375(resumeBackup375, "rollback-needs=2576980377")
	line = strings.Replace(line, "rollback-room=yes", "rollback-room=no", 1)
	line = strings.Replace(line, "free=51539607552", "free=1288490188", 1)
	s := planScreen375(t, 80, 30, line, opts375{})
	text, n := fifthLine375(t, s, lastBackupRow375(t, s))
	if text != fmt.Sprintf(fifthWith375, "1.3 GB") || n != 2 {
		t.Errorf("the fifth line is %q (%d rows), want the figure line in 2 rows:\n%s", text, n, s)
	}
}

func TestUpdateConfirm375_ResumeWithNoBackupFieldFallsBackToTheFreshForm(t *testing.T) {
	s := planScreen375(t, 80, 26, plan375("resume=no", "resume=yes"), opts375{})
	if !strings.Contains(s, "Backup to   /srv/orbit/backups") || !strings.Contains(s, "Start the update?") {
		t.Errorf("resume=yes with no backup field is not the fresh form:\n%s", s)
	}
}

func TestUpdateConfirm375_ALongBackupPathIsCutFromTheStartToTheValueRoom(t *testing.T) {
	path := "/srv/" + strings.Repeat("x", 39) + "/orbit-20261127-101500.tar"
	if lipgloss.Width(path) != 70 {
		t.Fatalf("setup: path is %d cells", lipgloss.Width(path))
	}
	s := planScreen375(t, 80, 30, resumeLine375(path), opts375{})
	i, rows := mustRow375(t, s, "Backup ")
	fields := strings.Fields(rows[i][strings.Index(rows[i], "Backup"):])
	value := fields[1]
	if !strings.HasPrefix(value, "…") || !strings.HasSuffix(value, ".tar") || lipgloss.Width(value) > 64 {
		t.Errorf("the path shows as %q (%d cells), want it cut from the start to at most 64 cells", value, lipgloss.Width(value))
	}
	f := rowIndex375(rows, "Folder ")
	if !strings.Contains(rows[i+1], "(taken") || col375(rows[i+1], "(taken") != col375(rows[f], "Folder")+12 {
		t.Errorf("the detail row is %q, want it at the value column", rows[i+1])
	}
}

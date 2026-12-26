package ui

// #394: a recovery command laid out over rows is read back by a shell as
// the words it was made of, whatever escapes its long words hold.

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// shellOutput394 runs script in bash and returns what it prints. The
// scripts here only print their own arguments.
func shellOutput394(t *testing.T, script string) string {
	t.Helper()
	cmd := exec.Command("bash", "-s")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bash rejected the script (%v):\n%s\n%s", err, script, out)
	}
	return string(out)
}

func TestWrapCmd394_RowsReadBackAsTheSameWordsThroughEveryKindOfEscape(t *testing.T) {
	long := strings.Repeat("0123456789", 4)
	for _, c := range []struct {
		name  string
		words []string
	}{
		{"unicode escape", []string{"--note", `$'` + strings.Repeat(`é`, 12) + `'`}},
		{"u escape", []string{"--note", `$'` + strings.Repeat(`\u00e9`, 12) + `'`}},
		{"long unicode escape", []string{"--note", `$'` + strings.Repeat(`\U0001f600`, 6) + `'`}},
		{"control escape", []string{"--note", `$'` + strings.Repeat(`\cA`, 14) + `'`}},
		{"hex and octal escapes", []string{"--note", `$'` + strings.Repeat(`\x41\101`, 8) + `'`}},
		{"bare escapes", []string{"--note", strings.Repeat(`\ `, 16)}},
		{"single quoted with a quote in it", []string{"--note", `'` + long + `'\''` + long + `'`}},
		{"plain long word", []string{"--path", "/srv/orbit/" + long + "/" + long}},
	} {
		for _, limit := range []int{24, 30, 40} {
			t.Run(fmt.Sprintf("%s/%d", c.name, limit), func(t *testing.T) {
				rows := wrapShellCommand(c.words, limit)
				for _, row := range rows {
					if w := ansi.StringWidth(row); w > limit {
						t.Errorf("limit %d: a row is %d cells wide: %q", limit, w, row)
					}
				}
				const printAll = "printf '<%s>\\n' "
				want := shellOutput394(t, printAll+strings.Join(c.words, " "))
				got := shellOutput394(t, printAll+strings.Join(rows, "\n"))
				if got != want {
					t.Errorf("limit %d: the rows read back as\n%s\nwant\n%s\nrows: %q", limit, got, want, rows)
				}
			})
		}
	}
}

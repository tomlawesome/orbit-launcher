package ui

// Blind tests for #340, Update's side (spec items 7 and 12): Update
// passes nothing to the engine, and its confirm screen names an off
// scanner as a read-only fact.

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
)

const scanner340UpdateRow = "virus scanner off by choice"

func scanner340UpdateDeployment(scanMode string) *deploy.Deployment {
	d := testDeployment()
	d.ScanMode = scanMode
	return d
}

// Spec 7: an Update run saw no ORBIT_INSTALL_SCANNER at all, not even
// an empty one, whatever the record says.
func TestScanner340_UpdatePassesNoScannerVariable(t *testing.T) {
	for _, c := range []struct{ name, mode string }{
		{"scanner disabled in the record", deploy.ScanModeDisabled},
		{"key absent from the record", ""},
		{"scanner required in the record", "required"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, out := scanner340Recorder(t)
			// The plan run (#375) records too, then answers with a plan.
			installScriptAt(t, "printf '%s\\n' \"${"+scanner340Env+"-<unset>}\" >> \"$ORBIT_T260_OUT/scanner\"\n"+
				"case \" $* \" in *\" --plan \"*) echo '"+testPlanLine+"'; exit 0 ;; esac\n"+
				"echo 'phase=host component=host state=failed reason=docker-host action=retry elapsed=0s'\n"+
				"exit 1\n")
			m := NewUpdateModel(scanner340UpdateDeployment(c.mode), t.TempDir(), "v9.9.9")
			s := newSink()
			m.send = s.Send
			m, _ = updateAs(t, m, tea.WindowSizeMsg{Width: 80, Height: 26})
			m = toConfirmation(t, m, s)
			m, cmd := updateAs(t, m, key(tea.KeyEnter)) // Yes
			if m.state != updateStateRunning || cmd == nil {
				t.Fatalf("Yes did not start the update (state %v):\n%s", m.state, screen(m))
			}
			drive(t, m, cmd, s)
			got := docs260Lines(t, out, "scanner")
			if len(got) != 2 || got[0] != "<unset>" || got[1] != "<unset>" {
				t.Errorf("the installer saw %s = %q, want the plan run and the update with the variable unset", scanner340Env, got)
			}
		})
	}
}

func TestScanner340_UpdateConfirmShowsNothingWhenTheScannerIsOn(t *testing.T) {
	want := screen(confirm340(t, ""))
	for _, mode := range []string{"", "required"} {
		got := screen(confirm340(t, mode))
		if strings.Contains(got, "virus scanner") {
			t.Errorf("ScanMode %q: the confirm screen speaks of the scanner:\n%s", mode, got)
		}
		if got != want {
			t.Errorf("ScanMode %q: the confirm screen differs from the one without the key:\n%s", mode, got)
		}
	}
}

// confirm340 is Update's confirmation for a record with scanMode, once
// the plan run has answered (#375).
func confirm340(t *testing.T, scanMode string) UpdateModel {
	t.Helper()
	m, s := newTestUpdateModel(scanner340UpdateDeployment(scanMode), engineRunSeams{prepareEngine: planFirst(nil)})
	return toConfirmation(t, m, s)
}

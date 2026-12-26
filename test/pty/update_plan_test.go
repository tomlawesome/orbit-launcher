package pty

import (
	"strings"
	"testing"
)

// An Update opens with its plan run (#375): install.sh --update --plan
// reports what the update would do and changes nothing, and the
// confirmation shows that plan. The fake install.sh scripts here answer
// the plan run with planLine and exit; every other run is the script's
// own.
const planLine = "update plan folder=/opt/orbit from=v0.3.6 from-digest=sha256:ab12 to=v0.3.7 to-digest=sha256:cd34 backup-dir=/opt/orbit/backups needs=1288490188 free=51539607552 rollback-room=yes resume=no"

// confirmQuestion is the confirmation's question, under the plan.
const confirmQuestion = "Start the update?"

// withPlanRun puts the plan run's answer at the top of script, after its
// shebang line.
func withPlanRun(script string) string {
	shebang, rest, ok := strings.Cut(script, "\n")
	if !ok || !strings.HasPrefix(shebang, "#!") {
		panic("withPlanRun: the script has no shebang line")
	}
	return shebang + "\ncase \" $* \" in *\" --plan \"*) echo '" + planLine + "'; exit 0 ;; esac\n" + rest
}

// confirmUpdate waits for the confirmation and says Yes (the caret's
// first row).
func confirmUpdate(t *testing.T, console *vtConsole) {
	t.Helper()
	if err := console.expectString(confirmQuestion); err != nil {
		t.Fatalf("did not reach the Update confirm screen: %v", err)
	}
	console.send("\r")
}

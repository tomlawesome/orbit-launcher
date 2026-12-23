package ui

// #394: what an update's stopped screen says when a rollback line does
// not match the failure beside it.

import (
	"strings"
	"testing"
)

// A rollback line that says complete beside a failure that says the
// services need repair is not "the previous version is running again":
// the screen keeps the repair wording.
func TestSentences394_ACompleteRollbackLineBesideARepairFailureDoesNotSayItIsRunningAgain(t *testing.T) {
	repair := ev("application", "application", "failed", "application-health", "repair")
	_, s := updateStopped376(t, 80, 26, true, appStarting, rollbackRunning, rollbackDone, rawLine376(rollbackComplete376), repair, exit1(installerLines376...))
	if strings.Contains(flat(s), sentence4a376) {
		t.Errorf("the screen claims the previous version is running again:\n%s", s)
	}
	if !strings.Contains(flat(s), "The update did not finish. Orbit's services were changed and may not all be running.") {
		t.Errorf("the services sentence is missing:\n%s", s)
	}
	if got := screenLabels(s); got[0] != "Open Repair" {
		t.Errorf("rows = %q, want Open Repair first", got)
	}
}

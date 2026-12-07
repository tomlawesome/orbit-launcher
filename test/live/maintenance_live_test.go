//go:build live

package live

import (
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/tomlawesome/orbit-launcher/test/internal/vtscreen"
)

// The Maintenance flow's screens (#242), as the owner ratified them in the
// issue's design notes and design/DECISIONS.md (status vocabulary: the
// splash says "maintenance", with "closed to users" beneath, while Orbit is
// closed; "alive" when it is open). Only the launcher under test draws them.
const (
	screenMaintenanceMenuClose = "Close Orbit for maintenance"
	screenMaintenanceMenuOpen  = "Reopen Orbit"
	screenMaintenanceNotice    = "What should people see?"
	screenMaintenanceWhen      = "When will Orbit be back?"
	screenMaintenanceConfirm   = "Close Orbit for maintenance?"
	screenMaintenanceStarted   = "Orbit is closed for maintenance"
	// The default notice also reads "Orbit is closed for maintenance ...",
	// and the confirm screen shows it, so the started screen is known by
	// this line, which only it has: an Enter sent while the run is still
	// working is dropped (pipeline 6691).
	screenMaintenanceStartedOnly = "Reopen from this menu"
	screenReopenConfirm          = "Reopen Orbit?"
	screenMaintenanceEnded       = "Orbit is open again"
	splashClosedWord             = "maintenance"
	splashClosedLine             = "closed to users"
	splashOpenWord               = "alive"
)

// TestLive_MaintenanceCloseThenReopen is #242's live step: on a fresh
// install, close Orbit from the Maintenance row (default notice, no end
// time), see the splash say it is closed, reopen it, see the splash say it
// is open again, and find the deployment as healthy as it was.
func TestLive_MaintenanceCloseThenReopen(t *testing.T) {
	requireLiveTools(t)
	sweepLeftoverLiveStacks(t)

	binPath := binaryPath(t)
	dir := t.TempDir()
	// Isolated by its own project name, as the other journeys are.
	t.Cleanup(func() { dockerComposeDown(t, dir) })

	appURL := fmt.Sprintf("https://orbit-live-maint-%d.internal", time.Now().UnixNano())
	fqdn := strings.TrimPrefix(appURL, "https://")

	var installed bool // set by Install itself (#310)
	t.Run("Install", func(t *testing.T) {
		session := startLive(t, binPath, dir)
		installLocalThroughConsole(t, session, appURL, "Get into Orbit")
		waitHealthy(t, session)
		quitFromSuccess(session)
		installed = !t.Failed()
	})

	t.Run("CloseThenReopen", func(t *testing.T) {
		if !installed {
			t.Skip("Install did not run or failed; nothing to put into maintenance")
		}
		session := startLive(t, binPath, dir)
		session.mustSoonScreen("Install", fqdn)

		// Close: default notice, no end time.
		session.choose("Maintenance")
		session.mustSoonScreen(screenMaintenanceMenuClose, screenMaintenanceMenuOpen)
		session.send("\r") // Close Orbit for maintenance
		session.mustSoon(screenMaintenanceNotice)
		session.send("\r") // empty: the default notice
		session.mustSoon(screenMaintenanceWhen)
		session.send("\r") // empty: no end time stated
		session.mustSoon(screenMaintenanceConfirm)
		session.send("\r") // Close Orbit selected by default
		session.mustSoonScreen(screenMaintenanceStarted, screenMaintenanceStartedOnly, "Menu")
		session.send("\r") // Menu
		session.mustSoonScreen(splashClosedWord, splashClosedLine)

		// Reopen.
		session.choose("Maintenance")
		session.mustSoonScreen(screenMaintenanceMenuClose, screenMaintenanceMenuOpen)
		session.send("\x1b[B") // Reopen Orbit, the row under Close
		session.send("\r")
		session.mustSoon(screenReopenConfirm)
		session.send("\r") // Reopen Orbit selected by default
		session.mustSoonScreen(screenMaintenanceEnded, "Menu")
		session.send("\r") // Menu
		session.mustSoon(splashOpenWord)
		if screen := vtscreen.Screen(session.term); strings.Contains(screen, splashClosedLine) {
			t.Errorf("after reopening, the splash still says %q:\n%s", splashClosedLine, screen)
		}

		// Health is what the install left: answering and ready.
		waitHealthy(t, session)
		resp, err := healthClient.Get("http://localhost:3000/api/health")
		if err != nil {
			t.Fatalf("after reopening, /api/health is unreachable: %v", err)
		}
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		status, statusErr := healthStatus(body)
		if readErr != nil || statusErr != nil || status != "ready" {
			t.Errorf("after reopening, /api/health reports %q, want ready (read: %v, parse: %v)", status, readErr, statusErr)
		}
		session.choose("Exit")
	})
}

// requireLiveTools skips, as the other journeys do, when docker or bash is
// missing from the runner.
func requireLiveTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"docker", "bash"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not available")
		}
	}
}

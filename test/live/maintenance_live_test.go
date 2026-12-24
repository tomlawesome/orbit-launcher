//go:build live

package live

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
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
		// The installer finishes while the malware scanner is still
		// fetching its first signatures, and the splash rightly says
		// "degraded" until that is over (#341), which would hide the
		// "maintenance" word this journey looks for.
		waitNoneStarting(t, session, dir)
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

// waitNoneStarting waits until Docker reports no container of the
// deployment in dir as still starting. One that ends up unhealthy ends
// the wait too: the splash then names it, and the journey fails there.
func waitNoneStarting(t *testing.T, session *liveSession, dir string) {
	t.Helper()
	// Longer than the scanner's own start period and retries together
	// (180 s, then 5 checks 30 s apart of up to 10 s each, in Orbit's
	// compose file).
	const budget = 7 * time.Minute
	start := time.Now()
	until := start.Add(capBudget(budget, session.deadline, start))
	last := "docker compose ps was never read"
	for time.Now().Before(until) {
		states, err := deploy.ServiceStates(context.Background(), dir)
		if err != nil {
			last = err.Error()
		} else if starting := startingServices(states); len(starting) > 0 {
			last = "still starting: " + strings.Join(starting, ", ")
		} else if len(states) == 0 {
			last = "no containers listed"
		} else {
			t.Logf("no container still starting after %s", time.Since(start).Round(time.Second))
			return
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("the deployment's containers did not finish starting within %s: %s", time.Since(start).Round(time.Second), last)
}

// startingServices names the services Docker reports as still starting.
func startingServices(states []deploy.ServiceState) []string {
	var names []string
	for _, s := range states {
		if s.Health == deploy.HealthStarting {
			names = append(names, s.Service)
		}
	}
	return names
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

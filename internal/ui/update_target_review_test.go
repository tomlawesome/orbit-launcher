package ui

// #336 review defects: a held Enter must not outlive the refusal that
// replaced the confirm screen, and the pin must reach the engine's
// environment, not only the run's channel field.

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
)

// runPinnedProbe starts an engine run through start() with a script that
// records what ORBIT_CHANNEL the engine saw ("<unset>" when none), using
// the run's script seam (prepareEngine nil, script set: start() goes to
// startEngine without a network fetch).
func runPinnedProbe(t *testing.T, channel string) string {
	t.Helper()
	t.Setenv("ORBIT_CHANNEL", "latest") // inherited, as a person might have it
	if channel == "" {
		t.Setenv("ORBIT_CHANNEL", "x")
		os.Unsetenv("ORBIT_CHANNEL")
	}
	out := filepath.Join(t.TempDir(), "channel")
	t.Setenv("ORBIT_TEST_PROBE_OUT", out)
	dir := t.TempDir()

	r := newEngineRun(deploy.ActionUpdate, dir, "Update", "v9.9.9").withChannel(channel)
	r.script = []byte("printf '%s' \"${ORBIT_CHANNEL-<unset>}\" > \"$ORBIT_TEST_PROBE_OUT\"\n")
	_, cmd := r.start(80, 26)
	if cmd == nil {
		t.Fatal("start returned no command")
	}
	var msg tea.Msg
	done := make(chan struct{})
	go func() { msg = cmd(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("start's command did not return")
	}
	ready, ok := msg.(engineReadyMsg)
	if !ok || ready.err != nil || ready.stream == nil {
		t.Fatalf("start's command gave %#v, want a started engine", msg)
	}
	defer func() {
		if ready.cleanup != nil {
			_ = ready.cleanup()
		}
	}()
	select {
	case <-ready.stream.Done():
	case <-time.After(10 * time.Second):
		ready.stream.Kill()
		t.Fatal("probe engine did not exit")
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("probe wrote nothing: %v", err)
	}
	return string(data)
}

func TestUpdateRun_PinnedChannelReachesTheEngineEnvironment(t *testing.T) {
	if got := runPinnedProbe(t, "v0.3.6"); got != "v0.3.6" {
		t.Errorf("engine saw ORBIT_CHANNEL=%q, want v0.3.6 (over the inherited latest)", got)
	}
}

func TestUpdateRun_NoPinAddsNoChannelToTheEngineEnvironment(t *testing.T) {
	if got := runPinnedProbe(t, ""); got != "<unset>" {
		t.Errorf("engine saw ORBIT_CHANNEL=%q, want it unset", got)
	}
}

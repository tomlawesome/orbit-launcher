package ui

// #394: leaving the in-console configuration while its preparation is
// still going, and the launcher's exit waiting for the removal that
// preparation holds.

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tomlawesome/orbit-launcher/internal/deploy"
)

// A result handed over and not yet taken is released by leaving, once;
// it is then not the session's to take.
func TestConfigLate394_LeavingReleasesAHandedResultOnceAndItCannotBeTaken(t *testing.T) {
	var released atomic.Int32
	late := &configLate{}
	if !late.hand(func() { released.Add(1) }) {
		t.Fatal("a result handed to a live session was refused")
	}
	late.stop()
	if got := released.Load(); got != 1 {
		t.Fatalf("leaving released the result %d times, want once", got)
	}
	if late.take() {
		t.Error("a result released by leaving could still be taken")
	}
	late.stop()
	if got := released.Load(); got != 1 {
		t.Errorf("leaving twice released the result %d times in all, want once", got)
	}
	// A result made after leaving is released by the command that made it.
	var after atomic.Int32
	if late.hand(func() { after.Add(1) }) || after.Load() != 1 {
		t.Errorf("a result made after leaving was kept (released %d times)", after.Load())
	}
}

// A configuration step that reports after its session released it
// changes nothing and is not released again.
func TestConfigLate394_AResultForAReleasedSessionIsDropped(t *testing.T) {
	var released atomic.Int32
	late := &configLate{}
	late.hand(func() { released.Add(1) })
	late.stop() // leaving, with the result still on its way to the run
	r := newEngineRun(deploy.ActionUpdate, t.TempDir(), "Update", "v9.9.9")
	r.state = runConfigCollect
	r.cfg = configCollect{late: late}
	got, cmd := r.handle(configPlanMsg{plan: configPlan{needSecret: true}})
	if cmd != nil || got.state != runConfigCollect || got.cfg.plan.needSecret {
		t.Errorf("a released result was taken (state %v, plan %+v, cmd %v)", got.state, got.cfg.plan, cmd != nil)
	}
	if released.Load() != 1 {
		t.Errorf("the result was released %d times, want once, by leaving", released.Load())
	}
}

// Leaving before the preparation command has started means nothing is
// prepared at all.
func TestConfigLate394_LeavingBeforeThePreparationStartsPreparesNothing(t *testing.T) {
	var prepared atomic.Int32
	r := newEngineRun(deploy.ActionUpdate, t.TempDir(), "Update", "v9.9.9")
	r.prepareConfig = func(context.Context, string, string) configPlanMsg {
		prepared.Add(1)
		return configPlanMsg{}
	}
	r, cmd := r.beginConfigCollect()
	r.cfg.close() // the person leaves before the command runs
	if msg := cmd(); msg != nil {
		t.Errorf("a session left before its preparation produced %T", msg)
	}
	if prepared.Load() != 0 {
		t.Errorf("the preparation ran %d times for a session already left", prepared.Load())
	}
}

// The launcher's exit waits for the removal a preparation still holds:
// it returns only after that removal has run, and runs it once.
func TestConfigLate394_ExitWaitsForTheRemovalAPreparationHolds(t *testing.T) {
	var removed atomic.Int32
	late := &configLate{}
	if !late.begin() {
		t.Fatal("begin refused on a live session")
	}
	if !late.releaseRunFilesAfter(func() { removed.Add(1) }) {
		t.Fatal("the removal was not left to the running preparation")
	}
	if got := len(deferredReleases.list()); got != 1 {
		t.Fatalf("%d removals are waited for at exit, want 1", got)
	}
	done := make(chan struct{})
	go func() {
		FinishDeferredCleanup()
		close(done)
	}()
	late.end() // the preparation ends and runs the removal it was holding
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the launcher's exit never finished waiting")
	}
	if got := removed.Load(); got != 1 {
		t.Errorf("the removal ran %d times, want once", got)
	}
	if got := len(deferredReleases.list()); got != 0 {
		t.Errorf("%d removals are still waited for after the preparation ended", got)
	}
}

// A preparation that has already ended is not waited for, and the removal
// it finished is not run again.
func TestConfigLate394_ExitDoesNotWaitForAPreparationThatHasEnded(t *testing.T) {
	var removed atomic.Int32
	late := &configLate{}
	late.begin()
	late.releaseRunFilesAfter(func() { removed.Add(1) })
	close(late.ended) // ended and its release finished, as end does
	start := time.Now()
	FinishDeferredCleanup()
	if waited := time.Since(start); waited > deferredCleanupWait/2 {
		t.Errorf("the exit waited %v for a preparation that had ended", waited)
	}
	if got := removed.Load(); got != 0 {
		t.Errorf("the exit ran a removal that had already finished: %d times", got)
	}
	deferredReleases.drop(late)
}

// Answers are held by copy: holding a second one leaves the first
// holder's map as it was, since copies of the model share it.
func TestConfigLate394_HoldingAnAnswerCopiesTheMapAndKeepsEarlierAnswers(t *testing.T) {
	r := newEngineRun(deploy.ActionUpdate, t.TempDir(), "Update", "v9.9.9")
	r.planHeld = true
	one := r.holdAnswer("OIDC_CLIENT_ID", "id-1")
	two := one.holdAnswer("OIDC_CLIENT_SECRET", "secret-2")
	if len(one.answers) != 1 || one.answers["OIDC_CLIENT_ID"] != "id-1" {
		t.Errorf("the first holder's answers changed: %v", one.answers)
	}
	if len(two.answers) != 2 || two.answers["OIDC_CLIENT_ID"] != "id-1" || two.answers["OIDC_CLIENT_SECRET"] != "secret-2" {
		t.Errorf("the second holder's answers are %v, want both", two.answers)
	}
	// Nothing is held when the run is not collecting for a plan, or the
	// answer is for no field.
	r.planHeld = false
	if got := r.holdAnswer("A", "b"); len(got.answers) != 0 {
		t.Errorf("an answer was held with no plan collecting: %v", got.answers)
	}
	r.planHeld = true
	if got := r.holdAnswer("", "b"); len(got.answers) != 0 {
		t.Errorf("an answer for no field was held: %v", got.answers)
	}
}

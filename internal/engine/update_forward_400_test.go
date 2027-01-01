package engine

import (
	"reflect"
	"testing"
)

// #400: the plan line of a forward update (Orbit v0.3.15, docs/engine-events.md:
// `forward=yes` after `missing-config`). With the database down, needs=, free=
// and rollback-needs= are empty; on such a line an empty count means "not
// known". On any other line an empty count is still an error. The new field
// is UpdatePlan.Forward, true only for forward=yes.

const planFwdHead400 = "update plan folder=/srv/orbit from=v0.3.9 from-digest=sha256:ab12 to=v0.3.11 to-digest=sha256:cd34 backup-dir=/srv/orbit/backups"

func fwdLine400(needs, free, rollbackNeeds, tail string) string {
	return planFwdHead400 + " needs=" + needs + " free=" + free + " rollback-room=yes resume=no rollback-needs=" + rollbackNeeds + " missing-config=" + tail
}

func TestForward400_EmptyCountsOnAForwardLineAreNotKnown(t *testing.T) {
	p, ok, err := ParseUpdatePlan(fwdLine400("", "", "", "") + " forward=yes")
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v, want a parsed plan", ok, err)
	}
	if !p.Forward {
		t.Errorf("Forward = false, want true")
	}
	if p.NeedsKnown || p.FreeKnown || p.RollbackNeedsKnown {
		t.Errorf("known flags = %v %v %v, want all false", p.NeedsKnown, p.FreeKnown, p.RollbackNeedsKnown)
	}
	if p.Needs != 0 || p.Free != 0 || p.RollbackNeeds != 0 {
		t.Errorf("figures = %d %d %d, want 0 0 0", p.Needs, p.Free, p.RollbackNeeds)
	}
	if p.RollbackRoom != RollbackRoomYes || p.Resume {
		t.Errorf("rollback-room/resume = %v/%v, want yes/no", p.RollbackRoom, p.Resume)
	}
	if p.To != "v0.3.11" || p.Folder != "/srv/orbit" {
		t.Errorf("other fields lost: %+v", p)
	}
}

func TestForward400_EachCountMayBeEmptyOnItsOwn(t *testing.T) {
	for name, line := range map[string]string{
		"needs":          fwdLine400("", "5000", "2000", "") + " forward=yes",
		"free":           fwdLine400("1000", "", "2000", "") + " forward=yes",
		"rollback-needs": fwdLine400("1000", "5000", "", "") + " forward=yes",
	} {
		t.Run(name, func(t *testing.T) {
			p, ok, err := ParseUpdatePlan(line)
			if !ok || err != nil || !p.Forward {
				t.Fatalf("ok=%v err=%v forward=%v, want a parsed forward plan", ok, err, p.Forward)
			}
			switch name {
			case "needs":
				if p.NeedsKnown || p.Needs != 0 || !p.FreeKnown || p.Free != 5000 || !p.RollbackNeedsKnown {
					t.Errorf("got %+v", p)
				}
			case "free":
				if p.FreeKnown || p.Free != 0 || !p.NeedsKnown || p.Needs != 1000 {
					t.Errorf("got %+v", p)
				}
			case "rollback-needs":
				if p.RollbackNeedsKnown || p.RollbackNeeds != 0 || !p.NeedsKnown || !p.FreeKnown {
					t.Errorf("got %+v", p)
				}
			}
		})
	}
}

func TestForward400_AForwardLineWithRealFiguresKeepsThem(t *testing.T) {
	p, ok, err := ParseUpdatePlan(fwdLine400("1288490188", "51539607552", "2576980376", "OIDC_ISSUER%20APP_URL") + " forward=yes")
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	want := UpdatePlan{
		Folder: "/srv/orbit", From: "v0.3.9", FromDigest: "sha256:ab12", To: "v0.3.11", ToDigest: "sha256:cd34",
		BackupDir: "/srv/orbit/backups",
		Needs:     1288490188, Free: 51539607552, NeedsKnown: true, FreeKnown: true,
		RollbackRoom:  RollbackRoomYes,
		RollbackNeeds: 2576980376, RollbackNeedsKnown: true,
		MissingConfig: []string{"OIDC_ISSUER", "APP_URL"}, MissingConfigKnown: true,
		Forward: true,
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("plan = %+v\nwant  %+v", p, want)
	}
}

func TestForward400_ForwardIsTrueOnlyForYes(t *testing.T) {
	for _, tail := range []string{"", " forward=no", " forward=maybe", " forward=YES"} {
		p, ok, err := ParseUpdatePlan(fwdLine400("1000", "5000", "2000", "") + tail)
		if !ok || err != nil {
			t.Fatalf("%q: ok=%v err=%v, want a parsed plan", tail, ok, err)
		}
		if p.Forward {
			t.Errorf("%q: Forward = true, want false", tail)
		}
	}
	// A forward=yes line with a figure given is not "unknown": Known stays true.
	p, _, _ := ParseUpdatePlan(fwdLine400("1000", "5000", "2000", "") + " forward=yes")
	if !p.Forward || !p.NeedsKnown || !p.FreeKnown || !p.RollbackNeedsKnown {
		t.Errorf("got %+v", p)
	}
}

func TestForward400_AnEmptyCountWithoutForwardYesIsStillAnError(t *testing.T) {
	for name, line := range map[string]string{
		"no forward field":  fwdLine400("", "", "", ""),
		"forward=no":        fwdLine400("", "", "", "") + " forward=no",
		"forward= (empty)":  fwdLine400("", "", "", "") + " forward=",
		"forward=other":     fwdLine400("", "", "", "") + " forward=true",
		"needs only":        fwdLine400("", "5000", "2000", ""),
		"free only":         fwdLine400("1000", "", "2000", "") + " forward=no",
		"rollback-needs":    fwdLine400("1000", "5000", "", "") + " forward=",
		"forward before mc": planFwdHead400 + " needs= free= rollback-room=yes resume=no forward=no rollback-needs= missing-config=",
	} {
		t.Run(name, func(t *testing.T) {
			p, ok, err := ParseUpdatePlan(line)
			if !ok || err == nil {
				t.Fatalf("ok=%v err=%v, want ok with an error", ok, err)
			}
			if !reflect.DeepEqual(p, UpdatePlan{}) {
				t.Errorf("plan = %+v, want the zero value with an error", p)
			}
		})
	}
}

func TestForward400_ANonEmptyMalformedCountOnAForwardLineIsStillAnError(t *testing.T) {
	for name, line := range map[string]string{
		"needs letters":          fwdLine400("12x", "", "", "") + " forward=yes",
		"free negative":          fwdLine400("", "-5", "", "") + " forward=yes",
		"rollback-needs decimal": fwdLine400("", "", "1.5", "") + " forward=yes",
		"needs spaced word":      fwdLine400("lots", "5000", "2000", "") + " forward=yes",
	} {
		t.Run(name, func(t *testing.T) {
			p, ok, err := ParseUpdatePlan(line)
			if !ok || err == nil {
				t.Fatalf("ok=%v err=%v, want ok with an error", ok, err)
			}
			if !reflect.DeepEqual(p, UpdatePlan{}) {
				t.Errorf("plan = %+v, want the zero value", p)
			}
		})
	}
}

func TestForward400_TheOtherRequiredFieldsAreStillRequiredOnAForwardLine(t *testing.T) {
	line := "update plan folder=/srv/orbit from=v0.3.9 from-digest=sha256:ab12 to=v0.3.11 to-digest=sha256:cd34 backup-dir=/srv/orbit/backups needs= free= rollback-room=maybe resume=no rollback-needs= missing-config= forward=yes"
	if _, ok, err := ParseUpdatePlan(line); !ok || err == nil {
		t.Errorf("ok=%v err=%v, want an error for rollback-room=maybe", ok, err)
	}
}

func TestForward400_ResolveUpdatePlanWithExitZeroReturnsTheForwardPlan(t *testing.T) {
	lines := []string{"Orbit installer: checking", fwdLine400("", "", "", "") + " forward=yes"}
	p, err := ResolveUpdatePlan(lines, 0)
	if err != nil {
		t.Fatalf("err = %v, want the plan", err)
	}
	if !p.Forward || p.NeedsKnown || p.FreeKnown || p.RollbackNeedsKnown {
		t.Errorf("plan = %+v, want Forward with nothing known", p)
	}
}

func TestForward400_ResolveUpdatePlanWithExitZeroStillRefusesAnEmptyCountWithoutForward(t *testing.T) {
	if _, err := ResolveUpdatePlan([]string{fwdLine400("", "", "", "")}, 0); err == nil {
		t.Error("err = nil, want the byte-count error")
	}
	if _, err := ResolveUpdatePlan([]string{fwdLine400("", "", "", "") + " forward=no"}, 0); err == nil {
		t.Error("err = nil for forward=no, want the byte-count error")
	}
}

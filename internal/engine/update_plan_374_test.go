package engine

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// API these tests expect (internal/engine/update.go), #374, orbit
// ai/orbit#1573 note 72525 + #1984 note 72609:
//
//	type UpdatePlan struct {
//		Folder, From, FromDigest, To, ToDigest, BackupDir string // percent-decoded as decodeURIComponent does
//		Needs, Free  int64 // bytes; 0 when not known
//		NeedsKnown, FreeKnown bool // false when needs=unknown / free=unknown (never turned into a number)
//		RollbackRoom RollbackRoomState // rollback-room=yes|no|unknown
//		Resume       bool  // resume=yes|no
//	}
//	func ParseUpdatePlan(line string) (UpdatePlan, bool, error)
//	    lead "update plan". ok=false, err=nil: not a plan line (prose, other update line).
//	    ok=true, err!=nil: a plan line with a missing/empty/malformed required field
//	    (bad %-escape, non-numeric needs/free, rollback-room/resume not yes|no);
//	    the plan is then the zero value. Unknown trailing fields ignored. '+' stays '+'.
//	    Optional trailing plan fields (absent = absent, never zero/empty-known; UpdatePlan holds a slice so
//	    compare with reflect.DeepEqual, not ==):
//	        RollbackNeeds int64; RollbackNeedsKnown bool   // rollback-needs=<bytes>; non-numeric/negative is an error
//	        MissingConfig []string; MissingConfigKnown bool // missing-config=<names>: decoded, then split on spaces;
//	                                                       // present+empty -> Known true, empty list; absent -> Known false
//	        Backup string                                  // backup=<path>, decoded; "" when absent
//	type RollbackRoomState int; consts RollbackRoomUnknown (zero value), RollbackRoomYes, RollbackRoomNo
//	    needs, free and rollback-room alone accept the word "unknown" (#374 note: engine before the
//	    backup slices); resume stays yes|no; "unknown" for any other numeric/enum field is an error.
//	    from and from-digest accept "none" (and any text) and keep it as given; to/to-digest "unknown"
//	    is just a literal string.
//	    A line leading "update plan|backup|rollback" that does not parse (bare word, no fields) is
//	    ok=true with an error, never ok=false.
//	type UpdateBackup struct{ Path string }          // decoded
//	func ParseUpdateBackup(line string) (UpdateBackup, bool, error)   // "update backup path=…"; path required
//	type UpdateRollback struct{ Result, Files, Containers, Data, Backup string }
//	func ParseUpdateRollback(line string) (UpdateRollback, bool, error)
//	    all five fields required; result complete|incomplete, files restored|kept,
//	    containers previous|stopped, data restored|unchanged|interrupted; anything else is an error.
//	func ResolveUpdatePlan(stdoutLines []string, exitCode int) (UpdatePlan, error)
//	    exit 0 + a good plan line -> plan, nil (first plan line wins); exit 0 with none -> ErrNoUpdatePlan;
//	    exit 0 + malformed plan line -> that parse error; exit 2 -> ErrUpdateUsage;
//	    any other non-zero exit (a plan line does not make it proceed) -> *UpdateFailure
//	    (errors.As) built from the last terminal failed/blocked event on stdout; with no
//	    such event -> ErrNoTerminalEvent.
//	type UpdateFailure struct {
//		Event           Event  // the terminal failed/blocked event
//		RecoveryCommand string // from a recovery-command: line just before it, "" if none
//		ExitCode        int
//	}
//	func (*UpdateFailure) Error() string
//	var ErrNoUpdatePlan, ErrUpdateUsage, ErrNoTerminalEvent error
//	const PhaseBackup = "backup"; ComponentBackup = "backup"; ActionRollback = "rollback";
//	      ReasonBackupSpace = "backup-space"; ReasonBackupPoint = "backup-point";
//	      ReasonBackupVerified = "backup-verified"; ReasonBackupFailure = "backup-failure";
//	      ReasonBackupUnverified = "backup-unverified"; ReasonRollback = "rollback"
//	    (PhaseRollback, ActionRetry, ActionRepair exist). ParseEvent has no allow-list;
//	    it must keep carrying these verbatim.

const planOK = "update plan folder=/srv/orbit from=v0.3.9 from-digest=sha256:ab12 to=v0.3.11 to-digest=sha256:cd34 backup-dir=/srv/orbit/backups needs=1288490188 free=51539607552 rollback-room=yes resume=no"

func TestParseUpdatePlan_HappyPath(t *testing.T) {
	p, ok, err := ParseUpdatePlan(planOK)
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	want := UpdatePlan{Folder: "/srv/orbit", From: "v0.3.9", FromDigest: "sha256:ab12", To: "v0.3.11", ToDigest: "sha256:cd34",
		BackupDir: "/srv/orbit/backups", Needs: 1288490188, Free: 51539607552, NeedsKnown: true, FreeKnown: true, RollbackRoom: RollbackRoomYes, Resume: false}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("plan = %+v, want %+v", p, want)
	}
}

func TestParseUpdatePlan_YesNoValues(t *testing.T) {
	for _, tc := range []struct{ room, resume string }{{"yes", "yes"}, {"yes", "no"}, {"no", "yes"}, {"no", "no"}} {
		line := strings.Replace(strings.Replace(planOK, "rollback-room=yes", "rollback-room="+tc.room, 1), "resume=no", "resume="+tc.resume, 1)
		p, ok, err := ParseUpdatePlan(line)
		if !ok || err != nil {
			t.Fatalf("%s/%s: ok=%v err=%v", tc.room, tc.resume, ok, err)
		}
		if p.RollbackRoom != map[string]RollbackRoomState{"yes": RollbackRoomYes, "no": RollbackRoomNo}[tc.room] || p.Resume != (tc.resume == "yes") {
			t.Errorf("%s/%s: got room=%v resume=%v", tc.room, tc.resume, p.RollbackRoom, p.Resume)
		}
	}
}

func TestParseUpdatePlan_PercentDecoding(t *testing.T) {
	cases := []struct{ name, enc, want string }{
		{"space", "/srv/my%20orbit", "/srv/my orbit"},
		{"equals", "/srv/a%3Db", "/srv/a=b"},
		{"percent", "/srv/100%25", "/srv/100%"},
		{"non-ascii", "/srv/caf%C3%A9", "/srv/café"},
		{"lowercase hex", "/srv/a%3db", "/srv/a=b"},
		{"plus stays plus", "/srv/a+b", "/srv/a+b"},
	}
	for _, tc := range cases {
		line := strings.Replace(planOK, "folder=/srv/orbit", "folder="+tc.enc, 1)
		line = strings.Replace(line, "backup-dir=/srv/orbit/backups", "backup-dir="+tc.enc+"/backups", 1)
		p, ok, err := ParseUpdatePlan(line)
		if !ok || err != nil {
			t.Fatalf("%s: ok=%v err=%v", tc.name, ok, err)
		}
		if p.Folder != tc.want || p.BackupDir != tc.want+"/backups" {
			t.Errorf("%s: folder=%q backup-dir=%q, want %q", tc.name, p.Folder, p.BackupDir, tc.want)
		}
	}
}

func TestParseUpdatePlan_BadPercentEscapeIsAnError(t *testing.T) {
	for _, enc := range []string{"/srv/a%", "/srv/a%2", "/srv/a%zz", "/srv/%E9"} {
		line := strings.Replace(planOK, "folder=/srv/orbit", "folder="+enc, 1)
		p, ok, err := ParseUpdatePlan(line)
		if !ok || err == nil {
			t.Errorf("%q: ok=%v err=%v, want a plan line with an error", enc, ok, err)
		}
		if !reflect.DeepEqual(p, UpdatePlan{}) {
			t.Errorf("%q: guessed a value: %+v", enc, p)
		}
	}
}

func TestParseUpdatePlan_UnknownTrailingFieldIgnored(t *testing.T) {
	p, ok, err := ParseUpdatePlan(planOK + " future=thing other=x%20y")
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if p.Folder != "/srv/orbit" || p.RollbackRoom != RollbackRoomYes {
		t.Fatalf("plan = %+v", p)
	}
}

func TestParseUpdatePlan_EachRequiredFieldMissingIsAnError(t *testing.T) {
	for _, key := range []string{"folder", "from", "from-digest", "to", "to-digest", "backup-dir", "needs", "free", "rollback-room", "resume"} {
		var kept []string
		for _, tok := range strings.Fields(planOK) {
			if !strings.HasPrefix(tok, key+"=") {
				kept = append(kept, tok)
			}
		}
		p, ok, err := ParseUpdatePlan(strings.Join(kept, " "))
		if !ok || err == nil {
			t.Errorf("missing %s: ok=%v err=%v, want a plan line with an error", key, ok, err)
		}
		if !reflect.DeepEqual(p, UpdatePlan{}) {
			t.Errorf("missing %s: guessed a value: %+v", key, p)
		}
		// present but empty is the same
		empty := strings.Replace(planOK, key+"="+valueOf(planOK, key), key+"=", 1)
		if _, ok, err := ParseUpdatePlan(empty); !ok || err == nil {
			t.Errorf("empty %s: ok=%v err=%v, want an error", key, ok, err)
		}
	}
}

func valueOf(line, key string) string {
	for _, tok := range strings.Fields(line) {
		if v, ok := strings.CutPrefix(tok, key+"="); ok {
			return v
		}
	}
	return ""
}

func TestParseUpdatePlan_BadValuesAreErrors(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"needs text", "needs=1288490188", "needs=lots"},
		{"needs negative", "needs=1288490188", "needs=-5"},
		{"needs decimal", "needs=1288490188", "needs=1.5"},
		{"needs unit", "needs=1288490188", "needs=1.2GB"},
		{"free text", "free=51539607552", "free=plenty"},
		{"free negative", "free=51539607552", "free=-1"},
		{"room maybe", "rollback-room=yes", "rollback-room=maybe"},
		{"room true", "rollback-room=yes", "rollback-room=true"},
		{"room upper", "rollback-room=yes", "rollback-room=YES"},
		{"resume 1", "resume=no", "resume=1"},
		{"resume true", "resume=no", "resume=true"},
	} {
		p, ok, err := ParseUpdatePlan(strings.Replace(planOK, tc.from, tc.to, 1))
		if !ok || err == nil {
			t.Errorf("%s: ok=%v err=%v, want a plan line with an error", tc.name, ok, err)
		}
		if !reflect.DeepEqual(p, UpdatePlan{}) {
			t.Errorf("%s: guessed a value: %+v", tc.name, p)
		}
	}
}

func TestParseUpdatePlan_NotAPlanLine(t *testing.T) {
	for _, line := range []string{
		"", "hello", "update backup path=/x", "update rollback result=complete",
		"update planned maintenance", "plan folder=/x",
		"phase=backup component=backup state=starting reason=backup-space action=check elapsed=1s",
	} {
		if _, ok, err := ParseUpdatePlan(line); ok || err != nil {
			t.Errorf("%q: ok=%v err=%v, want not-a-plan-line (false, nil)", line, ok, err)
		}
	}
}

// A line leading "update plan|backup|rollback" that does not parse is a
// malformed line the caller can show, not "some other line".
func TestUpdateLines_BareWordIsMalformedNotOther(t *testing.T) {
	type parse func(string) (bool, error)
	plan := func(l string) (bool, error) { _, ok, err := ParseUpdatePlan(l); return ok, err }
	backup := func(l string) (bool, error) { _, ok, err := ParseUpdateBackup(l); return ok, err }
	rollback := func(l string) (bool, error) { _, ok, err := ParseUpdateRollback(l); return ok, err }
	for _, tc := range []struct {
		line string
		fn   parse
	}{
		{"update plan the folder is /srv/orbit folder=/srv/orbit", plan},
		{"update plan the folder is /srv/orbit", plan},
		{"update plan", plan},
		{"update backup the file is /x.tar path=/x.tar", backup},
		{"update backup stuff", backup},
		{"update backup", backup},
		{"update rollback it went badly result=complete files=restored containers=previous data=restored backup=/b", rollback},
		{"update rollback stuff", rollback},
		{"update rollback", rollback},
	} {
		if ok, err := tc.fn(tc.line); !ok || err == nil {
			t.Errorf("%q: ok=%v err=%v, want ok=true with an error", tc.line, ok, err)
		}
	}
}

func TestParseUpdatePlan_UnknownNeedsFreeRoom(t *testing.T) {
	line := "update plan folder=/srv/orbit from=v0.3.9 from-digest=sha256:ab12 to=v0.3.11 to-digest=sha256:cd34 backup-dir=/srv/orbit/backups needs=unknown free=unknown rollback-room=unknown resume=no"
	p, ok, err := ParseUpdatePlan(line)
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if p.NeedsKnown || p.FreeKnown || p.Needs != 0 || p.Free != 0 || p.RollbackRoom != RollbackRoomUnknown || p.Resume {
		t.Fatalf("plan = %+v, want needs, free and rollback-room not known", p)
	}
	if p.RollbackRoom == RollbackRoomYes || p.RollbackRoom == RollbackRoomNo {
		t.Fatal("unknown turned into yes/no")
	}
	// mixed: needs known, free unknown
	mixed := strings.Replace(planOK, "free=51539607552", "free=unknown", 1)
	p, ok, err = ParseUpdatePlan(mixed)
	if !ok || err != nil || !p.NeedsKnown || p.Needs != 1288490188 || p.FreeKnown || p.Free != 0 || p.RollbackRoom != RollbackRoomYes {
		t.Fatalf("mixed plan = %+v ok=%v err=%v", p, ok, err)
	}
	// known values report known, including zero
	p, _, err = ParseUpdatePlan(strings.Replace(planOK, "needs=1288490188", "needs=0", 1))
	if err != nil || !p.NeedsKnown || p.Needs != 0 {
		t.Fatalf("needs=0: %+v err=%v", p, err)
	}
	if p, _, _ = ParseUpdatePlan(strings.Replace(planOK, "rollback-room=yes", "rollback-room=no", 1)); p.RollbackRoom != RollbackRoomNo {
		t.Fatalf("rollback-room=no read as %v", p.RollbackRoom)
	}
}

func TestParseUpdatePlan_UnknownOnlyWhereAllowed(t *testing.T) {
	for _, tc := range []struct{ from, to string }{
		{"resume=no", "resume=unknown"},
		{"rollback-room=yes", "rollback-room=Unknown"},
		{"needs=1288490188", "needs=Unknown"},
	} {
		if p, ok, err := ParseUpdatePlan(strings.Replace(planOK, tc.from, tc.to, 1)); !ok || err == nil || !reflect.DeepEqual(p, UpdatePlan{}) {
			t.Errorf("%s: got %+v ok=%v err=%v, want an error", tc.to, p, ok, err)
		}
	}
	// to/to-digest are plain strings: the word unknown is kept literally.
	p, _, err := ParseUpdatePlan(strings.Replace(strings.Replace(planOK, "to=v0.3.11", "to=unknown", 1), "to-digest=sha256:cd34", "to-digest=unknown", 1))
	if err != nil || p.To != "unknown" || p.ToDigest != "unknown" {
		t.Fatalf("to=unknown: %+v err=%v", p, err)
	}
}

func TestParseUpdatePlan_FromNoneKept(t *testing.T) {
	line := strings.Replace(strings.Replace(planOK, "from=v0.3.9", "from=none", 1), "from-digest=sha256:ab12", "from-digest=none", 1)
	p, ok, err := ParseUpdatePlan(line)
	if !ok || err != nil || p.From != "none" || p.FromDigest != "none" {
		t.Fatalf("plan = %+v ok=%v err=%v, want from and from-digest kept as none", p, ok, err)
	}
}

func TestParseUpdateBackup(t *testing.T) {
	for _, tc := range []struct{ line, want string }{
		{"update backup path=/srv/orbit/backups/orbit-20261127-101500.tar", "/srv/orbit/backups/orbit-20261127-101500.tar"},
		{"update backup path=/srv/my%20orbit/backups/orbit-20261127-101500.tar", "/srv/my orbit/backups/orbit-20261127-101500.tar"},
		{"update backup path=/srv/a%3Db/x.tar", "/srv/a=b/x.tar"},
		{"update backup path=/x.tar future=1", "/x.tar"},
	} {
		b, ok, err := ParseUpdateBackup(tc.line)
		if !ok || err != nil || b.Path != tc.want {
			t.Errorf("%q: got %+v ok=%v err=%v, want path %q", tc.line, b, ok, err, tc.want)
		}
	}
	for _, line := range []string{"update backup", "update backup path=", "update backup file=/x.tar", "update backup path=/x%zz"} {
		b, ok, err := ParseUpdateBackup(line)
		if err == nil || b != (UpdateBackup{}) {
			t.Errorf("%q: got %+v ok=%v err=%v, want an error and no path", line, b, ok, err)
		}
	}
	for _, line := range []string{"", "hello", planOK, "update rollback result=complete"} {
		if _, ok, err := ParseUpdateBackup(line); ok || err != nil {
			t.Errorf("%q: ok=%v err=%v, want (false, nil)", line, ok, err)
		}
	}
}

const rollbackOK = "update rollback result=complete files=restored containers=previous data=restored backup=/srv/orbit/backups/orbit-20261127-101500.tar"

func TestParseUpdateRollback_HappyPath(t *testing.T) {
	r, ok, err := ParseUpdateRollback(rollbackOK + " future=1")
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	want := UpdateRollback{Result: "complete", Files: "restored", Containers: "previous", Data: "restored", Backup: "/srv/orbit/backups/orbit-20261127-101500.tar"}
	if r != want {
		t.Fatalf("rollback = %+v, want %+v", r, want)
	}
	r, _, err = ParseUpdateRollback("update rollback result=incomplete files=kept containers=stopped data=interrupted backup=/b/my%20dir/o.tar")
	if err != nil || r.Result != "incomplete" || r.Files != "kept" || r.Containers != "stopped" || r.Data != "interrupted" || r.Backup != "/b/my dir/o.tar" {
		t.Fatalf("incomplete rollback = %+v err=%v", r, err)
	}
}

func TestParseUpdateRollback_EveryEnumValue(t *testing.T) {
	for _, tc := range []struct {
		key, from string
		values    []string
	}{
		{"result", "complete", []string{"complete", "incomplete"}},
		{"files", "restored", []string{"restored", "kept"}},
		{"containers", "previous", []string{"previous", "stopped", "unknown"}}, // unknown: Orbit v0.3.11 (#378)
		{"data", "restored", []string{"restored", "unchanged", "interrupted"}},
	} {
		for _, v := range tc.values {
			line := strings.Replace(rollbackOK, tc.key+"="+tc.from, tc.key+"="+v, 1)
			r, ok, err := ParseUpdateRollback(line)
			if !ok || err != nil {
				t.Errorf("%s=%s: ok=%v err=%v", tc.key, v, ok, err)
				continue
			}
			got := map[string]string{"result": r.Result, "files": r.Files, "containers": r.Containers, "data": r.Data}[tc.key]
			if got != v {
				t.Errorf("%s=%s: read %q", tc.key, v, got)
			}
		}
		bad := strings.Replace(rollbackOK, tc.key+"="+tc.from, tc.key+"=sideways", 1)
		if r, ok, err := ParseUpdateRollback(bad); !ok || err == nil || r != (UpdateRollback{}) {
			t.Errorf("%s=sideways: got %+v ok=%v err=%v, want an error and no value", tc.key, r, ok, err)
		}
	}
}

func TestParseUpdateRollback_MissingFieldIsAnError(t *testing.T) {
	for _, key := range []string{"result", "files", "containers", "data", "backup"} {
		var kept []string
		for _, tok := range strings.Fields(rollbackOK) {
			if !strings.HasPrefix(tok, key+"=") {
				kept = append(kept, tok)
			}
		}
		if r, ok, err := ParseUpdateRollback(strings.Join(kept, " ")); !ok || err == nil || r != (UpdateRollback{}) {
			t.Errorf("missing %s: got %+v ok=%v err=%v", key, r, ok, err)
		}
	}
	for _, line := range []string{"", "hello", planOK, "update backup path=/x"} {
		if _, ok, err := ParseUpdateRollback(line); ok || err != nil {
			t.Errorf("%q: ok=%v err=%v, want (false, nil)", line, ok, err)
		}
	}
}

func TestUpdateEventVocabularyParses(t *testing.T) {
	if PhaseBackup != "backup" || ComponentBackup != "backup" || ActionRollback != "rollback" || PhaseRollback != "rollback" || ReasonRollback != "rollback" {
		t.Fatalf("constants: %q %q %q %q %q", PhaseBackup, ComponentBackup, ActionRollback, PhaseRollback, ReasonRollback)
	}
	reasons := map[string]string{
		"backup-space": ReasonBackupSpace, "backup-point": ReasonBackupPoint, "backup-verified": ReasonBackupVerified,
		"backup-failure": ReasonBackupFailure, "backup-unverified": ReasonBackupUnverified,
	}
	for word, c := range reasons {
		if c != word {
			t.Errorf("constant for %q = %q", word, c)
		}
		e, ok := ParseEvent("phase=backup component=backup state=failed reason=" + word + " action=retry elapsed=4s")
		if !ok || e.Phase != PhaseBackup || e.Component != ComponentBackup || e.Reason != word || e.Action != ActionRetry || !e.IsTerminalFailure() {
			t.Errorf("%s: ok=%v event=%+v", word, ok, e)
		}
	}
	for _, line := range []string{
		"phase=backup component=backup state=starting reason=backup-space action=check elapsed=1s",
		"phase=backup component=backup state=running reason=backup-point action=start elapsed=2s",
		"phase=backup component=backup state=completed reason=backup-verified action=verify elapsed=90s",
	} {
		if e, ok := ParseEvent(line); !ok || e.Phase != "backup" {
			t.Errorf("%q: ok=%v %+v", line, ok, e)
		}
	}
	for _, state := range []string{"running", "completed"} {
		e, ok := ParseEvent("phase=rollback component=installer state=" + state + " reason=rollback action=rollback elapsed=30s")
		if !ok || e.Phase != PhaseRollback || e.Component != "installer" || e.State != state || e.Reason != ReasonRollback || e.Action != ActionRollback {
			t.Errorf("rollback %s: ok=%v %+v", state, ok, e)
		}
	}
}

func TestUpdateTerminalFailureActionRetryVersusRepair(t *testing.T) {
	retry, ok1 := ParseEvent("phase=application component=application state=failed reason=application-timeout action=retry elapsed=300s")
	repair, ok2 := ParseEvent("phase=application component=application state=failed reason=application-timeout action=repair elapsed=300s recovery=command")
	if !ok1 || !ok2 {
		t.Fatal("events did not parse")
	}
	if !retry.IsTerminalFailure() || retry.Action != ActionRetry {
		t.Errorf("retry event: %+v", retry)
	}
	if !repair.IsTerminalFailure() || repair.Action != ActionRepair || repair.Recovery != RecoveryHasCommand {
		t.Errorf("repair event: %+v", repair)
	}
}

func lines(s ...string) []string { return s }

func TestResolveUpdatePlan_Exit0WithPlan(t *testing.T) {
	p, err := ResolveUpdatePlan(lines("checking", planOK, "more prose"), 0)
	if err != nil || p.Folder != "/srv/orbit" || p.To != "v0.3.11" {
		t.Fatalf("plan=%+v err=%v", p, err)
	}
	second := strings.Replace(planOK, "folder=/srv/orbit", "folder=/other", 1)
	p, err = ResolveUpdatePlan(lines(planOK, second), 0)
	if err != nil || p.Folder != "/srv/orbit" {
		t.Fatalf("first plan line must win: plan=%+v err=%v", p, err)
	}
}

func TestResolveUpdatePlan_Exit0WithoutPlanIsAFailure(t *testing.T) {
	for _, in := range [][]string{
		nil,
		lines("hello"),
		lines("update backup path=/x.tar", "phase=complete component=installer state=completed reason=done action=none elapsed=1s"),
	} {
		p, err := ResolveUpdatePlan(in, 0)
		if !errors.Is(err, ErrNoUpdatePlan) || !reflect.DeepEqual(p, UpdatePlan{}) {
			t.Errorf("%v: plan=%+v err=%v, want ErrNoUpdatePlan", in, p, err)
		}
	}
}

func TestResolveUpdatePlan_Exit0MalformedPlanLineIsItsError(t *testing.T) {
	bad := strings.Replace(planOK, "needs=1288490188", "needs=lots", 1)
	p, err := ResolveUpdatePlan(lines(bad), 0)
	if err == nil || errors.Is(err, ErrNoUpdatePlan) || !reflect.DeepEqual(p, UpdatePlan{}) {
		t.Fatalf("plan=%+v err=%v, want the plan line's own error", p, err)
	}
}

func TestResolveUpdatePlan_Exit1And3CarryTheTerminalFailure(t *testing.T) {
	failed := "phase=host component=host state=failed reason=disk-space action=retry elapsed=2s"
	blocked := "phase=host component=host state=blocked reason=image-identity-mismatch action=repair elapsed=2s recovery=command"
	for _, tc := range []struct {
		name     string
		in       []string
		code     int
		wantRec  string
		wantActn string
	}{
		{"exit 1 failed", lines("prose", failed), 1, "", ActionRetry},
		{"exit 3 blocked with recovery", lines("prose", "recovery-command: bash scripts/repair.sh --check", blocked), 3, "bash scripts/repair.sh --check", ActionRepair},
		{"plan line does not let a failed run proceed", lines(planOK, failed), 1, "", ActionRetry},
	} {
		p, err := ResolveUpdatePlan(tc.in, tc.code)
		var uf *UpdateFailure
		if !errors.As(err, &uf) {
			t.Errorf("%s: err=%v, want *UpdateFailure", tc.name, err)
			continue
		}
		if !reflect.DeepEqual(p, UpdatePlan{}) {
			t.Errorf("%s: returned a plan with a failure: %+v", tc.name, p)
		}
		if uf.ExitCode != tc.code || uf.Event.Action != tc.wantActn || !uf.Event.IsTerminalFailure() || uf.RecoveryCommand != tc.wantRec {
			t.Errorf("%s: failure=%+v", tc.name, uf)
		}
		if uf.Error() == "" {
			t.Errorf("%s: empty Error()", tc.name)
		}
	}
}

func TestResolveUpdatePlan_UsageAndMissingTerminalEvent(t *testing.T) {
	if _, err := ResolveUpdatePlan(lines("usage: install.sh"), 2); !errors.Is(err, ErrUpdateUsage) {
		t.Errorf("exit 2: err=%v, want ErrUpdateUsage", err)
	}
	for _, code := range []int{1, 3} {
		if _, err := ResolveUpdatePlan(lines("prose only"), code); !errors.Is(err, ErrNoTerminalEvent) {
			t.Errorf("exit %d without a terminal event: err=%v, want ErrNoTerminalEvent", code, err)
		}
	}
}

func TestParseUpdatePlan_OptionalTrailingFields(t *testing.T) {
	// absent: reported as absent, never as zero or empty-known
	p, ok, err := ParseUpdatePlan(planOK)
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if p.RollbackNeedsKnown || p.RollbackNeeds != 0 || p.MissingConfigKnown || len(p.MissingConfig) != 0 || p.Backup != "" {
		t.Fatalf("absent optional fields not reported absent: %+v", p)
	}
	// present
	line := planOK + " rollback-needs=2576980377 missing-config=ORBIT_BASE_URL%20OIDC_ISSUER backup=/srv/my%20orbit/backups/orbit-20261127-101500.tar"
	p, ok, err = ParseUpdatePlan(line)
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if !p.RollbackNeedsKnown || p.RollbackNeeds != 2576980377 {
		t.Errorf("rollback-needs: %+v", p)
	}
	if !p.MissingConfigKnown || !reflect.DeepEqual(p.MissingConfig, []string{"ORBIT_BASE_URL", "OIDC_ISSUER"}) {
		t.Errorf("missing-config: known=%v %q, want two names", p.MissingConfigKnown, p.MissingConfig)
	}
	if p.Backup != "/srv/my orbit/backups/orbit-20261127-101500.tar" {
		t.Errorf("backup = %q, want it percent-decoded", p.Backup)
	}
	// each alone leaves the others absent
	p, _, err = ParseUpdatePlan(planOK + " backup=/b/o%3Dx.tar")
	if err != nil || p.Backup != "/b/o=x.tar" || p.RollbackNeedsKnown || p.MissingConfigKnown {
		t.Errorf("backup alone: %+v err=%v", p, err)
	}
	p, _, err = ParseUpdatePlan(planOK + " rollback-needs=0")
	if err != nil || !p.RollbackNeedsKnown || p.RollbackNeeds != 0 || p.MissingConfigKnown || p.Backup != "" {
		t.Errorf("rollback-needs=0 alone: %+v err=%v", p, err)
	}
	// resume=yes with backup and needs=0
	p, _, err = ParseUpdatePlan(strings.Replace(strings.Replace(planOK, "resume=no", "resume=yes", 1), "needs=1288490188", "needs=0", 1) + " backup=/b/o.tar")
	if err != nil || !p.Resume || !p.NeedsKnown || p.Needs != 0 || p.Backup != "/b/o.tar" {
		t.Errorf("resume plan: %+v err=%v", p, err)
	}
}

func TestParseUpdatePlan_MissingConfigEmptyAndSingle(t *testing.T) {
	p, ok, err := ParseUpdatePlan(planOK + " missing-config=")
	if !ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if !p.MissingConfigKnown || len(p.MissingConfig) != 0 {
		t.Errorf("empty missing-config: known=%v list=%q, want present and empty", p.MissingConfigKnown, p.MissingConfig)
	}
	p, _, err = ParseUpdatePlan(planOK + " missing-config=ORBIT_BASE_URL")
	if err != nil || !p.MissingConfigKnown || !reflect.DeepEqual(p.MissingConfig, []string{"ORBIT_BASE_URL"}) {
		t.Errorf("single name: %+v err=%v", p, err)
	}
}

func TestParseUpdatePlan_BadRollbackNeedsIsAnError(t *testing.T) {
	for _, v := range []string{"lots", "-5", "1.5", "2GB", "unknown", ""} {
		p, ok, err := ParseUpdatePlan(planOK + " rollback-needs=" + v)
		if !ok || err == nil || !reflect.DeepEqual(p, UpdatePlan{}) {
			t.Errorf("rollback-needs=%q: got %+v ok=%v err=%v, want an error", v, p, ok, err)
		}
	}
}

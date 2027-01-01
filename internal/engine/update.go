package engine

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Update additions to the engine event stream (orbit-launcher#374, part
// of #317; orbit docs/engine-events.md, ai/orbit#1573 and the
// corrections on ai/orbit#1984): the plan, backup and rollback lines of
// `install.sh --plain --update`, and the backup and rollback
// vocabulary of its events. ParseEvent has no allow-list, so these
// constants only name words it already carries verbatim.
const (
	// PhaseBackup and ComponentBackup name the events of the backup
	// taken before an update changes anything.
	PhaseBackup     = "backup"
	ComponentBackup = "backup"

	// ActionRollback is the action of the rollback phase's events on an
	// update (PhaseRollback already exists for a fresh install).
	ActionRollback = "rollback"

	ReasonBackupSpace      = "backup-space"
	ReasonBackupPoint      = "backup-point"
	ReasonBackupVerified   = "backup-verified"
	ReasonBackupFailure    = "backup-failure"
	ReasonBackupUnverified = "backup-unverified"
	ReasonRollback         = "rollback"
	ReasonFailure          = "failure"
)

// Errors a caller can show for a `--update --plan` run that gave no
// usable plan.
var (
	// ErrNoUpdatePlan is an exit 0 that printed no plan line: treated
	// as a failure, never as permission to proceed.
	ErrNoUpdatePlan = errors.New("update plan: install.sh exited 0 without a plan line")
	// ErrUpdateUsage is install.sh's usage error (exit 2).
	ErrUpdateUsage = errors.New("update plan: install.sh refused its arguments (usage error)")
	// ErrNoTerminalEvent is a non-zero exit with no failed or blocked
	// event on stdout to explain it.
	ErrNoTerminalEvent = errors.New("update plan: install.sh failed without a terminal event")
)

// UpdatePlan is the `update plan …` line: what an update would do,
// printed once on stdout. Text values are percent-decoded.
type UpdatePlan struct {
	Folder, From, FromDigest, To, ToDigest, BackupDir string
	Needs, Free                                       int64 // bytes; 0 when not known
	// NeedsKnown and FreeKnown are false when the engine printed
	// needs=unknown / free=unknown (before its backup slices land,
	// ai/orbit#1573): "unknown" is never turned into a number.
	NeedsKnown, FreeKnown bool
	RollbackRoom          RollbackRoomState // rollback-room=yes|no|unknown
	Resume                bool              // resume=yes|no

	// Optional trailing fields (ai/orbit#1573, ai/orbit#1988): absent
	// from an older engine, reported as absent, never as zero or
	// empty-known. UpdatePlan holds a slice, so compare plans with
	// reflect.DeepEqual, not ==.
	RollbackNeeds      int64 // rollback-needs=<bytes>: free room below which a rollback runs out
	RollbackNeedsKnown bool
	MissingConfig      []string // missing-config=<names>: settings the folder lacks; empty list when none
	MissingConfigKnown bool
	Backup             string // backup=<path>: on resume=yes, the earlier update's backup
	// Forward is forward=yes: an update that cannot put the previous
	// version back was begun in a terminal and did not finish
	// (ai/orbit#2028). Its figures are empty, so not known, when the
	// database is down.
	Forward bool
}

// RollbackRoomState is the plan's rollback-room value; the zero value
// is unknown, never a guess of yes or no.
type RollbackRoomState int

const (
	RollbackRoomUnknown RollbackRoomState = iota
	RollbackRoomYes
	RollbackRoomNo
)

// UpdateBackup is the `update backup path=…` line.
type UpdateBackup struct{ Path string }

// UpdateRollback is the `update rollback …` line: how far a rollback
// got. Each field is one of its closed set (see ParseUpdateRollback).
type UpdateRollback struct{ Result, Files, Containers, Data, Backup string }

// updateFields reads an "update <kind> key=value ..." line. isLine is
// false only for a line that does not lead with those two words. A line
// that does but is not all key=value tokens (a bare word, prose) is a
// malformed line: isLine with a non-nil err, never "some other line".
func updateFields(line, kind string) (fields map[string]string, isLine bool, err error) {
	tokens := strings.Fields(line)
	if len(tokens) < 2 || tokens[0] != "update" || tokens[1] != kind {
		return nil, false, nil
	}
	fields, ok := keyValueFields(tokens[2:])
	if !ok {
		return nil, true, fmt.Errorf("update %s line: not made of key=value fields", kind)
	}
	return fields, true, nil
}

// decodeComponent decodes a percent-encoded value as JavaScript's
// decodeURIComponent does: '+' stays '+', a bad escape is an error, and
// so is a result that is not valid UTF-8.
func decodeComponent(key, value string) (string, error) {
	if value == "" {
		return "", fmt.Errorf("%s is missing or empty", key)
	}
	return pathUnescapeUTF8(key, value)
}

// pathUnescapeUTF8 is decodeComponent for a value that may be empty.
func pathUnescapeUTF8(key, value string) (string, error) {
	decoded, err := url.PathUnescape(value)
	if err != nil || !utf8.ValidString(decoded) {
		return "", fmt.Errorf("%s is not valid percent-encoding", key)
	}
	return decoded, nil
}

// byteCount reads a non-negative decimal byte count.
func byteCount(key, value string) (int64, error) {
	if value == "" || strings.Trim(value, "0123456789") != "" {
		return 0, fmt.Errorf("%s is not a byte count", key)
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s is not a byte count", key)
	}
	return n, nil
}

// knownBytes reads a byte count that may be the word "unknown", which
// is reported as not known and never as a number.
func knownBytes(key, value string) (n int64, known bool, err error) {
	if value == "unknown" {
		return 0, false, nil
	}
	n, err = byteCount(key, value)
	return n, err == nil, err
}

// yesNo reads a yes|no value.
func yesNo(key, value string) (bool, error) {
	switch value {
	case "yes":
		return true, nil
	case "no":
		return false, nil
	}
	return false, fmt.Errorf("%s must be yes or no", key)
}

// oneOf checks value against a closed set.
func oneOf(key, value string, allowed ...string) (string, error) {
	for _, a := range allowed {
		if value == a {
			return value, nil
		}
	}
	return "", fmt.Errorf("%s=%q is not one of %s", key, value, strings.Join(allowed, "|"))
}

// ParseUpdatePlan parses the `update plan …` line. ok is false for any
// other line. ok with an error is a plan line with a missing, empty or
// malformed required field; the plan is then the zero value, never a
// guess. Unknown trailing fields are ignored.
func ParseUpdatePlan(line string) (p UpdatePlan, ok bool, err error) {
	f, ok, err := updateFields(line, "plan")
	if !ok || err != nil {
		return UpdatePlan{}, ok, err
	}
	fail := func(err error) (UpdatePlan, bool, error) {
		return UpdatePlan{}, true, fmt.Errorf("update plan line: %w", err)
	}
	var got UpdatePlan
	for _, t := range []struct {
		key string
		dst *string
	}{
		{"folder", &got.Folder}, {"from", &got.From}, {"from-digest", &got.FromDigest},
		{"to", &got.To}, {"to-digest", &got.ToDigest}, {"backup-dir", &got.BackupDir},
	} {
		if *t.dst, err = decodeComponent(t.key, f[t.key]); err != nil {
			return fail(err)
		}
	}
	got.Forward = f["forward"] == "yes"
	// unmeasured is a figure a forward line leaves empty; only such a line may.
	unmeasured := func(key string) bool {
		v, present := f[key]
		return got.Forward && present && v == ""
	}
	if !unmeasured("needs") {
		if got.Needs, got.NeedsKnown, err = knownBytes("needs", f["needs"]); err != nil {
			return fail(err)
		}
	}
	if !unmeasured("free") {
		if got.Free, got.FreeKnown, err = knownBytes("free", f["free"]); err != nil {
			return fail(err)
		}
	}
	switch f["rollback-room"] {
	case "yes":
		got.RollbackRoom = RollbackRoomYes
	case "no":
		got.RollbackRoom = RollbackRoomNo
	case "unknown":
		got.RollbackRoom = RollbackRoomUnknown
	default:
		return fail(errors.New("rollback-room must be yes, no or unknown"))
	}
	if got.Resume, err = yesNo("resume", f["resume"]); err != nil {
		return fail(err)
	}
	if v, present := f["rollback-needs"]; present && !unmeasured("rollback-needs") {
		if got.RollbackNeeds, err = byteCount("rollback-needs", v); err != nil {
			return fail(err)
		}
		got.RollbackNeedsKnown = true
	}
	if v, present := f["missing-config"]; present {
		names, err := pathUnescapeUTF8("missing-config", v)
		if err != nil {
			return fail(err)
		}
		got.MissingConfig = strings.Fields(names)
		got.MissingConfigKnown = true
	}
	if v, present := f["backup"]; present {
		if got.Backup, err = decodeComponent("backup", v); err != nil {
			return fail(err)
		}
	}
	return got, true, nil
}

// ParseUpdateBackup parses `update backup path=…`; path is required and
// decoded. Same ok/err contract as ParseUpdatePlan.
func ParseUpdateBackup(line string) (b UpdateBackup, ok bool, err error) {
	f, ok, err := updateFields(line, "backup")
	if !ok || err != nil {
		return UpdateBackup{}, ok, err
	}
	path, err := decodeComponent("path", f["path"])
	if err != nil {
		return UpdateBackup{}, true, fmt.Errorf("update backup line: %w", err)
	}
	return UpdateBackup{Path: path}, true, nil
}

// ParseUpdateRollback parses `update rollback …`: all five fields are
// required; result complete|incomplete, files restored|kept, containers
// previous|stopped|unknown, data restored|unchanged|interrupted, backup a
// decoded path. Same ok/err contract as ParseUpdatePlan.
func ParseUpdateRollback(line string) (r UpdateRollback, ok bool, err error) {
	f, ok, err := updateFields(line, "rollback")
	if !ok || err != nil {
		return UpdateRollback{}, ok, err
	}
	fail := func(err error) (UpdateRollback, bool, error) {
		return UpdateRollback{}, true, fmt.Errorf("update rollback line: %w", err)
	}
	var got UpdateRollback
	for _, t := range []struct {
		key     string
		dst     *string
		allowed []string
	}{
		{"result", &got.Result, []string{"complete", "incomplete"}},
		{"files", &got.Files, []string{"restored", "kept"}},
		{"containers", &got.Containers, []string{"previous", "stopped", "unknown"}},
		{"data", &got.Data, []string{"restored", "unchanged", "interrupted"}},
	} {
		if *t.dst, err = oneOf(t.key, f[t.key], t.allowed...); err != nil {
			return fail(err)
		}
	}
	if got.Backup, err = decodeComponent("backup", f["backup"]); err != nil {
		return fail(err)
	}
	return got, true, nil
}

// UpdateFailure is a `--update --plan` run that failed or was refused:
// the last terminal failed/blocked event on stdout, the command from a
// recovery-command line just before it ("" if none), and the exit code.
type UpdateFailure struct {
	Event           Event
	RecoveryCommand string
	ExitCode        int
}

func (f *UpdateFailure) Error() string {
	return fmt.Sprintf("update %s at %s (%s), exit %d", f.Event.State, f.Event.Phase, f.Event.Reason, f.ExitCode)
}

// ResolveUpdatePlan turns the stdout lines and exit code of
// `install.sh --plain --update --plan` into a plan or an error. Exit 0
// with a good plan line (the first wins) is the plan; exit 0 without
// one is ErrNoUpdatePlan, and with a malformed one that line's own
// error. Exit 2 is ErrUpdateUsage. Any other non-zero exit is an
// *UpdateFailure built from the last terminal event, whatever else was
// printed, or ErrNoTerminalEvent when there is none. Callers pass whole
// lines only: a line the reader truncated must not be passed, so a cut
// recovery-command: line is never read as a command.
func ResolveUpdatePlan(stdoutLines []string, exitCode int) (UpdatePlan, error) {
	switch exitCode {
	case 0:
		for _, line := range stdoutLines {
			if p, ok, err := ParseUpdatePlan(line); ok {
				return p, err
			}
		}
		return UpdatePlan{}, ErrNoUpdatePlan
	case 2:
		return UpdatePlan{}, ErrUpdateUsage
	}
	for i := len(stdoutLines) - 1; i >= 0; i-- {
		e, ok := ParseEvent(stdoutLines[i])
		if !ok || !e.IsTerminalFailure() {
			continue
		}
		fail := &UpdateFailure{Event: e, ExitCode: exitCode}
		if i > 0 {
			if cmd, ok := RecoveryCommand(stdoutLines[i-1]); ok {
				fail.RecoveryCommand = cmd
			}
		}
		return UpdatePlan{}, fail
	}
	return UpdatePlan{}, ErrNoTerminalEvent
}

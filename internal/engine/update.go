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
	Needs, Free                                       int64 // bytes
	RollbackRoom                                      bool  // rollback-room=yes|no
	Resume                                            bool  // resume=yes|no
}

// UpdateBackup is the `update backup path=…` line.
type UpdateBackup struct{ Path string }

// UpdateRollback is the `update rollback …` line: how far a rollback
// got. Each field is one of its closed set (see ParseUpdateRollback).
type UpdateRollback struct{ Result, Files, Containers, Data, Backup string }

// updateFields reads an "update <kind> key=value ..." line. isLine is
// false for anything that is not that line, prose included (a bare
// word after the lead); a line with the lead and no fields is a line
// with empty fields, so its required keys are reported missing.
func updateFields(line, kind string) (fields map[string]string, isLine bool) {
	tokens := strings.Fields(line)
	if len(tokens) < 2 || tokens[0] != "update" || tokens[1] != kind {
		return nil, false
	}
	fields, ok := keyValueFields(tokens[2:])
	return fields, ok
}

// decodeComponent decodes a percent-encoded value as JavaScript's
// decodeURIComponent does: '+' stays '+', a bad escape is an error, and
// so is a result that is not valid UTF-8.
func decodeComponent(key, value string) (string, error) {
	if value == "" {
		return "", fmt.Errorf("%s is missing or empty", key)
	}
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
	f, ok := updateFields(line, "plan")
	if !ok {
		return UpdatePlan{}, false, nil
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
	if got.Needs, err = byteCount("needs", f["needs"]); err != nil {
		return fail(err)
	}
	if got.Free, err = byteCount("free", f["free"]); err != nil {
		return fail(err)
	}
	if got.RollbackRoom, err = yesNo("rollback-room", f["rollback-room"]); err != nil {
		return fail(err)
	}
	if got.Resume, err = yesNo("resume", f["resume"]); err != nil {
		return fail(err)
	}
	return got, true, nil
}

// ParseUpdateBackup parses `update backup path=…`; path is required and
// decoded. Same ok/err contract as ParseUpdatePlan.
func ParseUpdateBackup(line string) (b UpdateBackup, ok bool, err error) {
	f, ok := updateFields(line, "backup")
	if !ok {
		return UpdateBackup{}, false, nil
	}
	path, err := decodeComponent("path", f["path"])
	if err != nil {
		return UpdateBackup{}, true, fmt.Errorf("update backup line: %w", err)
	}
	return UpdateBackup{Path: path}, true, nil
}

// ParseUpdateRollback parses `update rollback …`: all five fields are
// required; result complete|incomplete, files restored|kept, containers
// previous|stopped, data restored|unchanged|interrupted, backup a
// decoded path. Same ok/err contract as ParseUpdatePlan.
func ParseUpdateRollback(line string) (r UpdateRollback, ok bool, err error) {
	f, ok := updateFields(line, "rollback")
	if !ok {
		return UpdateRollback{}, false, nil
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
		{"containers", &got.Containers, []string{"previous", "stopped"}},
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
// printed, or ErrNoTerminalEvent when there is none.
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

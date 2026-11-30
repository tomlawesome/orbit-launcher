package main

// #381: runError turns Program.Run's error into the one the launcher exits on.
// A failed write to a terminal that has gone away is not an error; a nil
// result with interrupted set becomes tea.ErrInterrupted; everything else
// comes back unchanged. Assumed:
//   func runError(err error, interrupted bool) error

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestRunError(t *testing.T) {
	pe := func(op string, cause error) *fs.PathError {
		return &fs.PathError{Op: op, Path: "/dev/stdout", Err: cause}
	}
	flush := func(cause error) error {
		return fmt.Errorf("bubbletea: error flushing update to the writer: %w", pe("write", cause))
	}
	killed := func(cause error) error { return fmt.Errorf("%w: %w", tea.ErrProgramKilled, cause) }
	panicked := func(cause error) error { return fmt.Errorf("%w: %w", tea.ErrProgramPanic, cause) }
	unrelated := errors.New("something else broke")

	for _, c := range []struct {
		name        string
		err         error
		interrupted bool
		want        error // nil means nil; otherwise the very same value, or the sentinel
	}{
		{"nil, not interrupted", nil, false, nil},
		{"nil, interrupted", nil, true, tea.ErrInterrupted},

		{"wrapped write EIO, not interrupted", flush(syscall.EIO), false, nil},
		{"wrapped write EIO, interrupted", flush(syscall.EIO), true, tea.ErrInterrupted},
		{"wrapped write EPIPE, not interrupted", flush(syscall.EPIPE), false, nil},
		{"wrapped write EPIPE, interrupted", flush(syscall.EPIPE), true, tea.ErrInterrupted},
		{"wrapped write ErrClosed, not interrupted", flush(os.ErrClosed), false, nil},
		{"wrapped write ErrClosed, interrupted", flush(os.ErrClosed), true, tea.ErrInterrupted},

		{"bare PathError write EIO, not interrupted", pe("write", syscall.EIO), false, nil},
		{"bare PathError write EIO, interrupted", pe("write", syscall.EIO), true, tea.ErrInterrupted},
		{"bare PathError write EPIPE", pe("write", syscall.EPIPE), false, nil},
		{"bare PathError write ErrClosed", pe("write", os.ErrClosed), false, nil},

		{"killed wrapping write EIO", killed(pe("write", syscall.EIO)), false, nil},
		{"killed wrapping flush EIO, interrupted", killed(flush(syscall.EIO)), true, nil},
		{"panicked wrapping write EIO", panicked(pe("write", syscall.EIO)), false, nil},
		{"panicked wrapping flush EPIPE, interrupted", panicked(flush(syscall.EPIPE)), true, nil},
		{"interrupted sentinel wrapping write EIO", fmt.Errorf("%w: %w", tea.ErrInterrupted, pe("write", syscall.EIO)), false, nil},

		{"killed alone", tea.ErrProgramKilled, false, nil},
		{"panicked alone, interrupted", tea.ErrProgramPanic, true, nil},
		{"interrupted sentinel alone", tea.ErrInterrupted, false, nil},

		{"write ENOSPC, not interrupted", flush(syscall.ENOSPC), false, nil},
		{"write ENOSPC, interrupted", flush(syscall.ENOSPC), true, nil},
		{"bare write ENOSPC", pe("write", syscall.ENOSPC), false, nil},
		{"read EIO, not interrupted", pe("read", syscall.EIO), false, nil},
		{"read EIO, interrupted", pe("read", syscall.EIO), true, nil},
		{"wrapped read EIO", fmt.Errorf("bubbletea: reading input: %w", pe("read", syscall.EIO)), false, nil},
		{"unrelated error, not interrupted", unrelated, false, nil},
		{"unrelated error, interrupted", unrelated, true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := runError(c.err, c.interrupted)
			switch {
			case c.want != nil:
				if !errors.Is(got, c.want) {
					t.Errorf("returned %v, want %v", got, c.want)
				}
			case c.err == nil || isGone(c.err):
				if got != nil {
					t.Errorf("returned %v, want nil", got)
				}
			default:
				if got != c.err {
					t.Errorf("returned %v, want the same error %v", got, c.err)
				}
			}
		})
	}
}

// isGone mirrors the specification's gone-terminal rule so the table can say
// "nil expected" without a column for it: a write PathError with EIO, EPIPE
// or ErrClosed, and none of the three program sentinels.
func isGone(err error) bool {
	if errors.Is(err, tea.ErrProgramKilled) || errors.Is(err, tea.ErrProgramPanic) || errors.Is(err, tea.ErrInterrupted) {
		return false
	}
	var p *fs.PathError
	if !errors.As(err, &p) || p.Op != "write" {
		return false
	}
	return errors.Is(p.Err, syscall.EIO) || errors.Is(p.Err, syscall.EPIPE) || errors.Is(p.Err, os.ErrClosed)
}

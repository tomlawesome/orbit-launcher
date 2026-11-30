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

// What each case expects, spelled out per row: the table is the
// specification, so nothing here computes an expectation from the rule.
const (
	wantNil         = iota // no error
	wantInterrupted        // exactly tea.ErrInterrupted
	wantSame               // the very error passed in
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
		want        int
	}{
		{"nil, not interrupted", nil, false, wantNil},
		{"nil, interrupted", nil, true, wantInterrupted},

		{"wrapped write EIO, not interrupted", flush(syscall.EIO), false, wantNil},
		{"wrapped write EIO, interrupted", flush(syscall.EIO), true, wantInterrupted},
		{"wrapped write EPIPE, not interrupted", flush(syscall.EPIPE), false, wantNil},
		{"wrapped write EPIPE, interrupted", flush(syscall.EPIPE), true, wantInterrupted},
		{"wrapped write ErrClosed, not interrupted", flush(os.ErrClosed), false, wantNil},
		{"wrapped write ErrClosed, interrupted", flush(os.ErrClosed), true, wantInterrupted},

		{"bare PathError write EIO, not interrupted", pe("write", syscall.EIO), false, wantNil},
		{"bare PathError write EIO, interrupted", pe("write", syscall.EIO), true, wantInterrupted},
		{"bare PathError write EPIPE", pe("write", syscall.EPIPE), false, wantNil},
		{"bare PathError write ErrClosed", pe("write", os.ErrClosed), false, wantNil},

		{"killed wrapping write EIO", killed(pe("write", syscall.EIO)), false, wantSame},
		{"killed wrapping flush EIO, interrupted", killed(flush(syscall.EIO)), true, wantSame},
		{"panicked wrapping write EIO", panicked(pe("write", syscall.EIO)), false, wantSame},
		{"panicked wrapping flush EPIPE, interrupted", panicked(flush(syscall.EPIPE)), true, wantSame},
		{"interrupted sentinel wrapping write EIO", fmt.Errorf("%w: %w", tea.ErrInterrupted, pe("write", syscall.EIO)), false, wantSame},

		{"killed alone", tea.ErrProgramKilled, false, wantSame},
		{"panicked alone, interrupted", tea.ErrProgramPanic, true, wantSame},
		{"interrupted sentinel alone", tea.ErrInterrupted, false, wantSame},

		{"write ENOSPC, not interrupted", flush(syscall.ENOSPC), false, wantSame},
		{"write ENOSPC, interrupted", flush(syscall.ENOSPC), true, wantSame},
		{"bare write ENOSPC", pe("write", syscall.ENOSPC), false, wantSame},
		{"read EIO, not interrupted", pe("read", syscall.EIO), false, wantSame},
		{"read EIO, interrupted", pe("read", syscall.EIO), true, wantSame},
		{"wrapped read EIO", fmt.Errorf("bubbletea: reading input: %w", pe("read", syscall.EIO)), false, wantSame},
		{"unrelated error, not interrupted", unrelated, false, wantSame},
		{"unrelated error, interrupted", unrelated, true, wantSame},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := runError(c.err, c.interrupted)
			switch c.want {
			case wantNil:
				if got != nil {
					t.Errorf("returned %v, want nil", got)
				}
			case wantInterrupted:
				if got != tea.ErrInterrupted {
					t.Errorf("returned %v, want tea.ErrInterrupted", got)
				}
			case wantSame:
				if got != c.err {
					t.Errorf("returned %v, want the same error %v", got, c.err)
				}
			}
		})
	}
}

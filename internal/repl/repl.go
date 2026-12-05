// Package repl interprets local commands using a transport-independent executor.
package repl

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"svm/pkg/execution"
)

// CommandError marks a recoverable executor operation failure. Other executor
// errors terminate Run. Both CommandError values and pointers are supported.
type CommandError struct {
	Err error
}

func (e CommandError) Error() string { return e.Err.Error() }
func (e CommandError) Unwrap() error { return e.Err }

// BufferedInput hands off a buffered file reader to Run. Reader must wrap File;
// neither may be read concurrently or reused for input after the handoff.
// Run preserves Reader's prefetched bytes and never closes File.
type BufferedInput struct {
	Reader *bufio.Reader
	File   *os.File
}

func (input *BufferedInput) Read(p []byte) (int, error) {
	return input.Reader.Read(p)
}

const maxLine = 1 << 20

const help = "Commands:\n  help          Show this help\n  exit          Leave the REPL\n  exec <argv>   Execute a program directly (no shell expansion)\n"

// Run processes commands until exit, EOF, cancellation, or a fatal error.
// Direct *os.File and *BufferedInput input use a duplicated file so cancellation
// can interrupt pending reads without closing the caller's file. Other readers
// are used unchanged and must cooperate to interrupt a pending read.
func Run(ctx context.Context, executor execution.Executor, input io.Reader, stdout, stderr io.Writer, interactive bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var file *os.File
	var prefix []byte
	switch source := input.(type) {
	case *os.File:
		file = source
	case *BufferedInput:
		if source == nil || source.Reader == nil || source.File == nil {
			return fmt.Errorf("buffered REPL input requires a reader and file")
		}
		buffered, err := source.Reader.Peek(source.Reader.Buffered())
		if err != nil {
			return fmt.Errorf("read buffered REPL input: %w", err)
		}
		prefix = bytes.Clone(buffered)
		file = source.File
	}
	if file != nil {
		duplicate, cleanup, err := duplicateInput(file)
		if err != nil {
			return err
		}
		defer cleanup()
		stop := context.AfterFunc(ctx, func() { _ = duplicate.Close() })
		defer stop()
		input = io.MultiReader(bytes.NewReader(prefix), duplicate)
	}

	scanner := bufio.NewScanner(input)
	// Allow the delimiter (including CRLF) in addition to the line itself.
	scanner.Buffer(make([]byte, 4096), maxLine+2)
	if interactive {
		if _, err := io.WriteString(stderr, "svm REPL. Type help for commands.\n"); err != nil {
			return err
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if interactive {
			if _, err := io.WriteString(stderr, "svm> "); err != nil {
				return err
			}
		}
		ok := scanner.Scan()
		if err := ctx.Err(); err != nil {
			return err
		}
		if !ok {
			return scanner.Err()
		}
		line := scanner.Text()
		if len(line) > maxLine {
			return fmt.Errorf("REPL input exceeds the 1 MiB line limit")
		}
		args, err := parse(line)
		if err != nil {
			if _, err := fmt.Fprintln(stderr, err); err != nil {
				return err
			}
			continue
		}
		if len(args) == 0 {
			continue
		}
		var diagnostic string
		switch args[0] {
		case "help":
			if len(args) != 1 {
				diagnostic = "Usage: help\n"
			} else {
				diagnostic = help
			}
		case "exit":
			if len(args) == 1 {
				return nil
			}
			diagnostic = "Usage: exit\n"
		case "exec":
			if len(args) < 2 || args[1] == "" {
				diagnostic = "Usage: exec <executable> [args...]\n"
				break
			}
			result, err := executor.Execute(ctx, execution.Request{Argv: args[1:]})
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				var value CommandError
				var pointer *CommandError
				if !errors.As(err, &value) && !errors.As(err, &pointer) {
					return err
				}
				diagnostic = err.Error() + "\n"
				break
			}
			if _, err := io.WriteString(stdout, result.Stdout); err != nil {
				return err
			}
			if _, err := io.WriteString(stderr, result.Stderr); err != nil {
				return err
			}
			diagnostic = fmt.Sprintf("Exit status: %d\n", result.ExitCode)
		default:
			diagnostic = fmt.Sprintf("Unknown command %q. Type help for commands.\n", args[0])
		}
		if _, err := io.WriteString(stderr, diagnostic); err != nil {
			return err
		}
	}
}

func duplicateInput(file *os.File) (*os.File, func(), error) {
	connection, err := file.SyscallConn()
	if err != nil {
		return nil, nil, err
	}
	var flags, fd int
	var setupErr error
	err = connection.Control(func(original uintptr) {
		flags, setupErr = unix.FcntlInt(original, unix.F_GETFL, 0)
		if setupErr == nil {
			fd, setupErr = unix.FcntlInt(original, unix.F_DUPFD_CLOEXEC, 0)
		}
	})
	if err != nil || setupErr != nil {
		return nil, nil, fmt.Errorf("duplicate REPL input: %w", errors.Join(err, setupErr))
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, nil, fmt.Errorf("make REPL input nonblocking: %w", err)
	}
	duplicate := os.NewFile(uintptr(fd), file.Name())
	cleanup := func() {
		_ = duplicate.Close()
		// dup shares status flags with the original (and possibly the parent
		// shell's terminal). Restore them after closing our pollable copy.
		_ = connection.Control(func(original uintptr) {
			_, _ = unix.FcntlInt(original, unix.F_SETFL, flags)
		})
	}
	return duplicate, cleanup, nil
}

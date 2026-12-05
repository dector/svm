package smolvm

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"svm/internal/backend"
)

const (
	guestDiagnosticLimit = 16 * 1024
	guestExitGrace       = time.Second
)

var _ backend.Guest = Backend{}

// diagnosticTail retains only the last bytes and permits reads during execution.
type diagnosticTail struct {
	mu   sync.Mutex
	data []byte
}

func (t *diagnosticTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	if n >= guestDiagnosticLimit {
		t.data = append(t.data[:0], p[n-guestDiagnosticLimit:]...)
	} else {
		if excess := len(t.data) + n - guestDiagnosticLimit; excess > 0 {
			copy(t.data, t.data[excess:])
			t.data = t.data[:len(t.data)-excess]
		}
		t.data = append(t.data, p...)
	}
	return n, nil
}

func (t *diagnosticTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.data)
}

func guestCommand(ctx context.Context, name string, argv []string, stderr io.Writer) (*exec.Cmd, *diagnosticTail, error) {
	if len(argv) == 0 || argv[0] == "" {
		return nil, nil, operationError(ctx, errors.New("guest command requires a non-empty argv"), "")
	}
	args := append([]string{"machine", "exec", "--name", name, "-i", "--stream", "--"}, argv...)
	cmd := exec.CommandContext(ctx, "smolvm", args...)
	cmd.WaitDelay = guestExitGrace
	tail := &diagnosticTail{}
	cmd.Stderr = tail
	if stderr != nil {
		// Capture first so even a failed destination leaves diagnostics available.
		cmd.Stderr = io.MultiWriter(tail, stderr)
	}
	return cmd, tail, nil
}

func (Backend) Exec(ctx context.Context, name string, argv []string, streams backend.Streams) error {
	cmd, tail, err := guestCommand(ctx, name, argv, streams.Stderr)
	if err != nil {
		return err
	}
	cmd.Stdin = streams.Stdin
	cmd.Stdout = streams.Stdout
	if err := cmd.Run(); err != nil {
		return operationError(ctx, err, tail.String())
	}
	return nil
}

// Open starts a local smolvm client. Successful startup is not an acknowledgement
// that the guest command started; subsequent failures are reported by Read.
func (Backend) Open(ctx context.Context, name string, argv []string, stderr io.Writer) (io.ReadWriteCloser, error) {
	cmd, tail, err := guestCommand(ctx, name, argv, stderr)
	if err != nil {
		return nil, err
	}
	input, stdin, err := os.Pipe()
	if err != nil {
		return nil, operationError(ctx, err, "")
	}
	stdout, output, err := os.Pipe()
	if err != nil {
		_ = input.Close()
		_ = stdin.Close()
		return nil, operationError(ctx, err, "")
	}
	// Own the pipes rather than using StdoutPipe: Wait must not close stdout
	// before the caller has drained its buffered output.
	t := &guestTransport{
		ctx: ctx, cmd: cmd, tail: tail, stdin: stdin, stdout: stdout,
		done: make(chan struct{}), closing: make(chan struct{}), closed: make(chan struct{}),
	}
	cmd.Stdin, cmd.Stdout = input, output
	cmd.Cancel = func() error {
		// Also release blocked I/O when descendants retain inherited pipe ends.
		_ = stdin.Close()
		_ = stdout.Close()
		return cmd.Process.Kill()
	}
	err = cmd.Start()
	_ = input.Close()
	_ = output.Close()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, operationError(ctx, err, tail.String())
	}
	go func() {
		// This is the only owner of Wait, including during cancellation/Close.
		t.waitErr = cmd.Wait()
		_ = stdin.Close()
		close(t.done)
	}()
	if ctx.Done() != nil {
		go func() {
			// CommandContext stops watching after Wait. Keep cancellation active
			// for the transport too, even if a descendant still holds stdout.
			select {
			case <-ctx.Done():
				_ = t.Close()
			case <-t.closed:
			}
		}()
	}
	return t, nil
}

type guestTransport struct {
	ctx       context.Context
	cmd       *exec.Cmd
	tail      *diagnosticTail
	stdin     *os.File
	stdout    *os.File
	done      chan struct{}
	closing   chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
	// Published by closing done; read only after receiving from done.
	waitErr error
}

func (t *guestTransport) Read(p []byte) (int, error) {
	n, err := t.stdout.Read(p)
	if err == nil {
		return n, nil
	}
	if t.ctx.Err() != nil {
		return n, operationError(t.ctx, err, t.tail.String())
	}
	select {
	case <-t.closing:
		return n, io.EOF
	default:
	}
	if !errors.Is(err, io.EOF) {
		return n, err
	}
	// EOF can precede Wait finishing (or a process can close stdout and hang).
	// Do not block a reader indefinitely waiting for its exit status.
	timer := time.NewTimer(guestExitGrace)
	defer timer.Stop()
	select {
	case <-t.done:
		select {
		case <-t.closing:
			return n, io.EOF
		default:
		}
		if t.waitErr != nil {
			return n, operationError(t.ctx, t.waitErr, t.tail.String())
		}
		return n, io.EOF
	case <-t.closing:
		return n, io.EOF
	case <-timer.C:
		_ = t.Close()
		return n, operationError(t.ctx, errors.New("guest command closed stdout without exiting promptly"), t.tail.String())
	}
}

func (t *guestTransport) Write(p []byte) (int, error) {
	return t.stdin.Write(p)
}

func (t *guestTransport) Close() error {
	t.closeOnce.Do(func() {
		defer close(t.closed)
		close(t.closing)
		// EOF offers the local client a chance to exit. Closing both ends also
		// unblocks concurrent readers/writers before waiting for that grace.
		_ = t.stdin.Close()
		_ = t.stdout.Close()
		timer := time.NewTimer(guestExitGrace)
		defer timer.Stop()
		select {
		case <-t.done:
			return
		case <-timer.C:
		}
		_ = t.cmd.Process.Kill()
		// WaitDelay bounds inherited stderr pipes. Keep Close bounded as well;
		// a caller-provided writer must not block forever in Write.
		timer.Reset(2 * guestExitGrace)
		select {
		case <-t.done:
		case <-timer.C:
		}
	})
	<-t.closed
	// An intentional Close does not report the expected forced termination.
	return nil
}

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"svm/guest/internal/server"
	"svm/pkg/worker/protocol"
)

// interruptible duplicates the descriptor and enables Go's poller for pipes and
// sockets. Standard os.Stdin/os.Stdout may otherwise perform blocking syscalls
// that Close cannot interrupt when a peer stops reading or writing.
func interruptible(file *os.File) (*os.File, error) {
	fd, err := syscall.Dup(int(file.Fd()))
	if err != nil {
		return nil, err
	}
	syscall.CloseOnExec(fd)
	if err := syscall.SetNonblock(fd, true); err != nil {
		_ = syscall.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), file.Name()), nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "svm-worker:", err)
		os.Exit(1)
	}
}

func run() error {
	input, err := interruptible(os.Stdin)
	if err != nil {
		return fmt.Errorf("prepare stdin: %w", err)
	}
	defer input.Close()
	output, err := interruptible(os.Stdout)
	if err != nil {
		return fmt.Errorf("prepare stdout: %w", err)
	}
	defer output.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	stopClose := context.AfterFunc(ctx, func() {
		_ = output.Close()
		_ = input.Close()
	})
	defer stopClose()

	if err := server.Run(ctx, protocol.NewJSON(input, output)); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

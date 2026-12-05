package backend

import (
	"context"
	"io"
)

// Backend manages VMs independently of the CLI used to control them.
type Backend interface {
	List(context.Context) ([]VM, error)
	Create(ctx context.Context, name, image string, streams Streams) error
	Start(ctx context.Context, name string, streams Streams) error
	Stop(ctx context.Context, name string, streams Streams) error
	Shell(ctx context.Context, name, directory string, streams Streams) error
}

type VM struct {
	Name      string
	State     string
	Image     string
	CPUs      int
	MemoryMiB int
	Ports     int
}

// Streams carries command output and interactive shell input.
// Nil streams are disconnected, as with os/exec.Cmd.
type Streams struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

type ErrorKind int

const (
	OperationFailed ErrorKind = iota
	Unavailable
	InvalidResponse
	Canceled
)

// Error exposes backend failures without coupling callers to subprocess errors.
type Error struct {
	Kind   ErrorKind
	Detail string
	Cause  error
}

func (e *Error) Error() string { return e.Cause.Error() }
func (e *Error) Unwrap() error { return e.Cause }

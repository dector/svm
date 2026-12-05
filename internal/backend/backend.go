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

// VersionChecker optionally verifies the installed backend version and capabilities.
type VersionChecker interface {
	CheckVersion(context.Context) (string, error)
}

// Guest optionally provides non-TTY command execution inside a VM.
// Open keeps ctx active for the whole session; callers must close the transport.
// Closing or canceling stops the local client, not necessarily the guest command.
type Guest interface {
	Exec(ctx context.Context, name string, argv []string, streams Streams) error
	Open(ctx context.Context, name string, argv []string, stderr io.Writer) (io.ReadWriteCloser, error)
}

// Mounter optionally supports temporary and persistent host directory mounts.
type Mounter interface {
	Mount(ctx context.Context, name string, mount MountOptions, streams Streams) error
}

// GPUConfigurer optionally supports GPU configuration.
// CheckGPU checks backend and host support before enabling GPU access.
// SetGPU applies the setting without running host preflight, so disabling
// remains possible when GPU access is unavailable.
type GPUConfigurer interface {
	CheckGPU(ctx context.Context) error
	SetGPU(ctx context.Context, name string, enabled bool, streams Streams) error
}

type MountOptions struct {
	HostPath   string
	GuestPath  string
	ReadOnly   bool
	Persistent bool
}

type VM struct {
	Name      string
	State     string
	Image     string
	CPUs      int
	MemoryMiB int
	Ports     int
	// EnabledFeatures is nil when feature detection is unavailable.
	EnabledFeatures []string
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

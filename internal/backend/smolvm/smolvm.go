package smolvm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"

	"svm/internal/backend"
)

// Backend manages VMs through the smolvm executable on PATH.
type Backend struct{}

var _ backend.Backend = Backend{}
var _ backend.Mounter = Backend{}

func (Backend) List(ctx context.Context) ([]backend.VM, error) {
	cmd := exec.CommandContext(ctx, "smolvm", "machine", "ls", "--json")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, operationError(ctx, err, stderr.String())
	}

	var machines []struct {
		Name      string `json:"name"`
		State     string `json:"state"`
		Image     string `json:"image"`
		CPUs      int    `json:"cpus"`
		MemoryMiB int    `json:"memory_mib"`
		Ports     int    `json:"ports"`
		GPU       *bool  `json:"gpu"`
	}
	if err := json.Unmarshal(data, &machines); err != nil {
		return nil, &backend.Error{Kind: backend.InvalidResponse, Detail: err.Error(), Cause: err}
	}
	vms := make([]backend.VM, len(machines))
	for i, m := range machines {
		vms[i] = backend.VM{
			Name: m.Name, State: m.State, Image: m.Image,
			CPUs: m.CPUs, MemoryMiB: m.MemoryMiB, Ports: m.Ports,
		}
		if m.GPU != nil {
			vms[i].EnabledFeatures = []string{}
			if *m.GPU {
				vms[i].EnabledFeatures = append(vms[i].EnabledFeatures, "gpu")
			}
		}
	}
	return vms, nil
}

func (Backend) Create(ctx context.Context, name, image string, streams backend.Streams) error {
	return run(ctx, streams, "machine", "create", "--name", name, "--image", image)
}

func (Backend) Start(ctx context.Context, name string, streams backend.Streams) error {
	return run(ctx, streams, "machine", "start", "--name", name)
}

func (Backend) Stop(ctx context.Context, name string, streams backend.Streams) error {
	return run(ctx, streams, "machine", "stop", "--name", name)
}

func (Backend) Shell(ctx context.Context, name, directory string, streams backend.Streams) error {
	// Pass the directory as an argument, never as shell source. Resolve HOME
	// inside the VM, and only open a shell if changing directory succeeds.
	cmd := exec.CommandContext(ctx, "smolvm", "machine", "exec", "--name", name,
		"-i", "-t", "--", "/bin/sh", "-c", `cd -- "${1:-"$HOME"}" || exit
if command -v bash >/dev/null 2>&1; then
	exec bash -i
fi
exec /bin/sh -i`,
		"svm-shell", directory)
	cmd.Stdin = streams.Stdin
	cmd.Stdout = streams.Stdout
	cmd.Stderr = streams.Stderr
	if err := cmd.Run(); err != nil {
		return operationError(ctx, err, "")
	}
	return nil
}

func (Backend) Mount(ctx context.Context, name string, mount backend.MountOptions, streams backend.Streams) error {
	volume := mount.HostPath + ":" + mount.GuestPath
	if mount.ReadOnly {
		volume += ":ro"
	} else if mount.Persistent {
		volume += ":rw"
	}
	if mount.Persistent {
		return run(ctx, streams, "machine", "update", "--name", name, "-v", volume)
	}
	return run(ctx, streams, "machine", "mount", "add", "--name", name, "-v", volume)
}

func run(ctx context.Context, streams backend.Streams, args ...string) error {
	cmd := exec.CommandContext(ctx, "smolvm", args...)
	cmd.Stdout = streams.Stdout
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return operationError(ctx, err, stderr.String())
	}
	if streams.Stderr != nil {
		_, err := io.WriteString(streams.Stderr, stderr.String())
		return err
	}
	return nil
}

func operationError(ctx context.Context, cause error, stderr string) error {
	if ctx.Err() != nil {
		return &backend.Error{Kind: backend.Canceled, Cause: ctx.Err()}
	}
	if errors.Is(cause, exec.ErrNotFound) {
		return &backend.Error{Kind: backend.Unavailable, Cause: cause}
	}
	detail := strings.TrimSpace(stderr)
	var exitError *exec.ExitError
	if detail == "" && !errors.As(cause, &exitError) {
		detail = cause.Error()
	}
	return &backend.Error{Kind: backend.OperationFailed, Detail: detail, Cause: cause}
}

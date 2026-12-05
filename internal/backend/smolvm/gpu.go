package smolvm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"svm/internal/backend"
)

var _ backend.GPUConfigurer = Backend{}

func (Backend) CheckGPU(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "smolvm", "machine", "update", "--help")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("check smolvm GPU support: %w", operationError(ctx, err, stderr.String()))
	}

	var gpu, noGPU bool
	for _, token := range strings.Fields(stdout.String()) {
		switch token {
		case "--gpu":
			gpu = true
		case "--no-gpu":
			noGPU = true
		}
	}
	if !gpu || !noGPU {
		return fmt.Errorf("smolvm machine update does not advertise both --gpu and --no-gpu; GPU configuration requires a compatible smolvm version")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	switch runtime.GOOS {
	case "darwin":
		// The backend runtime determines GPU availability on macOS.
		return nil
	case "linux":
		return checkLinuxGPU()
	default:
		return fmt.Errorf("GPU access is not supported on host OS %s", runtime.GOOS)
	}
}

func checkLinuxGPU() error {
	paths, err := filepath.Glob("/dev/dri/renderD*")
	if err != nil {
		return fmt.Errorf("find GPU render devices: %w", err)
	}
	var failures []error
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			failures = append(failures, fmt.Errorf("inspect %s: %w", path, err))
			continue
		}
		if info.Mode()&os.ModeCharDevice == 0 {
			failures = append(failures, fmt.Errorf("%s is not a character device", path))
			continue
		}
		device, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			failures = append(failures, fmt.Errorf("open %s read/write: %w", path, err))
			continue
		}
		info, statErr := device.Stat()
		closeErr := device.Close()
		if statErr != nil {
			failures = append(failures, fmt.Errorf("inspect opened %s: %w", path, statErr))
			continue
		}
		if info.Mode()&os.ModeCharDevice == 0 {
			failures = append(failures, fmt.Errorf("opened %s is not a character device", path))
			continue
		}
		if closeErr != nil {
			failures = append(failures, fmt.Errorf("close %s: %w", path, closeErr))
			continue
		}
		return nil
	}
	if len(failures) == 0 {
		return fmt.Errorf("GPU access requires a read/write accessible character device at /dev/dri/renderD*; no render devices found")
	}
	return fmt.Errorf("GPU access requires a read/write accessible character device at /dev/dri/renderD*: %w", errors.Join(failures...))
}

func (Backend) SetGPU(ctx context.Context, name string, enabled bool, streams backend.Streams) error {
	flag := "--no-gpu"
	if enabled {
		flag = "--gpu"
	}
	return run(ctx, streams, "machine", "update", "--name", name, flag)
}

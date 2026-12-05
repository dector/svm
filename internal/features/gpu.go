// Package features coordinates backend configuration and guest provisioning.
package features

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"svm/internal/backend"
	"svm/internal/workerdeploy"
	"svm/pkg/execution"
)

// ApplyGPU applies an approved change. expected is the configuration the user
// reviewed; changes made outside SVM in the meantime require another review.
// Configuration and installed packages are not rolled back after failures.
func ApplyGPU(ctx context.Context, vmBackend backend.Backend, expected backend.VM, enable bool, streams backend.Streams) (err error) {
	gpu, ok := vmBackend.(backend.GPUConfigurer)
	if !ok {
		return fmt.Errorf("this VM backend cannot configure GPU acceleration")
	}
	if expected.State != "running" && expected.State != "stopped" && expected.State != "created" {
		return fmt.Errorf("VM %q is %s; GPU changes require a running or stopped VM", expected.Name, expected.State)
	}
	var guest backend.Guest
	if enable {
		guest, ok = vmBackend.(backend.Guest)
		if !ok {
			return fmt.Errorf("this VM backend cannot provision guest GPU drivers")
		}
		if err := gpu.CheckGPU(ctx); err != nil {
			return fmt.Errorf("GPU preflight: %w", backendDetail(err))
		}
	}
	current, err := findVM(ctx, vmBackend, expected.Name)
	if err != nil {
		return err
	}
	if current.State != expected.State || current.EnabledFeatures == nil || gpuEnabled(current) != gpuEnabled(expected) {
		return fmt.Errorf("VM %q changed since review; reopen the feature picker before applying changes", expected.Name)
	}
	if gpuEnabled(current) == enable {
		return nil
	}
	// Lifecycle calls can fail after taking effect. Reinspect during cleanup,
	// even after cancellation, instead of assuming their returned status.
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
		defer cancel()
		restoreErr := restoreState(cleanupCtx, vmBackend, expected, streams)
		err = errors.Join(err, restoreErr)
	}()
	if current.State == "running" {
		if err := status(streams, "Stopping VM..."); err != nil {
			return err
		}
		if err := vmBackend.Stop(ctx, current.Name, streams); err != nil {
			return fmt.Errorf("stop VM: %w", backendDetail(err))
		}
	}
	if err := gpu.SetGPU(ctx, current.Name, enable, streams); err != nil {
		return fmt.Errorf("update GPU configuration: %w", backendDetail(err))
	}
	configured, err := findVM(ctx, vmBackend, current.Name)
	if err != nil {
		return fmt.Errorf("confirm GPU configuration: %w", err)
	}
	if configured.EnabledFeatures == nil || gpuEnabled(configured) != enable {
		return fmt.Errorf("backend did not confirm the requested GPU configuration")
	}
	if !enable {
		return status(streams, "GPU disabled. Guest packages were kept.")
	}
	if err := status(streams, "Starting VM for GPU setup..."); err != nil {
		return err
	}
	if err := vmBackend.Start(ctx, current.Name, streams); err != nil {
		return fmt.Errorf("GPU configured, but VM startup failed: %w", backendDetail(err))
	}
	if err := provisionGPU(ctx, guest, current.Name, streams); err != nil {
		return fmt.Errorf("GPU is configured, but setup or verification failed (packages were not rolled back): %w", err)
	}
	return nil
}

func provisionGPU(ctx context.Context, guest backend.Guest, name string, streams backend.Streams) (err error) {
	client, err := workerdeploy.Connect(ctx, guest, name, streams.Stderr)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, client.Close()) }()
	packages := []execution.Package{{Name: "vulkan-virtio"}, {Name: "vulkan-tools"}}
	// Resolve all mappings before refreshing indexes or installing anything.
	if _, err := runGuest(ctx, client, execution.Request{Info: &execution.InfoRequest{Packages: packages}}, streams); err != nil {
		return fmt.Errorf("resolve Vulkan packages: %w", err)
	}
	if err := status(streams, "Refreshing guest package indexes..."); err != nil {
		return err
	}
	if _, err := runGuest(ctx, client, execution.Request{Update: &execution.UpdateRequest{}}, streams); err != nil {
		return fmt.Errorf("refresh package indexes (root and guest network access required): %w", err)
	}
	if err := status(streams, "Installing Vulkan drivers and diagnostics..."); err != nil {
		return err
	}
	if _, err := runGuest(ctx, client, execution.Request{Install: &execution.InstallRequest{Packages: packages}}, streams); err != nil {
		return fmt.Errorf("install Vulkan packages: %w", err)
	}
	if err := status(streams, "Verifying accelerated Vulkan device..."); err != nil {
		return err
	}
	result, err := runGuest(ctx, client, execution.Request{Argv: []string{"vulkaninfo", "--summary"}}, streams)
	if err != nil {
		return fmt.Errorf("vulkaninfo: %w; the guest Mesa build must include Venus/virtio Vulkan support (older distro releases may lack it)", err)
	}
	device, err := acceleratedDevice(result.Stdout)
	if err != nil {
		return err
	}
	return status(streams, "GPU verified: "+device)
}

func runGuest(ctx context.Context, executor execution.Executor, request execution.Request, streams backend.Streams) (execution.Result, error) {
	result, err := executor.Execute(ctx, request)
	if err != nil {
		return result, err
	}
	if streams.Stdout != nil {
		if _, err := io.WriteString(streams.Stdout, result.Stdout); err != nil {
			return result, err
		}
	}
	if streams.Stderr != nil {
		if _, err := io.WriteString(streams.Stderr, result.Stderr); err != nil {
			return result, err
		}
	}
	if result.ExitCode != 0 {
		return result, fmt.Errorf("guest operation exited with code %d: %s", result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	return result, nil
}

// Examine each device independently: a software device alongside Venus must not
// cause a false failure, nor may fields from different devices be combined.
func acceleratedDevice(summary string) (string, error) {
	device := make(map[string]string)
	check := func() string {
		name := device["deviceName"]
		driver := strings.ToLower(device["driverName"] + " " + device["driverID"])
		identity := strings.ToLower(name + " " + driver + " " + device["driverInfo"])
		if device["deviceType"] == "" || strings.Contains(strings.ToUpper(device["deviceType"]), "CPU") || strings.Contains(identity, "llvmpipe") || strings.Contains(identity, "lavapipe") {
			return ""
		}
		if strings.Contains(driver, "venus") || strings.Contains(strings.ToLower(name), "virtio-gpu") {
			return name
		}
		return ""
	}
	for _, line := range strings.Split(summary, "\n") {
		text := strings.TrimSpace(line)
		if strings.HasPrefix(text, "GPU") && strings.HasSuffix(text, ":") {
			if name := check(); name != "" {
				return name, nil
			}
			device = make(map[string]string)
		}
		if key, value, ok := strings.Cut(text, "="); ok {
			device[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	if name := check(); name != "" {
		return name, nil
	}
	return "", fmt.Errorf("no accelerated virtio/Venus Vulkan device detected; software rendering does not count (the guest Mesa build must include the virtio Vulkan driver)")
}

func gpuEnabled(machine backend.VM) bool {
	for _, feature := range machine.EnabledFeatures {
		if feature == "gpu" {
			return true
		}
	}
	return false
}

func findVM(ctx context.Context, vmBackend backend.Backend, name string) (backend.VM, error) {
	machines, err := vmBackend.List(ctx)
	if err != nil {
		return backend.VM{}, fmt.Errorf("inspect VM: %w", backendDetail(err))
	}
	for _, machine := range machines {
		if machine.Name == name {
			return machine, nil
		}
	}
	return backend.VM{}, fmt.Errorf("VM %q no longer exists", name)
}

func restoreState(ctx context.Context, vmBackend backend.Backend, original backend.VM, streams backend.Streams) error {
	current, err := findVM(ctx, vmBackend, original.Name)
	if err != nil {
		return fmt.Errorf("could not restore original VM state: %w", err)
	}
	if original.State == "running" && (current.State == "stopped" || current.State == "created") {
		if err := vmBackend.Start(ctx, original.Name, streams); err != nil {
			return fmt.Errorf("could not restore running state; start VM %q manually: %w", original.Name, backendDetail(err))
		}
	} else if original.State != "running" && current.State == "running" {
		if err := vmBackend.Stop(ctx, original.Name, streams); err != nil {
			return fmt.Errorf("could not restore stopped state; stop VM %q manually: %w", original.Name, backendDetail(err))
		}
	} else if current.State != original.State && !(original.State == "created" && current.State == "stopped") {
		return fmt.Errorf("VM %q is %s; could not restore its original %s state", original.Name, current.State, original.State)
	}
	return nil
}

func backendDetail(err error) error {
	var failure *backend.Error
	if errors.As(err, &failure) && failure.Detail != "" {
		return fmt.Errorf("%w: %s", err, failure.Detail)
	}
	return err
}

func status(streams backend.Streams, text string) error {
	if streams.Stdout == nil {
		return nil
	}
	_, err := fmt.Fprintln(streams.Stdout, text)
	return err
}

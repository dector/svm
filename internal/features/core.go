package features

import (
	"context"
	"errors"
	"fmt"
	"time"

	"svm/internal/backend"
	"svm/internal/workerdeploy"
	"svm/pkg/execution"
)

// InspectGuestFeatures reads saved guest features only for a running VM.
// A stopped VM's guest feature state remains unknown.
func InspectGuestFeatures(ctx context.Context, vmBackend backend.Backend, machine backend.VM, streams backend.Streams) (_ backend.VM, err error) {
	if machine.State != "running" {
		return machine, nil
	}
	guest, ok := vmBackend.(backend.Guest)
	if !ok {
		return machine, fmt.Errorf("this VM backend cannot read guest features")
	}
	client, err := workerdeploy.Connect(ctx, guest, machine.Name, streams.Stderr)
	if err != nil {
		return machine, err
	}
	defer func() { err = errors.Join(err, client.Close()) }()
	result, err := runGuest(ctx, client, execution.Request{Features: &execution.FeaturesRequest{Action: "list"}}, streams)
	if err != nil {
		return machine, fmt.Errorf("read guest features: %w", err)
	}
	for _, feature := range result.Features {
		machine.EnabledFeatures = append(machine.EnabledFeatures, feature.Name)
	}
	return machine, nil
}

// ApplyCore records the feature only after installation and verification succeed.
// Disabling removes its record but never uninstalls shared packages.
func ApplyCore(ctx context.Context, vmBackend backend.Backend, expected backend.VM, enable bool, streams backend.Streams) (err error) {
	guest, ok := vmBackend.(backend.Guest)
	if !ok {
		return fmt.Errorf("this VM backend cannot provision guest features")
	}
	current, err := findVM(ctx, vmBackend, expected.Name)
	if err != nil {
		return err
	}
	if current.State != expected.State {
		return fmt.Errorf("VM %q changed since review; reopen the feature picker", expected.Name)
	}
	if current.State != "running" && current.State != "stopped" && current.State != "created" {
		return fmt.Errorf("VM %q must be running or stopped", current.Name)
	}
	if current.State != "running" {
		defer func() {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
			defer cancel()
			err = errors.Join(err, restoreState(cleanupCtx, vmBackend, expected, streams))
		}()
		if err := status(streams, "Starting VM temporarily for dev/core setup..."); err != nil {
			return err
		}
		if err := vmBackend.Start(ctx, current.Name, streams); err != nil {
			return fmt.Errorf("start VM: %w", backendDetail(err))
		}
	}
	client, err := workerdeploy.Connect(ctx, guest, current.Name, streams.Stderr)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, client.Close()) }()
	if enable {
		packages := []execution.Package{{Name: "git"}}
		if _, err := runGuest(ctx, client, execution.Request{Info: &execution.InfoRequest{Packages: packages}}, streams); err != nil {
			return fmt.Errorf("resolve Git package: %w", err)
		}
		if err := status(streams, "Refreshing guest package indexes..."); err != nil {
			return err
		}
		if _, err := runGuest(ctx, client, execution.Request{Update: &execution.UpdateRequest{}}, streams); err != nil {
			return fmt.Errorf("refresh package indexes: %w", err)
		}
		if err := status(streams, "Installing Git..."); err != nil {
			return err
		}
		if _, err := runGuest(ctx, client, execution.Request{Install: &execution.InstallRequest{Packages: packages}}, streams); err != nil {
			return fmt.Errorf("install Git: %w", err)
		}
		if _, err := runGuest(ctx, client, execution.Request{Argv: []string{"git", "--version"}}, streams); err != nil {
			return fmt.Errorf("verify Git: %w", err)
		}
	}
	action := "disable"
	version := 0
	if enable {
		action, version = "enable", 1
	}
	if _, err := runGuest(ctx, client, execution.Request{Features: &execution.FeaturesRequest{Action: action, Name: "dev/core", Version: version}}, streams); err != nil {
		return fmt.Errorf("save dev/core state: %w", err)
	}
	if !enable {
		return status(streams, "dev/core disabled. Git was kept installed.")
	}
	return status(streams, "dev/core enabled and Git verified.")
}

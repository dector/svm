package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"svm/internal/backend"

	"github.com/urfave/cli/v3"
)

func createMachine(ctx context.Context, cmd *cli.Command, vmBackend backend.Backend) error {
	if cmd.Args().Len() > 2 {
		return &commandError{
			message: "Expected a VM name and an optional image.",
			usage:   "svm up --new <name> [image]",
			hint:    "For example: `svm up --new dev alpine:latest`.",
		}
	}
	prompt := inputPrompt{cmd: cmd}
	const usage = "svm up --new <name> <image>"
	const hint = "For example: `svm up --new dev alpine:latest`."
	machineName, err := prompt.required(cmd.Args().First(), "Name", usage, hint)
	if err != nil {
		return err
	}
	machines, err := vmBackend.List(ctx)
	if err != nil {
		return backendError("Could not list VMs.", err)
	}
	for _, machine := range machines {
		if machine.Name == machineName {
			return &commandError{
				message: fmt.Sprintf("VM %q already exists.", machineName),
				hint:    fmt.Sprintf("Choose a different name, or start the existing VM with `svm up %q`.", machineName),
			}
		}
	}

	image, err := prompt.required(strings.TrimSpace(cmd.Args().Get(1)), "Image", usage, hint)
	if err != nil {
		return err
	}
	if err := verifyImage(ctx, image); err != nil {
		return err
	}
	if err := vmBackend.Create(ctx, machineName, image, commandStreams(cmd)); err != nil {
		return backendError(fmt.Sprintf("Could not create VM %q.", machineName), err)
	}
	if err := vmBackend.Start(ctx, machineName, commandStreams(cmd)); err != nil {
		err = backendError(fmt.Sprintf("Could not start VM %q.", machineName), err)
		var friendly *commandError
		if errors.As(err, &friendly) {
			friendly.hint = fmt.Sprintf("The VM was created. Retry starting it with `svm up %q`.", machineName)
		}
		return err
	}
	return nil
}

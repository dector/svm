package cli

import (
	"context"
	"fmt"
	"strings"

	"svm/internal/backend"

	"github.com/urfave/cli/v3"
)

func machineStateCommand(vmBackend backend.Backend, name, action, targetState string) *cli.Command {
	command := &cli.Command{
		Name:      name,
		Usage:     fmt.Sprintf("%s a VM if it is not already %s", strings.ToUpper(action[:1])+action[1:], targetState),
		ArgsUsage: "<name>",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if name == "up" && cmd.Bool("new") {
				return createMachine(ctx, cmd, vmBackend)
			}
			if cmd.Args().Len() > 1 {
				return &commandError{
					message: "Expected exactly one VM name.",
					usage:   fmt.Sprintf("svm %s <name>", name),
					hint:    "Run `svm ls` to see available VMs.",
				}
			}
			machineName := cmd.Args().First()
			if name != "up" {
				prompt := inputPrompt{cmd: cmd}
				var err error
				machineName, err = prompt.required(machineName, "Name", fmt.Sprintf("svm %s <name>", name), "Run `svm ls` to see available VMs.")
				if err != nil {
					return err
				}
			}
			machines, err := vmBackend.List(ctx)
			if err != nil {
				return backendError("Could not list VMs.", err)
			}
			if name == "up" && strings.TrimSpace(machineName) == "" {
				machineName, err = selectMachine(ctx, cmd, machines)
				if err != nil {
					return err
				}
			}
			var found bool
			for _, m := range machines {
				if m.Name != machineName {
					continue
				}
				found = true
				if m.State == targetState {
					_, err := fmt.Fprintf(cmd.Writer, "VM %q is already %s.\n", machineName, targetState)
					return err
				}
				break
			}
			if !found {
				return &commandError{
					message: fmt.Sprintf("VM %q not found.", machineName),
					hint:    "Run `svm ls` to see available VMs.",
				}
			}

			if name == "up" {
				err = vmBackend.Start(ctx, machineName, commandStreams(cmd))
			} else {
				err = vmBackend.Stop(ctx, machineName, commandStreams(cmd))
			}
			if err != nil {
				return backendError(fmt.Sprintf("Could not %s VM %q.", action, machineName), err)
			}
			return nil
		},
	}
	if name == "up" {
		command.ArgsUsage = "<name> [image]"
		command.Flags = []cli.Flag{
			&cli.BoolFlag{Name: "new", Usage: "Create a new VM from an image, then start it"},
		}
	}
	return command
}

func commandStreams(cmd *cli.Command) backend.Streams {
	return backend.Streams{Stdin: cmd.Reader, Stdout: cmd.Writer, Stderr: cmd.ErrWriter}
}

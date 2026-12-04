package cli

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/urfave/cli/v3"
)

func machineStateCommand(name, action, targetState string) *cli.Command {
	command := &cli.Command{
		Name:      name,
		Usage:     fmt.Sprintf("%s a virtual machine if it is not already %s", strings.ToUpper(action[:1])+action[1:], targetState),
		ArgsUsage: "<name>",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if name == "up" && cmd.Bool("new") {
				return createMachine(ctx, cmd)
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
			machines, err := listMachines(ctx)
			if err != nil {
				return err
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

			return runMachine(ctx, cmd, action, machineName)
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

func runMachine(ctx context.Context, cmd *cli.Command, action, machineName string, options ...string) error {
	args := append([]string{"machine", action, "--name", machineName}, options...)
	process := exec.CommandContext(ctx, "smolvm", args...)
	process.Stdout = cmd.Writer
	var stderr bytes.Buffer
	process.Stderr = &stderr
	if err := process.Run(); err != nil {
		return smolvmError(ctx, fmt.Sprintf("Could not %s VM %q.", action, machineName), err, stderr.String())
	}
	_, err := fmt.Fprint(cmd.ErrWriter, stderr.String())
	return err
}

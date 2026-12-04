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
	return &cli.Command{
		Name:      name,
		Usage:     fmt.Sprintf("%s a virtual machine if it is not already %s", strings.ToUpper(action[:1])+action[1:], targetState),
		ArgsUsage: "<name>",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() != 1 || strings.TrimSpace(cmd.Args().First()) == "" {
				message := "Missing VM name."
				if cmd.Args().Len() > 1 {
					message = "Expected exactly one VM name."
				}
				return &commandError{
					message: message,
					usage:   fmt.Sprintf("svm %s <name>", name),
					hint:    "Run `svm ls` to see available VMs.",
				}
			}
			machineName := cmd.Args().First()
			machines, err := listMachines(ctx)
			if err != nil {
				return err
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

			process := exec.CommandContext(ctx, "smolvm", "machine", action, "--name", machineName)
			process.Stdout = cmd.Writer
			var stderr bytes.Buffer
			process.Stderr = &stderr
			if err := process.Run(); err != nil {
				return smolvmError(ctx, fmt.Sprintf("Could not %s VM %q.", action, machineName), err, stderr.String())
			}
			_, err = fmt.Fprint(cmd.ErrWriter, stderr.String())
			return err
		},
	}
}

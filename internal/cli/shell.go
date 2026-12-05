package cli

import (
	"context"
	"fmt"
	"strings"

	"svm/internal/backend"

	"github.com/urfave/cli/v3"
)

func shellCommand(vmBackend backend.Backend) *cli.Command {
	return &cli.Command{
		Name:      "shell",
		Usage:     "Open a shell in a VM",
		ArgsUsage: "[name] [directory]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "at", Usage: "Open the shell in this directory inside the VM"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			const usage = "svm shell [name] [directory | --at <directory>]"
			const hint = "Run `svm ls` to see available VMs."
			if cmd.Args().Len() > 2 {
				return &commandError{message: "Expected a VM name and an optional directory.", usage: usage}
			}
			name := cmd.Args().First()
			directory := cmd.Args().Get(1)
			if strings.HasPrefix(name, "/") || strings.HasPrefix(name, "~") {
				if cmd.Args().Len() > 1 || cmd.IsSet("at") {
					return &commandError{message: "Specify only one directory when omitting the VM name.", usage: usage}
				}
				directory = name
				name = ""
			}
			if cmd.IsSet("at") {
				if cmd.Args().Len() > 1 {
					return &commandError{message: "Use either --at or a positional directory, not both.", usage: usage}
				}
				directory = cmd.String("at")
			}
			prompt := inputPrompt{cmd: cmd}
			machines, err := vmBackend.List(ctx)
			if err != nil {
				return backendError("Could not list VMs.", err)
			}
			if strings.TrimSpace(name) == "" {
				name, err = selectMachine(ctx, cmd, machines)
				if err != nil {
					return err
				}
			}
			var target *backend.VM
			for i := range machines {
				if machines[i].Name == name {
					target = &machines[i]
					break
				}
			}
			if target == nil {
				return &commandError{message: fmt.Sprintf("VM %q not found.", name), hint: hint}
			}
			switch target.State {
			case "running":
			case "stopped":
				start, err := confirmMachineStart(&prompt, name)
				if err != nil {
					return err
				}
				if !start {
					return nil
				}
				if err := vmBackend.Start(ctx, name, commandStreams(cmd)); err != nil {
					return backendError(fmt.Sprintf("Could not start VM %q.", name), err)
				}
			default:
				return &commandError{message: fmt.Sprintf("VM %q is %s, not running.", name, target.State), hint: hint}
			}

			if err := vmBackend.Shell(ctx, name, directory, commandStreams(cmd)); err != nil {
				return backendError(fmt.Sprintf("Shell in VM %q exited unsuccessfully.", name), err)
			}
			return nil
		},
	}
}

func machineStartUsage(command string) string {
	if command == "repl" {
		return "svm repl [name]"
	}
	return "svm shell [name] [directory | --at <directory>]"
}

func confirmMachineStart(prompt *inputPrompt, name string) (bool, error) {
	label := fmt.Sprintf("VM %q is stopped. Start it? [y/n]", name)
	for {
		answer, err := prompt.required("", label, machineStartUsage(prompt.cmd.Name),
			fmt.Sprintf("Start the VM first with `svm up %q`.", name))
		if err != nil {
			return false, err
		}
		switch strings.ToLower(answer) {
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		default:
			if _, err := fmt.Fprintln(prompt.cmd.ErrWriter, "Please answer y or n."); err != nil {
				return false, err
			}
		}
	}
}

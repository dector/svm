package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"svm/internal/backend"
	featureops "svm/internal/features"

	"github.com/urfave/cli/v3"
)

func featuresCommand(vmBackend backend.Backend) *cli.Command {
	return &cli.Command{
		Name:      "features",
		Aliases:   []string{"f"},
		Usage:     "Show enabled VM features (configured, not guest-verified)",
		ArgsUsage: "[name]",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() > 1 {
				return &commandError{message: "Expected at most one VM name.", usage: "svm features [name]"}
			}
			machines, err := vmBackend.List(ctx)
			if err != nil {
				return backendError("Could not list VMs.", err)
			}
			name := cmd.Args().First()
			if strings.TrimSpace(name) == "" {
				name, err = selectMachine(ctx, cmd, machines)
				if err != nil {
					return err
				}
			}
			for _, machine := range machines {
				if machine.Name != name {
					continue
				}
				if machine.EnabledFeatures == nil {
					return &commandError{message: "The VM backend did not provide feature information.", hint: "Use a backend version that reports GPU configuration."}
				}
				machine, err = featureops.InspectGuestFeatures(ctx, vmBackend, machine, commandStreams(cmd))
				if err != nil {
					return &commandError{message: "Could not read guest features.", detail: err.Error(), cause: err}
				}
				return printFeatures(cmd.Writer, machine, useColor(cmd.Writer))
			}
			return &commandError{message: fmt.Sprintf("VM %q not found.", name), hint: "Run `svm ls` to see available VMs."}
		},
	}
}

func printFeatures(w io.Writer, machine backend.VM, color bool) error {
	style := func(code, text string) string {
		if !color {
			return text
		}
		return "\x1b[" + code + "m" + text + "\x1b[0m"
	}
	var out strings.Builder
	fmt.Fprintln(&out, style("1", pickerText(machine.Name, len(machine.Name)*2)))
	if machine.State != "running" {
		fmt.Fprintln(&out, "  "+style("2", "? Guest features unknown while VM is stopped."))
	}
	if len(machine.EnabledFeatures) == 0 && machine.State == "running" {
		fmt.Fprintln(&out, "  "+style("2", "No features enabled."))
	}
	for _, feature := range machine.EnabledFeatures {
		fmt.Fprintf(&out, "  %s %s\n", style("32", "✓"), pickerText(feature, len(feature)*2))
	}
	_, err := io.WriteString(w, out.String())
	return err
}

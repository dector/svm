package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"svm/internal/backend"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

func listCommand(vmBackend backend.Backend) *cli.Command {
	return &cli.Command{
		Name:  "ls",
		Usage: "List local VMs",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() != 0 {
				return &commandError{message: "The ls command does not accept arguments.", usage: "svm ls"}
			}

			machines, err := vmBackend.List(ctx)
			if err != nil {
				return backendError("Could not list VMs.", err)
			}
			return printMachines(cmd.Writer, machines, useColor(cmd.Writer))
		},
	}
}

func useColor(w io.Writer) bool {
	if _, disabled := os.LookupEnv("NO_COLOR"); disabled || os.Getenv("TERM") == "dumb" {
		return false
	}
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func printMachines(w io.Writer, machines []backend.VM, color bool) error {
	if len(machines) == 0 {
		_, err := fmt.Fprintln(w, "No VMs found.")
		return err
	}

	groups := make(map[string][]backend.VM)
	for _, m := range machines {
		groups[m.State] = append(groups[m.State], m)
	}

	// Keep running machines first, then stopped, then any other reported states.
	states := make([]string, 0, len(groups))
	for state := range groups {
		states = append(states, state)
	}
	priority := func(state string) int {
		switch state {
		case "running":
			return 0
		case "stopped":
			return 1
		default:
			return 2
		}
	}
	sort.Slice(states, func(i, j int) bool {
		if priority(states[i]) != priority(states[j]) {
			return priority(states[i]) < priority(states[j])
		}
		return states[i] < states[j]
	})

	style := func(code, text string) string {
		if !color {
			return text
		}
		return "\x1b[" + code + "m" + text + "\x1b[0m"
	}

	var out strings.Builder
	out.WriteByte('\n')
	for index, state := range states {
		if index > 0 {
			out.WriteByte('\n')
		}
		group := groups[state]
		sort.Slice(group, func(i, j int) bool { return group[i].Name < group[j].Name })
		label := state
		if label == "" {
			label = "Unknown"
		} else {
			label = strings.ToUpper(label[:1]) + label[1:]
		}
		fmt.Fprintf(&out, "%s\n\n", style("1", fmt.Sprintf("%s · %d", label, len(group))))

		indicator, indicatorColor := "?", "33"
		switch state {
		case "running":
			indicator, indicatorColor = "●", "32"
		case "stopped":
			indicator, indicatorColor = "○", "90"
		case "starting", "stopping":
			indicator = "◐"
		case "error", "failed", "crashed":
			indicator, indicatorColor = "!", "31"
		}

		for i, m := range group {
			branch, continuation := "├─", "│ "
			if i == len(group)-1 {
				branch, continuation = "└─", "  "
			}
			fmt.Fprintf(&out, "%s %s %s\n", style("2", branch), style(indicatorColor, indicator), style("1", m.Name))
			image := m.Image
			if image == "" {
				image = "bare VM"
			}
			memory := fmt.Sprintf("%d MiB", m.MemoryMiB)
			if m.MemoryMiB > 0 && m.MemoryMiB%1024 == 0 {
				memory = fmt.Sprintf("%d GiB", m.MemoryMiB/1024)
			}
			details := fmt.Sprintf("%s · %d CPU · %s", image, m.CPUs, memory)
			if m.Ports == 1 {
				details += " · 1 port"
			} else if m.Ports > 1 {
				details += fmt.Sprintf(" · %d ports", m.Ports)
			}
			fmt.Fprintf(&out, "%s   %s\n", style("2", continuation), style("2", details))
		}
	}
	out.WriteByte('\n')
	_, err := io.WriteString(w, out.String())
	return err
}

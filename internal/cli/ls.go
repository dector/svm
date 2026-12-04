package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

type machine struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	Image     string `json:"image"`
	CPUs      int    `json:"cpus"`
	MemoryMiB int    `json:"memory_mib"`
	Ports     int    `json:"ports"`
}

func listCommand() *cli.Command {
	return &cli.Command{
		Name:  "ls",
		Usage: "List local virtual machines",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() != 0 {
				return &commandError{message: "The ls command does not accept arguments.", usage: "svm ls"}
			}

			machines, err := listMachines(ctx)
			if err != nil {
				return err
			}
			return printMachines(cmd.Writer, machines, useColor(cmd.Writer))
		},
	}
}

func listMachines(ctx context.Context) ([]machine, error) {
	cmd := exec.CommandContext(ctx, "smolvm", "machine", "ls", "--json")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, smolvmError(ctx, "Could not list VMs.", err, stderr.String())
	}

	var machines []machine
	if err := json.Unmarshal(data, &machines); err != nil {
		return nil, &commandError{
			message: "Could not read the VM list returned by smolvm.",
			hint:    "Run `smolvm machine ls --json` to inspect the response.",
			detail:  err.Error(),
			cause:   err,
		}
	}
	return machines, nil
}

func useColor(w io.Writer) bool {
	if _, disabled := os.LookupEnv("NO_COLOR"); disabled || os.Getenv("TERM") == "dumb" {
		return false
	}
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func printMachines(w io.Writer, machines []machine, color bool) error {
	if len(machines) == 0 {
		_, err := fmt.Fprintln(w, "No VMs found.")
		return err
	}

	groups := make(map[string][]machine)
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

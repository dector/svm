package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"svm/internal/backend"
	featureops "svm/internal/features"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

func featurePickerCommand(vmBackend backend.Backend) *cli.Command {
	return &cli.Command{
		Name: "ff", Usage: "Review and apply VM feature changes", ArgsUsage: "[name]",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
			defer stop()
			if cmd.Args().Len() > 1 {
				return &commandError{message: "Expected at most one VM name.", usage: "svm ff [name]"}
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
				features := []string{"gpu", "dev/core"}
				sort.Strings(features)
				original, desired := map[string]bool{}, map[string]bool{}
				for _, feature := range machine.EnabledFeatures {
					original[feature], desired[feature] = true, true
				}
				var approved map[string]bool
				for {
					if err := pickFeatures(ctx, cmd, machine.Name, features, original, desired, machine.State != "running"); err != nil {
						return err
					}
					var back bool
					approved, back, err = reviewFeatureChanges(ctx, cmd, machine, features, original, desired)
					if err != nil {
						return err
					}
					if !back {
						break
					}
				}
				var out strings.Builder
				fmt.Fprintf(&out, "%s · Feature changes\n", pickerText(machine.Name, len(machine.Name)*2))
				changed := false
				for _, feature := range features {
					if !approved[feature] {
						continue
					}
					changed = true
					action := "Remove"
					if desired[feature] {
						action = "Install"
					}
					fmt.Fprintf(&out, "  %s: %s\n", action, feature)
				}
				if !changed {
					fmt.Fprintln(&out, "  No changes approved.")
				}
				if _, err := io.WriteString(cmd.Writer, out.String()); err != nil {
					return err
				}
				if !changed {
					return nil
				}
				if approved["gpu"] {
					if err := featureops.ApplyGPU(ctx, vmBackend, machine, desired["gpu"], commandStreams(cmd)); err != nil {
						return &commandError{
							message: "Could not complete the GPU change.", detail: err.Error(), cause: err,
							hint: "Configuration and packages are not rolled back. Check `svm features` and `svm ls` before retrying.",
						}
					}
				}
				if approved["dev/core"] {
					if err := featureops.ApplyCore(ctx, vmBackend, machine, desired["dev/core"], commandStreams(cmd)); err != nil {
						return &commandError{message: "Could not complete the dev/core change.", detail: err.Error(), cause: err,
							hint: "Installed packages are not rolled back. Check `svm features` and `svm ls` before retrying."}
					}
				}
				_, err := fmt.Fprintln(cmd.Writer, "Feature changes completed.")
				return err
			}
			return &commandError{message: fmt.Sprintf("VM %q not found.", name), hint: "Run `svm ls` to see available VMs."}
		},
	}
}

func pickFeatures(ctx context.Context, cmd *cli.Command, name string, features []string, original, desired map[string]bool, guestUnknown bool) (err error) {
	input, inputOK := cmd.Reader.(*os.File)
	output, outputOK := cmd.ErrWriter.(*os.File)
	if !inputOK || !outputOK || !term.IsTerminal(int(input.Fd())) || !term.IsTerminal(int(output.Fd())) {
		return &commandError{message: "The feature picker requires an interactive terminal."}
	}
	state, err := term.MakeRaw(int(input.Fd()))
	if err != nil {
		return err
	}
	display := inlinePicker{output: output}
	defer func() {
		clearErr := display.draw(nil)
		_, cursorErr := io.WriteString(output, "\x1b[?25h")
		restoreErr := term.Restore(int(input.Fd()), state)
		if err == nil {
			err = errors.Join(clearErr, cursorErr, restoreErr)
		}
	}()
	if _, err := io.WriteString(output, "\x1b[?25l"); err != nil {
		return err
	}
	color := useColor(output)
	style := func(code, text string) string {
		if color {
			return "\x1b[" + code + "m" + text + "\x1b[0m"
		}
		return text
	}
	query, searching, selected, start := "", false, 0, 0
	filtered := features
	filter := func() {
		filtered = nil
		for _, feature := range features {
			if strings.Contains(strings.ToLower(feature), strings.ToLower(query)) {
				filtered = append(filtered, feature)
			}
		}
		selected, start = 0, 0
	}
	for {
		if ctx.Err() != nil {
			return &commandError{message: "Feature selection canceled.", cause: ctx.Err()}
		}
		width, height, err := term.GetSize(int(output.Fd()))
		if err != nil {
			return err
		}
		width, height = max(1, width-1), max(1, height)
		showSearch := searching || query != ""
		reserved := 6
		if showSearch {
			reserved++
		}
		rows := min(8, max(0, height-reserved))
		if selected < start {
			start = selected
		}
		if selected >= start+rows {
			start = max(0, selected-rows+1)
		}
		lines := []string{style("1", pickerText("  Features · "+name, width)), ""}
		if len(filtered) == 0 && rows > 0 {
			lines = append(lines, pickerText("  No matching features.", width))
		}
		for i := start; i < len(filtered) && i < start+rows; i++ {
			feature := filtered[i]
			marker, symbol, code, suffix := " ", "○", "90", ""
			if i == selected {
				marker = "❯"
			}
			if original[feature] {
				symbol, code = "●", "39"
			}
			if guestUnknown && feature == "dev/core" {
				symbol, suffix = "?", " (unknown; toggle to enable)"
			}
			if desired[feature] != original[feature] {
				symbol, code, suffix = "●", "31", " (remove)"
				if desired[feature] {
					code, suffix = "32", " (install)"
				}
			}
			prefix := "  " + marker + " " + symbol + " "
			line := pickerText(prefix+feature+suffix, width)
			if strings.HasPrefix(line, prefix) {
				line = "  " + style("36", marker) + " " + style(code, symbol) + " " + style(code, strings.TrimPrefix(line, prefix))
			}
			lines = append(lines, line)
		}
		lines = append(lines, "")
		if showSearch {
			label := "  Filter: "
			if searching {
				label = "  / "
			}
			lines = append(lines, pickerText(label+query, width))
		}
		controls, actions := "  j/k move · J/K jump 5 · / search", "  enter/space toggle · g continue · esc/ctrl+c cancel"
		if searching {
			controls, actions = "  Type to filter · backspace erase", "  enter navigate · esc clear · ctrl+c cancel"
		}
		lines = append(lines, style("2;90", pickerText(controls, width)), style("2;90", pickerText(actions, width)))
		if len(lines) >= height {
			lines = lines[:max(0, height-1)]
		}
		if err := display.draw(lines); err != nil {
			return err
		}
		r, err := pickerReadRune(ctx, input)
		if err != nil {
			if ctx.Err() != nil {
				return &commandError{message: "Feature selection canceled.", cause: ctx.Err()}
			}
			if errors.Is(err, io.EOF) {
				return &commandError{message: "Input ended before feature selection was completed.", cause: err}
			}
			return err
		}
		switch r {
		case 3, 4:
			return &commandError{message: "Feature selection canceled."}
		case 27:
			if !searching {
				return &commandError{message: "Feature selection canceled."}
			}
			query, searching = "", false
			filter()
		case '\r', '\n':
			if searching {
				searching = false
			} else if len(filtered) > 0 {
				feature := filtered[selected]
				desired[feature] = !desired[feature]
			}
		default:
			if searching {
				if r == 127 || r == '\b' {
					_, size := utf8.DecodeLastRuneInString(query)
					query = query[:len(query)-size]
				} else if unicode.IsPrint(r) {
					query += string(r)
				}
				filter()
				continue
			}
			step := 0
			switch r {
			case 'g':
				return nil
			case ' ':
				if len(filtered) > 0 {
					feature := filtered[selected]
					desired[feature] = !desired[feature]
				}
			case '/':
				searching = true
			case 'j':
				step = 1
			case 'k':
				step = -1
			case 'J':
				step = 5
			case 'K':
				step = -5
			}
			if len(filtered) > 0 {
				selected += step
				if selected >= len(filtered) {
					selected = 0
				} else if selected < 0 {
					selected = len(filtered) - 1
				}
			}
		}
	}
}

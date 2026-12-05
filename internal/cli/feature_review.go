package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"svm/internal/backend"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

// reviewFeatureChanges collects approvals only. Escape discards approvals from
// this review and returns to the picker without changing its selections.
func reviewFeatureChanges(ctx context.Context, cmd *cli.Command, machine backend.VM, features []string, original, desired map[string]bool) (approved map[string]bool, back bool, err error) {
	approved = make(map[string]bool)
	pending := make([]string, 0, len(features))
	for _, feature := range features {
		if original[feature] != desired[feature] {
			pending = append(pending, feature)
		}
	}
	if len(pending) == 0 {
		return approved, false, nil
	}
	input, inputOK := cmd.Reader.(*os.File)
	output, outputOK := cmd.ErrWriter.(*os.File)
	if !inputOK || !outputOK || !term.IsTerminal(int(input.Fd())) || !term.IsTerminal(int(output.Fd())) {
		return nil, false, &commandError{message: "Feature review requires an interactive terminal."}
	}
	state, err := term.MakeRaw(int(input.Fd()))
	if err != nil {
		return nil, false, err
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
		return nil, false, err
	}
	color := useColor(output)
	for _, feature := range pending {
		for {
			if ctx.Err() != nil {
				return nil, false, &commandError{message: "Feature review canceled.", cause: ctx.Err()}
			}
			width, _, err := term.GetSize(int(output.Fd()))
			if err != nil {
				return nil, false, err
			}
			lines := featureReviewLines(machine, feature, desired[feature], max(1, width-1), color)
			if err := display.draw(lines); err != nil {
				return nil, false, err
			}
			r, err := pickerReadRune(ctx, input)
			if err != nil {
				return nil, false, &commandError{message: "Feature review interrupted.", cause: err}
			}
			switch r {
			case 'y', 'Y':
				approved[feature] = true
			case 'n', 'N':
				approved[feature] = false
			case 27:
				return nil, true, nil
			case 3, 4:
				return nil, false, &commandError{message: "Feature review canceled."}
			default:
				continue
			}
			break
		}
	}
	return approved, false, nil
}

func featureReviewLines(machine backend.VM, feature string, enable bool, width int, color bool) []string {
	style := func(code, text string) string {
		text = pickerText(text, width)
		if color {
			return "\x1b[" + code + "m" + text + "\x1b[0m"
		}
		return text
	}
	action := "Disable"
	if enable {
		action = "Enable"
	}
	lines := []string{style("1", fmt.Sprintf("  %s %s · %s", action, feature, machine.Name)), ""}
	if feature == "dev/core" {
		steps := []string{}
		if machine.State != "running" {
			steps = append(steps, "Guest feature state is unknown while stopped.", "Start the VM temporarily for setup.")
		}
		if enable {
			steps = append(steps, "Refresh package indexes and install Git.", "Verify git --version.", "Save dev/core in the worker's SQLite features table.")
		} else {
			steps = append(steps, "Remove dev/core from the worker's features table.", "Keep Git installed.")
		}
		if machine.State != "running" {
			steps = append(steps, "Return the VM to its stopped state.")
		}
		for _, step := range steps {
			lines = append(lines, pickerText("  • "+step, width))
		}
		lines = append(lines, "", style("2", "  Requires guest root; installation also requires network access."), style("2", "  Installed packages are not rolled back on failure."))
		return append(lines, "", pickerText("  Proceed? [y] yes · [n] skip · [esc] back", width))
	}
	if machine.State == "running" {
		lines = append(lines, style("1;38;5;214", "  /!\\ This action will restart VM"), "")
	}
	steps := []string{}
	if machine.State == "running" {
		steps = append(steps, "Stop the VM.")
	}
	if enable {
		steps = append(steps, "Enable Vulkan GPU acceleration.")
		if machine.State != "running" {
			steps = append(steps, "Start the VM temporarily for setup.")
		} else {
			steps = append(steps, "Start the VM again.")
		}
		steps = append(steps, "Refresh package indexes; install Vulkan drivers and diagnostics.", "Verify an accelerated Vulkan device is available.")
		if machine.State != "running" {
			steps = append(steps, "Return the VM to its stopped state.")
		}
	} else {
		steps = append(steps, "Disable GPU acceleration.", "Keep guest drivers and packages installed.")
		if machine.State == "running" {
			steps = append(steps, "Start the VM again.")
		}
	}
	for _, step := range steps {
		lines = append(lines, pickerText("  • "+step, width))
	}
	if enable {
		lines = append(lines, "", style("2", "  Requires guest root and network access. Host drivers are not installed."), style("2", "  On failure, configuration and installed packages are kept."))
	}
	return append(lines, "", pickerText("  Proceed? [y] yes · [n] skip · [esc] back", width))
}

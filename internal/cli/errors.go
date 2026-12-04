package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

type commandError struct {
	message string
	hint    string
	usage   string
	detail  string
	cause   error
}

func (e *commandError) Error() string { return e.message }
func (e *commandError) Unwrap() error { return e.cause }

func smolvmError(ctx context.Context, message string, cause error, stderr string) error {
	if ctx.Err() != nil {
		return &commandError{message: "Operation canceled.", cause: ctx.Err()}
	}
	if errors.Is(cause, exec.ErrNotFound) {
		return &commandError{
			message: "Could not find smolvm.",
			hint:    "Install smolvm and make sure it is on your PATH.",
			cause:   cause,
		}
	}
	detail := strings.TrimSpace(stderr)
	var exitError *exec.ExitError
	if detail == "" && !errors.As(cause, &exitError) {
		detail = cause.Error()
	}
	return &commandError{
		message: message,
		hint:    "Run `svm ls` to check your VMs and retry. If it still fails, check `smolvm machine --help`.",
		detail:  detail,
		cause:   cause,
	}
}

// PrintError renders errors consistently, with color only on supported terminals.
func PrintError(w io.Writer, err error) {
	color := useColor(w)
	style := func(code, text string) string {
		if !color {
			return text
		}
		return "\x1b[" + code + "m" + text + "\x1b[0m"
	}
	commands := func(text string) string {
		parts := strings.Split(text, "`")
		for i := range parts {
			code := "2;90"
			if i%2 == 1 {
				code = "1;2;90"
			}
			parts[i] = style(code, parts[i])
		}
		return strings.Join(parts, "")
	}
	var friendly *commandError
	if !errors.As(err, &friendly) {
		friendly = &commandError{message: err.Error()}
	}
	fmt.Fprintf(w, "%s %s\n", style("1;31", "Error:"), friendly.message)
	if friendly.usage != "" {
		fmt.Fprintf(w, "Usage: %s\n", style("1", friendly.usage))
	}
	if friendly.detail != "" {
		fmt.Fprintln(w, "Details:")
		for _, line := range strings.Split(friendly.detail, "\n") {
			fmt.Fprintf(w, "  %s\n", line)
		}
	}
	if friendly.hint != "" {
		fmt.Fprintln(w, commands("Hint: "+friendly.hint))
	}
}

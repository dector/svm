package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"svm/internal/backend"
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

func backendError(message string, cause error) error {
	var failure *backend.Error
	if !errors.As(cause, &failure) {
		return &commandError{message: message, detail: cause.Error(), cause: cause}
	}
	friendly := &commandError{
		message: message,
		hint:    "Run `svm ls` to check your VMs and retry.",
		detail:  failure.Detail,
		cause:   cause,
	}
	switch failure.Kind {
	case backend.Canceled:
		friendly.message = "Operation canceled."
		friendly.hint = ""
	case backend.Unavailable:
		friendly.message = "Could not find the VM backend."
		friendly.hint = "Install the VM backend and make sure it is on your PATH."
	case backend.InvalidResponse:
		friendly.message = "Could not read the VM list returned by the backend."
		friendly.hint = "Check that your VM backend is up to date and retry."
	}
	return friendly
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

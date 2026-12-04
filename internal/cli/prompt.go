package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

// Keep one reader per command so consecutive prompts retain buffered input.
type inputPrompt struct {
	cmd    *cli.Command
	reader *bufio.Reader
}

func (p *inputPrompt) required(value, label, usage, hint string) (string, error) {
	if strings.TrimSpace(value) != "" {
		return value, nil
	}
	input, ok := p.cmd.Reader.(*os.File)
	if !ok || !term.IsTerminal(int(input.Fd())) {
		return "", &commandError{
			message: fmt.Sprintf("%s is required when input is not interactive.", label),
			usage:   usage,
			hint:    hint,
		}
	}
	if p.reader == nil {
		p.reader = bufio.NewReader(input)
	}
	for {
		if _, err := fmt.Fprintf(p.cmd.ErrWriter, "%s: ", label); err != nil {
			return "", err
		}
		value, err := p.reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", &commandError{message: fmt.Sprintf("Could not read %s.", strings.ToLower(label)), detail: err.Error(), cause: err}
		}
		value = strings.TrimSpace(value)
		if value != "" {
			return value, nil
		}
		if errors.Is(err, io.EOF) {
			return "", &commandError{
				message: fmt.Sprintf("No %s provided before input ended.", strings.ToLower(label)),
				usage:   usage,
				hint:    hint,
			}
		}
		if _, err := fmt.Fprintf(p.cmd.ErrWriter, "%s cannot be empty. Please try again.\n", label); err != nil {
			return "", err
		}
	}
}

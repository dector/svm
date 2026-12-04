package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

func createMachine(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Len() < 1 || cmd.Args().Len() > 2 || strings.TrimSpace(cmd.Args().First()) == "" {
		return &commandError{
			message: "Expected a VM name and an optional image.",
			usage:   "svm up --new <name> [image]",
			hint:    "For example: `svm up --new dev alpine:latest`.",
		}
	}
	machineName := cmd.Args().First()
	machines, err := listMachines(ctx)
	if err != nil {
		return err
	}
	for _, machine := range machines {
		if machine.Name == machineName {
			return &commandError{
				message: fmt.Sprintf("VM %q already exists.", machineName),
				hint:    fmt.Sprintf("Choose a different name, or start the existing VM with `svm up %q`.", machineName),
			}
		}
	}

	image := strings.TrimSpace(cmd.Args().Get(1))
	if cmd.Args().Len() == 1 {
		image, err = promptImage(cmd)
		if err != nil {
			return err
		}
	}
	if image == "" {
		return &commandError{
			message: "An image is required to create a VM.",
			usage:   "svm up --new <name> <image>",
			hint:    "For example: `svm up --new dev alpine:latest`.",
		}
	}
	if err := verifyImage(ctx, image); err != nil {
		return err
	}
	if err := runMachine(ctx, cmd, "create", machineName, "--image", image); err != nil {
		return err
	}
	if err := runMachine(ctx, cmd, "start", machineName); err != nil {
		var friendly *commandError
		if errors.As(err, &friendly) {
			friendly.hint = fmt.Sprintf("The VM was created. Retry starting it with `svm up %q`.", machineName)
		}
		return err
	}
	return nil
}

func promptImage(cmd *cli.Command) (string, error) {
	input, ok := cmd.Reader.(*os.File)
	if !ok || !term.IsTerminal(int(input.Fd())) {
		return "", &commandError{
			message: "An image is required when input is not interactive.",
			usage:   "svm up --new <name> <image>",
			hint:    "For example: `svm up --new dev alpine:latest`.",
		}
	}
	if _, err := fmt.Fprint(cmd.ErrWriter, "Image: "); err != nil {
		return "", err
	}
	image, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", &commandError{message: "Could not read the image name.", detail: err.Error(), cause: err}
	}
	return strings.TrimSpace(image), nil
}

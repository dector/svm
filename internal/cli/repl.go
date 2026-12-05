package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"svm/internal/backend"
	"svm/internal/repl"
	"svm/internal/workerdeploy"
	"svm/pkg/execution"
	"svm/pkg/worker"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

func replCommand(vmBackend backend.Backend) *cli.Command {
	return &cli.Command{
		Name:      "repl",
		Usage:     "Open the SVM command REPL in a VM",
		ArgsUsage: "[name]",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			const usage = "svm repl [name]"
			if cmd.Args().Len() > 1 {
				return &commandError{message: "Expected at most one VM name.", usage: usage}
			}
			guest, ok := vmBackend.(backend.Guest)
			if !ok {
				return &commandError{message: "This VM backend does not support guest process connections."}
			}
			machines, err := vmBackend.List(ctx)
			if err != nil {
				return backendError("Could not list VMs.", err)
			}
			name := cmd.Args().First()
			if strings.TrimSpace(name) == "" {
				// Let the raw-mode picker restore the terminal on termination.
				// End this scope before the cooked-mode start confirmation.
				selectionCtx, stopSelection := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
				name, err = selectMachine(selectionCtx, cmd, machines)
				stopSelection()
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
				return &commandError{message: fmt.Sprintf("VM %q not found.", name), hint: "Run `svm ls` to see available VMs."}
			}
			prompt := inputPrompt{cmd: cmd}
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
				return &commandError{message: fmt.Sprintf("VM %q is %s, not running.", name, target.State)}
			}
			ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
			defer stop()
			client, err := workerdeploy.Connect(ctx, guest, name, cmd.ErrWriter)
			if err != nil {
				return backendError(fmt.Sprintf("Could not connect to the worker in VM %q.", name), err)
			}
			defer client.Close()
			// Reuse the start prompt's reader so any prefetched REPL input is retained.
			var input io.Reader = cmd.Reader
			if prompt.reader != nil {
				input = &repl.BufferedInput{Reader: prompt.reader, File: cmd.Reader.(*os.File)}
			}
			err = repl.Run(ctx, replExecutor{Executor: client}, input, cmd.Writer, cmd.ErrWriter, replInteractive(cmd))
			closeErr := client.Close()
			if errors.Is(err, context.Canceled) {
				return &commandError{message: "Operation canceled.", cause: err}
			}
			if err != nil {
				return backendError("REPL session ended unsuccessfully.", err)
			}
			if closeErr != nil {
				return backendError("Could not close the REPL connection.", closeErr)
			}
			return nil
		},
	}
}

// Translate worker-specific recoverable errors at the composition boundary.
// The REPL itself knows only the execution interface and its own error contract.
type replExecutor struct{ execution.Executor }

func (e replExecutor) Execute(ctx context.Context, request execution.Request) (execution.Result, error) {
	result, err := e.Executor.Execute(ctx, request)
	var remote *worker.RemoteError
	if errors.As(err, &remote) {
		return result, &repl.CommandError{Err: err}
	}
	return result, err
}

func replInteractive(cmd *cli.Command) bool {
	input, inputOK := cmd.Reader.(*os.File)
	output, outputOK := cmd.ErrWriter.(*os.File)
	return inputOK && outputOK && term.IsTerminal(int(input.Fd())) && term.IsTerminal(int(output.Fd()))
}

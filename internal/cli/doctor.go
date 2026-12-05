package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"svm/internal/backend"
	"svm/internal/workerdeploy"
	"svm/pkg/worker/protocol"

	"github.com/urfave/cli/v3"
)

func doctorCommand(vmBackend backend.Backend) *cli.Command {
	return &cli.Command{
		Name:      "doctor",
		Usage:     "Check backend and installed worker compatibility",
		ArgsUsage: "[name]",
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() > 1 {
				return &commandError{message: "Expected at most one VM name.", usage: "svm doctor [name]"}
			}
			ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
			defer stop()
			report := func(label string, err error) error {
				if err != nil {
					fmt.Fprintf(cmd.Writer, "FAIL %s: %s\n", label, err)
					return &commandError{message: "Doctor checks failed.", cause: err}
				}
				fmt.Fprintf(cmd.Writer, "PASS %s\n", label)
				return nil
			}
			checker, ok := vmBackend.(backend.VersionChecker)
			if !ok {
				return report("backend compatibility", fmt.Errorf("this VM backend does not support version checks"))
			}
			version, err := checker.CheckVersion(ctx)
			label := "smolvm"
			if version != "" {
				label = version
			}
			if err := report(label, err); err != nil {
				return err
			}
			guest, ok := vmBackend.(backend.Guest)
			if !ok {
				return report("worker", fmt.Errorf("this VM backend does not support guest process connections"))
			}
			machines, err := vmBackend.List(ctx)
			if err != nil {
				return report("VM list", err)
			}
			name := cmd.Args().First()
			if strings.TrimSpace(name) == "" {
				name, err = selectMachine(ctx, cmd, machines)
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
				return report("VM", fmt.Errorf("VM %q not found", name))
			}
			switch target.State {
			case "running":
			case "stopped":
				start, err := confirmMachineStart(&inputPrompt{cmd: cmd}, name)
				if err != nil {
					return err
				}
				if !start {
					return report("worker", fmt.Errorf("VM %q is stopped; start it to check the worker", name))
				}
				if err := vmBackend.Start(ctx, name, commandStreams(cmd)); err != nil {
					return report("VM start", err)
				}
			default:
				return report("worker", fmt.Errorf("VM %q is %s, not running", name, target.State))
			}
			checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			err = workerdeploy.Check(checkCtx, guest, name, cmd.ErrWriter)
			return report(fmt.Sprintf("worker in %q (protocol %d)", name, protocol.Version), err)
		},
	}
}

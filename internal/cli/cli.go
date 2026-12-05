package cli

import "github.com/urfave/cli/v3"

func New(version string) *cli.Command {
	return &cli.Command{
		Name:    "svm",
		Usage:   "Frontend for managing VMs",
		Version: version,
		Commands: []*cli.Command{
			listCommand(),
			shellCommand(),
			machineStateCommand("up", "start", "running"),
			machineStateCommand("down", "stop", "stopped"),
		},
	}
}

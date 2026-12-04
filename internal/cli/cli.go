package cli

import "github.com/urfave/cli/v3"

func New(version string) *cli.Command {
	return &cli.Command{
		Name:    "svm",
		Usage:   "A simple wrapper around the smolvm CLI",
		Version: version,
		Commands: []*cli.Command{
			listCommand(),
			shellCommand(),
			machineStateCommand("up", "start", "running"),
			machineStateCommand("down", "stop", "stopped"),
		},
	}
}

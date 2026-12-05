package cli

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/urfave/cli/v3"
)

// VersionInfo describes the source and build of the executable.
type VersionInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	BuiltAt string `json:"built_at"`
}

func (v VersionInfo) String() string {
	return fmt.Sprintf("%s commit=%s built=%s", v.Version, v.Commit, v.BuiltAt)
}

func versionCommand(info VersionInfo) *cli.Command {
	return &cli.Command{
		Name:  "version",
		Usage: "Show version and build metadata",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "json", Usage: "Output build metadata as JSON"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Bool("json") {
				return json.NewEncoder(cmd.Root().Writer).Encode(info)
			}
			_, err := fmt.Fprintf(cmd.Root().Writer, "svm %s\n", info)
			return err
		},
	}
}

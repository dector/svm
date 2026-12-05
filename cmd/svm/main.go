package main

import (
	"context"
	"fmt"
	"os"

	urfave "github.com/urfave/cli/v3"

	"svm/internal/backend/smolvm"
	"svm/internal/cli"
	"svm/internal/workerassets"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildTime = "unknown"
)

func main() {
	workerassets.Retain()
	info := cli.VersionInfo{Version: version, Commit: commit, BuiltAt: buildTime}
	urfave.VersionPrinter = func(cmd *urfave.Command) {
		fmt.Fprintf(cmd.Root().Writer, "%s %s\n", cmd.Name, cmd.Version)
	}
	if err := cli.New(info, smolvm.Backend{}).Run(context.Background(), os.Args); err != nil {
		cli.PrintError(os.Stderr, err)
		os.Exit(1)
	}
}

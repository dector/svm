package main

import (
	"context"
	"os"

	"svm/internal/backend/smolvm"
	"svm/internal/cli"
)

var version = "dev"

func main() {
	if err := cli.New(version, smolvm.Backend{}).Run(context.Background(), os.Args); err != nil {
		cli.PrintError(os.Stderr, err)
		os.Exit(1)
	}
}

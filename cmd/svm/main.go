package main

import (
	"context"
	"fmt"
	"os"

	"svm/internal/cli"
)

var version = "dev"

func main() {
	if err := cli.New(version).Run(context.Background(), os.Args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

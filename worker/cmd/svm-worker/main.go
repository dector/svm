package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"svm/guest/internal/server"
	"svm/pkg/worker/protocol"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	stopClose := context.AfterFunc(ctx, func() { _ = os.Stdin.Close() })
	defer stopClose()

	if err := server.Run(ctx, protocol.NewJSON(os.Stdin, os.Stdout)); err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		fmt.Fprintln(os.Stderr, "svm-worker:", err)
		os.Exit(1)
	}
}

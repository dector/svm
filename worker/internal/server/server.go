package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"svm/pkg/execution"
	"svm/pkg/worker/protocol"
)

// Run serves one sequential worker session until EOF, cancellation, or a fatal error.
func Run(ctx context.Context, codec protocol.Codec) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := codec.Send(protocol.Message{Type: protocol.Hello, MaxProtocolVersion: protocol.Version}); err != nil {
		return err
	}

	// Codec has no cancellation method. Its owner should close the input on
	// cancellation to release any blocked Receive call.
	type received struct {
		message protocol.Message
		err     error
	}
	incoming := make(chan received)
	go func() {
		for {
			message, err := codec.Receive()
			select {
			case incoming <- received{message, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	receive := func() (protocol.Message, error) {
		select {
		case <-ctx.Done():
			return protocol.Message{}, ctx.Err()
		case item := <-incoming:
			return item.message, item.err
		}
	}
	sendError := func(err error) error {
		return codec.Send(protocol.Message{Type: protocol.Error, Error: err.Error()})
	}

	accept, err := receive()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if sendErr := sendError(err); sendErr != nil {
			return sendErr
		}
		return err
	}
	if accept.Type != protocol.Accept || accept.ProtocolVersion != protocol.Version {
		err := fmt.Errorf("expected accept with protocol_version %d", protocol.Version)
		if sendErr := sendError(err); sendErr != nil {
			return sendErr
		}
		return err
	}
	if err := codec.Send(protocol.Message{Type: protocol.Ready, ProtocolVersion: protocol.Version}); err != nil {
		return err
	}

	for {
		message, err := receive()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if sendErr := sendError(err); sendErr != nil {
				return sendErr
			}
			return err
		}
		if message.Type != protocol.Execute || message.Request == nil {
			if err := sendError(errors.New("expected execute with a request")); err != nil {
				return err
			}
			continue
		}
		result, err := execute(ctx, *message.Request)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if err := sendError(err); err != nil {
				return err
			}
			continue
		}
		if err := codec.Send(protocol.Message{Type: protocol.Result, Result: &result}); err != nil {
			return err
		}
	}
}

func execute(ctx context.Context, request execution.Request) (execution.Result, error) {
	if len(request.Argv) == 0 || request.Argv[0] == "" {
		return execution.Result{}, errors.New("argv must contain a nonempty executable")
	}
	command := exec.CommandContext(ctx, request.Argv[0], request.Argv[1:]...)
	// Bound waiting for output pipes inherited by surviving subprocesses.
	command.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	result := execution.Result{Stdout: stdout.String(), Stderr: stderr.String()}
	if err != nil {
		var exitError *exec.ExitError
		if !errors.As(err, &exitError) {
			return execution.Result{}, fmt.Errorf("execute: %w", err)
		}
		result.ExitCode = exitError.ExitCode()
	}
	return result, nil
}

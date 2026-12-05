package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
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

const maxCommandOutput = 16 << 20 // Combined stdout and stderr, in bytes.

// commandOutput shares one budget between os/exec's concurrent copy goroutines.
type commandOutput struct {
	mu       sync.Mutex
	size     int
	exceeded bool
	cancel   context.CancelFunc
}

type commandOutputWriter struct {
	output *commandOutput
	buffer bytes.Buffer
}

func (w *commandOutputWriter) Write(p []byte) (int, error) {
	w.output.mu.Lock()
	defer w.output.mu.Unlock()

	n := len(p)
	remaining := maxCommandOutput - w.output.size
	if len(p) > remaining {
		p = p[:remaining]
		if !w.output.exceeded {
			w.output.exceeded = true
			w.output.cancel()
		}
	}
	_, _ = w.buffer.Write(p)
	w.output.size += len(p)
	// Drain discarded output until cancellation and WaitDelay close the pipes.
	return n, nil
}

func execute(ctx context.Context, request execution.Request) (execution.Result, error) {
	if err := request.Validate(); err != nil {
		return execution.Result{}, err
	}
	if request.Features != nil {
		return executeFeatures(ctx, *request.Features)
	}
	if request.List != nil {
		return listPackages(), nil
	}
	if request.Update != nil {
		return updatePackages(ctx)
	}
	if request.Info != nil {
		return infoPackages(ctx, request.Info.Packages)
	}
	if request.Install != nil {
		return installPackages(ctx, request.Install.Packages)
	}
	return executeCommand(ctx, request.Argv, nil)
}

// A nil env inherits the worker environment.
func executeCommand(ctx context.Context, argv, env []string) (execution.Result, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	command.Env = env
	// Bound waiting for output pipes inherited by surviving subprocesses.
	command.WaitDelay = time.Second
	output := commandOutput{cancel: cancel}
	stdout := commandOutputWriter{output: &output}
	stderr := commandOutputWriter{output: &output}
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	// Run has joined both copy goroutines. The limit error takes precedence
	// over any exit status or cancellation error caused by killing the command.
	if output.exceeded {
		return execution.Result{}, fmt.Errorf("execute: combined stdout and stderr exceeded %d-byte (16 MiB) limit", maxCommandOutput)
	}
	if ctx.Err() != nil {
		return execution.Result{}, ctx.Err()
	}
	result := execution.Result{Stdout: stdout.buffer.String(), Stderr: stderr.buffer.String()}
	if err != nil {
		var exitError *exec.ExitError
		if !errors.As(err, &exitError) {
			return execution.Result{}, fmt.Errorf("execute: %w", err)
		}
		result.ExitCode = exitError.ExitCode()
	}
	return result, nil
}

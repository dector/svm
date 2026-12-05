// Package worker implements execution.Executor over a guest worker connection.
// Installing and launching the worker are the backend's responsibility.
package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"svm/pkg/execution"
	"svm/pkg/worker/protocol"
)

var ErrClosed = errors.New("worker connection closed")

// VersionMismatchError reports incompatible protocol versions, not build versions.
type VersionMismatchError struct {
	ClientVersion int
	WorkerVersion int
}

func (e *VersionMismatchError) Error() string {
	return fmt.Sprintf("worker protocol mismatch: client requires %d, worker supports %d", e.ClientVersion, e.WorkerVersion)
}

// RemoteError is an operation rejected or failed by the worker. Unlike a broken
// connection, this does not prevent subsequent requests on the same session.
type RemoteError struct{ Message string }

func (e *RemoteError) Error() string { return "worker: " + e.Message }

// Client owns its transport and serializes operations. Cancellation of an active
// exchange closes the entire session: without request IDs, it cannot be reused
// safely. Cancellation does not guarantee that a remote command was stopped.
type Client struct {
	transport io.ReadWriteCloser
	codec     protocol.Codec
	gate      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
	closeErr  error
}

var _ execution.Executor = (*Client)(nil)

// Connect takes ownership of transport, including on failure. Closing transport
// must interrupt blocked reads and writes (as net.Conn and process pipes do).
// No process is installed or started here, and no terminal should be allocated.
func Connect(ctx context.Context, transport io.ReadWriteCloser) (*Client, error) {
	if transport == nil {
		return nil, errors.New("worker transport is nil")
	}
	c := &Client{
		transport: transport,
		codec:     protocol.NewJSON(transport, transport),
		gate:      make(chan struct{}, 1),
		done:      make(chan struct{}),
	}
	c.gate <- struct{}{}
	err := c.exchange(ctx, func() error {
		hello, err := c.receive(protocol.Hello)
		if err != nil {
			return err
		}
		if hello.MaxProtocolVersion != protocol.Version {
			return &VersionMismatchError{ClientVersion: protocol.Version, WorkerVersion: hello.MaxProtocolVersion}
		}
		if err := c.codec.Send(protocol.Message{Type: protocol.Accept, ProtocolVersion: protocol.Version}); err != nil {
			return err
		}
		ready, err := c.receive(protocol.Ready)
		if err != nil {
			return err
		}
		if ready.ProtocolVersion != protocol.Version {
			return fmt.Errorf("worker confirmed unexpected protocol version %d", ready.ProtocolVersion)
		}
		return nil
	})
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Client) Execute(ctx context.Context, request execution.Request) (execution.Result, error) {
	if err := request.Validate(); err != nil {
		return execution.Result{}, err
	}
	// Own the slice for the duration of a potentially cancelled exchange.
	request.Argv = append([]string(nil), request.Argv...)
	if request.Install != nil {
		request.Install = &execution.InstallRequest{Packages: append([]execution.Package(nil), request.Install.Packages...)}
	}
	if request.Info != nil {
		request.Info = &execution.InfoRequest{Packages: append([]execution.Package(nil), request.Info.Packages...)}
	}
	if request.Features != nil {
		features := *request.Features
		request.Features = &features
	}
	var result execution.Result
	err := c.exchange(ctx, func() error {
		if err := c.codec.Send(protocol.Message{Type: protocol.Execute, Request: &request}); err != nil {
			return err
		}
		message, err := c.receive(protocol.Result)
		if err != nil {
			return err
		}
		if message.Result == nil {
			return errors.New("worker response has no result")
		}
		result = *message.Result
		return nil
	})
	if err != nil {
		return execution.Result{}, err
	}
	return result, nil
}

func (c *Client) receive(expected string) (protocol.Message, error) {
	m, err := c.codec.Receive()
	if err != nil {
		return protocol.Message{}, err
	}
	if m.Type == protocol.Error {
		return protocol.Message{}, &RemoteError{Message: m.Error}
	}
	if m.Type != expected {
		return protocol.Message{}, fmt.Errorf("expected worker %q, received %q", expected, m.Type)
	}
	return m, nil
}

func (c *Client) exchange(ctx context.Context, operation func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return ErrClosed
	case <-c.gate:
	}
	defer func() { c.gate <- struct{}{} }()
	select {
	case <-c.done:
		return ErrClosed
	default:
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	finished := make(chan error, 1)
	go func() { finished <- operation() }()
	select {
	case <-ctx.Done():
		_ = c.Close()
		return ctx.Err()
	case <-c.done:
		return ErrClosed
	case err := <-finished:
		var remote *RemoteError
		if err != nil && !errors.As(err, &remote) {
			_ = c.Close()
		}
		return err
	}
}

func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		close(c.done)
		c.closeErr = c.transport.Close()
	})
	return c.closeErr
}
